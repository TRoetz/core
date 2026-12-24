-- ITSM change management tables (phase 4).
-- Change requests with implementation windows, risk / impact / ownership and
-- CI links; protected change windows (maintenance / blackout / freeze /
-- business event / vendor maintenance / outage) backing the change calendar;
-- and the CI link table feeding the availability KPI. The approval lifecycle
-- itself lives in the shared workflow tables (built-in workflow
-- "itsm-change-management", seeded by the database layer) so the admin
-- /admin/workflows UI can edit it — nothing about the workflow is hardcoded
-- in the handlers.
--
-- Conventions follow itsm.sql: INTEGER autoincrement PKs, TEXT + CHECK for
-- enum columns, BOOLEAN true/false literals, CREATE INDEX IF NOT EXISTS.

-- ---------------------------------------------------------------------------
-- 1. CHANGES
-- ---------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS itsm_changes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	reference TEXT NOT NULL,                -- CHG-%05d, derived from id at insert time
	title TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	change_type TEXT NOT NULL CHECK (change_type IN ('standard', 'normal', 'emergency')),
	risk TEXT NOT NULL CHECK (risk IN ('low', 'medium', 'high')),
	impact TEXT NOT NULL CHECK (impact IN ('none', 'degraded', 'partial_outage', 'full_outage')),
	owner_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
	team TEXT NOT NULL DEFAULT '',
	approver TEXT NOT NULL DEFAULT '',
	window_start DATETIME NOT NULL,         -- implementation window
	window_end DATETIME NOT NULL,
	lead_minutes INTEGER NOT NULL DEFAULT 0,     -- required lead time before window_start
	buffer_minutes INTEGER NOT NULL DEFAULT 0,   -- required buffer after window_end
	release_name TEXT NOT NULL DEFAULT '',
	ticket_id INTEGER REFERENCES itsm_tickets(id) ON DELETE SET NULL,  -- related helpdesk ticket
	workflow_id INTEGER NOT NULL REFERENCES workflows(id) ON DELETE RESTRICT,
	status_id INTEGER NOT NULL REFERENCES statuses(id) ON DELETE RESTRICT,
	outcome TEXT CHECK (outcome IN ('success', 'failed')),  -- set when the change reaches "completed"
	created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_itsm_changes_window_start ON itsm_changes(window_start);
CREATE INDEX IF NOT EXISTS idx_itsm_changes_status ON itsm_changes(status_id);
CREATE INDEX IF NOT EXISTS idx_itsm_changes_workflow ON itsm_changes(workflow_id);
CREATE INDEX IF NOT EXISTS idx_itsm_changes_ticket ON itsm_changes(ticket_id);

-- ---------------------------------------------------------------------------
-- 2. CI LINKS
-- ---------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS itsm_change_cis (
	change_id INTEGER NOT NULL REFERENCES itsm_changes(id) ON DELETE CASCADE,
	asset_id INTEGER NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
	UNIQUE(change_id, asset_id)
);
CREATE INDEX IF NOT EXISTS idx_itsm_change_cis_asset ON itsm_change_cis(asset_id);

-- ---------------------------------------------------------------------------
-- 3. PROTECTED WINDOWS
-- ---------------------------------------------------------------------------
-- recurrence is validated by the handlers against
-- ^(DAILY|WEEKLY:DOW(,DOW)*|MONTHLY:DD)$ (no portable CHECK); NULL = one-off.

CREATE TABLE IF NOT EXISTS itsm_change_windows (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	kind TEXT NOT NULL CHECK (kind IN ('maintenance', 'blackout', 'freeze', 'business_event', 'vendor_maintenance', 'outage')),
	starts_at DATETIME NOT NULL,
	ends_at DATETIME NOT NULL,
	recurrence TEXT,                        -- NULL | DAILY | WEEKLY:MON,... | MONTHLY:DD
	change_id INTEGER REFERENCES itsm_changes(id) ON DELETE SET NULL,  -- window pinned to a change
	description TEXT NOT NULL DEFAULT '',
	created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_itsm_change_windows_starts ON itsm_change_windows(starts_at);