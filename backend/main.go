package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const listenAddr = "127.0.0.1:18177"

const (
	ActionCreate        = "create"
	ActionResolve       = "resolve"
	ActionArchive       = "archive"
	ActionBatchArchive  = "batch_archive"
)

var (
	validEventTypes = map[string]bool{
		"temperature":    true,
		"delay":          true,
		"package_damage": true,
		"shortage":       true,
	}
	validStatuses = map[string]bool{
		"pending":               true,
		"approved":              true,
		"rejected":              true,
		"more_info":             true,
		"pending_second_review": true,
		"archived":              true,
	}
	terminalStatuses = map[string]bool{
		"approved": true,
		"rejected": true,
	}
	pendingStatuses = map[string]bool{
		"pending":   true,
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
	ArchivedAt         string  `json:"archivedAt,omitempty"`
	ArchiveNote        string  `json:"archiveNote,omitempty"`
}

type OperationLog struct {
	ID        string `json:"id"`
	ClaimID   string `json:"claimId"`
	Action    string `json:"action"`
	Operator  string `json:"operator"`
	Remark    string `json:"remark"`
	CreatedAt string `json:"createdAt"`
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

type archiveClaimRequest struct {
	ArchiveNote string `json:"archiveNote"`
}

type batchArchiveRequest struct {
	IdleDays    int    `json:"idleDays"`
	ArchiveNote string `json:"archiveNote"`
}

type batchArchiveResponse struct {
	ArchivedCount     int      `json:"archivedCount"`
	SkippedIds        []string `json:"skippedIds,omitempty"`
	SecondReviewIds   []string `json:"secondReviewIds,omitempty"`
	Message           string   `json:"message,omitempty"`
}

type claimStore struct {
	mu     sync.RWMutex
	path   string
	logPath string
	claims []Claim
	logs   []OperationLog
}

func main() {
	exePath, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	baseDir := filepath.Dir(exePath)
	store, err := newClaimStore(
		filepath.Join(baseDir, "data", "claims.json"),
		filepath.Join(baseDir, "data", "logs.json"),
	)
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/claims", store.claimsHandler)
	mux.HandleFunc("/api/claims/batch-archive", store.batchArchiveHandler)
	mux.HandleFunc("/api/claims/", store.claimDetailHandler)
	mux.HandleFunc("/api/stats", store.statsHandler)

	frontendDir := filepath.Clean(filepath.Join(baseDir, "..", "frontend"))
	mux.Handle("/", http.FileServer(http.Dir(frontendDir)))

	log.Printf("coldchain claim service listening on http://%s", listenAddr)
	log.Fatal(http.ListenAndServe(listenAddr, loggingMiddleware(mux)))
}

func newClaimStore(path string, logPath string) (*claimStore, error) {
	store := &claimStore{path: path, logPath: logPath}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		store.claims = seedClaims()
		if err := store.saveClaimsLocked(); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else {
		if len(strings.TrimSpace(string(content))) == 0 {
			store.claims = seedClaims()
			if err := store.saveClaimsLocked(); err != nil {
				return nil, err
			}
		} else if err := json.Unmarshal(content, &store.claims); err != nil {
			return nil, fmt.Errorf("read claims data: %w", err)
		}
	}

	logContent, err := os.ReadFile(logPath)
	if errors.Is(err, os.ErrNotExist) {
		store.logs = seedLogs(store.claims)
		if err := store.saveLogsLocked(); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else {
		if len(strings.TrimSpace(string(logContent))) == 0 {
			store.logs = seedLogs(store.claims)
			if err := store.saveLogsLocked(); err != nil {
				return nil, err
			}
		} else if err := json.Unmarshal(logContent, &store.logs); err != nil {
			return nil, fmt.Errorf("read logs data: %w", err)
		}
	}

	return store, nil
}

func seedLogs(claims []Claim) []OperationLog {
	var logs []OperationLog
	seq := 1
	for _, c := range claims {
		now := c.CreatedAt
		logs = append(logs, OperationLog{
			ID:        nextLogID(now, seq),
			ClaimID:   c.ID,
			Action:    ActionCreate,
			Operator:  "system",
			Remark:    "初始化数据",
			CreatedAt: now,
		})
		seq++
		if c.Status != "pending" {
			logs = append(logs, OperationLog{
				ID:        nextLogID(now, seq),
				ClaimID:   c.ID,
				Action:    ActionResolve,
				Operator:  "system",
				Remark:    fmt.Sprintf("状态变更为 %s", c.Status),
				CreatedAt: now,
			})
			seq++
		}
	}
	return logs
}

func (s *claimStore) statsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	activeClaims := make([]Claim, 0, len(s.claims))
	for _, c := range s.claims {
		if c.Status != "archived" {
			activeClaims = append(activeClaims, c)
		}
	}

	totalCount := len(activeClaims)
	pendingCount := 0
	approvedAmount := 0.0
	for _, c := range activeClaims {
		if c.Status == "pending" || c.Status == "more_info" || c.Status == "pending_second_review" {
			pendingCount++
		}
		if c.Status == "approved" {
			approvedAmount += c.ApprovedAmount
		}
	}

	stats := map[string]interface{}{
		"totalCount":     totalCount,
		"pendingCount":   pendingCount,
		"approvedAmount": approvedAmount,
		"archivedCount":  len(s.claims) - totalCount,
	}
	writeJSON(w, http.StatusOK, stats)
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

func (s *claimStore) batchArchiveHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	s.batchArchiveClaims(w, r)
}

func (s *claimStore) claimDetailHandler(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/claims/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "claim not found")
		return
	}
	id := parts[0]
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodPatch:
			s.resolveClaim(w, r, id)
			return
		case http.MethodGet:
			s.mu.RLock()
			defer s.mu.RUnlock()
			for _, c := range s.claims {
				if c.ID == id {
					writeJSON(w, http.StatusOK, c)
					return
				}
			}
			writeError(w, http.StatusNotFound, "claim not found")
			return
		}
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if len(parts) == 2 {
		switch parts[1] {
		case "archive":
			if r.Method == http.MethodPost {
				s.archiveClaim(w, r, id)
				return
			}
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		case "logs":
			if r.Method == http.MethodGet {
				s.listClaimLogs(w, r, id)
				return
			}
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
	}
	writeError(w, http.StatusNotFound, "not found")
}

func (s *claimStore) listClaims(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	eventType := strings.TrimSpace(r.URL.Query().Get("eventType"))
	archivedParam := strings.TrimSpace(r.URL.Query().Get("archived"))
	includeArchived := false
	if archivedParam != "" {
		v, err := strconv.ParseBool(archivedParam)
		if err == nil {
			includeArchived = v
		}
	}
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
		skipArchived := !includeArchived && status != "archived"
		if skipArchived && claim.Status == "archived" {
			continue
		}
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
	oldClaimsLen := len(s.claims)
	oldLogsLen := len(s.logs)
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
	s.appendLogLocked(claim.ID, ActionCreate, "admin", "创建赔付申请", now)
	if err := s.saveAllLocked(); err != nil {
		s.claims = s.claims[:oldClaimsLen]
		s.logs = s.logs[:oldLogsLen]
		writeError(w, http.StatusInternalServerError, "创建失败，数据已回滚，请重试")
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

	now := time.Now().Format(time.RFC3339)
	for i := range s.claims {
		if s.claims[i].ID != id {
			continue
		}
		if s.claims[i].Status == "archived" {
			writeError(w, http.StatusBadRequest, "已归档申请不可再处理")
			return
		}
		oldStatus := s.claims[i].Status
		oldClaim := s.claims[i]
		oldLogsLen := len(s.logs)
		s.claims[i].Status = req.Status
		s.claims[i].ApprovedAmount = req.ApprovedAmount
		s.claims[i].HandlerNote = req.HandlerNote
		s.claims[i].UpdatedAt = now
		remark := fmt.Sprintf("状态变更: %s -> %s", oldStatus, req.Status)
		if req.HandlerNote != "" {
			remark += fmt.Sprintf("; 处理说明: %s", req.HandlerNote)
		}
		s.appendLogLocked(id, ActionResolve, "admin", remark, now)
		if err := s.saveAllLocked(); err != nil {
			s.claims[i] = oldClaim
			s.logs = s.logs[:oldLogsLen]
			writeError(w, http.StatusInternalServerError, "处理失败，数据已回滚，请重试")
			return
		}
		writeJSON(w, http.StatusOK, s.claims[i])
		return
	}
	writeError(w, http.StatusNotFound, "claim not found")
}

func (s *claimStore) archiveClaim(w http.ResponseWriter, r *http.Request, id string) {
	var req archiveClaimRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		if !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid json body")
			return
		}
	}
	req.ArchiveNote = strings.TrimSpace(req.ArchiveNote)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().Format(time.RFC3339)
	for i := range s.claims {
		if s.claims[i].ID != id {
			continue
		}
		if s.claims[i].Status == "archived" {
			writeError(w, http.StatusBadRequest, "申请已归档，不可重复操作")
			return
		}
		if s.claims[i].Status == "pending_second_review" {
			writeError(w, http.StatusBadRequest, "申请处于待二审状态，请先取消二审后再归档")
			return
		}
		if !terminalStatuses[s.claims[i].Status] {
			writeError(w, http.StatusBadRequest, "仅终态申请（已通过/已驳回）可手动归档")
			return
		}
		oldStatus := s.claims[i].Status
		oldClaim := s.claims[i]
		oldLogsLen := len(s.logs)
		s.claims[i].Status = "archived"
		s.claims[i].ArchivedAt = now
		s.claims[i].ArchiveNote = req.ArchiveNote
		s.claims[i].UpdatedAt = now
		remark := fmt.Sprintf("状态变更: %s -> archived", oldStatus)
		if req.ArchiveNote != "" {
			remark += fmt.Sprintf("; 归档备注: %s", req.ArchiveNote)
		}
		s.appendLogLocked(id, ActionArchive, "admin", remark, now)
		if err := s.saveAllLocked(); err != nil {
			s.claims[i] = oldClaim
			s.logs = s.logs[:oldLogsLen]
			writeError(w, http.StatusInternalServerError, "归档失败，数据已回滚，请重试")
			return
		}
		writeJSON(w, http.StatusOK, s.claims[i])
		return
	}
	writeError(w, http.StatusNotFound, "claim not found")
}

func (s *claimStore) batchArchiveClaims(w http.ResponseWriter, r *http.Request) {
	var req batchArchiveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if req.IdleDays <= 0 {
		writeError(w, http.StatusBadRequest, "idleDays 必须大于 0")
		return
	}
	req.ArchiveNote = strings.TrimSpace(req.ArchiveNote)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	nowStr := now.Format(time.RFC3339)
	cutoff := now.Add(-time.Duration(req.IdleDays) * 24 * time.Hour)

	// --- Stage 1: 预扫描 ---
	// 发现任何 pending_second_review → 整体拒绝本次操作，不进行任何归档
	var secondReviewIds []string
	for _, c := range s.claims {
		if c.Status == "pending_second_review" {
			secondReviewIds = append(secondReviewIds, c.ID)
		}
	}
	if len(secondReviewIds) > 0 {
		msg := fmt.Sprintf(
			"批量归档已取消：检测到 %d 条申请处于待二审状态，请先取消二审后再归档。待二审 ID：%s",
			len(secondReviewIds),
			strings.Join(secondReviewIds, ", "),
		)
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	// --- Stage 2: 收集符合归档条件的目标 ---
	type target struct {
		idx      int
		oldClaim Claim
	}
	var targets []target
	var skippedIds []string

	for i := range s.claims {
		c := &s.claims[i]
		if c.Status == "archived" {
			continue
		}
		if !pendingStatuses[c.Status] {
			continue
		}
		updatedAt, err := time.Parse(time.RFC3339, c.UpdatedAt)
		if err != nil {
			skippedIds = append(skippedIds, c.ID)
			continue
		}
		if updatedAt.After(cutoff) {
			continue
		}
		targets = append(targets, target{idx: i, oldClaim: *c})
	}

	archivedCount := len(targets)
	if archivedCount == 0 && len(skippedIds) == 0 {
		writeJSON(w, http.StatusOK, batchArchiveResponse{
			ArchivedCount: 0,
			Message:       "批量归档完成：未命中符合条件的申请",
		})
		return
	}

	// --- Stage 3: 备份 + 修改内存 ---
	oldLogsLen := len(s.logs)
	for _, t := range targets {
		c := &s.claims[t.idx]
		oldStatus := c.Status
		c.Status = "archived"
		c.ArchivedAt = nowStr
		c.ArchiveNote = req.ArchiveNote
		c.UpdatedAt = nowStr
		remark := fmt.Sprintf("批量归档(超过 %d 天无操作): %s -> archived", req.IdleDays, oldStatus)
		if req.ArchiveNote != "" {
			remark += fmt.Sprintf("; 归档备注: %s", req.ArchiveNote)
		}
		s.appendLogLocked(c.ID, ActionBatchArchive, "admin", remark, nowStr)
	}

	// --- Stage 4: 持久化，失败则整体回滚 ---
	if err := s.saveAllLocked(); err != nil {
		// 回滚所有 claims
		for _, t := range targets {
			s.claims[t.idx] = t.oldClaim
		}
		// 回滚 logs
		s.logs = s.logs[:oldLogsLen]
		writeError(w, http.StatusInternalServerError, "批量归档失败，数据已全部回滚，请重试")
		return
	}

	// --- Stage 5: 成功响应 ---
	var message string
	if archivedCount > 0 && len(skippedIds) > 0 {
		message = fmt.Sprintf("批量归档完成：已归档 %d 条，跳过 %d 条（时间解析失败）", archivedCount, len(skippedIds))
	} else if archivedCount > 0 {
		message = fmt.Sprintf("批量归档完成：已归档 %d 条", archivedCount)
	} else {
		message = fmt.Sprintf("批量归档完成：未命中符合条件的申请，跳过 %d 条（时间解析失败）", len(skippedIds))
	}

	writeJSON(w, http.StatusOK, batchArchiveResponse{
		ArchivedCount: archivedCount,
		SkippedIds:    skippedIds,
		Message:       message,
	})
}

func (s *claimStore) listClaimLogs(w http.ResponseWriter, r *http.Request, id string) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	found := false
	for _, c := range s.claims {
		if c.ID == id {
			found = true
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "claim not found")
		return
	}

	var result []OperationLog
	for _, l := range s.logs {
		if l.ClaimID == id {
			result = append(result, l)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt > result[j].CreatedAt
	})
	writeJSON(w, http.StatusOK, result)
}

func (s *claimStore) appendLogLocked(claimID string, action string, operator string, remark string, createdAt string) {
	s.logs = append(s.logs, OperationLog{
		ID:        nextLogID(createdAt, len(s.logs)+1),
		ClaimID:   claimID,
		Action:    action,
		Operator:  operator,
		Remark:    remark,
		CreatedAt: createdAt,
	})
}

func (s *claimStore) saveAllLocked() error {
	claimsContent, err := json.MarshalIndent(s.claims, "", "  ")
	if err != nil {
		return err
	}
	logsContent, err := json.MarshalIndent(s.logs, "", "  ")
	if err != nil {
		return err
	}

	claimsTmp := s.path + ".tmp"
	logsTmp := s.logPath + ".tmp"

	if err := os.WriteFile(claimsTmp, claimsContent, 0644); err != nil {
		return err
	}
	if err := os.WriteFile(logsTmp, logsContent, 0644); err != nil {
		os.Remove(claimsTmp)
		return err
	}

	if err := os.Rename(logsTmp, s.logPath); err != nil {
		os.Remove(claimsTmp)
		os.Remove(logsTmp)
		return err
	}
	if err := os.Rename(claimsTmp, s.path); err != nil {
		os.Remove(claimsTmp)
		return err
	}

	return nil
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
	if !validStatuses[req.Status] || req.Status == "pending" || req.Status == "archived" {
		return errors.New("status must be approved, rejected, more_info, or pending_second_review")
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

func (s *claimStore) saveClaimsLocked() error {
	content, err := json.MarshalIndent(s.claims, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, content, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *claimStore) saveLogsLocked() error {
	content, err := json.MarshalIndent(s.logs, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.logPath + ".tmp"
	if err := os.WriteFile(tmp, content, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.logPath)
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

func nextLogID(now string, seq int) string {
	parsed, err := time.Parse(time.RFC3339, now)
	if err != nil {
		parsed = time.Now()
	}
	return fmt.Sprintf("LOG-%s-%06d", parsed.Format("20060102"), seq)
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
