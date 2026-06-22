CREATE TABLE coldchain_claims (
    id TEXT PRIMARY KEY,
    shipment_no TEXT NOT NULL UNIQUE,
    store_name TEXT NOT NULL,
    contact_name TEXT NOT NULL,
    event_type TEXT NOT NULL CHECK (event_type IN ('temperature', 'delay', 'package_damage', 'shortage')),
    temperature_celsius REAL NOT NULL,
    requested_amount REAL NOT NULL CHECK (requested_amount > 0),
    description TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'more_info', 'pending_second_review', 'archived')),
    approved_amount REAL NOT NULL DEFAULT 0 CHECK (approved_amount >= 0),
    handler_note TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    archived_at TEXT,
    archive_note TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_coldchain_claims_status ON coldchain_claims(status);
CREATE INDEX idx_coldchain_claims_event_type ON coldchain_claims(event_type);
CREATE INDEX idx_coldchain_claims_created_at ON coldchain_claims(created_at);
CREATE INDEX idx_coldchain_claims_updated_at ON coldchain_claims(updated_at);

CREATE TABLE coldchain_operation_logs (
    id TEXT PRIMARY KEY,
    claim_id TEXT NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('create', 'resolve', 'archive', 'batch_archive', 'withdraw', 'reapply', 'cancel_second_review', 'start_second_review')),
    operator TEXT NOT NULL,
    remark TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX idx_coldchain_operation_logs_claim_id ON coldchain_operation_logs(claim_id);
CREATE INDEX idx_coldchain_operation_logs_created_at ON coldchain_operation_logs(created_at);

INSERT INTO coldchain_claims (
    id,
    shipment_no,
    store_name,
    contact_name,
    event_type,
    temperature_celsius,
    requested_amount,
    description,
    status,
    approved_amount,
    handler_note,
    created_at,
    updated_at,
    archived_at,
    archive_note
) VALUES (
    'CLM-20260621-0001',
    'SHIP-DEMO-001',
    'Demo Store',
    'Demo Contact',
    'temperature',
    9.8,
    860.00,
    'Frozen goods arrived above agreed temperature for 42 minutes.',
    'pending',
    0,
    '',
    '2026-06-21T09:00:00+08:00',
    '2026-06-21T09:00:00+08:00',
    NULL,
    ''
);

INSERT INTO coldchain_operation_logs (
    id,
    claim_id,
    action,
    operator,
    remark,
    created_at
) VALUES (
    'LOG-20260621-000001',
    'CLM-20260621-0001',
    'create',
    'system',
    '初始化数据',
    '2026-06-21T09:00:00+08:00'
);
