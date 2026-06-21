package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const listenAddr = "127.0.0.1:18176"

var (
	validEventTypes = map[string]bool{
		"temperature":    true,
		"delay":          true,
		"package_damage": true,
		"shortage":       true,
	}
	validStatuses = map[string]bool{
		"pending":   true,
		"approved":  true,
		"rejected":  true,
		"more_info": true,
	}
)

type Claim struct {
	ID                 string  `json:"id"`
	ShipmentNo         string  `json:"shipmentNo"`
	StoreName          string  `json:"storeName"`
	ContactName        string  `json:"contactName"`
	EventType          string  `json:"eventType"`
	TemperatureCelsius float64 `json:"temperatureCelsius"`
	RequestedAmount    float64 `json:"requestedAmount"`
	Description        string  `json:"description"`
	Status             string  `json:"status"`
	ApprovedAmount     float64 `json:"approvedAmount"`
	HandlerNote        string  `json:"handlerNote"`
	CreatedAt          string  `json:"createdAt"`
	UpdatedAt          string  `json:"updatedAt"`
}

type createClaimRequest struct {
	ShipmentNo         string  `json:"shipmentNo"`
	StoreName          string  `json:"storeName"`
	ContactName        string  `json:"contactName"`
	EventType          string  `json:"eventType"`
	TemperatureCelsius float64 `json:"temperatureCelsius"`
	RequestedAmount    float64 `json:"requestedAmount"`
	Description        string  `json:"description"`
}

type resolveClaimRequest struct {
	Status         string  `json:"status"`
	ApprovedAmount float64 `json:"approvedAmount"`
	HandlerNote    string  `json:"handlerNote"`
}

type claimStore struct {
	mu     sync.RWMutex
	path   string
	claims []Claim
}

func main() {
	exePath, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	baseDir := filepath.Dir(exePath)
	store, err := newClaimStore(filepath.Join(baseDir, "data", "claims.json"))
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/claims", store.claimsHandler)
	mux.HandleFunc("/api/claims/", store.claimHandler)

	frontendDir := filepath.Clean(filepath.Join(baseDir, "..", "frontend"))
	mux.Handle("/", http.FileServer(http.Dir(frontendDir)))

	log.Printf("coldchain claim service listening on http://%s", listenAddr)
	log.Fatal(http.ListenAndServe(listenAddr, loggingMiddleware(mux)))
}

func newClaimStore(path string) (*claimStore, error) {
	store := &claimStore{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		store.claims = seedClaims()
		if err := store.saveLocked(); err != nil {
			return nil, err
		}
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(content))) == 0 {
		store.claims = seedClaims()
		if err := store.saveLocked(); err != nil {
			return nil, err
		}
		return store, nil
	}
	if err := json.Unmarshal(content, &store.claims); err != nil {
		return nil, fmt.Errorf("read claims data: %w", err)
	}
	return store, nil
}

func (s *claimStore) claimsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.listClaims(w, r)
	case http.MethodPost:
		s.createClaim(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *claimStore) claimHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/claims/")
	id = strings.TrimSpace(id)
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusNotFound, "claim not found")
		return
	}
	s.resolveClaim(w, r, id)
}

func (s *claimStore) listClaims(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	eventType := strings.TrimSpace(r.URL.Query().Get("eventType"))
	if status != "" && !validStatuses[status] {
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	if eventType != "" && !validEventTypes[eventType] {
		writeError(w, http.StatusBadRequest, "invalid event type")
		return
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var result []Claim
	for _, claim := range s.claims {
		if status != "" && claim.Status != status {
			continue
		}
		if eventType != "" && claim.EventType != eventType {
			continue
		}
		result = append(result, claim)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt > result[j].CreatedAt
	})
	writeJSON(w, http.StatusOK, result)
}

func (s *claimStore) createClaim(w http.ResponseWriter, r *http.Request) {
	var req createClaimRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	req.ShipmentNo = strings.TrimSpace(req.ShipmentNo)
	req.StoreName = strings.TrimSpace(req.StoreName)
	req.ContactName = strings.TrimSpace(req.ContactName)
	req.EventType = normalizeKey(req.EventType)
	req.Description = strings.TrimSpace(req.Description)
	if err := validateCreateRequest(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, claim := range s.claims {
		if strings.EqualFold(claim.ShipmentNo, req.ShipmentNo) {
			writeError(w, http.StatusConflict, "shipment claim already exists")
			return
		}
	}
	now := time.Now().Format(time.RFC3339)
	claim := Claim{
		ID:                 nextClaimID(now, len(s.claims)+1),
		ShipmentNo:         req.ShipmentNo,
		StoreName:          req.StoreName,
		ContactName:        req.ContactName,
		EventType:          req.EventType,
		TemperatureCelsius: req.TemperatureCelsius,
		RequestedAmount:    req.RequestedAmount,
		Description:        req.Description,
		Status:             "pending",
		ApprovedAmount:     0,
		HandlerNote:        "",
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	s.claims = append(s.claims, claim)
	if err := s.saveLocked(); err != nil {
		writeError(w, http.StatusInternalServerError, "save claim failed")
		return
	}
	writeJSON(w, http.StatusCreated, claim)
}

func (s *claimStore) resolveClaim(w http.ResponseWriter, r *http.Request, id string) {
	var req resolveClaimRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	req.Status = normalizeKey(req.Status)
	req.HandlerNote = strings.TrimSpace(req.HandlerNote)
	if err := validateResolveRequest(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.claims {
		if s.claims[i].ID != id {
			continue
		}
		s.claims[i].Status = req.Status
		s.claims[i].ApprovedAmount = req.ApprovedAmount
		s.claims[i].HandlerNote = req.HandlerNote
		s.claims[i].UpdatedAt = time.Now().Format(time.RFC3339)
		if err := s.saveLocked(); err != nil {
			writeError(w, http.StatusInternalServerError, "save claim failed")
			return
		}
		writeJSON(w, http.StatusOK, s.claims[i])
		return
	}
	writeError(w, http.StatusNotFound, "claim not found")
}

func validateCreateRequest(req createClaimRequest) error {
	if len(req.ShipmentNo) < 4 || len(req.ShipmentNo) > 40 {
		return errors.New("shipment number must be 4 to 40 characters")
	}
	if req.StoreName == "" || len(req.StoreName) > 80 {
		return errors.New("store name is required and must be within 80 characters")
	}
	if req.ContactName == "" || len(req.ContactName) > 40 {
		return errors.New("contact name is required and must be within 40 characters")
	}
	if !validEventTypes[req.EventType] {
		return errors.New("invalid event type")
	}
	if req.TemperatureCelsius < -40 || req.TemperatureCelsius > 40 {
		return errors.New("temperature must be between -40 and 40")
	}
	if req.RequestedAmount <= 0 || req.RequestedAmount > 100000 {
		return errors.New("requested amount must be between 0 and 100000")
	}
	if len(req.Description) < 8 || len(req.Description) > 500 {
		return errors.New("description must be 8 to 500 characters")
	}
	return nil
}

func validateResolveRequest(req resolveClaimRequest) error {
	if !validStatuses[req.Status] || req.Status == "pending" {
		return errors.New("status must be approved, rejected, or more_info")
	}
	if req.HandlerNote == "" || len(req.HandlerNote) > 300 {
		return errors.New("handler note is required and must be within 300 characters")
	}
	if req.Status == "approved" {
		if req.ApprovedAmount <= 0 || req.ApprovedAmount > 100000 {
			return errors.New("approved amount must be between 0 and 100000")
		}
		return nil
	}
	if req.ApprovedAmount != 0 {
		return errors.New("approved amount must be 0 unless approved")
	}
	return nil
}

func (s *claimStore) saveLocked() error {
	content, err := json.MarshalIndent(s.claims, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, content, 0644)
}

func seedClaims() []Claim {
	now := time.Now().Add(-2 * time.Hour).Format(time.RFC3339)
	return []Claim{
		{
			ID:                 "CLM-" + time.Now().Format("20060102") + "-0001",
			ShipmentNo:         "SHIP-DEMO-001",
			StoreName:          "Demo Store",
			ContactName:        "Demo Contact",
			EventType:          "temperature",
			TemperatureCelsius: 9.8,
			RequestedAmount:    860,
			Description:        "Frozen goods arrived above agreed temperature for 42 minutes.",
			Status:             "pending",
			ApprovedAmount:     0,
			HandlerNote:        "",
			CreatedAt:          now,
			UpdatedAt:          now,
		},
	}
}

func nextClaimID(now string, seq int) string {
	parsed, err := time.Parse(time.RFC3339, now)
	if err != nil {
		parsed = time.Now()
	}
	return fmt.Sprintf("CLM-%s-%04d", parsed.Format("20060102"), seq)
}

func normalizeKey(value string) string {
	return strings.TrimSpace(strings.ToLower(value))
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, r.URL.String())
		next.ServeHTTP(w, r)
	})
}
