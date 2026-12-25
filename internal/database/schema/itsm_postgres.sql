-- ITSM (IT Service Management) ticket module tables.
-- Standalone helpdesk tickets: a seeded ticket-type catalogue, tickets with a
-- status/priority workflow, and a per-ticket comment thread. Tickets are NOT
-- work items and never appear in boards/JQL/queues.
--
-- Conventions follow srm_postgres.sql: SERIAL PKs, TIMESTAMPTZ timestamps,
-- TEXT + CHECK for enum columns, BOOLEAN true/false literals.

-- ---------------------------------------------------------------------------
-- 1. TICKET TYPES (catalogue)
-- ---------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS itsm_ticket_types (
	id SERIAL PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	description TEXT NOT NULL DEFAULT '',
	icon TEXT NOT NULL DEFAULT '',          -- tabler icon name; '' falls back to a neutral icon
	color TEXT NOT NULL DEFAULT '',
	is_active BOOLEAN NOT NULL DEFAULT true,
	display_order INTEGER NOT NULL DEFAULT 0,
	created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
	updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);

-- ---------------------------------------------------------------------------
-- 2. TICKETS
-- ---------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS itsm_tickets (
	id SERIAL PRIMARY KEY,
	title TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	ticket_type_id INTEGER NOT NULL REFERENCES itsm_ticket_types(id) ON DELETE RESTRICT,
	status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'in_progress', 'pending', 'resolved', 'closed', 'cancelled')),
	priority TEXT NOT NULL DEFAULT 'medium' CHECK (priority IN ('low', 'medium', 'high', 'critical')),
	requester_name TEXT NOT NULL DEFAULT '',   -- free text: ticket is logged on behalf of anyone
	requester_email TEXT NOT NULL DEFAULT '',
	assignee_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
	asset_id INTEGER REFERENCES assets(id) ON DELETE SET NULL,  -- CMDB configuration item this ticket is about
	assignee_group_id INTEGER REFERENCES groups(id) ON DELETE SET NULL,  -- group owning the ticket (assignee may be a member)
	backlog_workspace_id INTEGER REFERENCES workspaces(id) ON DELETE SET NULL,  -- workspace the backlog task is filed in
	backlog_item_id INTEGER,  -- filed backlog item (no FK: items may outlive references)
	created_by INTEGER REFERENCES users(id) ON DELETE RESTRICT,  -- NULL for public-intake tickets
	source TEXT NOT NULL DEFAULT 'internal' CHECK (source IN ('internal', 'public')),
	triage_state TEXT NOT NULL DEFAULT 'none' CHECK (triage_state IN ('none', 'pending', 'triaged', 'failed')),
	triage_summary TEXT NOT NULL DEFAULT '',
	triage_at TIMESTAMPTZ,
	triage_stepflow_status TEXT NOT NULL DEFAULT '',
	triage_error TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
	updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_itsm_tickets_status ON itsm_tickets(status);
CREATE INDEX IF NOT EXISTS idx_itsm_tickets_type ON itsm_tickets(ticket_type_id);
CREATE INDEX IF NOT EXISTS idx_itsm_tickets_assignee ON itsm_tickets(assignee_id);
CREATE INDEX IF NOT EXISTS idx_itsm_tickets_triage_state ON itsm_tickets(triage_state);
CREATE INDEX IF NOT EXISTS idx_itsm_tickets_asset ON itsm_tickets(asset_id);
CREATE INDEX IF NOT EXISTS idx_itsm_tickets_assignee_group ON itsm_tickets(assignee_group_id);
CREATE INDEX IF NOT EXISTS idx_itsm_tickets_backlog_workspace ON itsm_tickets(backlog_workspace_id);

-- ---------------------------------------------------------------------------
-- 3. COMMENTS (text only; no attachments in this iteration)
-- ---------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS itsm_ticket_comments (
	id SERIAL PRIMARY KEY,
	ticket_id INTEGER NOT NULL REFERENCES itsm_tickets(id) ON DELETE CASCADE,
	author_id INTEGER REFERENCES users(id) ON DELETE CASCADE,  -- NULL for system comments (AI triage)
	body TEXT NOT NULL,
	created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_itsm_comments_ticket ON itsm_ticket_comments(ticket_id);

-- ---------------------------------------------------------------------------
-- 3b. CMDB SCOPE (phase 3b): which asset types / categories a ticket type's
-- CI picker may offer. Empty scope = no restriction.
-- ---------------------------------------------------------------------------

CREATE TABLE IF NOT EXISTS itsm_ticket_type_asset_types (
	ticket_type_id INTEGER NOT NULL,
	asset_type_id INTEGER NOT NULL,
	PRIMARY KEY (ticket_type_id, asset_type_id),
	FOREIGN KEY (ticket_type_id) REFERENCES itsm_ticket_types(id) ON DELETE CASCADE,
	FOREIGN KEY (asset_type_id) REFERENCES asset_types(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS itsm_ticket_type_asset_categories (
	ticket_type_id INTEGER NOT NULL,
	category_id INTEGER NOT NULL,
	PRIMARY KEY (ticket_type_id, category_id),
	FOREIGN KEY (ticket_type_id) REFERENCES itsm_ticket_types(id) ON DELETE CASCADE,
	FOREIGN KEY (category_id) REFERENCES asset_categories(id) ON DELETE CASCADE
);

-- ---------------------------------------------------------------------------
-- Seeds (idempotent)
-- ---------------------------------------------------------------------------

-- Default ticket catalogue: ON CONFLICT (name) DO NOTHING.
INSERT INTO itsm_ticket_types (name, description, icon, display_order) VALUES
	('Request a New Account', 'Create or restore a user account', 'user-plus', 10),
	('Network Change or Job', 'Network changes, connectivity jobs, or infrastructure work', 'network', 20),
	('Software or Service Request', 'New software, licences, or managed services', 'package', 30),
	('Access / IAM Request', 'Access to systems, groups, or IAM roles', '', 40),
	('General IT Request', 'Anything else the ITSM team should handle', '', 50)
ON CONFLICT (name) DO NOTHING;

-- Module settings (phase 2): public intake toggle, AI triage, StepFlow relay.
-- The handler upserts values at runtime; the StepFlow token is write-only.
INSERT INTO system_settings(key, value, value_type, description, category) VALUES
	('itsm.public_enabled', 'false', 'boolean', 'Serve the unauthenticated public ITSM intake page', 'itsm'),
	('itsm.ai_triage_enabled', 'false', 'boolean', 'Run AI triage on public tickets (manual run and background poller)', 'itsm'),
	('itsm.ai_triage_prompt', '', 'string', 'Custom system prompt for the ITSM triage agent (empty = built-in default)', 'itsm'),
	('itsm.stepflow_url', '', 'string', 'StepFlowBuilder webhook URL that receives itsm.ticket.triaged events', 'itsm'),
	('itsm.stepflow_token', '', 'string', 'Bearer token for the StepFlow webhook (write-only, never serialized)', 'itsm'),
	('itsm.backlog_assignment_enabled', 'false', 'boolean', 'Allow ITSM tickets to file backlog tasks in a workspace', 'itsm'),
	('itsm.notify_email_enabled', 'false', 'boolean', 'Email the ticket requester on ticket events (created, status change, comment)', 'itsm'),
	('itsm.notify_teams_enabled', 'false', 'boolean', 'Post ITSM ticket events to a Microsoft Teams incoming webhook', 'itsm'),
	('itsm.notify_teams_webhook', '', 'string', 'Teams incoming-webhook URL for ITSM notifications (write-only, never serialized)', 'itsm'),
	('itsm.notify_slack_enabled', 'false', 'boolean', 'Post ITSM ticket events to a Slack incoming webhook', 'itsm'),
	('itsm.notify_slack_webhook', '', 'string', 'Slack incoming-webhook URL for ITSM notifications (write-only, never serialized)', 'itsm')
ON CONFLICT (key) DO NOTHING;

-- Built-in helpdesk group + module grants. groups.name is NOT unique, so the
-- group row uses the p3m.sql-proven INSERT ... SELECT ... WHERE NOT EXISTS
-- shape; the grant rows skip (group, permission) pairs that already exist.
-- Requires the itsm.view / itsm.manage permission rows to exist already
-- (fresh installs get them from permissions_postgres.sql; migrations seed
-- them just before this schema runs).
INSERT INTO groups (name, description, is_system_group, is_active)
SELECT 'ITSM', 'ITSM helpdesk team', true, true
WHERE NOT EXISTS (SELECT 1 FROM groups WHERE name = 'ITSM');

INSERT INTO group_global_permissions (group_id, permission_id)
SELECT g.id, p.id
FROM groups g JOIN permissions p ON p.permission_key IN ('itsm.view', 'itsm.manage')
WHERE g.name = 'ITSM'
  AND NOT EXISTS (
	SELECT 1 FROM group_global_permissions ggp
	WHERE ggp.group_id = g.id AND ggp.permission_id = p.id
  );
