CREATE TABLE coldchain_claims (
    id TEXT PRIMARY KEY,
    shipment_no TEXT NOT NULL UNIQUE,
    store_name TEXT NOT NULL,
    contact_name TEXT NOT NULL,
    event_type TEXT NOT NULL CHECK (event_type IN ('temperature', 'delay', 'package_damage', 'shortage')),
    temperature_celsius REAL NOT NULL,
    requested_amount REAL NOT NULL CHECK (requested_amount > 0),
    description TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'more_info')),
    approved_amount REAL NOT NULL DEFAULT 0 CHECK (approved_amount >= 0),
    handler_note TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    more_info_sub_status TEXT CHECK (more_info_sub_status IN ('waiting_reply', 'replied', NULL)),
    more_info_deadline TEXT,
    version INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE coldchain_supplement_messages (
    id TEXT PRIMARY KEY,
    claim_id TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('handler', 'applicant')),
    content TEXT NOT NULL,
    created_at TEXT NOT NULL,
    FOREIGN KEY (claim_id) REFERENCES coldchain_claims(id) ON DELETE CASCADE
);

CREATE INDEX idx_coldchain_claims_status ON coldchain_claims(status);
CREATE INDEX idx_coldchain_claims_event_type ON coldchain_claims(event_type);
CREATE INDEX idx_coldchain_claims_created_at ON coldchain_claims(created_at);
CREATE INDEX idx_supplement_messages_claim ON coldchain_supplement_messages(claim_id);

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
    version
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
    1
);
