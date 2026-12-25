package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/lib/pq"
)

// pgJSONBColumnsCheck reports whether every named column already has the
// JSONB type, so type-conversion migrations stamp instead of re-running.
func pgJSONBColumnsCheck(columns ...[2]string) func(Database) (bool, error) {
	return func(db Database) (bool, error) {
		for _, column := range columns {
			var count int
			err := db.QueryRow(fmt.Sprintf(
				"SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='%s' AND column_name='%s' AND data_type='jsonb'",
				column[0], column[1],
			)).Scan(&count)
			if err != nil {
				return false, err
			}
			if count == 0 {
				return false, nil
			}
		}
		return true, nil
	}
}

const zammadSchemaMigrationSQLite = `
	CREATE TABLE zammad_connections (
		provider_id TEXT PRIMARY KEY,
		credential_id INTEGER NOT NULL,
		base_url TEXT NOT NULL,
		default_group_id INTEGER,
		default_group_name TEXT DEFAULT '',
		allowed_group_ids TEXT NOT NULL DEFAULT '[]',
		default_customer TEXT NOT NULL,
		correlation_field TEXT NOT NULL DEFAULT 'windshift_item_key',
		closed_state_ids TEXT NOT NULL DEFAULT '[]',
		completion_status_id INTEGER,
		applies_to_all_workspaces BOOLEAN NOT NULL DEFAULT false,
		last_tested_at DATETIME,
		last_test_error TEXT DEFAULT '',
		created_by INTEGER,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (provider_id) REFERENCES integration_providers(id) ON DELETE CASCADE,
		FOREIGN KEY (credential_id) REFERENCES action_credentials(id) ON DELETE RESTRICT,
		FOREIGN KEY (completion_status_id) REFERENCES statuses(id) ON DELETE SET NULL,
		FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL
	);
	CREATE INDEX idx_zammad_connections_credential ON zammad_connections(credential_id);
	CREATE TABLE zammad_connection_workspaces (
		provider_id TEXT NOT NULL,
		workspace_id INTEGER NOT NULL,
		PRIMARY KEY (provider_id, workspace_id),
		FOREIGN KEY (provider_id) REFERENCES zammad_connections(provider_id) ON DELETE CASCADE,
		FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
	);
	CREATE INDEX idx_zammad_connection_workspaces_workspace ON zammad_connection_workspaces(workspace_id);
	CREATE TABLE zammad_ticket_links (
		id TEXT PRIMARY KEY,
		item_id INTEGER NOT NULL,
		provider_id TEXT NOT NULL,
		item_integration_link_id TEXT,
		ticket_id INTEGER,
		ticket_number TEXT DEFAULT '',
		ticket_url TEXT DEFAULT '',
		group_id INTEGER,
		group_name TEXT DEFAULT '',
		correlation_key TEXT NOT NULL,
		sync_state TEXT NOT NULL DEFAULT 'pending',
		creating_started_at DATETIME,
		last_status_id INTEGER,
		last_status_name TEXT DEFAULT '',
		last_synced_at DATETIME,
		last_error TEXT DEFAULT '',
		completion_applied BOOLEAN NOT NULL DEFAULT false,
		sync_lock_until DATETIME,
		created_by INTEGER,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE,
		FOREIGN KEY (provider_id) REFERENCES zammad_connections(provider_id) ON DELETE CASCADE,
		FOREIGN KEY (item_integration_link_id) REFERENCES item_integration_links(id) ON DELETE SET NULL,
		FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
		UNIQUE(item_id, provider_id),
		UNIQUE(provider_id, ticket_id),
		UNIQUE(provider_id, correlation_key)
	);
	CREATE INDEX idx_zammad_ticket_links_item ON zammad_ticket_links(item_id);
	CREATE INDEX idx_zammad_ticket_links_sync ON zammad_ticket_links(sync_state, last_synced_at);
`

const zammadSchemaMigrationPostgres = `
	CREATE TABLE zammad_connections (
		provider_id TEXT PRIMARY KEY REFERENCES integration_providers(id) ON DELETE CASCADE,
		credential_id INTEGER NOT NULL REFERENCES action_credentials(id) ON DELETE RESTRICT,
		base_url TEXT NOT NULL,
		default_group_id INTEGER,
		default_group_name TEXT DEFAULT '',
		allowed_group_ids TEXT NOT NULL DEFAULT '[]',
		default_customer TEXT NOT NULL,
		correlation_field TEXT NOT NULL DEFAULT 'windshift_item_key',
		closed_state_ids TEXT NOT NULL DEFAULT '[]',
		completion_status_id INTEGER REFERENCES statuses(id) ON DELETE SET NULL,
		applies_to_all_workspaces BOOLEAN NOT NULL DEFAULT false,
		last_tested_at TIMESTAMPTZ,
		last_test_error TEXT DEFAULT '',
		created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
		created_at TIMESTAMPTZ DEFAULT NOW(),
		updated_at TIMESTAMPTZ DEFAULT NOW()
	);
	CREATE INDEX idx_zammad_connections_credential ON zammad_connections(credential_id);
	CREATE TABLE zammad_connection_workspaces (
		provider_id TEXT NOT NULL REFERENCES zammad_connections(provider_id) ON DELETE CASCADE,
		workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		PRIMARY KEY (provider_id, workspace_id)
	);
	CREATE INDEX idx_zammad_connection_workspaces_workspace ON zammad_connection_workspaces(workspace_id);
	CREATE TABLE zammad_ticket_links (
		id TEXT PRIMARY KEY,
		item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
		provider_id TEXT NOT NULL REFERENCES zammad_connections(provider_id) ON DELETE CASCADE,
		item_integration_link_id TEXT REFERENCES item_integration_links(id) ON DELETE SET NULL,
		ticket_id INTEGER,
		ticket_number TEXT DEFAULT '',
		ticket_url TEXT DEFAULT '',
		group_id INTEGER,
		group_name TEXT DEFAULT '',
		correlation_key TEXT NOT NULL,
		sync_state TEXT NOT NULL DEFAULT 'pending',
		creating_started_at TIMESTAMPTZ,
		last_status_id INTEGER,
		last_status_name TEXT DEFAULT '',
		last_synced_at TIMESTAMPTZ,
		last_error TEXT DEFAULT '',
		completion_applied BOOLEAN NOT NULL DEFAULT false,
		sync_lock_until TIMESTAMPTZ,
		created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
		created_at TIMESTAMPTZ DEFAULT NOW(),
		updated_at TIMESTAMPTZ DEFAULT NOW(),
		UNIQUE(item_id, provider_id),
		UNIQUE(provider_id, ticket_id),
		UNIQUE(provider_id, correlation_key)
	);
	CREATE INDEX idx_zammad_ticket_links_item ON zammad_ticket_links(item_id);
	CREATE INDEX idx_zammad_ticket_links_sync ON zammad_ticket_links(sync_state, last_synced_at);
`

// Migration is one entry in the schema_migrations catalog. Version is a
// stable slug used as the schema_migrations primary key; Name is a human
// label. CheckSQLite / CheckPostgres are queries that return COUNT >= 1
// when the migration's effect is already present, used for retroactive
// backfill on existing installs upgrading past the introduction of the
// schema_migrations table. SQLite / Postgres carry the backend-specific
// DDL to apply when the check reports the effect is missing. ApplySQLite /
// ApplyPostgres are reserved for migrations that cannot be expressed as one
// transactional SQL body (notably SQLite table rebuilds that must toggle
// foreign_keys outside their transaction). Their matching SQL field contains
// a stable implementation marker that participates in checksum validation.
//
// An empty Check on a backend means the migration body always runs when
// the version isn't already stamped. An empty body on a backend means
// the migration is skipped on that backend — the row is still stamped
// so the catalog stays consistent across backends.
type Migration struct {
	Version         string
	Name            string
	CheckSQLite     string
	CheckPostgres   string
	CheckSQLiteFn   func(Database) (bool, error)
	CheckPostgresFn func(Database) (bool, error)
	SQLite          string
	Postgres        string
	ApplySQLite     func(Database) error
	ApplyPostgres   func(Database) error

	// ReconcileChecksum permits intentional edits to schema_* compatibility
	// wrappers. Applied wrappers are not rerun; their checksum is advanced.
	ReconcileChecksum bool

	// Superseded accepts checksums from before validation was enforced and
	// restamps them once. New schema changes still require a new migration.
	Superseded []string
}

// acceptsSuperseded reports whether stored is a checksum this migration's body
// carried in an earlier release.
func (m Migration) acceptsSuperseded(stored string) bool {
	return slices.Contains(m.Superseded, stored)
}

// Catalog is the ordered list of migrations applied via runPendingMigrations.
// New migrations append with a date-prefixed Version slug such as
// "20260514_widgets_archived_at". Order matters only between migrations
// with row dependencies; otherwise entries may be reordered freely.
//
// 0.8.6 squashed the historical catalog: 0.8.5 is the minimum supported
// schema, the compact catalog only carries the upgrades introduced after
// v0.8.5, and the Initialize implementations refuse databases without a
// valid canonical schema checkpoint before any migration runs. Retired
// schema_migrations rows on upgraded databases are ignored because the
// runner iterates the catalog, never the stored rows.
var Catalog = []Migration{
	{
		Version: "0000_baseline",
		Name:    "fresh-install baseline marker",
	},
	{
		Version:       "20260924_generic_import_jobs",
		Name:          "Generalize asset import jobs into a shared CSV import pipeline",
		CheckSQLite:   sqliteTableCheck("import_jobs"),
		CheckPostgres: pgTableCheck("import_jobs"),
		SQLite: `
			ALTER TABLE asset_import_jobs RENAME TO import_jobs;
			ALTER TABLE asset_import_uploads RENAME TO import_uploads;
			ALTER TABLE import_jobs RENAME COLUMN set_id TO scope_id;
			ALTER TABLE import_uploads RENAME COLUMN set_id TO scope_id;
			ALTER TABLE import_jobs ADD COLUMN kind TEXT NOT NULL DEFAULT 'asset';
			ALTER TABLE import_uploads ADD COLUMN kind TEXT NOT NULL DEFAULT 'asset';
			DROP INDEX IF EXISTS idx_asset_import_jobs_set_id;
			DROP INDEX IF EXISTS idx_asset_import_jobs_status;
			DROP INDEX IF EXISTS idx_asset_import_jobs_created_by;
			CREATE INDEX IF NOT EXISTS idx_import_jobs_scope ON import_jobs(scope_id);
			CREATE INDEX IF NOT EXISTS idx_import_jobs_status ON import_jobs(status);
			CREATE INDEX IF NOT EXISTS idx_import_jobs_created_by ON import_jobs(created_by);
		`,
		Postgres: `
			ALTER TABLE asset_import_jobs RENAME TO import_jobs;
			ALTER TABLE asset_import_uploads RENAME TO import_uploads;
			ALTER TABLE import_jobs RENAME COLUMN set_id TO scope_id;
			ALTER TABLE import_uploads RENAME COLUMN set_id TO scope_id;
			ALTER TABLE import_jobs ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'asset';
			ALTER TABLE import_uploads ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'asset';
			DROP INDEX IF EXISTS idx_asset_import_jobs_set_id;
			DROP INDEX IF EXISTS idx_asset_import_jobs_status;
			DROP INDEX IF EXISTS idx_asset_import_jobs_created_by;
			CREATE INDEX IF NOT EXISTS idx_import_jobs_scope ON import_jobs(scope_id);
			CREATE INDEX IF NOT EXISTS idx_import_jobs_status ON import_jobs(status);
			CREATE INDEX IF NOT EXISTS idx_import_jobs_created_by ON import_jobs(created_by);
		`,
	},
	{
		Version:       "20260814_workflow_transitions_from_all",
		Name:          "Allow workflow transitions from every other status",
		CheckSQLite:   "SELECT COUNT(*) FROM pragma_table_info('workflow_transitions') WHERE name='from_all_statuses'",
		CheckPostgres: "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='workflow_transitions' AND column_name='from_all_statuses'",
		SQLite:        "ALTER TABLE workflow_transitions ADD COLUMN from_all_statuses BOOLEAN NOT NULL DEFAULT false",
		Postgres:      "ALTER TABLE workflow_transitions ADD COLUMN IF NOT EXISTS from_all_statuses BOOLEAN NOT NULL DEFAULT false",
	},
	{
		Version:       "20260816_portal_approval_vote_uniqueness",
		Name:          "Enforce one portal-customer vote per approval step",
		CheckSQLite:   sqliteIndexCheck("uq_approval_decisions_one_vote_per_portal_customer"),
		CheckPostgres: pgIndexCheck("uq_approval_decisions_one_vote_per_portal_customer"),
		SQLite: `
			DELETE FROM approval_decisions
			WHERE id IN (
				SELECT id FROM (
					SELECT id, ROW_NUMBER() OVER (
						PARTITION BY approval_step_instance_id, actor_portal_customer_id
						ORDER BY created_at, id
					) AS duplicate_rank
					FROM approval_decisions
					WHERE actor_portal_customer_id IS NOT NULL
					  AND decision IN ('approve', 'reject')
				) duplicate_votes
				WHERE duplicate_rank > 1
			);
			CREATE UNIQUE INDEX uq_approval_decisions_one_vote_per_portal_customer
				ON approval_decisions(approval_step_instance_id, actor_portal_customer_id)
				WHERE actor_portal_customer_id IS NOT NULL AND decision IN ('approve', 'reject');
		`,
		Postgres: `
			DELETE FROM approval_decisions
			WHERE id IN (
				SELECT id FROM (
					SELECT id, ROW_NUMBER() OVER (
						PARTITION BY approval_step_instance_id, actor_portal_customer_id
						ORDER BY created_at, id
					) AS duplicate_rank
					FROM approval_decisions
					WHERE actor_portal_customer_id IS NOT NULL
					  AND decision IN ('approve', 'reject')
				) duplicate_votes
				WHERE duplicate_rank > 1
			);
			CREATE UNIQUE INDEX uq_approval_decisions_one_vote_per_portal_customer
				ON approval_decisions(approval_step_instance_id, actor_portal_customer_id)
				WHERE actor_portal_customer_id IS NOT NULL AND decision IN ('approve', 'reject');
		`,
	},
	{
		Version:       "20260815_workspaces_is_template",
		Name:          "Mark workspaces as reusable templates",
		CheckSQLite:   sqliteColumnCheck("workspaces", "is_template"),
		CheckPostgres: pgColumnCheck("workspaces", "is_template"),
		// The body originally added the column NOT NULL while the fresh
		// schema files declared it nullable. The canonical contract is
		// nullable; Superseded advances databases stamped by unreleased
		// main builds that ran the NOT NULL body.
		Superseded: []string{"ea8a11f5aff9de67107eaaa4a23a1519397546f69d693b77beb1dd53c9478054"},
		SQLite: `
			ALTER TABLE workspaces ADD COLUMN is_template BOOLEAN DEFAULT false;
			CREATE INDEX IF NOT EXISTS idx_workspaces_template_active
				ON workspaces(is_template, active)
				WHERE is_template = true;
		`,
		Postgres: `
			ALTER TABLE workspaces ADD COLUMN is_template BOOLEAN DEFAULT false;
			CREATE INDEX IF NOT EXISTS idx_workspaces_template_active
				ON workspaces(is_template, active)
				WHERE is_template = true;
		`,
	},
	{
		Version:       "20260823_cfv_cleanup_retries",
		Name:          "Add retry scheduling to custom field maintenance jobs",
		CheckSQLite:   sqliteColumnCheck("pending_custom_field_cleanups", "attempt_count"),
		CheckPostgres: pgColumnCheck("pending_custom_field_cleanups", "attempt_count"),
		SQLite: `
			ALTER TABLE pending_custom_field_cleanups ADD COLUMN attempt_count INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE pending_custom_field_cleanups ADD COLUMN next_attempt_at DATETIME;
		`,
		Postgres: `
			ALTER TABLE pending_custom_field_cleanups ADD COLUMN attempt_count INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE pending_custom_field_cleanups ADD COLUMN next_attempt_at TIMESTAMPTZ;
		`,
	},
	{
		Version:       "20260824_agent_skill_page_snapshots",
		Name:          "Snapshot pages referenced by agent skills",
		CheckSQLite:   sqliteColumnCheck("workspace_agent_skill_pages", "content_snapshot"),
		CheckPostgres: pgColumnCheck("workspace_agent_skill_pages", "content_snapshot"),
		SQLite: `
			ALTER TABLE workspace_agent_skill_pages ADD COLUMN title_snapshot TEXT NOT NULL DEFAULT '';
			ALTER TABLE workspace_agent_skill_pages ADD COLUMN content_snapshot TEXT NOT NULL DEFAULT '';
			ALTER TABLE workspace_agent_skill_pages ADD COLUMN page_updated_at_snapshot DATETIME NOT NULL DEFAULT '1970-01-01 00:00:00';
			ALTER TABLE workspace_agent_skill_pages ADD COLUMN snapshot_at DATETIME NOT NULL DEFAULT '1970-01-01 00:00:00';
			UPDATE workspace_agent_skill_pages
			SET title_snapshot = COALESCE((SELECT title FROM pages WHERE pages.id = page_id), ''),
			    content_snapshot = COALESCE((SELECT content FROM pages WHERE pages.id = page_id), ''),
			    page_updated_at_snapshot = COALESCE((SELECT updated_at FROM pages WHERE pages.id = page_id), CURRENT_TIMESTAMP),
			    snapshot_at = CURRENT_TIMESTAMP;
		`,
		Postgres: `
			ALTER TABLE workspace_agent_skill_pages ADD COLUMN title_snapshot TEXT NOT NULL DEFAULT '';
			ALTER TABLE workspace_agent_skill_pages ADD COLUMN content_snapshot TEXT NOT NULL DEFAULT '';
			ALTER TABLE workspace_agent_skill_pages ADD COLUMN page_updated_at_snapshot TIMESTAMPTZ;
			ALTER TABLE workspace_agent_skill_pages ADD COLUMN snapshot_at TIMESTAMPTZ;
			UPDATE workspace_agent_skill_pages sp
			SET title_snapshot = p.title,
			    content_snapshot = p.content,
			    page_updated_at_snapshot = p.updated_at,
			    snapshot_at = CURRENT_TIMESTAMP
			FROM pages p WHERE p.id = sp.page_id;
			ALTER TABLE workspace_agent_skill_pages ALTER COLUMN page_updated_at_snapshot SET NOT NULL;
			ALTER TABLE workspace_agent_skill_pages ALTER COLUMN snapshot_at SET NOT NULL;
		`,
	},
	{
		Version:       "20260826_board_completed_item_retention",
		Name:          "Add completed item retention to board configurations",
		CheckSQLite:   sqliteColumnCheck("board_configurations", "completed_item_retention_days"),
		CheckPostgres: pgColumnCheck("board_configurations", "completed_item_retention_days"),
		SQLite:        "ALTER TABLE board_configurations ADD COLUMN completed_item_retention_days INTEGER",
		Postgres:      "ALTER TABLE board_configurations ADD COLUMN completed_item_retention_days INTEGER",
	},
	{
		Version:       "20260827_notification_provenance",
		Name:          "Add authorization provenance to notifications",
		CheckSQLite:   sqliteColumnCheck("notifications", "authorization_scope"),
		CheckPostgres: pgColumnCheck("notifications", "authorization_scope"),
		SQLite: `
			ALTER TABLE notifications ADD COLUMN authorization_scope TEXT NOT NULL DEFAULT 'legacy';
			ALTER TABLE notifications ADD COLUMN workspace_id INTEGER;
			ALTER TABLE notifications ADD COLUMN item_id INTEGER;
			ALTER TABLE notifications ADD COLUMN source_type TEXT;
			ALTER TABLE notifications ADD COLUMN source_id INTEGER;
			CREATE INDEX idx_notifications_workspace_id ON notifications(workspace_id);
		`,
		Postgres: `
			ALTER TABLE notifications ADD COLUMN authorization_scope TEXT NOT NULL DEFAULT 'legacy';
			ALTER TABLE notifications ADD COLUMN workspace_id INTEGER;
			ALTER TABLE notifications ADD COLUMN item_id INTEGER;
			ALTER TABLE notifications ADD COLUMN source_type TEXT;
			ALTER TABLE notifications ADD COLUMN source_id INTEGER;
			CREATE INDEX idx_notifications_workspace_id ON notifications(workspace_id);
		`,
	},
	{
		Version: "20260827_domain_event_engine",
		Name:    "Add durable domain event engine",
		CheckSQLite: `
			SELECT CASE WHEN COUNT(*) = 7 THEN 1 ELSE 0 END
			FROM sqlite_master
			WHERE type = 'table' AND name IN (
				'domain_event_streams',
				'domain_events',
				'domain_event_consumers',
				'domain_event_subscriptions',
				'domain_event_consumer_streams',
				'domain_event_deliveries',
				'domain_event_delivery_actions'
			)
		`,
		CheckPostgres: `
			SELECT CASE WHEN COUNT(*) = 7 THEN 1 ELSE 0 END
			FROM information_schema.tables
			WHERE table_schema = current_schema() AND table_name IN (
				'domain_event_streams',
				'domain_events',
				'domain_event_consumers',
				'domain_event_subscriptions',
				'domain_event_consumer_streams',
				'domain_event_deliveries',
				'domain_event_delivery_actions'
			)
		`,
		SQLite:   eventsSchema,
		Postgres: eventsSchemaPostgres,
	},
	{
		Version: "20260827_durable_action_consumer",
		Name:    "Add durable action consumer state",
		CheckSQLite: `
			SELECT CASE WHEN
				EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='action_event_targets')
				AND EXISTS (SELECT 1 FROM pragma_table_info('action_execution_logs') WHERE name='durable_event_key')
			THEN 1 ELSE 0 END
		`,
		CheckPostgres: `
			SELECT CASE WHEN
				EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='action_event_targets')
				AND EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='action_execution_logs' AND column_name='durable_event_key')
			THEN 1 ELSE 0 END
		`,
		SQLite:   actionEventTargetsSchema + actionEventsSchema,
		Postgres: actionEventTargetsSchemaPostgres + actionEventsSchemaPostgres,
	},
	{
		Version:       "20260827_durable_asset_action_consumer",
		Name:          "Add durable asset action execution identity",
		CheckSQLite:   sqliteColumnCheck("asset_action_execution_logs", "durable_event_key"),
		CheckPostgres: pgColumnCheck("asset_action_execution_logs", "durable_event_key"),
		SQLite:        assetActionEventsSchema,
		Postgres:      assetActionEventsSchemaPostgres,
	},
	{
		Version:       "20260827_scm_connection_health",
		Name:          "Add durable SCM connection health snapshots",
		CheckSQLite:   sqliteTableCheck("scm_connection_health"),
		CheckPostgres: pgTableCheck("scm_connection_health"),
		SQLite: `
			CREATE TABLE scm_connection_health (
				workspace_scm_connection_id INTEGER NOT NULL,
				operation TEXT NOT NULL,
				last_attempt_at DATETIME NOT NULL,
				last_success_at DATETIME,
				last_failure_at DATETIME,
				consecutive_failures INTEGER NOT NULL DEFAULT 0,
				checked_resources INTEGER NOT NULL DEFAULT 0,
				failed_resources INTEGER NOT NULL DEFAULT 0,
				last_error TEXT,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				PRIMARY KEY (workspace_scm_connection_id, operation),
				FOREIGN KEY (workspace_scm_connection_id) REFERENCES workspace_scm_connections(id) ON DELETE CASCADE
			);
			CREATE INDEX idx_scm_connection_health_failures
				ON scm_connection_health(consecutive_failures, last_failure_at);
		`,
		Postgres: `
			CREATE TABLE scm_connection_health (
				workspace_scm_connection_id INTEGER NOT NULL,
				operation TEXT NOT NULL,
				last_attempt_at TIMESTAMPTZ NOT NULL,
				last_success_at TIMESTAMPTZ,
				last_failure_at TIMESTAMPTZ,
				consecutive_failures INTEGER NOT NULL DEFAULT 0,
				checked_resources INTEGER NOT NULL DEFAULT 0,
				failed_resources INTEGER NOT NULL DEFAULT 0,
				last_error TEXT,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				PRIMARY KEY (workspace_scm_connection_id, operation),
				FOREIGN KEY (workspace_scm_connection_id) REFERENCES workspace_scm_connections(id) ON DELETE CASCADE
			);
			CREATE INDEX idx_scm_connection_health_failures
				ON scm_connection_health(consecutive_failures, last_failure_at);
		`,
	},
	{
		Version: "20260829_builtin_translation_keys",
		Name:    "Add immutable keys for localized built-in records",
		CheckSQLite: `SELECT CASE WHEN
			(SELECT COUNT(*) FROM pragma_table_info('configuration_sets') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('workflows') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('screens') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('notification_settings') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('item_types') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('hierarchy_levels') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('priorities') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('status_categories') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('statuses') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('workspace_roles') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('link_types') WHERE name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM pragma_table_info('themes') WHERE name='builtin_key') = 1
		THEN 1 ELSE 0 END`,
		CheckPostgres: `SELECT CASE WHEN
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='configuration_sets' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='workflows' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='screens' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='notification_settings' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='item_types' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='hierarchy_levels' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='priorities' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='status_categories' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='statuses' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='workspace_roles' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='link_types' AND column_name='builtin_key') = 1 AND
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='themes' AND column_name='builtin_key') = 1
		THEN 1 ELSE 0 END`,
		SQLite: `
			ALTER TABLE configuration_sets ADD COLUMN builtin_key TEXT;
			ALTER TABLE workflows ADD COLUMN builtin_key TEXT;
			ALTER TABLE screens ADD COLUMN builtin_key TEXT;
			ALTER TABLE notification_settings ADD COLUMN builtin_key TEXT;
			ALTER TABLE item_types ADD COLUMN builtin_key TEXT;
			ALTER TABLE hierarchy_levels ADD COLUMN builtin_key TEXT;
			ALTER TABLE priorities ADD COLUMN builtin_key TEXT;
			ALTER TABLE status_categories ADD COLUMN builtin_key TEXT;
			ALTER TABLE statuses ADD COLUMN builtin_key TEXT;
			ALTER TABLE workspace_roles ADD COLUMN builtin_key TEXT;
			ALTER TABLE link_types ADD COLUMN builtin_key TEXT;
			ALTER TABLE themes ADD COLUMN builtin_key TEXT;

			UPDATE configuration_sets SET builtin_key='default' WHERE name='Default Configuration' AND is_default=true;
			UPDATE workflows SET builtin_key='default' WHERE name='Default Workflow' AND is_default=true;
			UPDATE screens SET builtin_key='default' WHERE name='Default Screen';
			UPDATE notification_settings SET builtin_key='default' WHERE name='Default Notifications';
			UPDATE item_types SET builtin_key=CASE name
				WHEN 'Initiative' THEN 'initiative' WHEN 'Epic' THEN 'epic' WHEN 'Story' THEN 'story'
				WHEN 'Task' THEN 'task' WHEN 'Bug' THEN 'bug' WHEN 'Sub-task' THEN 'subtask' END
			WHERE is_default=true AND name IN ('Initiative','Epic','Story','Task','Bug','Sub-task');
			UPDATE hierarchy_levels SET builtin_key=CASE level
				WHEN 0 THEN 'initiative' WHEN 1 THEN 'epic' WHEN 2 THEN 'story'
				WHEN 3 THEN 'task' WHEN 4 THEN 'activity' END WHERE level BETWEEN 0 AND 4;
			UPDATE priorities SET builtin_key=LOWER(name) WHERE name IN ('Critical','High','Medium','Low');
			UPDATE status_categories SET builtin_key=CASE name
				WHEN 'To Do' THEN 'to_do' WHEN 'In Progress' THEN 'in_progress' WHEN 'Done' THEN 'done' END
			WHERE name IN ('To Do','In Progress','Done');
			UPDATE statuses SET builtin_key=CASE name
				WHEN 'Open' THEN 'open' WHEN 'In Progress' THEN 'in_progress' WHEN 'Done' THEN 'done' END
			WHERE name IN ('Open','In Progress','Done');
			UPDATE workspace_roles SET builtin_key=LOWER(name)
			WHERE is_system=true AND name IN ('Viewer','Editor','Administrator','Tester');
			UPDATE link_types SET builtin_key=CASE name
				WHEN 'Tests' THEN 'tests' WHEN 'Implements' THEN 'implements'
				WHEN 'Depends On' THEN 'depends_on' WHEN 'Relates To' THEN 'relates_to'
				WHEN 'Links To' THEN 'links_to' WHEN 'Duplicates' THEN 'duplicates'
				WHEN 'Child Of' THEN 'child_of' WHEN 'Page' THEN 'page' END
			WHERE is_system=true AND name IN ('Tests','Implements','Depends On','Relates To','Links To','Duplicates','Child Of','Page');
			UPDATE themes SET builtin_key='default'
			WHERE name='Default' AND description='Clean theme with standard navigation colors'
				AND nav_background_color_light='#ffffff' AND nav_text_color_light='#374151'
				AND nav_background_color_dark='#1f2937' AND nav_text_color_dark='#f3f4f6';
			UPDATE themes SET builtin_key='ocean'
			WHERE name='Ocean' AND description='Professional blue-tinted navigation theme'
				AND nav_background_color_light='#f0f9ff' AND nav_text_color_light='#0c4a6e'
				AND nav_background_color_dark='#0c4a6e' AND nav_text_color_dark='#e0f2fe';
			UPDATE themes SET builtin_key='forest'
			WHERE name='Forest' AND description='Nature-inspired green navigation theme'
				AND nav_background_color_light='#f0fdf4' AND nav_text_color_light='#14532d'
				AND nav_background_color_dark='#14532d' AND nav_text_color_dark='#dcfce7';

			CREATE UNIQUE INDEX uq_configuration_sets_builtin_key ON configuration_sets(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_workflows_builtin_key ON workflows(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_screens_builtin_key ON screens(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_notification_settings_builtin_key ON notification_settings(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_item_types_builtin_key ON item_types(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_hierarchy_levels_builtin_key ON hierarchy_levels(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_priorities_builtin_key ON priorities(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_status_categories_builtin_key ON status_categories(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_statuses_builtin_key ON statuses(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_workspace_roles_builtin_key ON workspace_roles(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_link_types_builtin_key ON link_types(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_themes_builtin_key ON themes(builtin_key) WHERE builtin_key IS NOT NULL;
		`,
		Postgres: `
			ALTER TABLE configuration_sets ADD COLUMN builtin_key TEXT;
			ALTER TABLE workflows ADD COLUMN builtin_key TEXT;
			ALTER TABLE screens ADD COLUMN builtin_key TEXT;
			ALTER TABLE notification_settings ADD COLUMN builtin_key TEXT;
			ALTER TABLE item_types ADD COLUMN builtin_key TEXT;
			ALTER TABLE hierarchy_levels ADD COLUMN builtin_key TEXT;
			ALTER TABLE priorities ADD COLUMN builtin_key TEXT;
			ALTER TABLE status_categories ADD COLUMN builtin_key TEXT;
			ALTER TABLE statuses ADD COLUMN builtin_key TEXT;
			ALTER TABLE workspace_roles ADD COLUMN builtin_key TEXT;
			ALTER TABLE link_types ADD COLUMN builtin_key TEXT;
			ALTER TABLE themes ADD COLUMN builtin_key TEXT;

			UPDATE configuration_sets SET builtin_key='default' WHERE name='Default Configuration' AND is_default=true;
			UPDATE workflows SET builtin_key='default' WHERE name='Default Workflow' AND is_default=true;
			UPDATE screens SET builtin_key='default' WHERE name='Default Screen';
			UPDATE notification_settings SET builtin_key='default' WHERE name='Default Notifications';
			UPDATE item_types SET builtin_key=CASE name
				WHEN 'Initiative' THEN 'initiative' WHEN 'Epic' THEN 'epic' WHEN 'Story' THEN 'story'
				WHEN 'Task' THEN 'task' WHEN 'Bug' THEN 'bug' WHEN 'Sub-task' THEN 'subtask' END
			WHERE is_default=true AND name IN ('Initiative','Epic','Story','Task','Bug','Sub-task');
			UPDATE hierarchy_levels SET builtin_key=CASE level
				WHEN 0 THEN 'initiative' WHEN 1 THEN 'epic' WHEN 2 THEN 'story'
				WHEN 3 THEN 'task' WHEN 4 THEN 'activity' END WHERE level BETWEEN 0 AND 4;
			UPDATE priorities SET builtin_key=LOWER(name) WHERE name IN ('Critical','High','Medium','Low');
			UPDATE status_categories SET builtin_key=CASE name
				WHEN 'To Do' THEN 'to_do' WHEN 'In Progress' THEN 'in_progress' WHEN 'Done' THEN 'done' END
			WHERE name IN ('To Do','In Progress','Done');
			UPDATE statuses SET builtin_key=CASE name
				WHEN 'Open' THEN 'open' WHEN 'In Progress' THEN 'in_progress' WHEN 'Done' THEN 'done' END
			WHERE name IN ('Open','In Progress','Done');
			UPDATE workspace_roles SET builtin_key=LOWER(name)
			WHERE is_system=true AND name IN ('Viewer','Editor','Administrator','Tester');
			UPDATE link_types SET builtin_key=CASE name
				WHEN 'Tests' THEN 'tests' WHEN 'Implements' THEN 'implements'
				WHEN 'Depends On' THEN 'depends_on' WHEN 'Relates To' THEN 'relates_to'
				WHEN 'Links To' THEN 'links_to' WHEN 'Duplicates' THEN 'duplicates'
				WHEN 'Child Of' THEN 'child_of' WHEN 'Page' THEN 'page' END
			WHERE is_system=true AND name IN ('Tests','Implements','Depends On','Relates To','Links To','Duplicates','Child Of','Page');
			UPDATE themes SET builtin_key='default'
			WHERE name='Default' AND description='Clean theme with standard navigation colors'
				AND nav_background_color_light='#ffffff' AND nav_text_color_light='#374151'
				AND nav_background_color_dark='#1f2937' AND nav_text_color_dark='#f3f4f6';
			UPDATE themes SET builtin_key='ocean'
			WHERE name='Ocean' AND description='Professional blue-tinted navigation theme'
				AND nav_background_color_light='#f0f9ff' AND nav_text_color_light='#0c4a6e'
				AND nav_background_color_dark='#0c4a6e' AND nav_text_color_dark='#e0f2fe';
			UPDATE themes SET builtin_key='forest'
			WHERE name='Forest' AND description='Nature-inspired green navigation theme'
				AND nav_background_color_light='#f0fdf4' AND nav_text_color_light='#14532d'
				AND nav_background_color_dark='#14532d' AND nav_text_color_dark='#dcfce7';

			CREATE UNIQUE INDEX uq_configuration_sets_builtin_key ON configuration_sets(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_workflows_builtin_key ON workflows(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_screens_builtin_key ON screens(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_notification_settings_builtin_key ON notification_settings(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_item_types_builtin_key ON item_types(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_hierarchy_levels_builtin_key ON hierarchy_levels(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_priorities_builtin_key ON priorities(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_status_categories_builtin_key ON status_categories(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_statuses_builtin_key ON statuses(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_workspace_roles_builtin_key ON workspace_roles(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_link_types_builtin_key ON link_types(builtin_key) WHERE builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_themes_builtin_key ON themes(builtin_key) WHERE builtin_key IS NOT NULL;
		`,
	},
	{
		Version:       "20260831_gitlab_release_metadata",
		Name:          "Add repository-scoped SCM release metadata",
		CheckSQLite:   sqliteColumnCheck("milestone_releases", "release_status"),
		CheckPostgres: pgColumnCheck("milestone_releases", "release_status"),
		SQLite: `
			ALTER TABLE milestone_releases ADD COLUMN workspace_repository_id INTEGER;
			ALTER TABLE milestone_releases ADD COLUMN tag_url TEXT;
			ALTER TABLE milestone_releases ADD COLUMN release_status TEXT NOT NULL DEFAULT 'tag_only';
			ALTER TABLE milestone_releases ADD COLUMN released_at DATETIME;
			ALTER TABLE milestone_releases ADD COLUMN assets_json TEXT NOT NULL DEFAULT '[]';
			ALTER TABLE milestone_releases ADD COLUMN last_synced_at DATETIME;
			CREATE UNIQUE INDEX uq_milestone_releases_repository_tag
				ON milestone_releases(workspace_repository_id, tag_name)
				WHERE workspace_repository_id IS NOT NULL;
		`,
		Postgres: `
			ALTER TABLE milestone_releases ADD COLUMN workspace_repository_id INTEGER;
			ALTER TABLE milestone_releases ADD COLUMN tag_url TEXT;
			ALTER TABLE milestone_releases ADD COLUMN release_status TEXT NOT NULL DEFAULT 'tag_only';
			ALTER TABLE milestone_releases ADD COLUMN released_at TIMESTAMPTZ;
			ALTER TABLE milestone_releases ADD COLUMN assets_json JSONB NOT NULL DEFAULT '[]'::jsonb;
			ALTER TABLE milestone_releases ADD COLUMN last_synced_at TIMESTAMPTZ;
			CREATE UNIQUE INDEX uq_milestone_releases_repository_tag
				ON milestone_releases(workspace_repository_id, tag_name)
				WHERE workspace_repository_id IS NOT NULL;
		`,
	},
	{
		Version:       "20260831_scm_webhook_ingress",
		Name:          "Add manual SCM webhook ingress",
		CheckSQLite:   "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='scm_webhooks'",
		CheckPostgres: "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='scm_webhooks'",
		SQLite: `
			CREATE TABLE scm_webhooks (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				workspace_repository_id INTEGER NOT NULL UNIQUE REFERENCES workspace_repositories(id) ON DELETE CASCADE,
				webhook_key TEXT NOT NULL UNIQUE,
				webhook_external_id TEXT,
				webhook_secret_encrypted TEXT NOT NULL,
				events TEXT NOT NULL DEFAULT '["push","tag_push","merge_request","note","release"]',
				is_active BOOLEAN NOT NULL DEFAULT true,
				last_delivery_at DATETIME,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE scm_webhook_deliveries (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				scm_webhook_id INTEGER NOT NULL REFERENCES scm_webhooks(id) ON DELETE CASCADE,
				delivery_id TEXT NOT NULL,
				event_type TEXT NOT NULL,
				payload_summary TEXT,
				status TEXT NOT NULL DEFAULT 'pending',
				error_message TEXT,
				processing_time_ms INTEGER,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(scm_webhook_id, delivery_id)
			);
			CREATE INDEX idx_scm_webhook_deliveries_status ON scm_webhook_deliveries(status, created_at);
		`,
		Postgres: `
			CREATE TABLE scm_webhooks (
				id SERIAL PRIMARY KEY,
				workspace_repository_id INTEGER NOT NULL UNIQUE REFERENCES workspace_repositories(id) ON DELETE CASCADE,
				webhook_key TEXT NOT NULL UNIQUE,
				webhook_external_id TEXT,
				webhook_secret_encrypted TEXT NOT NULL,
				events JSONB NOT NULL DEFAULT '["push","tag_push","merge_request","note","release"]'::jsonb,
				is_active BOOLEAN NOT NULL DEFAULT true,
				last_delivery_at TIMESTAMPTZ,
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE scm_webhook_deliveries (
				id SERIAL PRIMARY KEY,
				scm_webhook_id INTEGER NOT NULL REFERENCES scm_webhooks(id) ON DELETE CASCADE,
				delivery_id TEXT NOT NULL,
				event_type TEXT NOT NULL,
				payload_summary JSONB,
				status TEXT NOT NULL DEFAULT 'pending',
				error_message TEXT,
				processing_time_ms INTEGER,
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(scm_webhook_id, delivery_id)
			);
			CREATE INDEX idx_scm_webhook_deliveries_status ON scm_webhook_deliveries(status, created_at);
		`,
	},
	{
		Version:       "20260831_object_translations",
		Name:          "Add instance-wide configurable object translations",
		CheckSQLite:   "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='object_translations'",
		CheckPostgres: "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='object_translations'",
		SQLite:        objectTranslationsSchema,
		Postgres:      objectTranslationsSchemaPostgres,
	},
	{
		Version: "20260831_sso_email_verified_attribute_mapping",
		Name:    "Add the verified-email claim to the default SSO attribute mapping",
		CheckSQLite: `SELECT COUNT(*) FROM pragma_table_info('sso_providers')
			WHERE name='attribute_mapping' AND dflt_value LIKE '%"email_verified":"email_verified"%'`,
		CheckPostgres: `SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema=current_schema() AND table_name='sso_providers'
				AND column_name='attribute_mapping' AND column_default LIKE '%"email_verified":"email_verified"%'`,
		SQLite:      "applySQLiteSSOAttributeMappingDefault:v1",
		Postgres:    `ALTER TABLE sso_providers ALTER COLUMN attribute_mapping SET DEFAULT '{"email":"email","name":"name","given_name":"given_name","family_name":"family_name","username":"preferred_username","email_verified":"email_verified"}'`,
		ApplySQLite: applySQLiteSSOAttributeMappingDefault,
	},
	{
		Version:       "20260829_zammad_integration",
		Name:          "Add Zammad connections and durable ticket links",
		CheckSQLite:   sqliteTableCheck("zammad_ticket_links"),
		CheckPostgres: pgTableCheck("zammad_ticket_links"),
		SQLite:        zammadSchemaMigrationSQLite,
		Postgres:      zammadSchemaMigrationPostgres,
	},
	{
		Version:       "20260830_zammad_oauth_connections",
		Name:          "Add connection-scoped Zammad OAuth credentials",
		CheckSQLite:   sqliteTableCheck("zammad_oauth_tokens"),
		CheckPostgres: pgTableCheck("zammad_oauth_tokens"),
		SQLite: `
			ALTER TABLE zammad_connections ADD COLUMN auth_method TEXT NOT NULL DEFAULT 'api_token';
			CREATE TABLE zammad_oauth_tokens (
				provider_id TEXT PRIMARY KEY REFERENCES zammad_connections(provider_id) ON DELETE CASCADE,
				expires_at DATETIME NOT NULL,
				reauthorization_required BOOLEAN NOT NULL DEFAULT false, refresh_lock_until DATETIME, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE zammad_oauth_state (
				state TEXT PRIMARY KEY, provider_id TEXT NOT NULL REFERENCES zammad_connections(provider_id) ON DELETE CASCADE,
				initiated_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, expires_at DATETIME NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX idx_zammad_oauth_state_expires ON zammad_oauth_state(expires_at);
		`,
		Postgres: `
			ALTER TABLE zammad_connections ADD COLUMN IF NOT EXISTS auth_method TEXT NOT NULL DEFAULT 'api_token';
			CREATE TABLE zammad_oauth_tokens (
				provider_id TEXT PRIMARY KEY REFERENCES zammad_connections(provider_id) ON DELETE CASCADE,
				expires_at TIMESTAMPTZ NOT NULL,
				reauthorization_required BOOLEAN NOT NULL DEFAULT false, refresh_lock_until TIMESTAMPTZ, updated_at TIMESTAMPTZ DEFAULT NOW()
			);
			CREATE TABLE zammad_oauth_state (
				state TEXT PRIMARY KEY, provider_id TEXT NOT NULL REFERENCES zammad_connections(provider_id) ON DELETE CASCADE,
				initiated_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE, expires_at TIMESTAMPTZ NOT NULL, created_at TIMESTAMPTZ DEFAULT NOW()
			);
			CREATE INDEX idx_zammad_oauth_state_expires ON zammad_oauth_state(expires_at);
		`,
	},
	{
		Version:       "20260830_zammad_oauth_generation",
		Name:          "Bind Zammad OAuth writes to connection generations and refresh claims",
		CheckSQLite:   sqliteColumnCheck("zammad_connections", "oauth_generation"),
		CheckPostgres: pgColumnCheck("zammad_connections", "oauth_generation"),
		SQLite: `
			ALTER TABLE zammad_connections ADD COLUMN oauth_generation INTEGER NOT NULL DEFAULT 1;
			ALTER TABLE zammad_connections ADD COLUMN oauth_attempt_id TEXT;
			ALTER TABLE zammad_oauth_tokens ADD COLUMN oauth_generation INTEGER NOT NULL DEFAULT 1;
			ALTER TABLE zammad_oauth_tokens ADD COLUMN refresh_claim_owner TEXT;
			ALTER TABLE zammad_oauth_state ADD COLUMN oauth_generation INTEGER NOT NULL DEFAULT 1;
			DELETE FROM zammad_oauth_state;
			CREATE UNIQUE INDEX idx_zammad_oauth_state_provider ON zammad_oauth_state(provider_id);
		`,
		Postgres: `
			ALTER TABLE zammad_connections ADD COLUMN IF NOT EXISTS oauth_generation BIGINT NOT NULL DEFAULT 1;
			ALTER TABLE zammad_connections ADD COLUMN IF NOT EXISTS oauth_attempt_id TEXT;
			ALTER TABLE zammad_oauth_tokens ADD COLUMN IF NOT EXISTS oauth_generation BIGINT NOT NULL DEFAULT 1;
			ALTER TABLE zammad_oauth_tokens ADD COLUMN IF NOT EXISTS refresh_claim_owner TEXT;
			ALTER TABLE zammad_oauth_state ADD COLUMN IF NOT EXISTS oauth_generation BIGINT NOT NULL DEFAULT 1;
			DELETE FROM zammad_oauth_state;
			CREATE UNIQUE INDEX IF NOT EXISTS idx_zammad_oauth_state_provider ON zammad_oauth_state(provider_id);
		`,
	},
	{
		Version: "20260830_zammad_ticket_link_metadata",
		Name:    "Add Zammad ticket ownership and retry metadata",
		CheckSQLite: `
			SELECT CASE WHEN COUNT(*) = 4 THEN 1 ELSE 0 END
			FROM pragma_table_info('zammad_ticket_links')
			WHERE name IN ('owner_id', 'owner_name', 'last_attempt_at', 'next_attempt_at')
		`,
		CheckPostgres: `
			SELECT CASE WHEN COUNT(*) = 4 THEN 1 ELSE 0 END
			FROM information_schema.columns
			WHERE table_schema = current_schema()
			  AND table_name = 'zammad_ticket_links'
			  AND column_name IN ('owner_id', 'owner_name', 'last_attempt_at', 'next_attempt_at')
		`,
		SQLite: `
			ALTER TABLE zammad_ticket_links ADD COLUMN owner_id INTEGER;
			ALTER TABLE zammad_ticket_links ADD COLUMN owner_name TEXT DEFAULT '';
			ALTER TABLE zammad_ticket_links ADD COLUMN last_attempt_at DATETIME;
			ALTER TABLE zammad_ticket_links ADD COLUMN next_attempt_at DATETIME;
		`,
		Postgres: `
			ALTER TABLE zammad_ticket_links ADD COLUMN IF NOT EXISTS owner_id INTEGER;
			ALTER TABLE zammad_ticket_links ADD COLUMN IF NOT EXISTS owner_name TEXT DEFAULT '';
			ALTER TABLE zammad_ticket_links ADD COLUMN IF NOT EXISTS last_attempt_at TIMESTAMPTZ;
			ALTER TABLE zammad_ticket_links ADD COLUMN IF NOT EXISTS next_attempt_at TIMESTAMPTZ;
		`,
	},
	{
		Version:       "20260830_zammad_ticket_link_completion_postgres",
		Name:          "Backfill missing PostgreSQL Zammad completion marker",
		CheckSQLite:   `SELECT 1`,
		CheckPostgres: pgColumnCheck("zammad_ticket_links", "completion_applied"),
		SQLite:        `SELECT 1;`,
		Postgres: `
			ALTER TABLE zammad_ticket_links ADD COLUMN IF NOT EXISTS completion_applied BOOLEAN NOT NULL DEFAULT false;
		`,
	},
	{
		Version:       "20260831_zammad_connection_config_revision",
		Name:          "Add optimistic revision for Zammad connection configuration",
		CheckSQLite:   sqliteColumnCheck("zammad_connections", "config_revision"),
		CheckPostgres: pgColumnCheck("zammad_connections", "config_revision"),
		SQLite: `
			ALTER TABLE zammad_connections ADD COLUMN config_revision INTEGER NOT NULL DEFAULT 1;
		`,
		Postgres: `
			ALTER TABLE zammad_connections ADD COLUMN IF NOT EXISTS config_revision BIGINT NOT NULL DEFAULT 1;
		`,
	},
	{
		Version:       "20260831_zammad_ticket_sync_lock_owner",
		Name:          "Bind Zammad ticket sync leases to their owner",
		CheckSQLite:   sqliteColumnCheck("zammad_ticket_links", "sync_lock_owner"),
		CheckPostgres: pgColumnCheck("zammad_ticket_links", "sync_lock_owner"),
		SQLite: `
			ALTER TABLE zammad_ticket_links ADD COLUMN sync_lock_owner TEXT;
		`,
		Postgres: `
			ALTER TABLE zammad_ticket_links ADD COLUMN IF NOT EXISTS sync_lock_owner TEXT;
		`,
	},
	{
		Version: "20260831_zammad_ticket_link_item_restrict",
		Name:    "Require Zammad ticket unlink before item deletion",
		CheckSQLite: `
			SELECT COUNT(*)
			FROM pragma_foreign_key_list('zammad_ticket_links')
			WHERE "table" = 'items' AND "from" = 'item_id' AND on_delete = 'RESTRICT'
		`,
		CheckPostgres: `
			SELECT COUNT(*)
			FROM information_schema.referential_constraints rc
			JOIN information_schema.key_column_usage kcu
			  ON kcu.constraint_schema = rc.constraint_schema
			 AND kcu.constraint_name = rc.constraint_name
			WHERE rc.constraint_schema = current_schema()
			  AND kcu.table_schema = current_schema()
			  AND kcu.table_name = 'zammad_ticket_links'
			  AND kcu.column_name = 'item_id'
			  AND rc.delete_rule = 'RESTRICT'
		`,
		SQLite: `
			CREATE TABLE zammad_ticket_links_item_restrict (
				id TEXT PRIMARY KEY,
				item_id INTEGER NOT NULL,
				provider_id TEXT NOT NULL,
				item_integration_link_id TEXT,
				ticket_id INTEGER,
				ticket_number TEXT DEFAULT '',
				ticket_url TEXT DEFAULT '',
				group_id INTEGER,
				group_name TEXT DEFAULT '',
				owner_id INTEGER,
				owner_name TEXT DEFAULT '',
				correlation_key TEXT NOT NULL,
				sync_state TEXT NOT NULL DEFAULT 'pending',
				creating_started_at DATETIME,
				last_status_id INTEGER,
				last_status_name TEXT DEFAULT '',
				last_synced_at DATETIME,
				last_attempt_at DATETIME,
				next_attempt_at DATETIME,
				last_error TEXT DEFAULT '',
				completion_applied BOOLEAN NOT NULL DEFAULT false,
				sync_lock_until DATETIME,
				sync_lock_owner TEXT,
				created_by INTEGER,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE RESTRICT,
				FOREIGN KEY (provider_id) REFERENCES zammad_connections(provider_id) ON DELETE CASCADE,
				FOREIGN KEY (item_integration_link_id) REFERENCES item_integration_links(id) ON DELETE SET NULL,
				FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
				UNIQUE(item_id, provider_id),
				UNIQUE(provider_id, ticket_id),
				UNIQUE(provider_id, correlation_key)
			);
			INSERT INTO zammad_ticket_links_item_restrict (
				id, item_id, provider_id, item_integration_link_id, ticket_id,
				ticket_number, ticket_url, group_id, group_name, owner_id,
				owner_name, correlation_key, sync_state, creating_started_at,
				last_status_id, last_status_name, last_synced_at, last_attempt_at,
				next_attempt_at, last_error, completion_applied, sync_lock_until,
				sync_lock_owner, created_by, created_at, updated_at
			)
			SELECT
				id, item_id, provider_id, item_integration_link_id, ticket_id,
				ticket_number, ticket_url, group_id, group_name, owner_id,
				owner_name, correlation_key, sync_state, creating_started_at,
				last_status_id, last_status_name, last_synced_at, last_attempt_at,
				next_attempt_at, last_error, completion_applied, sync_lock_until,
				sync_lock_owner, created_by, created_at, updated_at
			FROM zammad_ticket_links;
			DROP TABLE zammad_ticket_links;
			ALTER TABLE zammad_ticket_links_item_restrict RENAME TO zammad_ticket_links;
			CREATE INDEX idx_zammad_ticket_links_item ON zammad_ticket_links(item_id);
			CREATE INDEX idx_zammad_ticket_links_sync ON zammad_ticket_links(sync_state, last_synced_at);
		`,
		Postgres: `
			ALTER TABLE zammad_ticket_links
				DROP CONSTRAINT zammad_ticket_links_item_id_fkey;
			ALTER TABLE zammad_ticket_links
				ADD CONSTRAINT zammad_ticket_links_item_id_fkey
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE RESTRICT;
		`,
	},
	{
		Version:       "20260831_zammad_persisted_group_catalog",
		Name:          "Persist Zammad group names for least-privilege runtime access",
		CheckSQLite:   sqliteColumnCheck("zammad_connections", "allowed_groups"),
		CheckPostgres: pgColumnCheck("zammad_connections", "allowed_groups"),
		SQLite: `
			ALTER TABLE zammad_connections ADD COLUMN allowed_groups TEXT NOT NULL DEFAULT '[]';
			UPDATE zammad_connections
			SET allowed_groups = COALESCE((
				SELECT json_group_array(json_object(
					'id', CAST(group_id.value AS INTEGER),
					'name', CASE
						WHEN CAST(group_id.value AS INTEGER) = default_group_id THEN default_group_name
						ELSE ''
					END
				))
				FROM json_each(zammad_connections.allowed_group_ids) AS group_id
				WHERE group_id.type = 'integer' AND CAST(group_id.value AS INTEGER) > 0
			), '[]');
		`,
		Postgres: `
			ALTER TABLE zammad_connections ADD COLUMN IF NOT EXISTS allowed_groups TEXT NOT NULL DEFAULT '[]';
			UPDATE zammad_connections
			SET allowed_groups = COALESCE((
				SELECT jsonb_agg(jsonb_build_object(
					'id', group_id.value::INTEGER,
					'name', CASE
						WHEN group_id.value::INTEGER = default_group_id THEN default_group_name
						ELSE ''
					END
				))::TEXT
				FROM jsonb_array_elements_text(zammad_connections.allowed_group_ids::jsonb) AS group_id(value)
				WHERE group_id.value ~ '^[1-9][0-9]*$'
			), '[]');
		`,
	},
	{
		Version: "20260901_zammad_canonical_workspace_scope",
		Name:    "Backfill managed-credential scope for existing Zammad connections",
		// A database with no Zammad connections has nothing to backfill, so
		// it counts as applied — including fresh installs whose schema files
		// already carry the final shape.
		CheckSQLite: `SELECT CASE WHEN
			NOT EXISTS (SELECT 1 FROM pragma_table_info('zammad_connections') WHERE name='applies_to_all_workspaces')
			OR NOT EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='zammad_connection_workspaces')
			OR NOT EXISTS (SELECT 1 FROM zammad_connections LIMIT 1)
			THEN 1 ELSE 0 END`,
		CheckPostgres: `SELECT CASE WHEN
			NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='zammad_connections' AND column_name='applies_to_all_workspaces')
			OR NOT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='zammad_connection_workspaces')
			OR NOT EXISTS (SELECT 1 FROM zammad_connections)
			THEN 1 ELSE 0 END`,
		SQLite: `
			UPDATE action_credentials
			SET applies_to_all_workspaces = (
				SELECT zc.applies_to_all_workspaces FROM zammad_connections zc
				WHERE zc.credential_id = action_credentials.id
			)
			WHERE id IN (SELECT credential_id FROM zammad_connections)
			  AND json_extract(secret_metadata, '$._windshift_managed_credential') = 'v1'
			  AND json_extract(secret_metadata, '$.managed_by') = 'zammad'
			  AND json_extract(secret_metadata, '$.owner_id') = (
				SELECT zc.provider_id FROM zammad_connections zc
				WHERE zc.credential_id = action_credentials.id
			  );
			INSERT OR IGNORE INTO action_credential_workspaces (credential_id, workspace_id)
			SELECT zc.credential_id, zcw.workspace_id
			FROM zammad_connections zc
			JOIN zammad_connection_workspaces zcw ON zcw.provider_id = zc.provider_id
			JOIN action_credentials ac ON ac.id = zc.credential_id
			WHERE zc.applies_to_all_workspaces = false
			  AND json_extract(ac.secret_metadata, '$._windshift_managed_credential') = 'v1'
			  AND json_extract(ac.secret_metadata, '$.managed_by') = 'zammad'
			  AND json_extract(ac.secret_metadata, '$.owner_id') = zc.provider_id;
		`,
		Postgres: `
			UPDATE action_credentials ac
			SET applies_to_all_workspaces = zc.applies_to_all_workspaces
			FROM zammad_connections zc
			WHERE zc.credential_id = ac.id
			  AND ac.secret_metadata::jsonb ->> '_windshift_managed_credential' = 'v1'
			  AND ac.secret_metadata::jsonb ->> 'managed_by' = 'zammad'
			  AND ac.secret_metadata::jsonb ->> 'owner_id' = zc.provider_id;
			INSERT INTO action_credential_workspaces (credential_id, workspace_id)
			SELECT zc.credential_id, zcw.workspace_id
			FROM zammad_connections zc
			JOIN zammad_connection_workspaces zcw ON zcw.provider_id = zc.provider_id
			JOIN action_credentials ac ON ac.id = zc.credential_id
			WHERE zc.applies_to_all_workspaces = false
			  AND ac.secret_metadata::jsonb ->> '_windshift_managed_credential' = 'v1'
			  AND ac.secret_metadata::jsonb ->> 'managed_by' = 'zammad'
			  AND ac.secret_metadata::jsonb ->> 'owner_id' = zc.provider_id
				ON CONFLICT (credential_id, workspace_id) DO NOTHING;
		`,
	},
	{
		Version:       "20260901_daily_briefing_workspace_provenance",
		Name:          "Record daily briefing workspace provenance",
		CheckSQLite:   sqliteColumnCheck("daily_briefings", "source_workspace_ids"),
		CheckPostgres: pgColumnCheck("daily_briefings", "source_workspace_ids"),
		SQLite:        "ALTER TABLE daily_briefings ADD COLUMN source_workspace_ids TEXT",
		Postgres:      "ALTER TABLE daily_briefings ADD COLUMN source_workspace_ids TEXT",
	},
	{
		Version:       "20260905_asset_import_leases",
		Name:          "Fence asset import workers and recovery with expiring leases",
		CheckSQLite:   sqliteColumnCheck("import_jobs", "lease_expires_at"),
		CheckPostgres: pgColumnCheck("import_jobs", "lease_expires_at"),
		Superseded:    []string{"616606ef9da70200801ed9df1b8bc266f1b90ec9efe7e9d72e47ab4398beaf5a"},
		SQLite:        "ALTER TABLE import_jobs ADD COLUMN lease_expires_at BIGINT",
		Postgres:      "ALTER TABLE import_jobs ADD COLUMN lease_expires_at BIGINT",
	},
	{
		Version:       "20260905_asset_import_upload_ownership",
		Name:          "Bind asset import uploads to their uploader and set",
		CheckSQLite:   sqliteTableCheck("import_uploads"),
		CheckPostgres: pgTableCheck("import_uploads"),
		Superseded:    []string{"d64288c0cab5f1b271aad7f328535cb3abbae551f7e8e603cfbac6aca6cecf14"},
		SQLite: `CREATE TABLE IF NOT EXISTS import_uploads (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL DEFAULT 'asset',
 scope_id INTEGER NOT NULL,
 created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 created_at BIGINT NOT NULL
);`,
		Postgres: `CREATE TABLE IF NOT EXISTS import_uploads (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL DEFAULT 'asset',
 scope_id INTEGER NOT NULL,
 created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 created_at BIGINT NOT NULL
);`,
	},
	{
		Version:       "20260905_notification_reference_provenance",
		Name:          "Preserve referenced notification authorization",
		CheckSQLite:   sqliteColumnCheck("notifications", "referenced_entity_type"),
		CheckPostgres: pgColumnCheck("notifications", "referenced_entity_type"),
		SQLite: `
			ALTER TABLE notifications ADD COLUMN referenced_entity_type TEXT;
			ALTER TABLE notifications ADD COLUMN referenced_entity_id INTEGER;
			ALTER TABLE notifications ADD COLUMN referenced_workspace_id INTEGER;
			ALTER TABLE notifications ADD COLUMN referenced_workspace_permission TEXT;
		`,
		Postgres: `
			ALTER TABLE notifications ADD COLUMN referenced_entity_type TEXT;
			ALTER TABLE notifications ADD COLUMN referenced_entity_id INTEGER;
			ALTER TABLE notifications ADD COLUMN referenced_workspace_id INTEGER;
			ALTER TABLE notifications ADD COLUMN referenced_workspace_permission TEXT;
		`,
	},
	{
		Version:       "20260911_users_offboarded_at",
		Name:          "Add irreversible offboarded lifecycle state to users",
		CheckSQLite:   sqliteColumnCheck("users", "offboarded_at"),
		CheckPostgres: pgColumnCheck("users", "offboarded_at"),
		SQLite:        `ALTER TABLE users ADD COLUMN offboarded_at DATETIME`,
		Postgres:      `ALTER TABLE users ADD COLUMN IF NOT EXISTS offboarded_at TIMESTAMPTZ`,
	},
	{
		Version:       "20260911_users_scim_deleted_at",
		Name:          "Add hidden SCIM deprovisioning tombstone state to users",
		CheckSQLite:   sqliteColumnCheck("users", "scim_deleted_at"),
		CheckPostgres: pgColumnCheck("users", "scim_deleted_at"),
		SQLite:        `ALTER TABLE users ADD COLUMN scim_deleted_at DATETIME`,
		Postgres:      `ALTER TABLE users ADD COLUMN IF NOT EXISTS scim_deleted_at TIMESTAMPTZ`,
	},
	{
		Version:       "20260914_users_erased_at",
		Name:          "Add irreversible Article 17 erasure state to users (WI-1307)",
		CheckSQLite:   sqliteColumnCheck("users", "erased_at"),
		CheckPostgres: pgColumnCheck("users", "erased_at"),
		SQLite:        `ALTER TABLE users ADD COLUMN erased_at DATETIME`,
		Postgres:      `ALTER TABLE users ADD COLUMN IF NOT EXISTS erased_at TIMESTAMPTZ`,
	},
	{
		Version:       "20260914_user_erasure_records",
		Name:          "Add DSAR erasure completion evidence table (WI-1307)",
		CheckSQLite:   sqliteTableCheck("user_erasure_records"),
		CheckPostgres: pgTableCheck("user_erasure_records"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS user_erasure_records (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				user_id INTEGER NOT NULL,
				requested_by TEXT NOT NULL,
				requested_at DATETIME NOT NULL,
				approved_by INTEGER NOT NULL,
				executed_at DATETIME NOT NULL,
				policy_version TEXT NOT NULL,
				notes TEXT,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_user_erasure_records_user_id ON user_erasure_records(user_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS user_erasure_records (
				id SERIAL PRIMARY KEY,
				user_id INTEGER NOT NULL,
				requested_by TEXT NOT NULL,
				requested_at TIMESTAMPTZ NOT NULL,
				approved_by INTEGER NOT NULL,
				executed_at TIMESTAMPTZ NOT NULL,
				policy_version TEXT NOT NULL,
				notes TEXT,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_user_erasure_records_user_id ON user_erasure_records(user_id);
		`,
	},
	{
		Version:       "20260905_notification_email_claims",
		Name:          "Add recoverable notification email claims",
		CheckSQLite:   sqliteColumnCheck("notifications", "email_delivery_state"),
		CheckPostgres: pgColumnCheck("notifications", "email_delivery_state"),
		SQLite: `
			ALTER TABLE notifications ADD COLUMN email_delivery_state TEXT NOT NULL DEFAULT 'pending';
			ALTER TABLE notifications ADD COLUMN email_claim_owner TEXT;
			ALTER TABLE notifications ADD COLUMN email_claim_token TEXT;
			ALTER TABLE notifications ADD COLUMN email_claim_expires_at DATETIME;
			ALTER TABLE notifications ADD COLUMN email_delivery_attempts INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE notifications ADD COLUMN email_last_error TEXT;
			CREATE INDEX idx_notifications_email_delivery ON notifications(email_delivery_state, email_claim_expires_at);
		`,
		Postgres: `
			ALTER TABLE notifications ADD COLUMN email_delivery_state TEXT NOT NULL DEFAULT 'pending';
			ALTER TABLE notifications ADD COLUMN email_claim_owner TEXT;
			ALTER TABLE notifications ADD COLUMN email_claim_token TEXT;
			ALTER TABLE notifications ADD COLUMN email_claim_expires_at TIMESTAMPTZ;
			ALTER TABLE notifications ADD COLUMN email_delivery_attempts INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE notifications ADD COLUMN email_last_error TEXT;
			CREATE INDEX idx_notifications_email_delivery ON notifications(email_delivery_state, email_claim_expires_at);
		`,
	},
	{
		Version:       "20260905_notification_delivery_keys",
		Name:          "Deduplicate durable notification deliveries",
		CheckSQLite:   sqliteIndexCheck("uq_notifications_delivery_key"),
		CheckPostgres: pgIndexCheck("uq_notifications_delivery_key"),
		SQLite: `
			ALTER TABLE notifications ADD COLUMN delivery_key TEXT;
			CREATE UNIQUE INDEX uq_notifications_delivery_key ON notifications(delivery_key) WHERE delivery_key IS NOT NULL;
		`,
		Postgres: `
			ALTER TABLE notifications ADD COLUMN delivery_key TEXT;
			CREATE UNIQUE INDEX uq_notifications_delivery_key ON notifications(delivery_key) WHERE delivery_key IS NOT NULL;
		`,
	},
	{
		Version: "20260911_theme_logo_url",
		Name:    "Add an optional company logo URL to themes",
		CheckSQLite: `SELECT CASE WHEN
			(SELECT COUNT(*) FROM pragma_table_info('themes') WHERE name='logo_url') = 1
		THEN 1 ELSE 0 END`,
		CheckPostgres: `SELECT CASE WHEN
			(SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='themes' AND column_name='logo_url') = 1
		THEN 1 ELSE 0 END`,
		SQLite: `
			ALTER TABLE themes ADD COLUMN logo_url TEXT;
		`,
		Postgres: `
			ALTER TABLE themes ADD COLUMN logo_url TEXT;
		`,
	},
	{
		Version:       "20260911_bdd_test_case_format",
		Name:          "Add BDD test case format storage",
		CheckSQLite:   sqliteColumnCheck("test_cases", "format"),
		CheckPostgres: pgColumnCheck("test_cases", "format"),
		SQLite: `
			ALTER TABLE test_cases ADD COLUMN format TEXT NOT NULL DEFAULT 'steps';
			CREATE TABLE IF NOT EXISTS test_case_bdd (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				test_case_id INTEGER NOT NULL UNIQUE,
				gherkin TEXT NOT NULL,
				feature_name TEXT NOT NULL DEFAULT '',
				scenario_keyword TEXT NOT NULL DEFAULT 'Scenario',
				spec TEXT NOT NULL DEFAULT '{}',
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (test_case_id) REFERENCES test_cases(id) ON DELETE CASCADE
			);
			CREATE TABLE IF NOT EXISTS test_run_case_snapshots (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				run_id INTEGER NOT NULL,
				test_case_id INTEGER NOT NULL,
				title TEXT NOT NULL,
				preconditions TEXT DEFAULT '',
				gherkin TEXT NOT NULL,
				spec TEXT NOT NULL DEFAULT '{}',
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (run_id) REFERENCES test_runs(id) ON DELETE CASCADE,
				FOREIGN KEY (test_case_id) REFERENCES test_cases(id) ON DELETE CASCADE,
				UNIQUE(run_id, test_case_id)
			);
			CREATE TABLE IF NOT EXISTS test_example_results (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				run_id INTEGER NOT NULL,
				test_case_id INTEGER NOT NULL,
				example_index INTEGER NOT NULL,
				row_values TEXT NOT NULL DEFAULT '{}',
				status TEXT NOT NULL DEFAULT 'not_run',
				actual_result TEXT DEFAULT '',
				notes TEXT DEFAULT '',
				executed_at DATETIME,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (run_id) REFERENCES test_runs(id) ON DELETE CASCADE,
				FOREIGN KEY (test_case_id) REFERENCES test_cases(id) ON DELETE CASCADE,
				UNIQUE(run_id, test_case_id, example_index)
			);
			CREATE TABLE IF NOT EXISTS test_example_step_results (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				example_result_id INTEGER NOT NULL,
				step_number INTEGER NOT NULL,
				status TEXT NOT NULL DEFAULT 'not_run',
				actual_result TEXT DEFAULT '',
				notes TEXT DEFAULT '',
				item_id INTEGER,
				executed_at DATETIME,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (example_result_id) REFERENCES test_example_results(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE SET NULL,
				UNIQUE(example_result_id, step_number)
			);
			CREATE INDEX IF NOT EXISTS idx_test_example_results_run_id ON test_example_results(run_id);
			CREATE INDEX IF NOT EXISTS idx_test_example_step_results_result_id ON test_example_step_results(example_result_id);
		`,
		Postgres: `
			ALTER TABLE test_cases ADD COLUMN format TEXT NOT NULL DEFAULT 'steps';
			CREATE TABLE IF NOT EXISTS test_case_bdd (
				id SERIAL PRIMARY KEY,
				test_case_id INTEGER NOT NULL UNIQUE,
				gherkin TEXT NOT NULL,
				feature_name TEXT NOT NULL DEFAULT '',
				scenario_keyword TEXT NOT NULL DEFAULT 'Scenario',
				spec TEXT NOT NULL DEFAULT '{}',
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (test_case_id) REFERENCES test_cases(id) ON DELETE CASCADE
			);
			CREATE TABLE IF NOT EXISTS test_run_case_snapshots (
				id SERIAL PRIMARY KEY,
				run_id INTEGER NOT NULL,
				test_case_id INTEGER NOT NULL,
				title TEXT NOT NULL,
				preconditions TEXT DEFAULT '',
				gherkin TEXT NOT NULL,
				spec TEXT NOT NULL DEFAULT '{}',
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (run_id) REFERENCES test_runs(id) ON DELETE CASCADE,
				FOREIGN KEY (test_case_id) REFERENCES test_cases(id) ON DELETE CASCADE,
				UNIQUE(run_id, test_case_id)
			);
			CREATE TABLE IF NOT EXISTS test_example_results (
				id SERIAL PRIMARY KEY,
				run_id INTEGER NOT NULL,
				test_case_id INTEGER NOT NULL,
				example_index INTEGER NOT NULL,
				row_values TEXT NOT NULL DEFAULT '{}',
				status TEXT NOT NULL DEFAULT 'not_run',
				actual_result TEXT DEFAULT '',
				notes TEXT DEFAULT '',
				executed_at TIMESTAMPTZ,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (run_id) REFERENCES test_runs(id) ON DELETE CASCADE,
				FOREIGN KEY (test_case_id) REFERENCES test_cases(id) ON DELETE CASCADE,
				UNIQUE(run_id, test_case_id, example_index)
			);
			CREATE TABLE IF NOT EXISTS test_example_step_results (
				id SERIAL PRIMARY KEY,
				example_result_id INTEGER NOT NULL,
				step_number INTEGER NOT NULL,
				status TEXT NOT NULL DEFAULT 'not_run',
				actual_result TEXT DEFAULT '',
				notes TEXT DEFAULT '',
				item_id INTEGER,
				executed_at TIMESTAMPTZ,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (example_result_id) REFERENCES test_example_results(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE SET NULL,
				UNIQUE(example_result_id, step_number)
			);
			CREATE INDEX IF NOT EXISTS idx_test_example_results_run_id ON test_example_results(run_id);
			CREATE INDEX IF NOT EXISTS idx_test_example_step_results_result_id ON test_example_step_results(example_result_id);
		`,
	},
	{
		Version:       "20260918_workspaces_personal_owner_uniqueness",
		Name:          "Enforce one personal workspace per owner",
		CheckSQLite:   sqliteIndexCheck("uq_workspaces_personal_owner"),
		CheckPostgres: pgIndexCheck("uq_workspaces_personal_owner"),
		SQLite: `
			-- Duplicates from the racy get-or-create keep their oldest row; the
			-- rest become inactive regular workspaces so no data is lost.
			UPDATE workspaces SET is_personal = FALSE, active = FALSE
			WHERE is_personal = TRUE AND id NOT IN (
				SELECT MIN(id) FROM workspaces WHERE is_personal = TRUE GROUP BY owner_id
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_workspaces_personal_owner ON workspaces(owner_id) WHERE is_personal = TRUE;
		`,
		Postgres: `
			UPDATE workspaces SET is_personal = false, active = false
			WHERE is_personal = true AND id NOT IN (
				SELECT MIN(id) FROM workspaces WHERE is_personal = true GROUP BY owner_id
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_workspaces_personal_owner ON workspaces(owner_id) WHERE is_personal = true;
		`,
	},
	{
		Version:       "20260918_kb_events",
		Name:          "Add portal knowledge-base usage-signal event log",
		CheckSQLite:   sqliteTableCheck("kb_events"),
		CheckPostgres: pgTableCheck("kb_events"),
		SQLite: `
			CREATE TABLE kb_events (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				channel_id INTEGER NOT NULL,
				portal_customer_id INTEGER,
				event_type TEXT NOT NULL,
				page_id INTEGER,
				workspace_id INTEGER,
				source TEXT,
				query TEXT,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (channel_id) REFERENCES channels(id) ON DELETE CASCADE,
				FOREIGN KEY (portal_customer_id) REFERENCES portal_customers(id) ON DELETE SET NULL,
				FOREIGN KEY (page_id) REFERENCES pages(id) ON DELETE SET NULL,
				CHECK (event_type IN ('search', 'no_result', 'view', 'deflection'))
			);
			CREATE INDEX idx_kb_events_channel_created ON kb_events(channel_id, created_at);
			CREATE INDEX idx_kb_events_type_created ON kb_events(event_type, created_at);
			CREATE INDEX idx_kb_events_customer_created ON kb_events(portal_customer_id, created_at);
		`,
		Postgres: `
			CREATE TABLE kb_events (
				id SERIAL PRIMARY KEY,
				channel_id INTEGER NOT NULL,
				portal_customer_id INTEGER,
				event_type TEXT NOT NULL,
				page_id INTEGER,
				workspace_id INTEGER,
				source TEXT,
				query TEXT,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (channel_id) REFERENCES channels(id) ON DELETE CASCADE,
				FOREIGN KEY (portal_customer_id) REFERENCES portal_customers(id) ON DELETE SET NULL,
				FOREIGN KEY (page_id) REFERENCES pages(id) ON DELETE SET NULL,
				CHECK (event_type IN ('search', 'no_result', 'view', 'deflection'))
			);
			CREATE INDEX idx_kb_events_channel_created ON kb_events(channel_id, created_at);
			CREATE INDEX idx_kb_events_type_created ON kb_events(event_type, created_at);
			CREATE INDEX idx_kb_events_customer_created ON kb_events(portal_customer_id, created_at);
		`,
	},
	{
		Version:       "20260923_email_intake_rate_limit",
		Name:          "Track rate-limited inbound email for flood recovery",
		CheckSQLite:   sqliteColumnCheck("email_message_tracking", "rate_limited_at"),
		CheckPostgres: pgColumnCheck("email_message_tracking", "rate_limited_at"),
		SQLite: `
			ALTER TABLE email_message_tracking ADD COLUMN uid INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE email_message_tracking ADD COLUMN uid_validity INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE email_message_tracking ADD COLUMN rate_limited_at DATETIME;
		`,
		Postgres: `
			ALTER TABLE email_message_tracking ADD COLUMN IF NOT EXISTS uid BIGINT NOT NULL DEFAULT 0;
			ALTER TABLE email_message_tracking ADD COLUMN IF NOT EXISTS uid_validity BIGINT NOT NULL DEFAULT 0;
			ALTER TABLE email_message_tracking ADD COLUMN IF NOT EXISTS rate_limited_at TIMESTAMPTZ;
		`,
	},
	{
		Version:       "20260923_email_reply_outbox_discarded_at",
		Name:          "Let operators discard stuck outbound email replies",
		CheckSQLite:   sqliteColumnCheck("email_reply_outbox", "discarded_at"),
		CheckPostgres: pgColumnCheck("email_reply_outbox", "discarded_at"),
		SQLite: `
			ALTER TABLE email_reply_outbox ADD COLUMN discarded_at DATETIME;
		`,
		Postgres: `
			ALTER TABLE email_reply_outbox ADD COLUMN IF NOT EXISTS discarded_at TIMESTAMPTZ;
		`,
	},
	{
		Version:       "20260924_theme_dark_logo_url",
		Name:          "Add an optional dark-mode company logo URL to themes",
		CheckSQLite:   sqliteColumnCheck("themes", "logo_url_dark"),
		CheckPostgres: pgColumnCheck("themes", "logo_url_dark"),
		SQLite: `
			ALTER TABLE themes ADD COLUMN logo_url_dark TEXT;
		`,
		Postgres: `
			ALTER TABLE themes ADD COLUMN IF NOT EXISTS logo_url_dark TEXT;
		`,
	},
	{
		Version:       "20260924_items_merged_into",
		Name:          "Point merged duplicate tickets at their canonical item",
		CheckSQLite:   sqliteColumnCheck("items", "merged_into_item_id"),
		CheckPostgres: pgColumnCheck("items", "merged_into_item_id"),
		SQLite: `
			ALTER TABLE items ADD COLUMN merged_into_item_id INTEGER REFERENCES items(id) ON DELETE SET NULL;
		`,
		Postgres: `
			ALTER TABLE items ADD COLUMN IF NOT EXISTS merged_into_item_id BIGINT REFERENCES items(id) ON DELETE SET NULL;
		`,
	},
	{
		Version:       "20260924_item_import_rows",
		Name:          "Track ticket CSV import rows for retry idempotency",
		CheckSQLite:   sqliteTableCheck("item_import_rows"),
		CheckPostgres: pgTableCheck("item_import_rows"),
		SQLite: `
			CREATE TABLE item_import_rows (
				workspace_id INTEGER NOT NULL,
				external_ref TEXT NOT NULL,
				item_id INTEGER NOT NULL,
				job_id TEXT NOT NULL,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				PRIMARY KEY (workspace_id, external_ref),
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
			);
		`,
		Postgres: `
			CREATE TABLE item_import_rows (
				workspace_id INTEGER NOT NULL,
				external_ref TEXT NOT NULL,
				item_id INTEGER NOT NULL,
				job_id TEXT NOT NULL,
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				PRIMARY KEY (workspace_id, external_ref),
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
			);
		`,
	},
	{
		Version:       "20260925_items_team",
		Name:          "Assign a team to work items",
		CheckSQLite:   sqliteColumnCheck("items", "team_id"),
		CheckPostgres: pgColumnCheck("items", "team_id"),
		SQLite: `
			ALTER TABLE items ADD COLUMN team_id INTEGER REFERENCES teams(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_items_team_id ON items(team_id);
		`,
		Postgres: `
			ALTER TABLE items ADD COLUMN IF NOT EXISTS team_id INTEGER REFERENCES teams(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_items_team_id ON items(team_id);
		`,
	},
	{
		// Carries the on-call incident history forward from 0.8.9 (WI-1535):
		// rows archive to on_call_incidents_archive and the latest open
		// incident per item migrates into the new model. ReconcileChecksum
		// restamps installs that already ran the original destructive body.
		Version:           "20260925_incidents",
		Name:              "Model incidents as pager state on work items",
		CheckSQLite:       sqliteTableCheck("incidents"),
		CheckPostgres:     pgTableCheck("incidents"),
		ReconcileChecksum: true,
		SQLite: `
			CREATE TABLE incidents (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				item_id INTEGER NOT NULL,
				status TEXT NOT NULL DEFAULT 'triggered',
				urgency TEXT NOT NULL DEFAULT 'high',
				source TEXT NOT NULL DEFAULT 'manual',
				escalation_policy_id INTEGER,
				triggered_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				acknowledged_at DATETIME,
				acknowledged_by INTEGER,
				resolved_at DATETIME,
				resolved_by INTEGER,
				escalation_step INTEGER NOT NULL DEFAULT 0,
				escalation_repeat_count INTEGER NOT NULL DEFAULT 0,
				next_escalation_at DATETIME,
				dedup_key TEXT,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE,
				FOREIGN KEY (escalation_policy_id) REFERENCES on_call_escalation_policies(id) ON DELETE SET NULL,
				FOREIGN KEY (acknowledged_by) REFERENCES users(id) ON DELETE SET NULL,
				FOREIGN KEY (resolved_by) REFERENCES users(id) ON DELETE SET NULL
			);
			CREATE INDEX idx_incidents_item_id ON incidents(item_id);
			CREATE INDEX idx_incidents_status ON incidents(status);
			CREATE INDEX idx_incidents_escalation_policy_id ON incidents(escalation_policy_id);
			CREATE INDEX idx_incidents_next_escalation ON incidents(next_escalation_at) WHERE status = 'triggered';
			CREATE UNIQUE INDEX uq_incidents_open_item ON incidents(item_id) WHERE status = 'triggered';
			ALTER TABLE items ADD COLUMN incident_id INTEGER REFERENCES incidents(id) ON DELETE SET NULL;
			CREATE UNIQUE INDEX uq_items_incident ON items(incident_id) WHERE incident_id IS NOT NULL;
			CREATE TABLE on_call_incidents_archive (
				id INTEGER PRIMARY KEY,
				escalation_policy_id INTEGER,
				item_id INTEGER,
				status TEXT,
				triggered_at DATETIME,
				acknowledged_at DATETIME,
				acknowledged_by INTEGER,
				resolved_at DATETIME,
				resolved_by INTEGER,
				current_escalation_step INTEGER,
				escalation_repeat_count INTEGER,
				created_at DATETIME
			);
			INSERT INTO on_call_incidents_archive
				SELECT id, escalation_policy_id, item_id, status, triggered_at, acknowledged_at,
					acknowledged_by, resolved_at, resolved_by, current_escalation_step,
					escalation_repeat_count, created_at
				FROM on_call_incidents;
			INSERT INTO incidents (item_id, status, urgency, source, escalation_policy_id,
					triggered_at, acknowledged_at, acknowledged_by, escalation_step,
					escalation_repeat_count, next_escalation_at, created_at, updated_at)
			SELECT o.item_id, o.status, 'high', 'manual',
				CASE WHEN EXISTS (
					SELECT 1 FROM on_call_escalation_policies p WHERE p.id = o.escalation_policy_id
				) THEN o.escalation_policy_id END,
				o.triggered_at, o.acknowledged_at, o.acknowledged_by,
				COALESCE(o.current_escalation_step, 0), COALESCE(o.escalation_repeat_count, 0),
				CASE WHEN o.status = 'triggered' THEN CURRENT_TIMESTAMP END,
				o.created_at, CURRENT_TIMESTAMP
			FROM on_call_incidents o
			WHERE o.item_id IS NOT NULL AND o.status IN ('triggered', 'acknowledged')
				AND NOT EXISTS (
					SELECT 1 FROM on_call_incidents o2
					WHERE o2.item_id = o.item_id AND o2.status IN ('triggered', 'acknowledged')
						AND o2.id > o.id
				);
			UPDATE items SET incident_id = (
				SELECT i.id FROM incidents i
				WHERE i.item_id = items.id AND i.status != 'resolved'
				ORDER BY i.id DESC LIMIT 1
			), updated_at = CURRENT_TIMESTAMP
			WHERE EXISTS (
				SELECT 1 FROM incidents i WHERE i.item_id = items.id
			);
			DROP TABLE IF EXISTS on_call_incidents;
		`,
		Postgres: `
			CREATE TABLE incidents (
				id SERIAL PRIMARY KEY,
				item_id INTEGER NOT NULL,
				status TEXT NOT NULL DEFAULT 'triggered',
				urgency TEXT NOT NULL DEFAULT 'high',
				source TEXT NOT NULL DEFAULT 'manual',
				escalation_policy_id INTEGER,
				triggered_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				acknowledged_at TIMESTAMPTZ,
				acknowledged_by INTEGER,
				resolved_at TIMESTAMPTZ,
				resolved_by INTEGER,
				escalation_step INTEGER NOT NULL DEFAULT 0,
				escalation_repeat_count INTEGER NOT NULL DEFAULT 0,
				next_escalation_at TIMESTAMPTZ,
				dedup_key TEXT,
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE,
				FOREIGN KEY (escalation_policy_id) REFERENCES on_call_escalation_policies(id) ON DELETE SET NULL,
				FOREIGN KEY (acknowledged_by) REFERENCES users(id) ON DELETE SET NULL,
				FOREIGN KEY (resolved_by) REFERENCES users(id) ON DELETE SET NULL
			);
			CREATE INDEX IF NOT EXISTS idx_incidents_item_id ON incidents(item_id);
			CREATE INDEX IF NOT EXISTS idx_incidents_status ON incidents(status);
			CREATE INDEX IF NOT EXISTS idx_incidents_escalation_policy_id ON incidents(escalation_policy_id);
			CREATE INDEX IF NOT EXISTS idx_incidents_next_escalation ON incidents(next_escalation_at) WHERE status = 'triggered';
			CREATE UNIQUE INDEX IF NOT EXISTS uq_incidents_open_item ON incidents(item_id) WHERE status = 'triggered';
			ALTER TABLE items ADD COLUMN IF NOT EXISTS incident_id INTEGER REFERENCES incidents(id) ON DELETE SET NULL;
			CREATE UNIQUE INDEX IF NOT EXISTS uq_items_incident ON items(incident_id) WHERE incident_id IS NOT NULL;
			CREATE TABLE on_call_incidents_archive (
				id INTEGER PRIMARY KEY,
				escalation_policy_id INTEGER,
				item_id INTEGER,
				status TEXT,
				triggered_at TIMESTAMPTZ,
				acknowledged_at TIMESTAMPTZ,
				acknowledged_by INTEGER,
				resolved_at TIMESTAMPTZ,
				resolved_by INTEGER,
				current_escalation_step INTEGER,
				escalation_repeat_count INTEGER,
				created_at TIMESTAMPTZ
			);
			INSERT INTO on_call_incidents_archive
				SELECT id, escalation_policy_id, item_id, status, triggered_at, acknowledged_at,
					acknowledged_by, resolved_at, resolved_by, current_escalation_step,
					escalation_repeat_count, created_at
				FROM on_call_incidents;
			INSERT INTO incidents (item_id, status, urgency, source, escalation_policy_id,
					triggered_at, acknowledged_at, acknowledged_by, escalation_step,
					escalation_repeat_count, next_escalation_at, created_at, updated_at)
			SELECT o.item_id, o.status, 'high', 'manual',
				CASE WHEN EXISTS (
					SELECT 1 FROM on_call_escalation_policies p WHERE p.id = o.escalation_policy_id
				) THEN o.escalation_policy_id END,
				o.triggered_at, o.acknowledged_at, o.acknowledged_by,
				COALESCE(o.current_escalation_step, 0), COALESCE(o.escalation_repeat_count, 0),
				CASE WHEN o.status = 'triggered' THEN CURRENT_TIMESTAMP END,
				o.created_at, CURRENT_TIMESTAMP
			FROM on_call_incidents o
			WHERE o.item_id IS NOT NULL AND o.status IN ('triggered', 'acknowledged')
				AND NOT EXISTS (
					SELECT 1 FROM on_call_incidents o2
					WHERE o2.item_id = o.item_id AND o2.status IN ('triggered', 'acknowledged')
						AND o2.id > o.id
				);
			UPDATE items SET incident_id = (
				SELECT i.id FROM incidents i
				WHERE i.item_id = items.id AND i.status != 'resolved'
				ORDER BY i.id DESC LIMIT 1
			), updated_at = CURRENT_TIMESTAMP
			WHERE EXISTS (
				SELECT 1 FROM incidents i WHERE i.item_id = items.id
			);
			DROP TABLE IF EXISTS on_call_incidents;
		`,
	},
	{
		Version:       "20260926_incident_notification_state",
		Name:          "Schedule delayed and repeated incident notifications",
		CheckSQLite:   sqliteTableCheck("incident_notification_state"),
		CheckPostgres: pgTableCheck("incident_notification_state"),
		SQLite: `
			CREATE TABLE incident_notification_state (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				incident_id INTEGER NOT NULL,
				escalation_rule_id INTEGER NOT NULL,
				notification_rule_id INTEGER NOT NULL,
				repeat_index INTEGER NOT NULL DEFAULT 0,
				next_notification_at DATETIME NOT NULL,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (incident_id) REFERENCES incidents(id) ON DELETE CASCADE,
				FOREIGN KEY (notification_rule_id) REFERENCES on_call_notification_rules(id) ON DELETE CASCADE
			);
			CREATE UNIQUE INDEX uq_incident_notification_state ON incident_notification_state(incident_id, notification_rule_id, repeat_index);
			CREATE INDEX idx_incident_notification_state_due ON incident_notification_state(next_notification_at);
		`,
		Postgres: `
			CREATE TABLE incident_notification_state (
				id SERIAL PRIMARY KEY,
				incident_id INTEGER NOT NULL,
				escalation_rule_id INTEGER NOT NULL,
				notification_rule_id INTEGER NOT NULL,
				repeat_index INTEGER NOT NULL DEFAULT 0,
				next_notification_at TIMESTAMPTZ NOT NULL,
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (incident_id) REFERENCES incidents(id) ON DELETE CASCADE,
				FOREIGN KEY (notification_rule_id) REFERENCES on_call_notification_rules(id) ON DELETE CASCADE
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_incident_notification_state ON incident_notification_state(incident_id, notification_rule_id, repeat_index);
			CREATE INDEX IF NOT EXISTS idx_incident_notification_state_due ON incident_notification_state(next_notification_at);
		`,
	},
	{
		Version:       "20260927_asset_set_portal_access",
		Name:          "Add per-set portal access grants for asset sets",
		CheckSQLite:   sqliteTableCheck("asset_set_portal_access"),
		CheckPostgres: pgTableCheck("asset_set_portal_access"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS asset_set_portal_access (
				set_id INTEGER PRIMARY KEY,
				granted_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				granted_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (set_id) REFERENCES asset_management_sets(id) ON DELETE CASCADE
			);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS asset_set_portal_access (
				set_id INTEGER PRIMARY KEY REFERENCES asset_management_sets(id) ON DELETE CASCADE,
				granted_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				granted_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
		`,
	},
	{
		Version:       "20260928_sla_engine",
		Name:          "Add SLA calendars, metrics, goals, cycles, and jobs",
		CheckSQLite:   sqliteTableCheck("sla_metrics"),
		CheckPostgres: pgTableCheck("sla_metrics"),
		SQLite:        slaSchema,
		Postgres:      slaSchemaPostgres,
		// The canonical schema was corrected in place (BIGINT durations and
		// hot-path indexes) while this migration was unreleased, so advance the
		// checksum instead of failing databases stamped with the earlier body.
		ReconcileChecksum: true,
	},
	{
		Version:       "20260929_sla_warning_thresholds",
		Name:          "Add SLA warning thresholds",
		CheckSQLite:   sqliteTableCheck("sla_warning_thresholds"),
		CheckPostgres: pgTableCheck("sla_warning_thresholds"),
		SQLite:        slaWarningThresholdsSchema,
		Postgres:      slaWarningThresholdsSchemaPostgres,
	},
	{
		Version:       "20260930_sla_cycle_source_id",
		Name:          "Add SLA cycle import source identity",
		CheckSQLite:   sqliteColumnCheck("item_sla_cycles", "source_id"),
		CheckPostgres: pgColumnCheck("item_sla_cycles", "source_id"),
		SQLite:        slaImportSchema,
		Postgres:      slaImportSchemaPostgres,
	},
	{
		Version:       "20260932_sla_hot_indexes",
		Name:          "Add SLA job and cycle hot-path indexes",
		CheckSQLite:   sqliteIndexCheck("idx_item_sla_cycles_metric"),
		CheckPostgres: pgIndexCheck("idx_item_sla_cycles_metric"),
		SQLite: `
			CREATE INDEX IF NOT EXISTS idx_item_sla_cycles_metric ON item_sla_cycles(metric_id);
			CREATE INDEX IF NOT EXISTS idx_item_sla_cycles_goal ON item_sla_cycles(goal_id);
			CREATE INDEX IF NOT EXISTS idx_item_sla_cycles_calendar ON item_sla_cycles(calendar_id);
			CREATE INDEX IF NOT EXISTS idx_sla_jobs_cycle ON sla_jobs(cycle_id);
			CREATE INDEX IF NOT EXISTS idx_sla_jobs_item ON sla_jobs(item_id);
			CREATE INDEX IF NOT EXISTS idx_sla_jobs_metric ON sla_jobs(metric_id);
		`,
		Postgres: `
			CREATE INDEX IF NOT EXISTS idx_item_sla_cycles_metric ON item_sla_cycles(metric_id);
			CREATE INDEX IF NOT EXISTS idx_item_sla_cycles_goal ON item_sla_cycles(goal_id);
			CREATE INDEX IF NOT EXISTS idx_item_sla_cycles_calendar ON item_sla_cycles(calendar_id);
			CREATE INDEX IF NOT EXISTS idx_sla_jobs_cycle ON sla_jobs(cycle_id);
			CREATE INDEX IF NOT EXISTS idx_sla_jobs_item ON sla_jobs(item_id);
			CREATE INDEX IF NOT EXISTS idx_sla_jobs_metric ON sla_jobs(metric_id);
		`,
	},
	{
		Version:       "20261001_action_trigger_marks",
		Name:          "Per-action inactivity trigger marks (WI-1132)",
		CheckSQLite:   sqliteTableCheck("action_trigger_marks"),
		CheckPostgres: pgTableCheck("action_trigger_marks"),
		SQLite: `
			CREATE TABLE action_trigger_marks (
				action_id INTEGER NOT NULL,
				item_id INTEGER NOT NULL,
				last_activity_at DATETIME NOT NULL,
				marked_at DATETIME NOT NULL,
				PRIMARY KEY (action_id, item_id),
				FOREIGN KEY (action_id) REFERENCES actions(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
			);
			CREATE INDEX idx_action_trigger_marks_item ON action_trigger_marks(item_id);
		`,
		Postgres: `
			CREATE TABLE action_trigger_marks (
				action_id BIGINT NOT NULL,
				item_id BIGINT NOT NULL,
				last_activity_at TIMESTAMPTZ NOT NULL,
				marked_at TIMESTAMPTZ NOT NULL,
				PRIMARY KEY (action_id, item_id),
				FOREIGN KEY (action_id) REFERENCES actions(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_action_trigger_marks_item ON action_trigger_marks(item_id);
		`,
	},
	{
		Version:       "20261001_canned_responses",
		Name:          "Workspace canned responses for support agents (WI-1138)",
		CheckSQLite:   sqliteTableCheck("canned_responses"),
		CheckPostgres: pgTableCheck("canned_responses"),
		SQLite: `
			CREATE TABLE canned_responses (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				workspace_id INTEGER NOT NULL,
				name TEXT NOT NULL,
				body TEXT NOT NULL,
				is_private BOOLEAN NOT NULL DEFAULT false,
				is_active BOOLEAN NOT NULL DEFAULT true,
				created_by INTEGER,
				updated_by INTEGER,
				used_count INTEGER NOT NULL DEFAULT 0,
				last_used_at DATETIME,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
				FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
			);
			CREATE UNIQUE INDEX uq_canned_responses_ws_name_ci ON canned_responses(LOWER(name), workspace_id);
			CREATE INDEX idx_canned_responses_ws_active ON canned_responses(workspace_id, is_active, name);
		`,
		Postgres: `
			CREATE TABLE canned_responses (
				id BIGSERIAL PRIMARY KEY,
				workspace_id BIGINT NOT NULL,
				name TEXT NOT NULL,
				body TEXT NOT NULL,
				is_private BOOLEAN NOT NULL DEFAULT false,
				is_active BOOLEAN NOT NULL DEFAULT true,
				created_by BIGINT,
				updated_by BIGINT,
				used_count INTEGER NOT NULL DEFAULT 0,
				last_used_at TIMESTAMPTZ,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL,
				FOREIGN KEY (updated_by) REFERENCES users(id) ON DELETE SET NULL
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_canned_responses_ws_name_ci ON canned_responses(LOWER(name), workspace_id);
			CREATE INDEX IF NOT EXISTS idx_canned_responses_ws_active ON canned_responses(workspace_id, is_active, name);
		`,
	},
	{
		Version:       "20261001_board_view_settings",
		Name:          "Add view settings and convert board JSON columns to JSONB",
		CheckSQLite:   sqliteColumnCheck("board_configurations", "view_settings"),
		CheckPostgres: pgColumnCheck("board_configurations", "view_settings"),
		SQLite:        "ALTER TABLE board_configurations ADD COLUMN view_settings TEXT",
		Postgres: `
			ALTER TABLE board_configurations ADD COLUMN view_settings JSONB;
			ALTER TABLE board_configurations ALTER COLUMN backlog_status_ids TYPE JSONB USING NULLIF(btrim(backlog_status_ids), '')::jsonb;
			ALTER TABLE board_configurations ALTER COLUMN list_columns TYPE JSONB USING NULLIF(btrim(list_columns), '')::jsonb;
			ALTER TABLE board_configurations ALTER COLUMN roadmap_config TYPE JSONB USING NULLIF(btrim(roadmap_config), '')::jsonb;
			ALTER TABLE board_configurations ALTER COLUMN card_fields TYPE JSONB USING NULLIF(btrim(card_fields), '')::jsonb;
		`,
	},
	{
		Version: "20261002_jsonb_hygiene",
		Name:    "Convert remaining legacy JSON TEXT columns to JSONB",
		CheckPostgresFn: pgJSONBColumnsCheck(
			[2]string{"reviews", "review_data"},
			[2]string{"test_coverage_configurations", "requirement_item_type_ids"},
		),
		SQLite: "",
		Postgres: `
			ALTER TABLE reviews ALTER COLUMN review_data TYPE JSONB USING NULLIF(btrim(review_data), '')::jsonb;
			ALTER TABLE test_coverage_configurations ALTER COLUMN requirement_item_type_ids TYPE JSONB USING NULLIF(btrim(requirement_item_type_ids), '')::jsonb;
		`,
	},
	{
		Version:       "20261003_item_history_portal_actors",
		Name:          "Carry portal-customer and system actors in item history",
		CheckSQLite:   sqliteColumnCheck("item_history", "actor_kind"),
		CheckPostgres: pgColumnCheck("item_history", "actor_kind"),
		// SQLite cannot drop NOT NULL in place; ApplySQLite rebuilds the table.
		SQLite: "item_history actor attribution rebuild (applySQLiteItemHistoryPortalActors)",
		Postgres: `
			ALTER TABLE item_history ALTER COLUMN user_id DROP NOT NULL;
			ALTER TABLE item_history ADD COLUMN actor_kind TEXT NOT NULL DEFAULT 'user';
			ALTER TABLE item_history ADD COLUMN actor_portal_customer_id INTEGER REFERENCES portal_customers(id) ON DELETE SET NULL;
		`,
		ApplySQLite: applySQLiteItemHistoryPortalActors,
	},
	{
		Version:       "20261003_attachments_portal_uploader",
		Name:          "Attribute attachment uploads to portal customers",
		CheckSQLite:   sqliteColumnCheck("attachments", "uploaded_by_portal_customer_id"),
		CheckPostgres: pgColumnCheck("attachments", "uploaded_by_portal_customer_id"),
		SQLite: `
			ALTER TABLE attachments ADD COLUMN uploaded_by_portal_customer_id INTEGER REFERENCES portal_customers(id) ON DELETE SET NULL;
			CREATE INDEX idx_attachments_uploaded_by_portal_customer ON attachments(uploaded_by_portal_customer_id);
		`,
		Postgres: `
			ALTER TABLE attachments ADD COLUMN IF NOT EXISTS uploaded_by_portal_customer_id INTEGER REFERENCES portal_customers(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_attachments_uploaded_by_portal_customer ON attachments(uploaded_by_portal_customer_id);
		`,
	},
	{
		Version: "20261004_import_jobs_scope_fk",
		Name:    "Drop the stale asset-set foreign key from the generic import tables",
		// The 20260924 rename preserved the original set_id →
		// asset_management_sets foreign keys under the new scope_id name, so
		// on every upgraded install ticket CSV imports (scope_id = workspace
		// id) fail the constraint and deleting an asset set can cascade into
		// unrelated import rows. Fresh installs never had the FKs; the checks
		// report the effect present when neither table carries such an FK.
		CheckSQLite: `
			SELECT CASE WHEN (SELECT COUNT(*) FROM pragma_foreign_key_list('import_jobs') WHERE "table"='asset_management_sets') = 0
				AND (SELECT COUNT(*) FROM pragma_foreign_key_list('import_uploads') WHERE "table"='asset_management_sets') = 0
			THEN 1 ELSE 0 END`,
		CheckPostgres: `
			SELECT CASE WHEN COUNT(*) = 0 THEN 1 ELSE 0 END
			FROM pg_constraint con
			JOIN pg_class child ON child.oid = con.conrelid
			JOIN pg_class parent ON parent.oid = con.confrelid
			JOIN pg_namespace n ON n.oid = child.relnamespace
			WHERE con.contype = 'f'
				AND n.nspname = current_schema()
				AND child.relname IN ('import_jobs', 'import_uploads')
				AND parent.relname = 'asset_management_sets'`,
		// SQLite cannot drop a constraint in place; rebuild both tables
		// without the asset-set FK, copying rows and restoring the indexes.
		SQLite: `
			CREATE TABLE import_jobs_scope_fk_rebuild (
				id TEXT PRIMARY KEY,
				kind TEXT NOT NULL DEFAULT 'asset',
				scope_id INTEGER NOT NULL,
				status TEXT NOT NULL DEFAULT 'queued',
				phase TEXT DEFAULT 'initializing',
				file_path TEXT NOT NULL,
				config_json TEXT,
				progress_json TEXT,
				error_message TEXT,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				started_at DATETIME,
				completed_at DATETIME,
				lease_expires_at BIGINT
			);
			INSERT INTO import_jobs_scope_fk_rebuild
				SELECT id, kind, scope_id, status, phase, file_path, config_json, progress_json, error_message, created_by, created_at, started_at, completed_at, lease_expires_at
				FROM import_jobs;
			DROP TABLE import_jobs;
			ALTER TABLE import_jobs_scope_fk_rebuild RENAME TO import_jobs;
			CREATE INDEX IF NOT EXISTS idx_import_jobs_scope ON import_jobs(scope_id);
			CREATE INDEX IF NOT EXISTS idx_import_jobs_status ON import_jobs(status);
			CREATE INDEX IF NOT EXISTS idx_import_jobs_created_by ON import_jobs(created_by);
			CREATE TABLE import_uploads_scope_fk_rebuild (
				id TEXT PRIMARY KEY,
				kind TEXT NOT NULL DEFAULT 'asset',
				scope_id INTEGER NOT NULL,
				created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
				created_at BIGINT NOT NULL
			);
			INSERT INTO import_uploads_scope_fk_rebuild
				SELECT id, kind, scope_id, created_by, created_at
				FROM import_uploads;
			DROP TABLE import_uploads;
			ALTER TABLE import_uploads_scope_fk_rebuild RENAME TO import_uploads;
		`,
		Postgres: `
			DO $$
			DECLARE fk record;
			BEGIN
				FOR fk IN
					SELECT rel.relname AS table_name, con.conname AS constraint_name
					FROM pg_constraint con
					JOIN pg_class rel ON rel.oid = con.conrelid
					JOIN pg_class parent ON parent.oid = con.confrelid
					JOIN pg_namespace n ON n.oid = rel.relnamespace
					WHERE con.contype = 'f'
						AND n.nspname = current_schema()
						AND rel.relname IN ('import_jobs', 'import_uploads')
						AND parent.relname = 'asset_management_sets'
				LOOP
					EXECUTE format('ALTER TABLE %I DROP CONSTRAINT %I', fk.table_name, fk.constraint_name);
				END LOOP;
			END $$;
		`,
	},
	{
		Version:       "20261005_portal_customers_erased_at",
		Name:          "Add irreversible Article 17 erasure state to portal customers (WI-1550)",
		CheckSQLite:   sqliteColumnCheck("portal_customers", "erased_at"),
		CheckPostgres: pgColumnCheck("portal_customers", "erased_at"),
		SQLite:        `ALTER TABLE portal_customers ADD COLUMN erased_at DATETIME`,
		Postgres:      `ALTER TABLE portal_customers ADD COLUMN IF NOT EXISTS erased_at TIMESTAMPTZ`,
	},
	{
		Version:       "20261005_customer_erasure_records",
		Name:          "Add DSAR erasure completion evidence table for portal customers (WI-1550)",
		CheckSQLite:   sqliteTableCheck("customer_erasure_records"),
		CheckPostgres: pgTableCheck("customer_erasure_records"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS customer_erasure_records (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				portal_customer_id INTEGER NOT NULL,
				requested_by TEXT NOT NULL,
				requested_at DATETIME NOT NULL,
				approved_by INTEGER NOT NULL,
				executed_at DATETIME NOT NULL,
				policy_version TEXT NOT NULL,
				notes TEXT,
				FOREIGN KEY (portal_customer_id) REFERENCES portal_customers(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_customer_erasure_records_customer_id ON customer_erasure_records(portal_customer_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS customer_erasure_records (
				id SERIAL PRIMARY KEY,
				portal_customer_id INTEGER NOT NULL,
				requested_by TEXT NOT NULL,
				requested_at TIMESTAMPTZ NOT NULL,
				approved_by INTEGER NOT NULL,
				executed_at TIMESTAMPTZ NOT NULL,
				policy_version TEXT NOT NULL,
				notes TEXT,
				FOREIGN KEY (portal_customer_id) REFERENCES portal_customers(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_customer_erasure_records_customer_id ON customer_erasure_records(portal_customer_id);
		`,
	},
	{
		Version:       "20261006_portal_customers_deactivated_at",
		Name:          "Add security deactivation lifecycle state to portal customers (WI-1554)",
		CheckSQLite:   sqliteColumnCheck("portal_customers", "deactivated_at"),
		CheckPostgres: pgColumnCheck("portal_customers", "deactivated_at"),
		SQLite:        `ALTER TABLE portal_customers ADD COLUMN deactivated_at DATETIME`,
		Postgres:      `ALTER TABLE portal_customers ADD COLUMN IF NOT EXISTS deactivated_at TIMESTAMPTZ`,
	},
	{
		Version:       "20261006_portal_customers_created_via",
		Name:          "Record creation provenance on portal customers (WI-1553)",
		CheckSQLite:   sqliteColumnCheck("portal_customers", "created_via"),
		CheckPostgres: pgColumnCheck("portal_customers", "created_via"),
		// The DEFAULT backfills existing rows to 'unknown' in the same
		// statement — no separate rewrite is needed.
		SQLite:   `ALTER TABLE portal_customers ADD COLUMN created_via TEXT NOT NULL DEFAULT 'unknown'`,
		Postgres: `ALTER TABLE portal_customers ADD COLUMN IF NOT EXISTS created_via TEXT NOT NULL DEFAULT 'unknown'`,
	},
	{
		Version:       "20261006_item_import_rows_lookup_indexes",
		Name:          "Index ticket import mapping by job and item (WI-1596)",
		CheckSQLite:   sqliteIndexCheck("idx_item_import_rows_job_id"),
		CheckPostgres: pgIndexCheck("idx_item_import_rows_job_id"),
		SQLite: `
			CREATE INDEX IF NOT EXISTS idx_item_import_rows_job_id ON item_import_rows(job_id);
			CREATE INDEX IF NOT EXISTS idx_item_import_rows_item_id ON item_import_rows(item_id);
		`,
		Postgres: `
			CREATE INDEX IF NOT EXISTS idx_item_import_rows_job_id ON item_import_rows(job_id);
			CREATE INDEX IF NOT EXISTS idx_item_import_rows_item_id ON item_import_rows(item_id);
		`,
	},
	{
		Version:       "20261006_email_tracking_sender_indexes",
		Name:          "Index email sender lookups by channel and normalized address (WI-1597)",
		CheckSQLite:   sqliteIndexCheck("idx_email_message_tracking_sender"),
		CheckPostgres: pgIndexCheck("idx_email_message_tracking_sender"),
		SQLite: `
			CREATE INDEX IF NOT EXISTS idx_email_message_tracking_sender ON email_message_tracking(from_email);
			CREATE INDEX IF NOT EXISTS idx_email_message_tracking_channel_sender_time ON email_message_tracking(channel_id, LOWER(from_email), processed_at);
		`,
		Postgres: `
			CREATE INDEX IF NOT EXISTS idx_email_message_tracking_sender ON email_message_tracking(from_email);
			CREATE INDEX IF NOT EXISTS idx_email_message_tracking_channel_sender_time ON email_message_tracking(channel_id, LOWER(from_email), processed_at);
		`,
	},
	{
		// Incidents had a never-read dedup_key column and scheduled incident
		// notifications kept no escalation-rule reference (WI-1536). The drop
		// removes the dead column; the state table rebuild adds the missing
		// foreign key after clearing rows whose rule no longer exists.
		Version: "20261006_incident_state_hardening",
		Name:    "Drop incidents.dedup_key and reference escalation rules from notification state",
		CheckSQLite: `
			SELECT CASE WHEN (SELECT COUNT(*) FROM pragma_table_info('incidents') WHERE name='dedup_key') = 0
				AND (SELECT COUNT(*) FROM pragma_foreign_key_list('incident_notification_state') WHERE "table"='on_call_escalation_rules') > 0
			THEN 1 ELSE 0 END`,
		CheckPostgres: `
			SELECT CASE WHEN NOT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema = current_schema() AND table_name = 'incidents' AND column_name = 'dedup_key'
			) AND EXISTS (
				SELECT 1 FROM pg_constraint con
				JOIN pg_class child ON child.oid = con.conrelid
				JOIN pg_class parent ON parent.oid = con.confrelid
				JOIN pg_namespace n ON n.oid = child.relnamespace
				WHERE con.contype = 'f' AND n.nspname = current_schema()
					AND child.relname = 'incident_notification_state'
					AND parent.relname = 'on_call_escalation_rules'
			) THEN 1 ELSE 0 END`,
		// Databases stamped before the constraint was renamed to match the
		// fresh-schema default are restamped rather than rejected.
		Superseded: []string{"f5adf8c7e589157ad5b7b2a254875f05d0d78382ce4997c43696d7f88293e8f2"},
		SQLite: `
			ALTER TABLE incidents DROP COLUMN dedup_key;
			DELETE FROM incident_notification_state WHERE escalation_rule_id NOT IN (SELECT id FROM on_call_escalation_rules);
			CREATE TABLE incident_notification_state_state_fk_rebuild (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				incident_id INTEGER NOT NULL,
				escalation_rule_id INTEGER NOT NULL,
				notification_rule_id INTEGER NOT NULL,
				repeat_index INTEGER NOT NULL DEFAULT 0,
				next_notification_at DATETIME NOT NULL,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (incident_id) REFERENCES incidents(id) ON DELETE CASCADE,
				FOREIGN KEY (escalation_rule_id) REFERENCES on_call_escalation_rules(id) ON DELETE CASCADE,
				FOREIGN KEY (notification_rule_id) REFERENCES on_call_notification_rules(id) ON DELETE CASCADE
			);
			INSERT INTO incident_notification_state_state_fk_rebuild
				SELECT id, incident_id, escalation_rule_id, notification_rule_id, repeat_index,
					next_notification_at, created_at, updated_at
				FROM incident_notification_state;
			DROP TABLE incident_notification_state;
			ALTER TABLE incident_notification_state_state_fk_rebuild RENAME TO incident_notification_state;
			CREATE UNIQUE INDEX uq_incident_notification_state ON incident_notification_state(incident_id, notification_rule_id, repeat_index);
			CREATE INDEX idx_incident_notification_state_due ON incident_notification_state(next_notification_at);
		`,
		Postgres: `
			ALTER TABLE incidents DROP COLUMN IF EXISTS dedup_key;
			DELETE FROM incident_notification_state WHERE escalation_rule_id NOT IN (SELECT id FROM on_call_escalation_rules);
			ALTER TABLE incident_notification_state DROP CONSTRAINT IF EXISTS incident_notification_state_escalation_rule_id_fkey;
			ALTER TABLE incident_notification_state ADD CONSTRAINT incident_notification_state_escalation_rule_id_fkey
				FOREIGN KEY (escalation_rule_id) REFERENCES on_call_escalation_rules(id) ON DELETE CASCADE;
		`,
	},
	{
		// Outbox delivery leases need an owner so a manual retry can tell a
		// live claim from retry backoff (WI-1572).
		Version:       "20261006_email_outbox_lease_owner",
		Name:          "Track outbound-email delivery lease ownership",
		CheckSQLite:   sqliteColumnCheck("email_reply_outbox", "lease_owner"),
		CheckPostgres: pgColumnCheck("email_reply_outbox", "lease_owner"),
		SQLite: `
			ALTER TABLE email_reply_outbox ADD COLUMN lease_owner TEXT;
		`,
		Postgres: `
			ALTER TABLE email_reply_outbox ADD COLUMN IF NOT EXISTS lease_owner TEXT;
		`,
	},
	{
		Version:         "20261002_view_settings_backfill_tools",
		Name:            "Backfill tools entries into stored workspace view-visibility overrides",
		CheckSQLiteFn:   checkViewSettingsToolsBackfill,
		CheckPostgresFn: checkViewSettingsToolsBackfill,
		SQLite:          "applyViewSettingsToolsBackfill:v1",
		Postgres:        "applyViewSettingsToolsBackfill:v1",
		ApplySQLite:     applyViewSettingsToolsBackfill,
		ApplyPostgres:   applyViewSettingsToolsBackfill,
	},
	{
		Version:       "20261007_support_queues",
		Name:          "Persisted, scope-aware support queues (WI-1603)",
		CheckSQLite:   sqliteTableCheck("queues"),
		CheckPostgres: pgTableCheck("queues"),
		SQLite: `
			CREATE TABLE queues (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				workspace_id INTEGER NOT NULL,
				collection_id INTEGER,
				name TEXT NOT NULL,
				ql_query TEXT NOT NULL,
				filter_state TEXT,
				position INTEGER NOT NULL DEFAULT 0,
				created_by INTEGER,
				builtin_key TEXT,
				is_hidden BOOLEAN NOT NULL DEFAULT false,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (collection_id) REFERENCES collections(id) ON DELETE CASCADE,
				FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL
			);
			CREATE INDEX idx_queues_workspace_scope ON queues(workspace_id, collection_id, position);
			CREATE UNIQUE INDEX uq_queues_ws_builtin ON queues(workspace_id, builtin_key) WHERE collection_id IS NULL AND builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX uq_queues_coll_builtin ON queues(collection_id, builtin_key) WHERE collection_id IS NOT NULL AND builtin_key IS NOT NULL;
		`,
		Postgres: `
			CREATE TABLE queues (
				id BIGSERIAL PRIMARY KEY,
				workspace_id BIGINT NOT NULL,
				collection_id BIGINT,
				name TEXT NOT NULL,
				ql_query TEXT NOT NULL,
				filter_state TEXT,
				position INTEGER NOT NULL DEFAULT 0,
				created_by BIGINT,
				builtin_key TEXT,
				is_hidden BOOLEAN NOT NULL DEFAULT false,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (collection_id) REFERENCES collections(id) ON DELETE CASCADE,
				FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL
			);
			CREATE INDEX IF NOT EXISTS idx_queues_workspace_scope ON queues(workspace_id, collection_id, position);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_queues_ws_builtin ON queues(workspace_id, builtin_key) WHERE collection_id IS NULL AND builtin_key IS NOT NULL;
			CREATE UNIQUE INDEX IF NOT EXISTS uq_queues_coll_builtin ON queues(collection_id, builtin_key) WHERE collection_id IS NOT NULL AND builtin_key IS NOT NULL;
		`,
	},
	{
		Version:       "20261008_item_participants",
		Name:          "External request participants on work items (WI-1136)",
		CheckSQLite:   sqliteTableCheck("item_participants"),
		CheckPostgres: pgTableCheck("item_participants"),
		SQLite: `
			CREATE TABLE item_participants (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				item_id INTEGER NOT NULL,
				portal_customer_id INTEGER NOT NULL,
				added_by INTEGER,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE,
				FOREIGN KEY (portal_customer_id) REFERENCES portal_customers(id) ON DELETE CASCADE,
				FOREIGN KEY (added_by) REFERENCES users(id) ON DELETE SET NULL,
				UNIQUE(item_id, portal_customer_id)
			);
			CREATE INDEX idx_item_participants_item ON item_participants(item_id);
			CREATE INDEX idx_item_participants_customer ON item_participants(portal_customer_id);
		`,
		Postgres: `
			CREATE TABLE item_participants (
				id BIGSERIAL PRIMARY KEY,
				item_id BIGINT NOT NULL,
				portal_customer_id BIGINT NOT NULL,
				added_by BIGINT,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE,
				FOREIGN KEY (portal_customer_id) REFERENCES portal_customers(id) ON DELETE CASCADE,
				FOREIGN KEY (added_by) REFERENCES users(id) ON DELETE SET NULL,
				UNIQUE(item_id, portal_customer_id)
			);
			CREATE INDEX IF NOT EXISTS idx_item_participants_item ON item_participants(item_id);
			CREATE INDEX IF NOT EXISTS idx_item_participants_customer ON item_participants(portal_customer_id);
		`,
	},
	{
		Version:       "20261009_email_reply_outbox_per_recipient",
		Name:          "Allow one outbound reply per comment recipient (WI-1136)",
		CheckSQLite:   sqliteIndexCheck("uq_email_reply_outbox_comment_recipient"),
		CheckPostgres: pgIndexCheck("uq_email_reply_outbox_comment_recipient"),
		Postgres: `
			ALTER TABLE email_reply_outbox DROP CONSTRAINT IF EXISTS email_reply_outbox_comment_id_key;
			CREATE UNIQUE INDEX IF NOT EXISTS uq_email_reply_outbox_comment_recipient
				ON email_reply_outbox(comment_id, to_email);
		`,
		// SQLite cannot drop the inline UNIQUE(comment_id) without a table
		// rebuild. The SQL field stays non-empty so the runner reaches
		// ApplySQLite instead of stamping the row.
		SQLite:      "applySQLiteEmailReplyOutboxPerRecipient:v1",
		ApplySQLite: applySQLiteEmailReplyOutboxPerRecipient,
	},
	{
		Version:       "20261010_portal_org_sharing",
		Name:          "Portal organisation request sharing (WI-1139)",
		CheckSQLite:   sqliteColumnCheck("customer_organisations", "settings"),
		CheckPostgres: pgColumnCheck("customer_organisations", "settings"),
		SQLite: `
			ALTER TABLE customer_organisations ADD COLUMN settings TEXT NOT NULL DEFAULT '{}';
			ALTER TABLE contact_roles ADD COLUMN sort_order INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE items ADD COLUMN portal_org_shared BOOLEAN NOT NULL DEFAULT false;
		`,
		Postgres: `
			ALTER TABLE customer_organisations ADD COLUMN IF NOT EXISTS settings JSONB NOT NULL DEFAULT '{}'::JSONB;
			ALTER TABLE contact_roles ADD COLUMN IF NOT EXISTS sort_order INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE items ADD COLUMN IF NOT EXISTS portal_org_shared BOOLEAN NOT NULL DEFAULT false;
		`,
	},
	{
		Version:       "20261011_item_support_events",
		Name:          "Append-only ticket fact events for support metrics (WI-1133)",
		CheckSQLite:   sqliteTableCheck("item_support_events"),
		CheckPostgres: pgTableCheck("item_support_events"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS item_support_events (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				workspace_id INTEGER NOT NULL,
				item_id INTEGER NOT NULL,
				kind TEXT NOT NULL,
				occurred_at DATETIME NOT NULL,
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_item_support_events_scope ON item_support_events(workspace_id, kind, occurred_at);
			CREATE INDEX IF NOT EXISTS idx_item_support_events_item ON item_support_events(item_id, kind);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_item_support_events_single_shot ON item_support_events(item_id, kind) WHERE kind IN ('first_response', 'resolved');

			INSERT INTO item_support_events (workspace_id, item_id, kind, occurred_at)
			SELECT i.workspace_id, i.id, 'first_response', MIN(c.created_at)
			FROM items i
			JOIN comments c ON c.item_id = i.id
			WHERE (i.channel_id IS NOT NULL OR i.creator_portal_customer_id IS NOT NULL)
				AND c.is_private = false
				AND c.author_id IS NOT NULL
				AND c.portal_customer_id IS NULL
			GROUP BY i.workspace_id, i.id
			ON CONFLICT DO NOTHING;

			INSERT INTO item_support_events (workspace_id, item_id, kind, occurred_at)
			SELECT i.workspace_id, ih.item_id, 'resolved', MIN(ih.changed_at)
			FROM items i
			JOIN item_history ih ON ih.item_id = i.id AND ih.field_name = 'status_id'
			JOIN statuses st ON ih.new_value = CAST(st.id AS TEXT)
			JOIN status_categories sc ON st.category_id = sc.id AND sc.is_completed = true
			WHERE (i.channel_id IS NOT NULL OR i.creator_portal_customer_id IS NOT NULL)
			GROUP BY i.workspace_id, ih.item_id
			ON CONFLICT DO NOTHING;

			INSERT INTO item_support_events (workspace_id, item_id, kind, occurred_at)
			SELECT i.workspace_id, ih.item_id, 'reopened', ih.changed_at
			FROM items i
			JOIN item_history ih ON ih.item_id = i.id AND ih.field_name = 'status_id'
			JOIN statuses st_old ON ih.old_value = CAST(st_old.id AS TEXT)
			JOIN status_categories sc_old ON st_old.category_id = sc_old.id AND sc_old.is_completed = true
			LEFT JOIN statuses st_new ON ih.new_value = CAST(st_new.id AS TEXT)
			LEFT JOIN status_categories sc_new ON st_new.category_id = sc_new.id
			WHERE (i.channel_id IS NOT NULL OR i.creator_portal_customer_id IS NOT NULL)
				AND COALESCE(sc_new.is_completed, false) = false;
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS item_support_events (
				id BIGSERIAL PRIMARY KEY,
				workspace_id BIGINT NOT NULL,
				item_id BIGINT NOT NULL,
				kind TEXT NOT NULL,
				occurred_at TIMESTAMPTZ NOT NULL,
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_item_support_events_scope ON item_support_events(workspace_id, kind, occurred_at);
			CREATE INDEX IF NOT EXISTS idx_item_support_events_item ON item_support_events(item_id, kind);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_item_support_events_single_shot ON item_support_events(item_id, kind) WHERE kind IN ('first_response', 'resolved');

			INSERT INTO item_support_events (workspace_id, item_id, kind, occurred_at)
			SELECT i.workspace_id, i.id, 'first_response', MIN(c.created_at)
			FROM items i
			JOIN comments c ON c.item_id = i.id
			WHERE (i.channel_id IS NOT NULL OR i.creator_portal_customer_id IS NOT NULL)
				AND c.is_private = false
				AND c.author_id IS NOT NULL
				AND c.portal_customer_id IS NULL
			GROUP BY i.workspace_id, i.id
			ON CONFLICT DO NOTHING;

			INSERT INTO item_support_events (workspace_id, item_id, kind, occurred_at)
			SELECT i.workspace_id, ih.item_id, 'resolved', MIN(ih.changed_at)
			FROM items i
			JOIN item_history ih ON ih.item_id = i.id AND ih.field_name = 'status_id'
			JOIN statuses st ON ih.new_value = CAST(st.id AS TEXT)
			JOIN status_categories sc ON st.category_id = sc.id AND sc.is_completed = true
			WHERE (i.channel_id IS NOT NULL OR i.creator_portal_customer_id IS NOT NULL)
			GROUP BY i.workspace_id, ih.item_id
			ON CONFLICT DO NOTHING;

			INSERT INTO item_support_events (workspace_id, item_id, kind, occurred_at)
			SELECT i.workspace_id, ih.item_id, 'reopened', ih.changed_at
			FROM items i
			JOIN item_history ih ON ih.item_id = i.id AND ih.field_name = 'status_id'
			JOIN statuses st_old ON ih.old_value = CAST(st_old.id AS TEXT)
			JOIN status_categories sc_old ON st_old.category_id = sc_old.id AND sc_old.is_completed = true
			LEFT JOIN statuses st_new ON ih.new_value = CAST(st_new.id AS TEXT)
			LEFT JOIN status_categories sc_new ON st_new.category_id = sc_new.id
			WHERE (i.channel_id IS NOT NULL OR i.creator_portal_customer_id IS NOT NULL)
				AND COALESCE(sc_new.is_completed, false) = false;
		`,
	},
	{
		Version: "20261002_zammad_ticket_change_history",
		Name:    "Record observed Zammad ticket field changes",
		CheckSQLite: `
			SELECT CASE WHEN EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'zammad_ticket_changes')
			THEN 1 ELSE 0 END
		`,
		CheckPostgres: `
			SELECT CASE WHEN EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'zammad_ticket_changes')
			THEN 1 ELSE 0 END
		`,
		SQLite: `
			CREATE TABLE zammad_ticket_changes (
				id TEXT PRIMARY KEY,
				ticket_link_id TEXT NOT NULL,
				field_name TEXT NOT NULL CHECK (field_name IN ('status', 'owner', 'group')),
				old_value_id INTEGER,
				old_value_name TEXT NOT NULL DEFAULT '',
				new_value_id INTEGER,
				new_value_name TEXT NOT NULL DEFAULT '',
				observed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (ticket_link_id) REFERENCES zammad_ticket_links(id) ON DELETE CASCADE
			);
			CREATE INDEX idx_zammad_ticket_changes_link_observed ON zammad_ticket_changes(ticket_link_id, observed_at DESC);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS zammad_ticket_changes (
				id TEXT PRIMARY KEY,
				ticket_link_id TEXT NOT NULL REFERENCES zammad_ticket_links(id) ON DELETE CASCADE,
				field_name TEXT NOT NULL CHECK (field_name IN ('status', 'owner', 'group')),
				old_value_id INTEGER,
				old_value_name TEXT NOT NULL DEFAULT '',
				new_value_id INTEGER,
				new_value_name TEXT NOT NULL DEFAULT '',
				observed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			);
			CREATE INDEX IF NOT EXISTS idx_zammad_ticket_changes_link_observed ON zammad_ticket_changes(ticket_link_id, observed_at DESC);
		`,
	},
	{
		Version:       "20260931_item_history_source",
		Name:          "Record the acting surface on item history rows",
		CheckSQLite:   sqliteColumnCheck("item_history", "source"),
		CheckPostgres: pgColumnCheck("item_history", "source"),
		SQLite:        "ALTER TABLE item_history ADD COLUMN source TEXT",
		Postgres:      "ALTER TABLE item_history ADD COLUMN IF NOT EXISTS source TEXT",
	},
	{
		Version:       "20260931_item_history_agent_run",
		Name:          "Link agent-written item history rows to the run that made them",
		CheckSQLite:   sqliteColumnCheck("item_history", "agent_run_id"),
		CheckPostgres: pgColumnCheck("item_history", "agent_run_id"),
		SQLite:        "ALTER TABLE item_history ADD COLUMN agent_run_id INTEGER",
		Postgres:      "ALTER TABLE item_history ADD COLUMN IF NOT EXISTS agent_run_id INTEGER",
	},
	{
		Version:       "20260931_llm_usage_calls",
		Name:          "Count provider round-trips on metered LLM usage rows",
		CheckSQLite:   sqliteColumnCheck("llm_usage", "calls"),
		CheckPostgres: pgColumnCheck("llm_usage", "calls"),
		SQLite:        "ALTER TABLE llm_usage ADD COLUMN calls INTEGER NOT NULL DEFAULT 1",
		Postgres:      "ALTER TABLE llm_usage ADD COLUMN IF NOT EXISTS calls INTEGER NOT NULL DEFAULT 1",
	},
	{
		Version:         "20261012_transactional_email_copy",
		Name:            "Align transactional email copy with real expiries and reply behavior",
		CheckSQLiteFn:   checkTransactionalEmailCopyMigration,
		CheckPostgresFn: checkTransactionalEmailCopyMigration,
		SQLite:          transactionalEmailCopyMigration,
		Postgres:        transactionalEmailCopyMigration,
	},
	{
		Version:         "20261013_portal_reply_markdown",
		Name:            "Render portal reply Markdown in the HTML email",
		CheckSQLiteFn:   checkPortalReplyMarkdownMigration,
		CheckPostgresFn: checkPortalReplyMarkdownMigration,
		SQLite:          portalReplyMarkdownMigration,
		Postgres:        portalReplyMarkdownMigration,
	},
	{
		Version:         "20261014_notification_digest_links",
		Name:            "Add clickable action links to notification digest emails",
		CheckSQLiteFn:   checkNotificationDigestLinksMigration,
		CheckPostgresFn: checkNotificationDigestLinksMigration,
		SQLite:          notificationDigestLinksMigration,
		Postgres:        notificationDigestLinksMigration,
	},
	{
		Version:       "20261121_notification_template_customized",
		Name:          "Track admin-customized email templates so localized defaults apply (WI-2034)",
		CheckSQLite:   sqliteColumnCheck("notification_templates", "is_customized"),
		CheckPostgres: pgColumnCheck("notification_templates", "is_customized"),
		SQLite: `
			ALTER TABLE notification_templates ADD COLUMN is_customized BOOLEAN NOT NULL DEFAULT FALSE;
			UPDATE notification_templates SET is_customized = TRUE WHERE updated_at > created_at;
		`,
		Postgres: `
			ALTER TABLE notification_templates ADD COLUMN IF NOT EXISTS is_customized BOOLEAN NOT NULL DEFAULT false;
			UPDATE notification_templates SET is_customized = true WHERE updated_at > created_at;
		`,
	},
	{
		Version:       "20261122_portal_customer_language",
		Name:          "Store portal customer language and timezone preferences (WI-2034)",
		CheckSQLite:   sqliteColumnCheck("portal_customers", "language"),
		CheckPostgres: pgColumnCheck("portal_customers", "language"),
		SQLite: `
			ALTER TABLE portal_customers ADD COLUMN language TEXT;
			ALTER TABLE portal_customers ADD COLUMN timezone TEXT;
		`,
		Postgres: `
			ALTER TABLE portal_customers ADD COLUMN IF NOT EXISTS language TEXT;
			ALTER TABLE portal_customers ADD COLUMN IF NOT EXISTS timezone TEXT;
		`,
	},
	{
		Version:       "20261123_notification_template_translations",
		Name:          "Store per-locale overrides for built-in email templates (WI-2034)",
		CheckSQLite:   sqliteTableCheck("notification_template_translations"),
		CheckPostgres: pgTableCheck("notification_template_translations"),
		SQLite: `
			CREATE TABLE notification_template_translations (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				template_id INTEGER NOT NULL,
				locale TEXT NOT NULL,
				subject TEXT,
				content TEXT,
				text_body TEXT,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(template_id, locale),
				FOREIGN KEY (template_id) REFERENCES notification_templates(id) ON DELETE CASCADE
			);
			CREATE INDEX idx_notification_template_translations_template ON notification_template_translations(template_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS notification_template_translations (
				id SERIAL PRIMARY KEY,
				template_id INTEGER NOT NULL,
				locale TEXT NOT NULL,
				subject TEXT,
				content TEXT,
				text_body TEXT,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(template_id, locale),
				FOREIGN KEY (template_id) REFERENCES notification_templates(id) ON DELETE CASCADE
			);
		`,
	},
	{
		Version:       "20261015_request_types_kind",
		Name:          "Add system intake kind to request types (WI-1644)",
		CheckSQLite:   sqliteColumnCheck("request_types", "kind"),
		CheckPostgres: pgColumnCheck("request_types", "kind"),
		SQLite:        `ALTER TABLE request_types ADD COLUMN kind TEXT NOT NULL DEFAULT ''`,
		Postgres:      `ALTER TABLE request_types ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT ''`,
	},
	{
		Version:       "20261016_email_outbox_reply_to",
		Name:          "Persist the monitored reply address on queued customer replies (WI-1644)",
		CheckSQLite:   sqliteColumnCheck("email_reply_outbox", "reply_to_email"),
		CheckPostgres: pgColumnCheck("email_reply_outbox", "reply_to_email"),
		SQLite: `
			ALTER TABLE email_reply_outbox ADD COLUMN reply_to_email TEXT NOT NULL DEFAULT '';
			ALTER TABLE email_reply_outbox ADD COLUMN reply_to_name TEXT NOT NULL DEFAULT '';
		`,
		Postgres: `
			ALTER TABLE email_reply_outbox ADD COLUMN IF NOT EXISTS reply_to_email TEXT NOT NULL DEFAULT '';
			ALTER TABLE email_reply_outbox ADD COLUMN IF NOT EXISTS reply_to_name TEXT NOT NULL DEFAULT '';
		`,
	},
	{
		Version:         "20261018_intake_split",
		Name:            "Split email intake routing out of mailbox channels (WI-1644)",
		CheckSQLite:     sqliteTableCheck("intakes"),
		CheckPostgres:   pgTableCheck("intakes"),
		CheckSQLiteFn:   checkIntakeSplitMigration,
		CheckPostgresFn: checkIntakeSplitMigration,
		SQLite:          "applyIntakeSplitMigration:v1",
		Postgres:        "applyIntakeSplitMigration:v1",
		ApplySQLite:     applyIntakeSplitMigration,
		ApplyPostgres:   applyIntakeSplitMigration,
	},
	{
		Version:         "20261026_intake_workspace_portal",
		Name:            "Route email intakes by workspace with an optional portal link (WI-1644)",
		CheckSQLiteFn:   checkIntakeWorkspacePortalMigration,
		CheckPostgresFn: checkIntakeWorkspacePortalMigration,
		SQLite:          "applyIntakeWorkspacePortalMigration:v1",
		Postgres:        "applyIntakeWorkspacePortalMigration:v1",
		ApplySQLite:     applyIntakeWorkspacePortalMigration,
		ApplyPostgres:   applyIntakeWorkspacePortalMigration,
	},
	{
		Version:       "20261027_intake_send_confirmation",
		Name:          "Send an optional submission receipt for an email intake (WI-1712)",
		CheckSQLite:   sqliteColumnCheck("intakes", "send_confirmation"),
		CheckPostgres: pgColumnCheck("intakes", "send_confirmation"),
		SQLite:        `ALTER TABLE intakes ADD COLUMN send_confirmation BOOLEAN NOT NULL DEFAULT false`,
		Postgres:      `ALTER TABLE intakes ADD COLUMN IF NOT EXISTS send_confirmation BOOLEAN NOT NULL DEFAULT false`,
	},
	{
		Version:       "20261019_email_tracking_completed_at",
		Name:          "Keep email dedup after an intake-created item is deleted (WI-1658)",
		CheckSQLite:   sqliteColumnCheck("email_message_tracking", "completed_at"),
		CheckPostgres: pgColumnCheck("email_message_tracking", "completed_at"),
		SQLite:        `ALTER TABLE email_message_tracking ADD COLUMN completed_at DATETIME`,
		Postgres:      `ALTER TABLE email_message_tracking ADD COLUMN IF NOT EXISTS completed_at TIMESTAMPTZ`,
	},
	{
		// WI-1658 added completed_at but left pre-existing tracking rows NULL.
		// When one of their tickets was deleted the FK nulled item_id while the
		// marker stayed NULL, so preclaimTracking reclaimed the row and recreated
		// the ticket. Stamp the tombstones the column should have had: any row
		// that still references an item/comment is definitely completed, and an
		// orphaned row older than an hour (well past the 5-minute stale-claim
		// window) that was never rate-limited is a deleted-ticket tombstone
		// rather than a live claim. Rate-limited rows stay untouched so operators
		// can requeue them, and recent orphans stay untouched so a genuine retry
		// can finish.
		Version:         "20261020_email_tracking_completed_backfill",
		Name:            "Backfill completed_at for email tracking rows that predate the tombstone (WI-1658)",
		CheckSQLiteFn:   checkEmailTrackingCompletedBackfill,
		CheckPostgresFn: checkEmailTrackingCompletedBackfill,
		SQLite: `UPDATE email_message_tracking
		SET completed_at = processed_at
		WHERE completed_at IS NULL
		  AND rate_limited_at IS NULL
		  AND (item_id IS NOT NULL
		       OR comment_id IS NOT NULL
		       OR processed_at < datetime('now', '-1 hour'))`,
		Postgres: `UPDATE email_message_tracking
		SET completed_at = processed_at
		WHERE completed_at IS NULL
		  AND rate_limited_at IS NULL
		  AND (item_id IS NOT NULL
		       OR comment_id IS NOT NULL
		       OR processed_at < NOW() - INTERVAL '1 hour')`,
	},
	{
		Version:       "20261021_collections_private",
		Name:          "Add opt-out privacy flag to collections",
		CheckSQLite:   sqliteColumnCheck("collections", "is_private"),
		CheckPostgres: pgColumnCheck("collections", "is_private"),
		SQLite:        `ALTER TABLE collections ADD COLUMN is_private BOOLEAN NOT NULL DEFAULT false`,
		Postgres:      `ALTER TABLE collections ADD COLUMN IF NOT EXISTS is_private BOOLEAN NOT NULL DEFAULT false`,
	},
	{
		Version: "20261022_request_types_workspace_pinned",
		Name:    "Cascade request-type workspaces with the workspace (WI-1695)",
		// A fresh schema already cascades; an upgraded database still nulls the
		// route when its workspace is deleted.
		CheckSQLite:   `SELECT COUNT(*) FROM pragma_foreign_key_list('request_types') WHERE "from"='workspace_id' AND on_delete='CASCADE'`,
		CheckPostgres: `SELECT COUNT(*) FROM pg_constraint WHERE conrelid='request_types'::regclass AND contype='f' AND confdeltype='c' AND pg_get_constraintdef(oid) LIKE '%workspace_id%'`,
		SQLite:        "applyRequestTypeWorkspacePinned:v2",
		Postgres:      "applyRequestTypeWorkspacePinned:v2",
		Superseded:    []string{"6e5f5a942b5d7465e3a07d67c7f3872bed659b2ac644106147693e7619072944"},
		ApplySQLite:   applyRequestTypeWorkspacePinned,
		ApplyPostgres: applyRequestTypeWorkspacePinned,
	},
	{
		Version:       "20261023_asset_reports_workspace_pinned",
		Name:          "Pin form-mode asset report workspaces and cascade them with the workspace (WI-1697)",
		CheckSQLite:   `SELECT COUNT(*) FROM pragma_foreign_key_list('asset_reports') WHERE "from"='workspace_id' AND on_delete='CASCADE'`,
		CheckPostgres: `SELECT COUNT(*) FROM pg_constraint WHERE conrelid='asset_reports'::regclass AND contype='f' AND confdeltype='c' AND pg_get_constraintdef(oid) LIKE '%workspace_id%'`,
		SQLite:        "applyAssetReportsWorkspacePinned:v1",
		Postgres:      "applyAssetReportsWorkspacePinned:v1",
		ApplySQLite:   applyAssetReportsWorkspacePinned,
		ApplyPostgres: applyAssetReportsWorkspacePinned,
	},
	{
		Version:       "20261024_attachments_internal_visibility",
		Name:          "Hide internal attachments from portal customers (WI-1700)",
		CheckSQLite:   sqliteColumnCheck("attachments", "is_internal"),
		CheckPostgres: pgColumnCheck("attachments", "is_internal"),
		SQLite:        `ALTER TABLE attachments ADD COLUMN is_internal BOOLEAN NOT NULL DEFAULT false;`,
		Postgres:      `ALTER TABLE attachments ADD COLUMN IF NOT EXISTS is_internal BOOLEAN NOT NULL DEFAULT false;`,
	},
	{
		Version:       "20261025_jira_import_job_leases",
		Name:          "Lease Jira import jobs so restarts recover interrupted runs (WI-1703)",
		CheckSQLite:   sqliteColumnCheck("jira_import_jobs", "lease_expires_at"),
		CheckPostgres: pgColumnCheck("jira_import_jobs", "lease_expires_at"),
		SQLite:        `ALTER TABLE jira_import_jobs ADD COLUMN lease_expires_at BIGINT;`,
		Postgres:      `ALTER TABLE jira_import_jobs ADD COLUMN IF NOT EXISTS lease_expires_at BIGINT;`,
	},
	{
		Version:       "20261028_jira_import_job_lease_token",
		Name:          "Fence Jira import workers with an ownership token (WI-1718)",
		CheckSQLite:   sqliteColumnCheck("jira_import_jobs", "lease_token"),
		CheckPostgres: pgColumnCheck("jira_import_jobs", "lease_token"),
		SQLite:        `ALTER TABLE jira_import_jobs ADD COLUMN lease_token TEXT;`,
		Postgres:      `ALTER TABLE jira_import_jobs ADD COLUMN IF NOT EXISTS lease_token TEXT;`,
	},
	{
		Version:       "20261029_mention_email_outbox",
		Name:          "Queue dedicated @mention emails that carry the message body (WI-1726)",
		CheckSQLite:   sqliteTableCheck("mention_email_outbox"),
		CheckPostgres: pgTableCheck("mention_email_outbox"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS mention_email_outbox (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				mention_id INTEGER NOT NULL,
				notification_id INTEGER,
				user_id INTEGER NOT NULL,
				workspace_id INTEGER NOT NULL,
				item_id INTEGER NOT NULL,
				to_email TEXT NOT NULL,
				to_name TEXT NOT NULL DEFAULT '',
				actor_name TEXT NOT NULL DEFAULT '',
				item_key TEXT NOT NULL DEFAULT '',
				item_title TEXT NOT NULL DEFAULT '',
				source_type TEXT NOT NULL DEFAULT '',
				content TEXT NOT NULL DEFAULT '',
				action_url TEXT NOT NULL DEFAULT '',
				attempt_count INTEGER NOT NULL DEFAULT 0,
				next_attempt_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				lease_owner TEXT,
				last_error TEXT,
				delivered_at DATETIME,
				discarded_at DATETIME,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (mention_id) REFERENCES mentions(id) ON DELETE CASCADE,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_mention_email_outbox_pending
				ON mention_email_outbox(delivered_at, discarded_at, next_attempt_at);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_mention_email_outbox_mention
				ON mention_email_outbox(mention_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS mention_email_outbox (
				id SERIAL PRIMARY KEY,
				mention_id INTEGER NOT NULL,
				notification_id INTEGER,
				user_id INTEGER NOT NULL,
				workspace_id INTEGER NOT NULL,
				item_id INTEGER NOT NULL,
				to_email TEXT NOT NULL,
				to_name TEXT NOT NULL DEFAULT '',
				actor_name TEXT NOT NULL DEFAULT '',
				item_key TEXT NOT NULL DEFAULT '',
				item_title TEXT NOT NULL DEFAULT '',
				source_type TEXT NOT NULL DEFAULT '',
				content TEXT NOT NULL DEFAULT '',
				action_url TEXT NOT NULL DEFAULT '',
				attempt_count INTEGER NOT NULL DEFAULT 0,
				next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				lease_owner TEXT,
				last_error TEXT,
				delivered_at TIMESTAMPTZ,
				discarded_at TIMESTAMPTZ,
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (mention_id) REFERENCES mentions(id) ON DELETE CASCADE,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_mention_email_outbox_pending
				ON mention_email_outbox(delivered_at, discarded_at, next_attempt_at);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_mention_email_outbox_mention
				ON mention_email_outbox(mention_id);
		`,
	},
	{
		Version:       "20261030_customer_organisations_builtin_key",
		Name:          "Add stable builtin_key to customer organisations (no-customer placeholder)",
		CheckSQLite:   sqliteColumnCheck("customer_organisations", "builtin_key"),
		CheckPostgres: pgColumnCheck("customer_organisations", "builtin_key"),
		// Existing installs keep working without a customer: the placeholder row
		// absorbs projects and worklogs that would otherwise need a real one.
		// Fresh installs get the row from the default-data seed instead.
		SQLite: `
			ALTER TABLE customer_organisations ADD COLUMN builtin_key TEXT;
			CREATE UNIQUE INDEX IF NOT EXISTS uq_customer_organisations_builtin_key ON customer_organisations(builtin_key) WHERE builtin_key IS NOT NULL;
			INSERT INTO customer_organisations (builtin_key, name, description, active)
			SELECT 'no_customer', 'No customer', 'Placeholder for projects and worklogs without a customer', true
			WHERE NOT EXISTS (SELECT 1 FROM customer_organisations WHERE builtin_key = 'no_customer');
		`,
		Postgres: `
			ALTER TABLE customer_organisations ADD COLUMN IF NOT EXISTS builtin_key TEXT;
			CREATE UNIQUE INDEX IF NOT EXISTS uq_customer_organisations_builtin_key ON customer_organisations(builtin_key) WHERE builtin_key IS NOT NULL;
			INSERT INTO customer_organisations (builtin_key, name, description, active)
			SELECT 'no_customer', 'No customer', 'Placeholder for projects and worklogs without a customer', true
			WHERE NOT EXISTS (SELECT 1 FROM customer_organisations WHERE builtin_key = 'no_customer');
		`,
	},
	{
		Version:       "20261031_email_tracking_skipped_reason",
		Name:          "Record machine-generated inbound mail that was not turned into a ticket",
		CheckSQLite:   sqliteColumnCheck("email_message_tracking", "skipped_reason"),
		CheckPostgres: pgColumnCheck("email_message_tracking", "skipped_reason"),
		SQLite:        `ALTER TABLE email_message_tracking ADD COLUMN skipped_reason TEXT`,
		Postgres:      `ALTER TABLE email_message_tracking ADD COLUMN IF NOT EXISTS skipped_reason TEXT`,
	},
	{
		// Per-email lookups keyed on normalized addresses or item id scanned
		// whole tables at the target intake volume (WI-1767). Expression and
		// composite indexes keep intake, rate limiting, and reply threading on
		// an index search; the queries keep their LOWER(...) form so the
		// expression indexes apply.
		Version:       "20261101_email_lookup_indexes",
		Name:          "Index email intake and reply threading lookups (WI-1767)",
		CheckSQLite:   sqliteIndexCheck("idx_email_message_tracking_intake_sender_time"),
		CheckPostgres: pgIndexCheck("idx_email_message_tracking_intake_sender_time"),
		SQLite: `
			CREATE INDEX IF NOT EXISTS idx_portal_customers_email_lower ON portal_customers(LOWER(email));
			CREATE INDEX IF NOT EXISTS idx_email_message_tracking_intake_sender_time ON email_message_tracking(intake_id, LOWER(from_email), processed_at);
			CREATE INDEX IF NOT EXISTS idx_email_message_tracking_item_time ON email_message_tracking(item_id, processed_at);
		`,
		Postgres: `
			CREATE INDEX IF NOT EXISTS idx_portal_customers_email_lower ON portal_customers(LOWER(email));
			CREATE INDEX IF NOT EXISTS idx_email_message_tracking_intake_sender_time ON email_message_tracking(intake_id, LOWER(from_email), processed_at);
			CREATE INDEX IF NOT EXISTS idx_email_message_tracking_item_time ON email_message_tracking(item_id, processed_at);
		`,
	},
	{
		// The digest recipient scan groups by user and orders by the oldest
		// eligible notification. A partial index keeps suppressed and sent rows
		// out of the access path so it stays small as notifications accumulate
		// (WI-1768).
		Version:       "20261102_notification_digest_recipient_index",
		Name:          "Index the notification digest recipient scan (WI-1768)",
		CheckSQLite:   sqliteIndexCheck("idx_notifications_email_digest_pending"),
		CheckPostgres: pgIndexCheck("idx_notifications_email_digest_pending"),
		SQLite: `
			CREATE INDEX IF NOT EXISTS idx_notifications_email_digest_pending
				ON notifications(user_id, timestamp)
				WHERE sent_at IS NULL AND read = false AND email_delivery_state IN ('pending', 'failed');
		`,
		Postgres: `
			CREATE INDEX IF NOT EXISTS idx_notifications_email_digest_pending
				ON notifications(user_id, timestamp)
				WHERE sent_at IS NULL AND read = false AND email_delivery_state IN ('pending', 'failed');
		`,
	},
	{
		// Intake receipts move from an inline SMTP send to the durable reply
		// outbox (WI-1769). Receipts have no comment, so comment_id becomes
		// nullable and a kind discriminator plus a partial unique index keeps
		// one receipt per item. SQLite cannot drop NOT NULL in place.
		Version:       "20261103_email_confirmation_outbox",
		Name:          "Queue intake confirmation receipts in the durable reply outbox (WI-1769)",
		CheckSQLite:   sqliteColumnCheck("email_reply_outbox", "kind"),
		CheckPostgres: pgColumnCheck("email_reply_outbox", "kind"),
		Postgres: `
			ALTER TABLE email_reply_outbox ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'reply';
			ALTER TABLE email_reply_outbox ALTER COLUMN comment_id DROP NOT NULL;
			DROP INDEX IF EXISTS uq_email_reply_outbox_comment_recipient;
			CREATE UNIQUE INDEX IF NOT EXISTS uq_email_reply_outbox_comment_recipient
				ON email_reply_outbox(comment_id, to_email) WHERE comment_id IS NOT NULL;
			CREATE UNIQUE INDEX IF NOT EXISTS uq_email_reply_outbox_confirmation
				ON email_reply_outbox(item_id) WHERE kind = 'intake_confirmation';
		`,
		// The SQL field stays non-empty so the runner reaches ApplySQLite.
		SQLite:      "applySQLiteEmailReplyOutboxConfirmation:v1",
		ApplySQLite: applySQLiteEmailReplyOutboxConfirmation,
	},
	{
		// Priority-scoped targets are replaced by one goal per target, with
		// priority-specific durations expressed through the goal's QL query.
		// Collapse any multi-target goal to a single target (the fallback when
		// present, otherwise the lowest position) and drop the now-unused
		// columns.
		Version:       "20261104_sla_single_goal_target",
		Name:          "Collapse SLA goals to one target and drop priority/fallback columns",
		CheckSQLite:   "SELECT CASE WHEN (SELECT COUNT(*) FROM pragma_table_info('sla_goal_targets') WHERE name IN ('priority_id', 'is_fallback')) = 0 THEN 1 ELSE 0 END",
		CheckPostgres: "SELECT CASE WHEN (SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='sla_goal_targets' AND column_name IN ('priority_id', 'is_fallback')) = 0 THEN 1 ELSE 0 END",
		SQLite: `
			DELETE FROM sla_goal_targets
			WHERE id IN (
				SELECT id FROM (
					SELECT id, ROW_NUMBER() OVER (PARTITION BY goal_id ORDER BY is_fallback DESC, position ASC, id ASC) AS rn
					FROM sla_goal_targets
				) ranked
				WHERE rn > 1
			);
			ALTER TABLE sla_goal_targets DROP COLUMN is_fallback;
			ALTER TABLE sla_goal_targets DROP COLUMN priority_id;
		`,
		Postgres: `
			DELETE FROM sla_goal_targets
			WHERE id IN (
				SELECT id FROM (
					SELECT id, ROW_NUMBER() OVER (PARTITION BY goal_id ORDER BY is_fallback DESC, position ASC, id ASC) AS rn
					FROM sla_goal_targets
				) ranked
				WHERE rn > 1
			);
			ALTER TABLE sla_goal_targets DROP COLUMN IF EXISTS is_fallback;
			ALTER TABLE sla_goal_targets DROP COLUMN IF EXISTS priority_id;
		`,
	},
	{
		Version:       "20261105_comment_reactions",
		Name:          "React to comments with a fixed set of emoji (core#298)",
		CheckSQLite:   sqliteTableCheck("comment_reactions"),
		CheckPostgres: pgTableCheck("comment_reactions"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS comment_reactions (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				comment_id INTEGER NOT NULL,
				user_id INTEGER NOT NULL,
				reaction TEXT NOT NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (comment_id) REFERENCES comments(id) ON DELETE CASCADE,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
				UNIQUE(comment_id, user_id, reaction)
			);
			CREATE INDEX IF NOT EXISTS idx_comment_reactions_user_id ON comment_reactions(user_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS comment_reactions (
				id SERIAL PRIMARY KEY,
				comment_id INTEGER NOT NULL,
				user_id INTEGER NOT NULL,
				reaction TEXT NOT NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (comment_id) REFERENCES comments(id) ON DELETE CASCADE,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
				UNIQUE(comment_id, user_id, reaction)
			);
			CREATE INDEX IF NOT EXISTS idx_comment_reactions_user_id ON comment_reactions(user_id);
		`,
	},
	{
		Version:       "20261106_collections_public_milestone_swimlanes",
		Name:          "Preconfigure milestone swimlanes on public collection boards",
		CheckSQLite:   sqliteColumnCheck("collections", "public_milestone_swimlanes"),
		CheckPostgres: pgColumnCheck("collections", "public_milestone_swimlanes"),
		SQLite:        "ALTER TABLE collections ADD COLUMN public_milestone_swimlanes BOOLEAN NOT NULL DEFAULT false",
		Postgres:      "ALTER TABLE collections ADD COLUMN IF NOT EXISTS public_milestone_swimlanes BOOLEAN NOT NULL DEFAULT false",
	},
	{
		Version:       "20261107_custom_widgets",
		Name:          "Store user-authored OpenUI dashboard widgets",
		CheckSQLite:   sqliteTableCheck("custom_widgets"),
		CheckPostgres: pgTableCheck("custom_widgets"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS custom_widgets (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				workspace_id INTEGER,
				owner_user_id INTEGER,
				name TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				program TEXT NOT NULL,
				lang_version TEXT NOT NULL DEFAULT '',
				library_version TEXT NOT NULL DEFAULT '',
				queries TEXT NOT NULL DEFAULT '{}',
				visibility TEXT NOT NULL DEFAULT 'private',
				created_by INTEGER NOT NULL,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
				FOREIGN KEY (owner_user_id) REFERENCES users(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_custom_widgets_owner ON custom_widgets(owner_user_id);
			CREATE INDEX IF NOT EXISTS idx_custom_widgets_workspace ON custom_widgets(workspace_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS custom_widgets (
				id SERIAL PRIMARY KEY,
				workspace_id INTEGER REFERENCES workspaces(id) ON DELETE CASCADE,
				owner_user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
				name TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				program TEXT NOT NULL,
				lang_version TEXT NOT NULL DEFAULT '',
				library_version TEXT NOT NULL DEFAULT '',
				queries TEXT NOT NULL DEFAULT '{}',
				visibility TEXT NOT NULL DEFAULT 'private',
				created_by INTEGER NOT NULL,
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_custom_widgets_owner ON custom_widgets(owner_user_id);
			CREATE INDEX IF NOT EXISTS idx_custom_widgets_workspace ON custom_widgets(workspace_id);
		`,
	},
	{
		Version:       "20261108_jira_connection_soft_delete",
		Name:          "Retain Jira import connections referenced by history when removed",
		CheckSQLite:   sqliteColumnCheck("jira_import_connections", "deleted_at"),
		CheckPostgres: pgColumnCheck("jira_import_connections", "deleted_at"),
		SQLite:        `ALTER TABLE jira_import_connections ADD COLUMN deleted_at DATETIME;`,
		Postgres:      `ALTER TABLE jira_import_connections ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;`,
	},
	{
		Version:       "20261109_jira_import_job_hidden_at",
		Name:          "Let operators clear a Jira import from the history without deleting data",
		CheckSQLite:   sqliteColumnCheck("jira_import_jobs", "hidden_at"),
		CheckPostgres: pgColumnCheck("jira_import_jobs", "hidden_at"),
		SQLite:        `ALTER TABLE jira_import_jobs ADD COLUMN hidden_at DATETIME;`,
		Postgres:      `ALTER TABLE jira_import_jobs ADD COLUMN IF NOT EXISTS hidden_at TIMESTAMPTZ;`,
	},
	{
		Version:       "20261109_milestone_comments",
		Name:          "Markdown comments on milestones",
		CheckSQLite:   sqliteTableCheck("milestone_comments"),
		CheckPostgres: pgTableCheck("milestone_comments"),
		SQLite: `
			CREATE TABLE milestone_comments (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				milestone_id INTEGER NOT NULL,
				author_id INTEGER NOT NULL,
				content TEXT NOT NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (milestone_id) REFERENCES milestones(id) ON DELETE CASCADE,
				FOREIGN KEY (author_id) REFERENCES users(id) ON DELETE CASCADE
			);
			CREATE INDEX idx_milestone_comments_milestone ON milestone_comments(milestone_id, created_at, id);
			CREATE INDEX idx_milestone_comments_author ON milestone_comments(author_id);
		`,
		Postgres: `
			CREATE TABLE milestone_comments (
				id SERIAL PRIMARY KEY,
				milestone_id INTEGER NOT NULL,
				author_id INTEGER NOT NULL,
				content TEXT NOT NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (milestone_id) REFERENCES milestones(id) ON DELETE CASCADE,
				FOREIGN KEY (author_id) REFERENCES users(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_milestone_comments_milestone ON milestone_comments(milestone_id, created_at, id);
			CREATE INDEX IF NOT EXISTS idx_milestone_comments_author ON milestone_comments(author_id);
		`,
	},
	{
		Version:       "20261109_milestone_activity",
		Name:          "Milestone history and item milestone-change index for the milestone Activity tab",
		CheckSQLite:   sqliteTableCheck("milestone_history"),
		CheckPostgres: pgTableCheck("milestone_history"),
		SQLite: `
			CREATE TABLE milestone_history (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				milestone_id INTEGER NOT NULL,
				user_id INTEGER,
				field_name TEXT NOT NULL,
				old_value TEXT,
				new_value TEXT,
				changed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (milestone_id) REFERENCES milestones(id) ON DELETE CASCADE,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT
			);
			CREATE INDEX idx_milestone_history_milestone ON milestone_history(milestone_id, changed_at, id);
			CREATE INDEX idx_milestone_history_user ON milestone_history(user_id);
			CREATE INDEX IF NOT EXISTS idx_item_history_milestones
				ON item_history(changed_at DESC, id DESC)
				WHERE field_name = 'milestones';
		`,
		Postgres: `
			CREATE TABLE milestone_history (
				id SERIAL PRIMARY KEY,
				milestone_id INTEGER NOT NULL,
				user_id INTEGER,
				field_name TEXT NOT NULL,
				old_value TEXT,
				new_value TEXT,
				changed_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				FOREIGN KEY (milestone_id) REFERENCES milestones(id) ON DELETE CASCADE,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT
			);
			CREATE INDEX IF NOT EXISTS idx_milestone_history_milestone ON milestone_history(milestone_id, changed_at, id);
			CREATE INDEX IF NOT EXISTS idx_milestone_history_user ON milestone_history(user_id);
			CREATE INDEX IF NOT EXISTS idx_item_history_milestones
				ON item_history(changed_at DESC, id DESC)
				WHERE field_name = 'milestones';
		`,
	},
	{
		Version:       "20261109_milestone_last_activity",
		Name:          "Store the time of each milestone's newest Activity entry",
		CheckSQLite:   sqliteColumnCheck("milestones", "last_activity_at"),
		CheckPostgres: pgColumnCheck("milestones", "last_activity_at"),
		SQLite:        `ALTER TABLE milestones ADD COLUMN last_activity_at DATETIME;`,
		Postgres:      `ALTER TABLE milestones ADD COLUMN IF NOT EXISTS last_activity_at TIMESTAMPTZ;`,
	},
	{
		Version:       "20261110_intake_import_existing_mail",
		Name:          "Let a new email intake start from new mail instead of importing the mailbox history (WI-1775)",
		CheckSQLite:   sqliteColumnCheck("intakes", "import_existing_mail"),
		CheckPostgres: pgColumnCheck("intakes", "import_existing_mail"),
		SQLite:        `ALTER TABLE intakes ADD COLUMN import_existing_mail BOOLEAN NOT NULL DEFAULT false`,
		Postgres:      `ALTER TABLE intakes ADD COLUMN IF NOT EXISTS import_existing_mail BOOLEAN NOT NULL DEFAULT false`,
	},
	{
		Version:       "20261111_queues_collection_scope",
		Name:          "Scope saved collection views by collection instead of workspace (WI-1870)",
		CheckSQLite:   sqliteIndexCheck("idx_queues_collection_scope"),
		CheckPostgres: pgIndexCheck("idx_queues_collection_scope"),
		// A collection scope is identified by collection_id alone; workspace_id
		// is NULL for a collection that spans multiple workspaces. SQLite cannot
		// drop NOT NULL in place, so ApplySQLite rebuilds the table. The SQLite
		// body must stay non-empty or the runner would stamp without applying.
		SQLite: "queues collection scope rebuild (applySQLiteQueuesCollectionScope)",
		Postgres: `
			ALTER TABLE queues ALTER COLUMN workspace_id DROP NOT NULL;
			CREATE INDEX IF NOT EXISTS idx_queues_collection_scope ON queues(collection_id, position);
		`,
		ApplySQLite: applySQLiteQueuesCollectionScope,
	},
	{
		Version:       "20261112_audit_logs_source",
		Name:          "Add audit_logs.source for system/SCIM/user attribution",
		CheckSQLite:   sqliteColumnCheck("audit_logs", "source"),
		CheckPostgres: pgColumnCheck("audit_logs", "source"),
		SQLite:        "ALTER TABLE audit_logs ADD COLUMN source TEXT NOT NULL DEFAULT ''",
		Postgres:      "ALTER TABLE audit_logs ADD COLUMN source TEXT NOT NULL DEFAULT ''",
	},
	{
		Version:       "20261113_item_due_reminders",
		Name:          "Record sent due-date reminders so dismissed reminders are not re-created",
		CheckSQLite:   sqliteTableCheck("item_due_reminders"),
		CheckPostgres: pgTableCheck("item_due_reminders"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS item_due_reminders (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				item_id INTEGER NOT NULL,
				user_id INTEGER NOT NULL,
				due_date TEXT NOT NULL,
				sent_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(item_id, user_id, due_date),
				FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE,
				FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
			);
			CREATE INDEX IF NOT EXISTS idx_item_due_reminders_item ON item_due_reminders(item_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS item_due_reminders (
				id SERIAL PRIMARY KEY,
				item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
				user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
				due_date TEXT NOT NULL,
				sent_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(item_id, user_id, due_date)
			);
			CREATE INDEX IF NOT EXISTS idx_item_due_reminders_item ON item_due_reminders(item_id);
		`,
	},
	{
		Version:       "20261114_user_due_date_reminder_prefs",
		Name:          "Add per-user due-date reminder preferences",
		CheckSQLite:   "SELECT CASE WHEN (SELECT COUNT(*) FROM pragma_table_info('user_preferences') WHERE name IN ('due_date_reminders_enabled','due_date_reminder_days')) = 2 THEN 1 ELSE 0 END",
		CheckPostgres: "SELECT CASE WHEN (SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='user_preferences' AND column_name IN ('due_date_reminders_enabled','due_date_reminder_days')) = 2 THEN 1 ELSE 0 END",
		SQLite: `
			ALTER TABLE user_preferences ADD COLUMN due_date_reminders_enabled BOOLEAN NOT NULL DEFAULT FALSE;
			ALTER TABLE user_preferences ADD COLUMN due_date_reminder_days INTEGER NOT NULL DEFAULT 3;
		`,
		Postgres: `
			ALTER TABLE user_preferences ADD COLUMN due_date_reminders_enabled BOOLEAN NOT NULL DEFAULT FALSE;
			ALTER TABLE user_preferences ADD COLUMN due_date_reminder_days INTEGER NOT NULL DEFAULT 3;
		`,
	},
	{
		Version: "20261115_remove_personal_labels",
		Name:    "Remove the unused personal labels feature",
		// Effect present when neither table exists, which is also true on fresh
		// installs (the tables are gone from the schema).
		CheckSQLite:   "SELECT CASE WHEN (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('personal_labels','personal_item_labels')) = 0 THEN 1 ELSE 0 END",
		CheckPostgres: "SELECT CASE WHEN (SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=current_schema() AND table_name IN ('personal_labels','personal_item_labels')) = 0 THEN 1 ELSE 0 END",
		SQLite: `
			DROP TABLE IF EXISTS personal_item_labels;
			DROP TABLE IF EXISTS personal_labels;
		`,
		Postgres: `
			DROP TABLE IF EXISTS personal_item_labels;
			DROP TABLE IF EXISTS personal_labels;
		`,
	},
	{
		Version: "20261116_item_search_prefix",
		Name:    "Index item title/description search with token-prefix FTS (WI-413)",
		// Ready only when the FTS table and all three sync triggers exist, so a
		// partially applied migration is retried rather than stamped.
		CheckSQLite: "SELECT CASE WHEN (SELECT COUNT(*) FROM sqlite_master WHERE name IN ('items_fts', 'items_fts_ai', 'items_fts_ad', 'items_fts_au')) = 4 THEN 1 ELSE 0 END",
		// Ready only for a valid index; an invalid one is a failed
		// CREATE INDEX CONCURRENTLY leftover and must be rebuilt.
		CheckPostgres: "SELECT CASE WHEN EXISTS (SELECT 1 FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relname = 'idx_items_search' AND n.nspname = current_schema() AND i.indisvalid) THEN 1 ELSE 0 END",
		SQLite:        "applyItemSearchFTS:v1",
		Postgres:      "applyItemSearchIndexPostgres:v1",
		ApplySQLite:   applyItemSearchFTS,
		ApplyPostgres: applyItemSearchIndexPostgres,
	},
	{
		Version: "20261117_time_project_customer_backfill",
		Name:    "Backfill NULL time-project customers to the no-customer placeholder",
		// Effect present when no project lacks a customer. Projects written before
		// the no-customer placeholder existed can still carry NULL; the worklog
		// customer is now derived from the project, so the invariant must hold.
		CheckSQLite:   "SELECT CASE WHEN (SELECT COUNT(*) FROM time_projects WHERE customer_id IS NULL) = 0 THEN 1 ELSE 0 END",
		CheckPostgres: "SELECT CASE WHEN (SELECT COUNT(*) FROM time_projects WHERE customer_id IS NULL) = 0 THEN 1 ELSE 0 END",
		SQLite: `
			UPDATE time_projects
			SET customer_id = (SELECT id FROM customer_organisations WHERE builtin_key = 'no_customer')
			WHERE customer_id IS NULL;
		`,
		Postgres: `
			UPDATE time_projects
			SET customer_id = (SELECT id FROM customer_organisations WHERE builtin_key = 'no_customer')
			WHERE customer_id IS NULL;
		`,
	},
	{
		Version: "20261118_drop_time_worklog_customer",
		Name:    "Drop the denormalised customer reference from time worklogs",
		// Effect present when the column is gone. Worklogs derive their customer
		// from the project (customer -> project -> worklog), so deleting an
		// organisation can no longer cascade into worklog data.
		CheckSQLite:   "SELECT CASE WHEN (SELECT COUNT(*) FROM pragma_table_info('time_worklogs') WHERE name='customer_id') = 0 THEN 1 ELSE 0 END",
		CheckPostgres: "SELECT CASE WHEN (SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='time_worklogs' AND column_name='customer_id') = 0 THEN 1 ELSE 0 END",
		// SQLite cannot drop a column used in a foreign key in place; the
		// ApplySQLite rebuild handles it. The SQL field is the checksum marker.
		SQLite:      "drop-time-worklog-customer:v1",
		ApplySQLite: dropTimeWorklogCustomerSQLite,
		Postgres: `
			ALTER TABLE time_worklogs DROP COLUMN IF EXISTS customer_id;
			DROP INDEX IF EXISTS idx_time_worklogs_customer_id;
		`,
	},
	{
		Version:       "20261119_workflow_transition_screen",
		Name:          "Attach a screen to a workflow transition",
		CheckSQLite:   sqliteColumnCheck("workflow_transitions", "screen_id"),
		CheckPostgres: pgColumnCheck("workflow_transitions", "screen_id"),
		// A transition has at most one screen, so the binding is a nullable FK on
		// the topology row. ON DELETE RESTRICT means an in-use screen cannot be
		// deleted and silently drop a gate; the admin unbinds instead.
		SQLite: `
			ALTER TABLE workflow_transitions ADD COLUMN screen_id INTEGER REFERENCES screens(id) ON DELETE RESTRICT;
			CREATE INDEX IF NOT EXISTS idx_workflow_transitions_screen_id ON workflow_transitions(screen_id);
		`,
		Postgres: `
			ALTER TABLE workflow_transitions ADD COLUMN IF NOT EXISTS screen_id INTEGER REFERENCES screens(id) ON DELETE RESTRICT;
			CREATE INDEX IF NOT EXISTS idx_workflow_transitions_screen_id ON workflow_transitions(screen_id);
		`,
	},
	{
		Version:         "20261120_customer_cfv_numeric_keys",
		Name:            "Key portal customer/organisation custom field values by field id",
		CheckSQLiteFn:   checkCustomerCFVNumericKeys,
		CheckPostgresFn: checkCustomerCFVNumericKeys,
		SQLite:          "applyCustomerCFVNumericKeys:v1",
		Postgres:        "applyCustomerCFVNumericKeys:v1",
		ApplySQLite:     applyCustomerCFVNumericKeys,
		ApplyPostgres:   applyCustomerCFVNumericKeys,
	},
	{
		Version:       "20261120_integration_oauth_pkce_refresh",
		Name:          "Add PKCE and refresh-token support to the integration OAuth framework",
		CheckSQLite:   sqliteColumnCheck("integration_oauth_state", "code_verifier"),
		CheckPostgres: pgColumnCheck("integration_oauth_state", "code_verifier"),
		// Public-client providers (Docmost) need a PKCE verifier on the state row
		// and refresh/expiry on the per-user token. Existing confidential-client
		// providers (Notion, Todoist) leave the new token columns NULL.
		SQLite: `
			ALTER TABLE integration_oauth_state ADD COLUMN code_verifier TEXT;
			ALTER TABLE user_integration_tokens ADD COLUMN encrypted_refresh_token TEXT;
			ALTER TABLE user_integration_tokens ADD COLUMN expires_at DATETIME;
			ALTER TABLE user_integration_tokens ADD COLUMN scopes TEXT;
			ALTER TABLE user_integration_tokens ADD COLUMN refresh_lock_until DATETIME;
			ALTER TABLE user_integration_tokens ADD COLUMN refresh_claim_owner TEXT;
			ALTER TABLE user_integration_tokens ADD COLUMN auth_method TEXT NOT NULL DEFAULT 'oauth';
			ALTER TABLE user_integration_tokens ADD COLUMN invalidated_at DATETIME;
		`,
		Postgres: `
			ALTER TABLE integration_oauth_state ADD COLUMN IF NOT EXISTS code_verifier TEXT;
			ALTER TABLE user_integration_tokens ADD COLUMN IF NOT EXISTS encrypted_refresh_token TEXT;
			ALTER TABLE user_integration_tokens ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;
			ALTER TABLE user_integration_tokens ADD COLUMN IF NOT EXISTS scopes TEXT;
			ALTER TABLE user_integration_tokens ADD COLUMN IF NOT EXISTS refresh_lock_until TIMESTAMPTZ;
			ALTER TABLE user_integration_tokens ADD COLUMN IF NOT EXISTS refresh_claim_owner TEXT;
			ALTER TABLE user_integration_tokens ADD COLUMN IF NOT EXISTS auth_method TEXT NOT NULL DEFAULT 'oauth';
			ALTER TABLE user_integration_tokens ADD COLUMN IF NOT EXISTS invalidated_at TIMESTAMPTZ;
		`,
	},
	{
		Version:       "20261121_item_due_reminders_delivered",
		Name:          "Track whether a due-date reminder was delivered so skipped candidates can be retried",
		CheckSQLite:   sqliteColumnCheck("item_due_reminders", "delivered"),
		CheckPostgres: pgColumnCheck("item_due_reminders", "delivered"),
		// Existing rows predate the distinction and are treated as delivered so
		// the sweep keeps its previous behavior. New skipped rows carry
		// delivered=false and are retried after the retry backoff.
		SQLite: `
			ALTER TABLE item_due_reminders ADD COLUMN delivered BOOLEAN NOT NULL DEFAULT TRUE;
		`,
		Postgres: `
			ALTER TABLE item_due_reminders ADD COLUMN IF NOT EXISTS delivered BOOLEAN NOT NULL DEFAULT TRUE;
		`,
	},
	{
		Version:       "20261121_theme_branding",
		Name:          "Add full-logo and brand layout columns to themes",
		CheckSQLite:   sqliteColumnCheck("themes", "brand_layout"),
		CheckPostgres: pgColumnCheck("themes", "brand_layout"),
		SQLite: `
			ALTER TABLE themes ADD COLUMN logo_full_url TEXT;
			ALTER TABLE themes ADD COLUMN logo_full_url_dark TEXT;
			ALTER TABLE themes ADD COLUMN brand_layout TEXT NOT NULL DEFAULT 'mark_text';
		`,
		Postgres: `
			ALTER TABLE themes ADD COLUMN IF NOT EXISTS logo_full_url TEXT;
			ALTER TABLE themes ADD COLUMN IF NOT EXISTS logo_full_url_dark TEXT;
			ALTER TABLE themes ADD COLUMN IF NOT EXISTS brand_layout TEXT NOT NULL DEFAULT 'mark_text';
		`,
	},
	{
		Version:       "20261028_p3m_module",
		Name:          "Add P3M portfolio, programme, and project management module tables",
		CheckSQLite:   sqliteTableCheck("p3m_portfolios"),
		CheckPostgres: pgTableCheck("p3m_portfolios"),
		// The embedded DDL gained time_project_id and the workspace bridge in
		// 20261030_p3m_project_links; accept installs stamped with the
		// pre-change body and restamp them forward. Existing databases get
		// the new objects from that migration, not a re-run of this one.
		Superseded: []string{
			"3f51803f29600ebffa50cc9c8bae1456dbb2829c4139fc1f4966cafbe073e60b", // SQLite, pre time_project_id/workspace bridge
			"9bcbb72c492fe1e4bc1428f417121a035fe4f4ab2e5c1ed65054da7d41da11ba", // Postgres, pre time_project_id/workspace bridge
			// p3m.sql gained sms_stakeholder_id + index after this body shipped;
			// existing databases get the column from 20261124_sms_sot_links.
			"51960f8bb8e5e78e563debb4ab92a46a8dba951ba308b4c83bf7a822658f3656", // SQLite, pre sms_stakeholder_id
			// Intermediate bodies shipped in 1501ec45..05e28159; each change's
			// schema objects come from their own migrations.
			"4c9cbb40476e4321392ff7b19365fa26192e955c1a1957d6237e4994c105b0aa", // SQLite, as of 1501ec45
			"27b029c8151c8d3df6e401afc13758d9f73b418fd8ab2c8a3f8040268acafa59", // Postgres, as of 1501ec45
			"4c3f9fe153f3af6d0f046164b24fc70486aa627528e567e0abeed29074ee43f5", // Postgres, as of 0328dbf4
			// p3m.sql/p3m_postgres.sql gained p3m_investment_cases in 05e28159;
			// existing databases get the table from 20261107_p3m_investment_cases.
			"2d8f88c5d161b6514de578143da916b0e2eed04ead92c6308d00c52b168f0e0b", // SQLite, pre p3m_investment_cases
			"32809ae921038f2589c17c233988525d870d9fa3ea68e17624a0bbb70e97399e", // Postgres, pre p3m_investment_cases
			"367e1e277143099390b731befaf4094d6cf7d2c512d52889ab4739425ec9bf3f", // SQLite, as of 05e28159
			"e7578ef2a4baeb2c34c913d422890feb83c20eee05a4cc99ce6467d1bbd25887", // Postgres, as of 05e28159
			// Uncommitted dev build stamped the smoke DB with a body that never
			// shipped in any commit; accept and restamp forward.
			"3c3d399f609212271bebf417722e6cf86ad5b52c4574c4125ec6dbb70efca5b9", // SQLite, uncommitted dev state
			"1e1e99a4a2e3a18a1980f666f09c4da343e5693ba2f3c01ef3a7973193de4831", // Postgres, as of 31d0c5f1
			// Body as of 73c366754 (fork integration onto v0.9.4); OHP portfolio
			// report objects come from 20261124_p3m_portfolio_report.
			"702549474caa614f468d0be51a1b0f4c07e9eaaca7d1fdc4a3f2e04f3c5a55c9", // SQLite, as of 73c366754
			// Same body stamped by Windows builds (CRLF worktree embed of
			// schema/p3m.sql); local dev DBs carry this stamp, as does the
			// server DB if the previous deploy binary was built on Windows.
			"fcd8fad028a4d5cbead9ea1a3fb627aa0601d1d9b0819d90d9fe3e1b0c3d59cc", // SQLite, as of 73c366754, CRLF worktree build
		},
		// Reuses the embedded fresh-install DDL (idempotent CREATE ... IF NOT
		// EXISTS) plus the p3m.view permission seed for pre-existing databases.
		SQLite: p3mSchema + `
			INSERT OR IGNORE INTO permissions (permission_key, permission_name, description, scope) VALUES ('p3m.view', 'View P3M Module', 'Can view the Portfolio, Programme, and Project Management (P3M) module', 'global');`,
		Postgres: p3mSchemaPostgres + `
			INSERT INTO permissions (permission_key, permission_name, description, scope, is_system) VALUES ('p3m.view', 'View P3M Module', 'Can view the Portfolio, Programme, and Project Management (P3M) module', 'global', false) ON CONFLICT (permission_key) DO NOTHING;`,
	},
	{
		Version:       "20261029_srm_module",
		Name:          "Add SRM supplier relationship management module tables",
		CheckSQLite:   sqliteTableCheck("srm_suppliers"),
		CheckPostgres: pgTableCheck("srm_suppliers"),
		// Reuses the embedded fresh-install DDL (idempotent CREATE ... IF NOT
		// EXISTS) plus the srm.view permission seed for pre-existing databases.
		// The body embeds srmSchema/srmSchemaPostgres; the nzbn -> business_id
		// column rename edited those files after this migration shipped, so
		// already-stamped rows advance their checksum instead of mismatching.
		ReconcileChecksum: true,
		SQLite: srmSchema + `
			INSERT OR IGNORE INTO permissions (permission_key, permission_name, description, scope) VALUES ('srm.view', 'View SRM Module', 'Can view the Supplier Relationship Management (SRM) module', 'global');`,
		Postgres: srmSchemaPostgres + `
			INSERT INTO permissions (permission_key, permission_name, description, scope, is_system) VALUES ('srm.view', 'View SRM Module', 'Can view the Supplier Relationship Management (SRM) module', 'global', false) ON CONFLICT (permission_key) DO NOTHING;`,
	},
	{
		Version:       "20261030_p3m_project_links",
		Name:          "Link P3M projects to core time projects and workspaces for cross-module tracking",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM pragma_table_info('p3m_projects') WHERE name='time_project_id') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='workspace_p3m_projects')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_projects' AND column_name='time_project_id') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='workspace_p3m_projects')`,
		SQLite: `
			ALTER TABLE p3m_projects ADD COLUMN time_project_id INTEGER REFERENCES time_projects(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_p3m_projects_time_project_id ON p3m_projects(time_project_id);
			CREATE TABLE IF NOT EXISTS workspace_p3m_projects (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
				p3m_project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(workspace_id, p3m_project_id)
			);
			CREATE INDEX IF NOT EXISTS idx_workspace_p3m_projects_workspace_id ON workspace_p3m_projects(workspace_id);
			CREATE INDEX IF NOT EXISTS idx_workspace_p3m_projects_project_id ON workspace_p3m_projects(p3m_project_id);
		`,
		Postgres: `
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS time_project_id INTEGER REFERENCES time_projects(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_p3m_projects_time_project_id ON p3m_projects(time_project_id);
			CREATE TABLE IF NOT EXISTS workspace_p3m_projects (
				id SERIAL PRIMARY KEY,
				workspace_id INTEGER NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
				p3m_project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(workspace_id, p3m_project_id)
			);
			CREATE INDEX IF NOT EXISTS idx_workspace_p3m_projects_workspace_id ON workspace_p3m_projects(workspace_id);
			CREATE INDEX IF NOT EXISTS idx_workspace_p3m_projects_project_id ON workspace_p3m_projects(p3m_project_id);
		`,
	},
	{
		Version:       "20261031_sms_module",
		Name:          "Add SMS stakeholder management system module tables",
		CheckSQLite:   sqliteTableCheck("sms_stakeholders"),
		CheckPostgres: pgTableCheck("sms_stakeholders"),
		// The embedded DDL gained the engagement-plan channel CHECK in
		// 20261031_sms_plan_channel_check; accept installs stamped with the
		// pre-checksum-change body and restamp them forward.
		Superseded: []string{
			"268941e8b1c82041ac0f704ccc46d776aefec3950f35c04d6e1fbc3811bc7631", // SQLite, pre channel CHECK
			"e0e447d2779a9d5701276f460bf3e00f6367cf039eb4ed9202e7c161888ed14e", // Postgres, pre channel CHECK
			// Embedded DDL comments anonymized after shipping; accept installs
			// stamped with the pre-anonymization body and restamp forward.
			"571a4ed3b5937970603724d9f1869f604ddc7ac254332ac9fdb20b40289d3312", // SQLite, pre spec-reference anonymization
			"17955d4874c4145a28bbfa0971690e573635c3d7230cbc5cc4e532115816794d", // Postgres, pre spec-reference anonymization
			// A relationship_status comment was reworded after this body shipped;
			// the schema objects are unchanged, so restamp forward.
			"e0b891ba015fc73f41ef38f70a894704dbf650266ac82afb98ae549496b84fe4", // SQLite, pre relationship-status comment reword
			// Body as of 1501ec45..0328dbf4 (before feff9dce1's stakeholder
			// updates); schema objects unchanged, so restamp forward.
			"c42d1f22a859adadd118dc38dc40df7502e2429856c04d61bef4d08982229e6f", // SQLite, pre feff9dce1 stakeholder updates
			// Unrecorded intermediate states from fork commits; schema objects
			// come from their own migrations, so restamp forward.
			"3774519ec8de5cf81478573174f5536a583574be3fe1d469577bb50ebce68559", // Postgres, as of 2c39ad65
			"af7896c7b62533b6a1e0d688d63cddfaadffdcbffa65e7a166bb7c515cce6dea", // Postgres, as of ba687232
			"d3d401d28202ef51a6dbecd5c51958dc9beaa0fc2409c05d4efe3003418191d7", // Postgres, as of 076af60b
			"1c3796350ea4282ab8908f5cf3253702f8e361973b7592a7364970ab10d14f84", // SQLite, as of ba687232
			"1a41e2a2512fe25165c3e3df05a632c60d933c3e7e2ebab6a18a0429cefc4700", // SQLite, as of 60cd7fb5
		},
		// The embedded DDL gained node-taxonomy/campaign/RACI tables and a
		// widened channel enum after this body shipped (migrations
		// 20261126–20261128 add the objects to existing databases); advance
		// already-stamped checksums instead of mismatching.
		ReconcileChecksum: true,
		// Reuses the embedded fresh-install DDL (idempotent CREATE ... IF NOT
		// EXISTS) plus the sms.view permission seed for pre-existing databases.
		SQLite: smsSchema + `
			INSERT OR IGNORE INTO permissions (permission_key, permission_name, description, scope) VALUES ('sms.view', 'View SMS Module', 'Can view the Stakeholder Management System (SMS) module', 'global');`,
		Postgres: smsSchemaPostgres + `
			INSERT INTO permissions (permission_key, permission_name, description, scope, is_system) VALUES ('sms.view', 'View SMS Module', 'Can view the Stakeholder Management System (SMS) module', 'global', false) ON CONFLICT (permission_key) DO NOTHING;`,
	},
	{
		Version:       "20261031_sms_plan_channel_check",
		Name:          "Constrain engagement plan channels to the known enum (SMS)",
		CheckSQLite:   `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='sms_engagement_plans' AND sql LIKE '%DEFAULT ''email'' CHECK (channel IN (%'`,
		CheckPostgres: `SELECT COUNT(*) FROM pg_constraint c JOIN pg_class t ON t.oid = c.conrelid WHERE t.relname='sms_engagement_plans' AND c.contype='c' AND pg_get_constraintdef(c.oid) LIKE '%(channel IN%'`,
		// Legacy rows with a channel outside the enum (possible before backend
		// validation existed) are normalized to the 'email' default so the
		// constraint can be added without aborting startup.
		Postgres: `
			UPDATE sms_engagement_plans SET channel='email' WHERE channel NOT IN ('email','phone','meeting','in_person','slack','teams','other');
			ALTER TABLE sms_engagement_plans ADD CONSTRAINT chk_sms_plan_channel CHECK (channel IN ('email','phone','meeting','in_person','slack','teams','other'));
		`,
		// SQLite cannot add a CHECK to an existing column without a table
		// rebuild. The SQL field stays non-empty so the runner reaches
		// ApplySQLite instead of stamping the row.
		SQLite:      "applySQLiteSMSPlanChannelCheck:v1",
		ApplySQLite: applySQLiteSMSPlanChannelCheck,
	},
	{
		Version:       "20261120_plans_module",
		Name:          "Add Plans module tables (cross-workspace plan grouping)",
		CheckSQLite:   sqliteTableCheck("plans"),
		CheckPostgres: pgTableCheck("plans"),
		// Reuses the embedded fresh-install DDL (idempotent CREATE ... IF NOT
		// EXISTS) plus the plans.view permission seed for pre-existing
		// databases.
		SQLite: plansSchema + `
			INSERT OR IGNORE INTO permissions (permission_key, permission_name, description, scope) VALUES ('plans.view', 'View Plans Module', 'Can view the Plans module, which groups workspaces, P3M entities, and stakeholders into delivery plans', 'global');`,
		Postgres: plansSchemaPostgres + `
			INSERT INTO permissions (permission_key, permission_name, description, scope, is_system) VALUES ('plans.view', 'View Plans Module', 'Can view the Plans module, which groups workspaces, P3M entities, and stakeholders into delivery plans', 'global', false) ON CONFLICT (permission_key) DO NOTHING;`,
	},
	{
		Version:         "20261121_plans_planning",
		Name:            "Add plan planning tables (filter sources, item dependencies, scenarios, team capacity)",
		CheckSQLiteFn:   sqliteAllTablesCheck("plan_filters", "item_dependencies", "plan_scenarios", "plan_scenario_items", "team_capacities"),
		CheckPostgresFn: pgAllTablesCheck("plan_filters", "item_dependencies", "plan_scenarios", "plan_scenario_items", "team_capacities"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS plan_filters (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				plan_id INTEGER NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
				name TEXT NOT NULL,
				cql_query TEXT NOT NULL DEFAULT '',
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(plan_id, name)
			);
			CREATE INDEX IF NOT EXISTS idx_plan_filters_plan ON plan_filters(plan_id);

			CREATE TABLE IF NOT EXISTS item_dependencies (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				source_item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
				target_item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
				dep_type TEXT NOT NULL DEFAULT 'blocks' CHECK (dep_type IN ('blocks', 'related')),
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(source_item_id, target_item_id),
				CHECK (source_item_id <> target_item_id)
			);
			CREATE INDEX IF NOT EXISTS idx_item_dependencies_source ON item_dependencies(source_item_id);
			CREATE INDEX IF NOT EXISTS idx_item_dependencies_target ON item_dependencies(target_item_id);

			CREATE TABLE IF NOT EXISTS plan_scenarios (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				plan_id INTEGER NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
				name TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'active', 'archived')),
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(plan_id, name)
			);
			CREATE INDEX IF NOT EXISTS idx_plan_scenarios_plan ON plan_scenarios(plan_id);

			CREATE TABLE IF NOT EXISTS plan_scenario_items (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				scenario_id INTEGER NOT NULL REFERENCES plan_scenarios(id) ON DELETE CASCADE,
				item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
				start_date DATE,
				end_date DATE,
				due_date DATE,
				notes TEXT NOT NULL DEFAULT '',
				UNIQUE(scenario_id, item_id)
			);
			CREATE INDEX IF NOT EXISTS idx_plan_scenario_items_item ON plan_scenario_items(item_id);

			CREATE TABLE IF NOT EXISTS team_capacities (
				team_id INTEGER PRIMARY KEY REFERENCES teams(id) ON DELETE CASCADE,
				unit TEXT NOT NULL DEFAULT 'hours' CHECK (unit IN ('points', 'days', 'hours')),
				weekly_value REAL NOT NULL DEFAULT 0,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS plan_filters (
				id SERIAL PRIMARY KEY,
				plan_id INTEGER NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
				name TEXT NOT NULL,
				cql_query TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(plan_id, name)
			);
			CREATE INDEX IF NOT EXISTS idx_plan_filters_plan ON plan_filters(plan_id);

			CREATE TABLE IF NOT EXISTS item_dependencies (
				id SERIAL PRIMARY KEY,
				source_item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
				target_item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
				dep_type TEXT NOT NULL DEFAULT 'blocks' CHECK (dep_type IN ('blocks', 'related')),
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(source_item_id, target_item_id),
				CHECK (source_item_id <> target_item_id)
			);
			CREATE INDEX IF NOT EXISTS idx_item_dependencies_source ON item_dependencies(source_item_id);
			CREATE INDEX IF NOT EXISTS idx_item_dependencies_target ON item_dependencies(target_item_id);

			CREATE TABLE IF NOT EXISTS plan_scenarios (
				id SERIAL PRIMARY KEY,
				plan_id INTEGER NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
				name TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'active', 'archived')),
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(plan_id, name)
			);
			CREATE INDEX IF NOT EXISTS idx_plan_scenarios_plan ON plan_scenarios(plan_id);

			CREATE TABLE IF NOT EXISTS plan_scenario_items (
				id SERIAL PRIMARY KEY,
				scenario_id INTEGER NOT NULL REFERENCES plan_scenarios(id) ON DELETE CASCADE,
				item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
				start_date DATE,
				end_date DATE,
				due_date DATE,
				notes TEXT NOT NULL DEFAULT '',
				UNIQUE(scenario_id, item_id)
			);
			CREATE INDEX IF NOT EXISTS idx_plan_scenario_items_item ON plan_scenario_items(item_id);

			CREATE TABLE IF NOT EXISTS team_capacities (
				team_id INTEGER PRIMARY KEY REFERENCES teams(id) ON DELETE CASCADE,
				unit TEXT NOT NULL DEFAULT 'hours' CHECK (unit IN ('points', 'days', 'hours')),
				weekly_value REAL NOT NULL DEFAULT 0,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
		`,
	},
	{
		// The decision register reuses p3m_raid_items with item_type='decision'
		// and links entries to work items; ARB reviews track per-project
		// architecture sign-off. SQLite cannot alter a CHECK in place, so the
		// RAID table is rebuilt with the widened constraint plus the new
		// item_id column (P3M expansion).
		Version:         "20261122_p3m_decision_arb",
		Name:            "Add P3M decision register linkage and architecture review board tracking",
		CheckSQLiteFn:   checkP3MDecisionARBSQLite,
		CheckPostgresFn: checkP3MDecisionARBPostgres,
		SQLite: `
			CREATE TABLE p3m_raid_items_rebuild (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('portfolio', 'programme', 'project')),
				entity_id INTEGER NOT NULL,
				item_type TEXT NOT NULL CHECK (item_type IN ('risk', 'assumption', 'issue', 'dependency', 'decision')),
				title TEXT NOT NULL,
				description TEXT DEFAULT '',
				impact_score INTEGER NOT NULL DEFAULT 1 CHECK (impact_score BETWEEN 1 AND 5),
				probability_score INTEGER NOT NULL DEFAULT 1 CHECK (probability_score BETWEEN 1 AND 5),
				mitigation_plan TEXT DEFAULT '',
				owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
				status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'mitigating', 'closed', 'escalated')),
				item_id INTEGER REFERENCES items(id) ON DELETE SET NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			INSERT INTO p3m_raid_items_rebuild (id, entity_type, entity_id, item_type, title, description, impact_score, probability_score, mitigation_plan, owner_id, status, created_at, updated_at)
				SELECT id, entity_type, entity_id, item_type, title, description, impact_score, probability_score, mitigation_plan, owner_id, status, created_at, updated_at FROM p3m_raid_items;
			DROP TABLE p3m_raid_items;
			ALTER TABLE p3m_raid_items_rebuild RENAME TO p3m_raid_items;
			CREATE INDEX IF NOT EXISTS idx_p3m_raid_entity ON p3m_raid_items(entity_type, entity_id);
			CREATE INDEX IF NOT EXISTS idx_p3m_raid_item ON p3m_raid_items(item_id);

			CREATE TABLE IF NOT EXISTS p3m_architecture_reviews (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
				title TEXT NOT NULL,
				description TEXT DEFAULT '',
				status TEXT NOT NULL DEFAULT 'wip' CHECK (status IN ('wip', 'in_review', 'needs_work', 'approved')),
				reviewer_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				decided_at DATETIME,
				comments TEXT DEFAULT '',
				architecture_page_id INTEGER REFERENCES pages(id) ON DELETE SET NULL,
				decision_item_id INTEGER REFERENCES p3m_raid_items(id) ON DELETE SET NULL,
				created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_arch_reviews_project ON p3m_architecture_reviews(project_id);
		`,
		Postgres: `
			ALTER TABLE p3m_raid_items ADD COLUMN IF NOT EXISTS item_id INTEGER REFERENCES items(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_p3m_raid_item ON p3m_raid_items(item_id);

			DO $$
			DECLARE con record;
			BEGIN
				FOR con IN
					SELECT c.conname AS name
					FROM pg_constraint c
					JOIN pg_class t ON t.oid = c.conrelid
					WHERE t.relname = 'p3m_raid_items' AND c.contype = 'c'
					  AND pg_get_constraintdef(c.oid) LIKE '%item_type%'
				LOOP
					EXECUTE format('ALTER TABLE p3m_raid_items DROP CONSTRAINT %I', con.name);
				END LOOP;
			END $$;
			ALTER TABLE p3m_raid_items ADD CONSTRAINT p3m_raid_items_item_type_check CHECK (item_type IN ('risk', 'assumption', 'issue', 'dependency', 'decision'));

			CREATE TABLE IF NOT EXISTS p3m_architecture_reviews (
				id SERIAL PRIMARY KEY,
				project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
				title TEXT NOT NULL,
				description TEXT DEFAULT '',
				status TEXT NOT NULL DEFAULT 'wip' CHECK (status IN ('wip', 'in_review', 'needs_work', 'approved')),
				reviewer_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				decided_at TIMESTAMPTZ,
				comments TEXT DEFAULT '',
				architecture_page_id INTEGER REFERENCES pages(id) ON DELETE SET NULL,
				decision_item_id INTEGER REFERENCES p3m_raid_items(id) ON DELETE SET NULL,
				created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_arch_reviews_project ON p3m_architecture_reviews(project_id);
		`,
	},
	{
		Version:         "20261123_sms_register_v2",
		Name:            "SMS register v2 for SRM gap closure (register fields, relationship entities, permission split)",
		CheckSQLiteFn:   checkSMSRegisterV2SQLite,
		CheckPostgresFn: checkSMSRegisterV2Postgres,
		// The Postgres body lost a spec-reference comment after shipping; accept
		// installs stamped with the pre-anonymization body and restamp forward.
		Superseded: []string{
			"93bfd4b0ad49d34aa700a86d34085b361ff565bf57142d968b3a96dd27b2f952", // Postgres, pre spec-reference anonymization
		},
		// SQLite cannot add a CHECK to an existing column without a table
		// rebuild; the SQL field stays non-empty so the runner reaches
		// ApplySQLite instead of stamping the row.
		SQLite:      "applySQLiteSMSRegisterV2:v1",
		ApplySQLite: applySQLiteSMSRegisterV2,
		Postgres: `
			-- Map legacy relationship_status values onto the five-point scale.
			UPDATE sms_stakeholders SET relationship_status = CASE relationship_status
				WHEN 'positive' THEN 'supportive'
				WHEN 'tense' THEN 'concerned'
				ELSE relationship_status END;
			DO $$ BEGIN
				IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'sms_stakeholders_relationship_status_check') THEN
					ALTER TABLE sms_stakeholders DROP CONSTRAINT sms_stakeholders_relationship_status_check;
				END IF;
			END $$;
			ALTER TABLE sms_stakeholders ADD CONSTRAINT chk_sms_stakeholder_rel_status CHECK (relationship_status IN ('advocate','supportive','neutral','concerned','opposed'));
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS external_id TEXT UNIQUE;
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS stakeholder_type TEXT CHECK (stakeholder_type IS NULL OR stakeholder_type IN ('mana_whenua','elected_member','government_agency','regional_authority','regulatory_partner','infrastructure_partner','business','developer','business_association','strategic_supplier','utility_provider','community_organisation','industry_group','advocacy_group','educational_institution','major_landowner','project_stakeholder','other'));
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS category TEXT NOT NULL DEFAULT '';
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS tier TEXT NOT NULL DEFAULT 'tier_3' CHECK (tier IN ('tier_1','tier_2','tier_3','tier_4'));
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS business_unit TEXT NOT NULL DEFAULT '';
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS backup_owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS executive_sponsor_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS risk_rating TEXT CHECK (risk_rating IS NULL OR risk_rating IN ('low','medium','high','critical'));
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS trust_level TEXT CHECK (trust_level IS NULL OR trust_level IN ('very_high','high','moderate','low','critical'));
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS last_engagement_at TIMESTAMPTZ;
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS next_engagement_at TIMESTAMPTZ;
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS info_classification TEXT NOT NULL DEFAULT 'internal' CHECK (info_classification IN ('public','internal','confidential','restricted'));
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS consent_status TEXT NOT NULL DEFAULT 'not_required' CHECK (consent_status IN ('not_required','granted','declined','withdrawn','unknown'));
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS retention_category TEXT NOT NULL DEFAULT '';
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS last_reviewed_at TIMESTAMPTZ;
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS review_cadence TEXT NOT NULL DEFAULT 'quarterly' CHECK (review_cadence IN ('monthly','quarterly','semi_annual','annual'));
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS location_lat REAL;
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS location_lon REAL;
			ALTER TABLE sms_stakeholders ADD COLUMN IF NOT EXISTS location_text TEXT NOT NULL DEFAULT '';
			CREATE INDEX IF NOT EXISTS idx_sms_stakeholders_tier ON sms_stakeholders(tier);
			-- Engagement plan upgrade (Std §14).
			ALTER TABLE sms_engagement_plans ADD COLUMN IF NOT EXISTS objective TEXT NOT NULL DEFAULT '';
			ALTER TABLE sms_engagement_plans ADD COLUMN IF NOT EXISTS approach TEXT CHECK (approach IS NULL OR approach IN ('inform','consult','involve','collaborate','partner'));
			ALTER TABLE sms_engagement_plans ADD COLUMN IF NOT EXISTS key_messages TEXT NOT NULL DEFAULT '';
			ALTER TABLE sms_engagement_plans ADD COLUMN IF NOT EXISTS success_measures TEXT NOT NULL DEFAULT '';
			ALTER TABLE sms_engagement_plans ADD COLUMN IF NOT EXISTS entity_type TEXT;
			ALTER TABLE sms_engagement_plans ADD COLUMN IF NOT EXISTS entity_id INTEGER;
			CREATE TABLE IF NOT EXISTS sms_engagement_plan_stakeholders (
				id SERIAL PRIMARY KEY,
				plan_id INTEGER NOT NULL REFERENCES sms_engagement_plans(id) ON DELETE CASCADE,
				stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				UNIQUE (plan_id, stakeholder_id)
			);
			CREATE INDEX IF NOT EXISTS idx_sms_plan_stakeholders_stakeholder ON sms_engagement_plan_stakeholders(stakeholder_id);
			-- Migrate existing per-stakeholder plans into single-member plans.
			INSERT INTO sms_engagement_plan_stakeholders (plan_id, stakeholder_id)
			SELECT id, stakeholder_id FROM sms_engagement_plans ON CONFLICT DO NOTHING;
			-- Issue/risk category taxonomy (Std §15).
			ALTER TABLE sms_issues ADD COLUMN IF NOT EXISTS category TEXT NOT NULL DEFAULT 'other' CHECK (category IN ('relationship','reputation','delivery','communication','dependency','knowledge_loss','commitment','other'));
			ALTER TABLE sms_issues ADD COLUMN IF NOT EXISTS escalation_path TEXT NOT NULL DEFAULT '';
			CREATE TABLE IF NOT EXISTS sms_commitments (
				id SERIAL PRIMARY KEY,
				stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				direction TEXT NOT NULL DEFAULT 'from_them' CHECK (direction IN ('from_us','from_them','mutual')),
				title TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				due_date TIMESTAMPTZ,
				status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','in_progress','at_risk','completed','cancelled')),
				escalated BOOLEAN NOT NULL DEFAULT false,
				escalation_level INTEGER NOT NULL DEFAULT 0,
				source_communication_id INTEGER REFERENCES sms_communications(id) ON DELETE SET NULL,
				linked_issue_id INTEGER REFERENCES sms_issues(id) ON DELETE SET NULL,
				notes TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_sms_commitments_stakeholder ON sms_commitments(stakeholder_id);
			CREATE INDEX IF NOT EXISTS idx_sms_commitments_due ON sms_commitments(due_date);
			CREATE TABLE IF NOT EXISTS sms_grievances (
				id SERIAL PRIMARY KEY,
				stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				title TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				category TEXT NOT NULL DEFAULT '',
				severity TEXT NOT NULL DEFAULT 'medium' CHECK (severity IN ('low','medium','high','critical')),
				status TEXT NOT NULL DEFAULT 'received' CHECK (status IN ('received','acknowledged','investigating','responded','closed')),
				escalated BOOLEAN NOT NULL DEFAULT false,
				escalation_level INTEGER NOT NULL DEFAULT 0,
				acknowledged_at TIMESTAMPTZ,
				response_due_at TIMESTAMPTZ,
				response TEXT NOT NULL DEFAULT '',
				resolution TEXT NOT NULL DEFAULT '',
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_sms_grievances_stakeholder ON sms_grievances(stakeholder_id);
			CREATE TABLE IF NOT EXISTS sms_decisions (
				id SERIAL PRIMARY KEY,
				stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				title TEXT NOT NULL,
				decision TEXT NOT NULL DEFAULT '',
				context TEXT NOT NULL DEFAULT '',
				decided_at TIMESTAMPTZ,
				decided_by_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				entity_type TEXT,
				entity_id INTEGER,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_sms_decisions_stakeholder ON sms_decisions(stakeholder_id);
			CREATE TABLE IF NOT EXISTS sms_stakeholder_groups (
				id SERIAL PRIMARY KEY,
				name TEXT NOT NULL UNIQUE,
				description TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE IF NOT EXISTS sms_stakeholder_group_members (
				id SERIAL PRIMARY KEY,
				group_id INTEGER NOT NULL REFERENCES sms_stakeholder_groups(id) ON DELETE CASCADE,
				stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				UNIQUE (group_id, stakeholder_id)
			);
			CREATE INDEX IF NOT EXISTS idx_sms_group_members_stakeholder ON sms_stakeholder_group_members(stakeholder_id);
			CREATE TABLE IF NOT EXISTS sms_stakeholder_links (
				id SERIAL PRIMARY KEY,
				source_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				target_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				relation_type TEXT NOT NULL DEFAULT '',
				notes TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (source_id, target_id)
			);
			CREATE INDEX IF NOT EXISTS idx_sms_links_target ON sms_stakeholder_links(target_id);
			CREATE TABLE IF NOT EXISTS sms_ownership_transfers (
				id SERIAL PRIMARY KEY,
				stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				from_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				to_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				reason TEXT NOT NULL DEFAULT '',
				history_reviewed BOOLEAN NOT NULL DEFAULT false,
				risks_reviewed BOOLEAN NOT NULL DEFAULT false,
				commitments_reviewed BOOLEAN NOT NULL DEFAULT false,
				notes TEXT NOT NULL DEFAULT '',
				completed_at TIMESTAMPTZ,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_sms_transfers_stakeholder ON sms_ownership_transfers(stakeholder_id);
			CREATE TABLE IF NOT EXISTS sms_pilot_baselines (
				metric_key TEXT PRIMARY KEY,
				baseline_value REAL,
				target_value REAL,
				set_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			INSERT INTO permissions (permission_key, permission_name, description, scope, is_system) VALUES
				('sms.manage', 'Manage SMS Module', 'Can create and modify Stakeholder Management System records', 'global', false),
				('sms.sensitive.view', 'View Sensitive SMS Data', 'Can view restricted stakeholder fields and communications in the SMS module', 'global', false)
			ON CONFLICT (permission_key) DO NOTHING;
		`,
	},
	{
		Version:       "20261124_sms_sot_links",
		Name:          "Link P3M and SRM stakeholder rows to the SMS register (single source of truth)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM pragma_table_info('p3m_stakeholders') WHERE name='sms_stakeholder_id') * (SELECT COUNT(*) FROM pragma_table_info('srm_stakeholders') WHERE name='sms_stakeholder_id')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_stakeholders' AND column_name='sms_stakeholder_id') * (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='srm_stakeholders' AND column_name='sms_stakeholder_id')`,
		SQLite: `
			ALTER TABLE p3m_stakeholders ADD COLUMN sms_stakeholder_id INTEGER REFERENCES sms_stakeholders(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_p3m_stakeholders_sms ON p3m_stakeholders(sms_stakeholder_id);
			ALTER TABLE srm_stakeholders ADD COLUMN sms_stakeholder_id INTEGER REFERENCES sms_stakeholders(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_srm_stakeholders_sms ON srm_stakeholders(sms_stakeholder_id);
			-- Backfill: SRM rows match on exact email (case-insensitive).
			UPDATE srm_stakeholders SET sms_stakeholder_id = (SELECT MIN(id) FROM sms_stakeholders WHERE lower(email) = lower(srm_stakeholders.email)) WHERE email <> '' AND EXISTS (SELECT 1 FROM sms_stakeholders WHERE lower(email) = lower(srm_stakeholders.email));
			-- Backfill: P3M rows carry no email; link only unambiguous exact name matches.
			UPDATE p3m_stakeholders SET sms_stakeholder_id = (SELECT MIN(id) FROM sms_stakeholders WHERE lower(name) = lower(p3m_stakeholders.name)) WHERE (SELECT COUNT(*) FROM sms_stakeholders WHERE lower(name) = lower(p3m_stakeholders.name)) = 1;
		`,
		Postgres: `
			ALTER TABLE p3m_stakeholders ADD COLUMN IF NOT EXISTS sms_stakeholder_id INTEGER REFERENCES sms_stakeholders(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_p3m_stakeholders_sms ON p3m_stakeholders(sms_stakeholder_id);
			ALTER TABLE srm_stakeholders ADD COLUMN IF NOT EXISTS sms_stakeholder_id INTEGER REFERENCES sms_stakeholders(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_srm_stakeholders_sms ON srm_stakeholders(sms_stakeholder_id);
			UPDATE srm_stakeholders ss SET sms_stakeholder_id = (SELECT MIN(id) FROM sms_stakeholders WHERE lower(email) = lower(ss.email)) WHERE email <> '' AND EXISTS (SELECT 1 FROM sms_stakeholders WHERE lower(email) = lower(ss.email));
			UPDATE p3m_stakeholders ps SET sms_stakeholder_id = (SELECT MIN(id) FROM sms_stakeholders WHERE lower(name) = lower(ps.name)) WHERE (SELECT COUNT(*) FROM sms_stakeholders WHERE lower(name) = lower(ps.name)) = 1;
		`,
	},
	{
		Version:       "20261125_srm_business_id",
		Name:          "Rename srm_suppliers.nzbn to vendor-neutral business_id",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM pragma_table_info('srm_suppliers') WHERE name='business_id') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='srm_suppliers')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='srm_suppliers' AND column_name='business_id') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='srm_suppliers')`,
		// SQLite RENAME COLUMN keeps the legacy 9-digit CHECK constraint
		// (rewritten against business_id), so the column is rebuilt to drop
		// it; the rebuild toggles foreign_keys outside its transaction, hence
		// ApplySQLite with a stable implementation marker.
		SQLite:      "applySQLiteSRMBusinessID:v1",
		ApplySQLite: applySQLiteSRMBusinessID,
		Postgres: `
			ALTER TABLE srm_suppliers RENAME COLUMN nzbn TO business_id;
			ALTER TABLE srm_suppliers DROP CONSTRAINT IF EXISTS srm_suppliers_nzbn_check;
		`,
	},
	{
		Version:       "20261107_p3m_investment_cases",
		Name:          "Add P3M investment cases (prioritization pipeline and scores)",
		CheckSQLite:   sqliteTableCheck("p3m_investment_cases"),
		CheckPostgres: pgTableCheck("p3m_investment_cases"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_investment_cases (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				project_id INTEGER NOT NULL UNIQUE REFERENCES p3m_projects(id) ON DELETE CASCADE,
				status TEXT NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'under_review', 'approved', 'rejected', 'deferred')),
				benefit_score INTEGER NOT NULL DEFAULT 3 CHECK (benefit_score BETWEEN 1 AND 5),
				risk_score INTEGER NOT NULL DEFAULT 3 CHECK (risk_score BETWEEN 1 AND 5),
				roi_percent REAL,
				payback_months INTEGER,
				business_case TEXT NOT NULL DEFAULT '',
				page_id INTEGER REFERENCES pages(id) ON DELETE SET NULL,
				decided_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				decision_date DATE,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_investment_cases (
				id SERIAL PRIMARY KEY,
				project_id INTEGER NOT NULL UNIQUE REFERENCES p3m_projects(id) ON DELETE CASCADE,
				status TEXT NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'under_review', 'approved', 'rejected', 'deferred')),
				benefit_score INTEGER NOT NULL DEFAULT 3 CHECK (benefit_score BETWEEN 1 AND 5),
				risk_score INTEGER NOT NULL DEFAULT 3 CHECK (risk_score BETWEEN 1 AND 5),
				roi_percent REAL,
				payback_months INTEGER,
				business_case TEXT NOT NULL DEFAULT '',
				page_id INTEGER REFERENCES pages(id) ON DELETE SET NULL,
				decided_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				decision_date DATE,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
		`,
	},
	{
		Version: "20261109_p3m_configurable_lifecycle",
		Name:    "Replace hard-coded P3M stages with admin-configurable lifecycle, gate templates and proportional skips",
		// Superseded advances installs stamped by pre-normalization builds;
		// the body now uses TRUE/FALSE instead of numeric boolean literals.
		Superseded: []string{
			"8155abf018be35033234d6bd2fa45a79af10e753f718181f8c4d714d96d0392e", // sqlite
			"d800f34e3a94db457109759ef84b2b27e4722cd7bd30fc6078251e62f0d4fbd0", // postgres
		},
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_lifecycle_stages') * (SELECT COUNT(*) FROM pragma_table_info('p3m_projects') WHERE name='work_type')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_lifecycle_stages') * (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_projects' AND column_name='work_type')`,
		// SQLite cannot drop the legacy stage CHECK constraints without full
		// rebuilds of p3m_projects and p3m_stage_gate_reviews, so the body runs
		// as an Apply function that toggles foreign_keys outside its
		// transaction (same pattern as applySQLiteSRMBusinessID).
		SQLite:      "applySQLiteP3MConfigurableLifecycle:v1",
		ApplySQLite: applySQLiteP3MConfigurableLifecycle,
		Postgres: `
			-- Drop the legacy stage CHECKs before remapping values into them.
			ALTER TABLE p3m_projects DROP CONSTRAINT IF EXISTS p3m_projects_current_stage_check;
			ALTER TABLE p3m_stage_gate_reviews DROP CONSTRAINT IF EXISTS p3m_stage_gate_reviews_from_stage_check;
			ALTER TABLE p3m_stage_gate_reviews DROP CONSTRAINT IF EXISTS p3m_stage_gate_reviews_to_stage_check;
			-- Remap legacy stage values to the proportional lifecycle keys.
			UPDATE p3m_projects SET current_stage = CASE current_stage WHEN 'initiation' THEN 'front_door' WHEN 'planning' THEN 'proposal' WHEN 'execution' THEN 'implement_deliver' WHEN 'closure' THEN 'close' ELSE current_stage END;
			UPDATE p3m_stage_gate_reviews SET from_stage = CASE from_stage WHEN 'initiation' THEN 'front_door' WHEN 'planning' THEN 'proposal' WHEN 'execution' THEN 'implement_deliver' WHEN 'closure' THEN 'close' ELSE from_stage END;
			UPDATE p3m_stage_gate_reviews SET to_stage = CASE to_stage WHEN 'initiation' THEN 'front_door' WHEN 'planning' THEN 'proposal' WHEN 'execution' THEN 'implement_deliver' WHEN 'closure' THEN 'close' ELSE to_stage END;
			CREATE TABLE IF NOT EXISTS p3m_lifecycle_stages (
				id SERIAL PRIMARY KEY,
				stage_key TEXT NOT NULL UNIQUE,
				name TEXT NOT NULL,
				description TEXT DEFAULT '',
				sort_order INTEGER NOT NULL UNIQUE,
				is_entry INTEGER NOT NULL DEFAULT 0,
				is_exit INTEGER NOT NULL DEFAULT 0,
				gate_required INTEGER NOT NULL DEFAULT 1,
				skippable INTEGER NOT NULL DEFAULT 1,
				enabled INTEGER NOT NULL DEFAULT 1,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE IF NOT EXISTS p3m_stage_gate_templates (
				id SERIAL PRIMARY KEY,
				name TEXT NOT NULL,
				from_stage_key TEXT,
				to_stage_key TEXT NOT NULL REFERENCES p3m_lifecycle_stages(stage_key) ON DELETE RESTRICT,
				mandatory INTEGER NOT NULL DEFAULT 1,
				work_type TEXT,
				required_artifacts TEXT DEFAULT '[]',
				description TEXT DEFAULT '',
				enabled INTEGER NOT NULL DEFAULT 1,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_gate_templates_to ON p3m_stage_gate_templates(to_stage_key, enabled);
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS work_type TEXT;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS external_ref TEXT;
			CREATE UNIQUE INDEX IF NOT EXISTS uq_p3m_projects_external_ref ON p3m_projects(external_ref);
			ALTER TABLE p3m_projects ALTER COLUMN current_stage SET DEFAULT 'front_door';
			ALTER TABLE p3m_stage_gate_reviews ADD COLUMN IF NOT EXISTS template_id INTEGER REFERENCES p3m_stage_gate_templates(id) ON DELETE SET NULL;
			CREATE TABLE IF NOT EXISTS p3m_project_stage_skips (
				id SERIAL PRIMARY KEY,
				project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
				stage_key TEXT NOT NULL REFERENCES p3m_lifecycle_stages(stage_key) ON DELETE RESTRICT,
				reason TEXT NOT NULL,
				decided_by INTEGER NOT NULL,
				decided_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE(project_id, stage_key)
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_stage_skips_project ON p3m_project_stage_skips(project_id);
			INSERT INTO p3m_lifecycle_stages (stage_key, name, description, sort_order, is_entry, is_exit, gate_required, skippable, enabled) VALUES
				('front_door', 'Idea / Front Door', 'Intake and initial assessment of the idea or request.', 0, 1, 0, 0, 0, TRUE),
				('proposal', 'Proposal', 'Business proposal with indicative cost and strategic alignment.', 1, 0, 0, 1, 1, TRUE),
				('define_planning', 'Define / Planning', 'Detailed definition, planning and baseline approval.', 2, 0, 0, 1, 0, TRUE),
				('implement_deliver', 'Implement / Deliver & Monitor', 'Delivery execution with monitoring against the baseline.', 3, 0, 0, 1, 0, TRUE),
				('close', 'Close', 'Delivery acceptance and financial close-out.', 4, 0, 0, 1, 0, TRUE),
				('benefits_realisation', 'Benefits Realisation', 'Post-implementation review and benefit tracking to target.', 5, 0, 1, 1, 1, TRUE)
			ON CONFLICT (stage_key) DO NOTHING;
			INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Front Door assessment', 'front_door', 'proposal', 1, NULL, '[{"name":"Classification","required":true},{"name":"Initial assessment","required":true}]', 'Mandatory intake gate: classify the idea and record the initial assessment.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Front Door assessment' AND from_stage_key IS 'front_door' AND to_stage_key = 'proposal');
			INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Governance go/no-go', 'proposal', 'define_planning', 1, NULL, '[{"name":"Governance go/no-go decision","required":true},{"name":"Financial endorsement","required":true}]', 'Governance go/no-go with financial endorsement before detailed planning.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Governance go/no-go' AND from_stage_key IS 'proposal' AND to_stage_key = 'define_planning');
			INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Baseline & sponsor approval', 'define_planning', 'implement_deliver', 1, NULL, '[{"name":"Approved baseline","required":true},{"name":"Sponsor approval","required":true}]', 'Baseline (scope/schedule/cost) approved by the sponsor before delivery starts.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Baseline & sponsor approval' AND from_stage_key IS 'define_planning' AND to_stage_key = 'implement_deliver');
			INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Delivery acceptance & financial close-out', 'implement_deliver', 'close', 1, NULL, '[{"name":"Delivery acceptance","required":true},{"name":"Financial close-out","required":true}]', 'Delivered scope accepted and finances closed out before closure.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Delivery acceptance & financial close-out' AND from_stage_key IS 'implement_deliver' AND to_stage_key = 'close');
			INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Post-implementation review (PIR)', 'close', 'benefits_realisation', 1, NULL, '[{"name":"PIR report","required":true}]', 'Mandatory-but-skippable PIR gate into benefits realisation; projects may remain at Close when the skip is recorded.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Post-implementation review (PIR)' AND from_stage_key IS 'close' AND to_stage_key = 'benefits_realisation');
			INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Return for information', 'proposal', 'front_door', 0, NULL, '[]', 'Optional return-to-intake path when a proposal needs more information.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Return for information' AND from_stage_key IS 'proposal' AND to_stage_key IS 'front_door');
		`,
	},
	{
		Version:       "20261110_p3m_financial_fields",
		Name:          "Add P3M financial record fields and close-out records (FIN-002/006/010)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM pragma_table_info('p3m_projects') WHERE name='funding_source') * (SELECT COUNT(*) FROM pragma_table_info('p3m_budget_tranches') WHERE name='expenditure_class') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_financial_close_outs')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_projects' AND column_name='funding_source') * (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_budget_tranches' AND column_name='expenditure_class') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_financial_close_outs')`,
		SQLite: `
			ALTER TABLE p3m_projects ADD COLUMN funding_source TEXT;
			ALTER TABLE p3m_projects ADD COLUMN contingency REAL NOT NULL DEFAULT 0;
			-- SQLite's ALTER cannot attach a CHECK to the added column, so the
			-- one_off|ongoing domain is enforced in the handlers.
			ALTER TABLE p3m_budget_tranches ADD COLUMN expenditure_class TEXT;
			CREATE TABLE IF NOT EXISTS p3m_financial_close_outs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				project_id INTEGER NOT NULL UNIQUE REFERENCES p3m_projects(id) ON DELETE CASCADE,
				final_budget REAL NOT NULL DEFAULT 0,
				actual_to_date REAL NOT NULL DEFAULT 0,
				outstanding_commitments REAL NOT NULL DEFAULT 0,
				ongoing_obligations TEXT DEFAULT '',
				finance_reviewer_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'validated')),
				notes TEXT DEFAULT '',
				closed_at DATETIME,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
		`,
		Postgres: `
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS funding_source TEXT;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS contingency REAL NOT NULL DEFAULT 0;
			ALTER TABLE p3m_budget_tranches ADD COLUMN IF NOT EXISTS expenditure_class TEXT CHECK (expenditure_class IN ('one_off', 'ongoing'));
			CREATE TABLE IF NOT EXISTS p3m_financial_close_outs (
				id SERIAL PRIMARY KEY,
				project_id INTEGER NOT NULL UNIQUE REFERENCES p3m_projects(id) ON DELETE CASCADE,
				final_budget REAL NOT NULL DEFAULT 0,
				actual_to_date REAL NOT NULL DEFAULT 0,
				outstanding_commitments REAL NOT NULL DEFAULT 0,
				ongoing_obligations TEXT DEFAULT '',
				finance_reviewer_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'validated')),
				notes TEXT DEFAULT '',
				closed_at TIMESTAMPTZ,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
		`,
	},
	{
		Version:       "20261111_p3m_front_door",
		Name:          "Add P3M Front Door intake pack (FD-001..005, FD-008/010/011)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_intakes') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_front_door_screens')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_intakes') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_front_door_screens')`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_intakes (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				title TEXT NOT NULL,
				source TEXT NOT NULL DEFAULT 'standard',
				description TEXT NOT NULL DEFAULT '',
				problem_opportunity TEXT NOT NULL DEFAULT '',
				strategic_alignment TEXT NOT NULL DEFAULT '',
				intended_outcomes TEXT NOT NULL DEFAULT '',
				indicative_cost REAL,
				resource_requirements TEXT NOT NULL DEFAULT '',
				risk_notes TEXT NOT NULL DEFAULT '',
				change_impact_notes TEXT NOT NULL DEFAULT '',
				business_group TEXT NOT NULL DEFAULT '',
				work_type TEXT,
				complexity TEXT NOT NULL DEFAULT 'med' CHECK (complexity IN ('low', 'med', 'high')),
				status TEXT NOT NULL DEFAULT 'captured' CHECK (status IN ('captured', 'assessing', 'decided')),
				decision TEXT CHECK (decision IS NULL OR decision IN ('proceed', 'redirect', 'defer', 'decline', 'return_info')),
				decided_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				decision_date DATETIME,
				conditions TEXT NOT NULL DEFAULT '',
				rationale TEXT NOT NULL DEFAULT '',
				target_project_id INTEGER REFERENCES p3m_projects(id) ON DELETE SET NULL,
				lifecycle_position TEXT,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at DATETIME NOT NULL,
				updated_at DATETIME NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_intakes_status ON p3m_intakes(status);
			CREATE TABLE IF NOT EXISTS p3m_front_door_screens (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				complexity TEXT NOT NULL CHECK (complexity IN ('low', 'med', 'high')),
				field_key TEXT NOT NULL,
				required INTEGER NOT NULL DEFAULT 0,
				UNIQUE (complexity, field_key)
			);
			INSERT OR IGNORE INTO p3m_front_door_screens (complexity, field_key, required) VALUES
				('low', 'title', 1), ('low', 'source', 1), ('low', 'description', 1),
				('low', 'problem_opportunity', 1), ('low', 'strategic_alignment', 1),
				('low', 'intended_outcomes', 1), ('low', 'work_type', 1), ('low', 'business_group', 1),
				('med', 'title', 1), ('med', 'source', 1), ('med', 'description', 1),
				('med', 'problem_opportunity', 1), ('med', 'strategic_alignment', 1),
				('med', 'intended_outcomes', 1), ('med', 'work_type', 1), ('med', 'business_group', 1),
				('med', 'resource_requirements', 1), ('med', 'risk_notes', 1),
				('high', 'title', 1), ('high', 'source', 1), ('high', 'description', 1),
				('high', 'problem_opportunity', 1), ('high', 'strategic_alignment', 1),
				('high', 'intended_outcomes', 1), ('high', 'work_type', 1), ('high', 'business_group', 1),
				('high', 'resource_requirements', 1), ('high', 'risk_notes', 1),
				('high', 'change_impact_notes', 1), ('high', 'indicative_cost', 1);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_intakes (
				id SERIAL PRIMARY KEY,
				title TEXT NOT NULL,
				source TEXT NOT NULL DEFAULT 'standard',
				description TEXT NOT NULL DEFAULT '',
				problem_opportunity TEXT NOT NULL DEFAULT '',
				strategic_alignment TEXT NOT NULL DEFAULT '',
				intended_outcomes TEXT NOT NULL DEFAULT '',
				indicative_cost REAL,
				resource_requirements TEXT NOT NULL DEFAULT '',
				risk_notes TEXT NOT NULL DEFAULT '',
				change_impact_notes TEXT NOT NULL DEFAULT '',
				business_group TEXT NOT NULL DEFAULT '',
				work_type TEXT,
				complexity TEXT NOT NULL DEFAULT 'med' CHECK (complexity IN ('low', 'med', 'high')),
				status TEXT NOT NULL DEFAULT 'captured' CHECK (status IN ('captured', 'assessing', 'decided')),
				decision TEXT CHECK (decision IS NULL OR decision IN ('proceed', 'redirect', 'defer', 'decline', 'return_info')),
				decided_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				decision_date TIMESTAMPTZ,
				conditions TEXT NOT NULL DEFAULT '',
				rationale TEXT NOT NULL DEFAULT '',
				target_project_id INTEGER REFERENCES p3m_projects(id) ON DELETE SET NULL,
				lifecycle_position TEXT,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_intakes_status ON p3m_intakes(status);
			CREATE TABLE IF NOT EXISTS p3m_front_door_screens (
				id SERIAL PRIMARY KEY,
				complexity TEXT NOT NULL CHECK (complexity IN ('low', 'med', 'high')),
				field_key TEXT NOT NULL,
				required BOOLEAN NOT NULL DEFAULT false,
				UNIQUE (complexity, field_key)
			);
			INSERT INTO p3m_front_door_screens (complexity, field_key, required) VALUES
				('low', 'title', true), ('low', 'source', true), ('low', 'description', true),
				('low', 'problem_opportunity', true), ('low', 'strategic_alignment', true),
				('low', 'intended_outcomes', true), ('low', 'work_type', true), ('low', 'business_group', true),
				('med', 'title', true), ('med', 'source', true), ('med', 'description', true),
				('med', 'problem_opportunity', true), ('med', 'strategic_alignment', true),
				('med', 'intended_outcomes', true), ('med', 'work_type', true), ('med', 'business_group', true),
				('med', 'resource_requirements', true), ('med', 'risk_notes', true),
				('high', 'title', true), ('high', 'source', true), ('high', 'description', true),
				('high', 'problem_opportunity', true), ('high', 'strategic_alignment', true),
				('high', 'intended_outcomes', true), ('high', 'work_type', true), ('high', 'business_group', true),
				('high', 'resource_requirements', true), ('high', 'risk_notes', true),
			('high', 'change_impact_notes', true), ('high', 'indicative_cost', true)
		ON CONFLICT (complexity, field_key) DO NOTHING;
	`,
	},
	{
		Version:       "20261112_p3m_finance_sync",
		Name:          "Add P3M financial system sync tables (FIN-007)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_finance_sync_configs') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_finance_actuals') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_finance_sync_runs') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_finance_sync_rejections')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_finance_sync_configs') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_finance_actuals') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_finance_sync_runs') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_finance_sync_rejections')`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_finance_sync_configs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name TEXT NOT NULL,
				enabled INTEGER NOT NULL DEFAULT 1,
				source_type TEXT NOT NULL CHECK (source_type IN ('file_path', 's3')),
				source_ref TEXT NOT NULL,
				schedule_minutes INTEGER NOT NULL DEFAULT 60,
				period_format TEXT NOT NULL DEFAULT 'yyyy-mm',
				default_currency TEXT NOT NULL DEFAULT 'NZD',
				match_mode TEXT NOT NULL DEFAULT 'ref_then_title' CHECK (match_mode IN ('ref_only', 'ref_then_title')),
				last_run_at DATETIME,
				last_run_status TEXT,
				last_file_hash TEXT,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_sync_configs_enabled ON p3m_finance_sync_configs(enabled);
			CREATE TABLE IF NOT EXISTS p3m_finance_sync_runs (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				config_id INTEGER NOT NULL REFERENCES p3m_finance_sync_configs(id) ON DELETE CASCADE,
				trigger TEXT NOT NULL CHECK (trigger IN ('schedule', 'manual', 'upload')),
				started_at DATETIME NOT NULL,
				completed_at DATETIME,
				status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'success', 'partial', 'failed')),
				file_hash TEXT,
				rows_total INTEGER NOT NULL DEFAULT 0,
				rows_matched INTEGER NOT NULL DEFAULT 0,
				rows_unmatched INTEGER NOT NULL DEFAULT 0,
				rows_failed INTEGER NOT NULL DEFAULT 0,
				error_summary TEXT
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_runs_config ON p3m_finance_sync_runs(config_id, started_at DESC);
			CREATE TABLE IF NOT EXISTS p3m_finance_actuals (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				config_id INTEGER NOT NULL REFERENCES p3m_finance_sync_configs(id) ON DELETE CASCADE,
				run_id INTEGER REFERENCES p3m_finance_sync_runs(id) ON DELETE SET NULL,
				project_id INTEGER REFERENCES p3m_projects(id) ON DELETE SET NULL,
				external_ref TEXT NOT NULL,
				cost_center TEXT,
				work_order TEXT,
				period TEXT NOT NULL,
				line_type TEXT NOT NULL CHECK (line_type IN ('actual', 'commitment', 'forecast')),
				amount REAL NOT NULL,
				currency TEXT NOT NULL DEFAULT 'NZD',
				description TEXT,
				match_status TEXT NOT NULL DEFAULT 'unmatched' CHECK (match_status IN ('matched', 'unmatched', 'rejected')),
				raw_row TEXT,
				imported_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_actuals_proj_period ON p3m_finance_actuals(project_id, period, line_type);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_actuals_ref ON p3m_finance_actuals(external_ref, period);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_actuals_unmatched ON p3m_finance_actuals(match_status) WHERE match_status = 'unmatched';
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_actuals_run ON p3m_finance_actuals(run_id);
			CREATE TABLE IF NOT EXISTS p3m_finance_sync_rejections (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				external_ref TEXT NOT NULL,
				period TEXT NOT NULL,
				line_type TEXT NOT NULL CHECK (line_type IN ('actual', 'commitment', 'forecast')),
				reason TEXT NOT NULL,
				rejected_by INTEGER NOT NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_p3m_fin_rejections ON p3m_finance_sync_rejections(external_ref, period, line_type);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_finance_sync_configs (
				id SERIAL PRIMARY KEY,
				name TEXT NOT NULL,
				enabled BOOLEAN NOT NULL DEFAULT TRUE,
				source_type TEXT NOT NULL CHECK (source_type IN ('file_path', 's3')),
				source_ref TEXT NOT NULL,
				schedule_minutes INTEGER NOT NULL DEFAULT 60,
				period_format TEXT NOT NULL DEFAULT 'yyyy-mm',
				default_currency TEXT NOT NULL DEFAULT 'NZD',
				match_mode TEXT NOT NULL DEFAULT 'ref_then_title' CHECK (match_mode IN ('ref_only', 'ref_then_title')),
				last_run_at TIMESTAMPTZ,
				last_run_status TEXT,
				last_file_hash TEXT,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_sync_configs_enabled ON p3m_finance_sync_configs(enabled);
			CREATE TABLE IF NOT EXISTS p3m_finance_sync_runs (
				id SERIAL PRIMARY KEY,
				config_id INTEGER NOT NULL REFERENCES p3m_finance_sync_configs(id) ON DELETE CASCADE,
				trigger TEXT NOT NULL CHECK (trigger IN ('schedule', 'manual', 'upload')),
				started_at TIMESTAMPTZ NOT NULL,
				completed_at TIMESTAMPTZ,
				status TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'success', 'partial', 'failed')),
				file_hash TEXT,
				rows_total INTEGER NOT NULL DEFAULT 0,
				rows_matched INTEGER NOT NULL DEFAULT 0,
				rows_unmatched INTEGER NOT NULL DEFAULT 0,
				rows_failed INTEGER NOT NULL DEFAULT 0,
				error_summary TEXT
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_runs_config ON p3m_finance_sync_runs(config_id, started_at DESC);
			CREATE TABLE IF NOT EXISTS p3m_finance_actuals (
				id SERIAL PRIMARY KEY,
				config_id INTEGER NOT NULL REFERENCES p3m_finance_sync_configs(id) ON DELETE CASCADE,
				run_id INTEGER REFERENCES p3m_finance_sync_runs(id) ON DELETE SET NULL,
				project_id INTEGER REFERENCES p3m_projects(id) ON DELETE SET NULL,
				external_ref TEXT NOT NULL,
				cost_center TEXT,
				work_order TEXT,
				period TEXT NOT NULL,
				line_type TEXT NOT NULL CHECK (line_type IN ('actual', 'commitment', 'forecast')),
				amount REAL NOT NULL,
				currency TEXT NOT NULL DEFAULT 'NZD',
				description TEXT,
				match_status TEXT NOT NULL DEFAULT 'unmatched' CHECK (match_status IN ('matched', 'unmatched', 'rejected')),
				raw_row TEXT,
				imported_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_actuals_proj_period ON p3m_finance_actuals(project_id, period, line_type);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_actuals_ref ON p3m_finance_actuals(external_ref, period);
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_actuals_unmatched ON p3m_finance_actuals(match_status) WHERE match_status = 'unmatched';
			CREATE INDEX IF NOT EXISTS idx_p3m_fin_actuals_run ON p3m_finance_actuals(run_id);
			CREATE TABLE IF NOT EXISTS p3m_finance_sync_rejections (
				id SERIAL PRIMARY KEY,
				external_ref TEXT NOT NULL,
				period TEXT NOT NULL,
				line_type TEXT NOT NULL CHECK (line_type IN ('actual', 'commitment', 'forecast')),
				reason TEXT NOT NULL,
				rejected_by INTEGER NOT NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_p3m_fin_rejections ON p3m_finance_sync_rejections(external_ref, period, line_type);
		`,
	},
	{
		Version:       "20261113_p3m_change_calendar",
		Name:          "Add P3M change calendar entries (CHG-008/009)",
		CheckSQLite:   `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_change_calendar_entries'`,
		CheckPostgres: `SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_change_calendar_entries'`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_change_calendar_entries (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				entity_type TEXT CHECK (entity_type IN ('portfolio', 'programme', 'project')),
				entity_id INTEGER,
				activity TEXT NOT NULL,
				business_unit TEXT,
				start_week TEXT NOT NULL,
				end_week TEXT NOT NULL,
				impact_level INTEGER NOT NULL DEFAULT 3 CHECK (impact_level BETWEEN 1 AND 5),
				source TEXT NOT NULL DEFAULT 'local' CHECK (source IN ('corporate_project', 'corporate_activity', 'bau', 'local')),
				notes TEXT,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_change_cal_weeks ON p3m_change_calendar_entries(start_week, end_week);
			CREATE INDEX IF NOT EXISTS idx_p3m_change_cal_bu ON p3m_change_calendar_entries(business_unit);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_change_calendar_entries (
				id SERIAL PRIMARY KEY,
				entity_type TEXT CHECK (entity_type IN ('portfolio', 'programme', 'project')),
				entity_id INTEGER,
				activity TEXT NOT NULL,
				business_unit TEXT,
				start_week TEXT NOT NULL,
				end_week TEXT NOT NULL,
				impact_level INTEGER NOT NULL DEFAULT 3 CHECK (impact_level BETWEEN 1 AND 5),
				source TEXT NOT NULL DEFAULT 'local' CHECK (source IN ('corporate_project', 'corporate_activity', 'bau', 'local')),
				notes TEXT,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_change_cal_weeks ON p3m_change_calendar_entries(start_week, end_week);
			CREATE INDEX IF NOT EXISTS idx_p3m_change_cal_bu ON p3m_change_calendar_entries(business_unit);
		`,
	},
	{
		Version:       "20261114_p3m_change_readiness",
		Name:          "Add P3M change impact and readiness assessments (CHG-002/003/004/006)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_change_assessments') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_readiness_assessments')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_change_assessments') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_readiness_assessments')`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_change_assessments (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('project', 'programme')),
				entity_id INTEGER NOT NULL,
				impacted_groups TEXT,
				impact_by_characteristic TEXT,
				overall_rating INTEGER NOT NULL DEFAULT 3 CHECK (overall_rating BETWEEN 1 AND 5),
				support_level TEXT NOT NULL DEFAULT 'none' CHECK (support_level IN ('none', 'light', 'full')),
				approach TEXT,
				deliverables TEXT,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_p3m_change_assessments ON p3m_change_assessments(entity_type, entity_id);
			CREATE TABLE IF NOT EXISTS p3m_readiness_assessments (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('project', 'programme')),
				entity_id INTEGER NOT NULL,
				questions TEXT NOT NULL,
				answers TEXT,
				assessed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				outcome TEXT NOT NULL CHECK (outcome IN ('go', 'no_go', 'reassess')),
				reassessment_of INTEGER REFERENCES p3m_readiness_assessments(id) ON DELETE SET NULL,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_readiness_entity ON p3m_readiness_assessments(entity_type, entity_id, assessed_at DESC);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_change_assessments (
				id SERIAL PRIMARY KEY,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('project', 'programme')),
				entity_id INTEGER NOT NULL,
				impacted_groups TEXT,
				impact_by_characteristic TEXT,
				overall_rating INTEGER NOT NULL DEFAULT 3 CHECK (overall_rating BETWEEN 1 AND 5),
				support_level TEXT NOT NULL DEFAULT 'none' CHECK (support_level IN ('none', 'light', 'full')),
				approach TEXT,
				deliverables TEXT,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_p3m_change_assessments ON p3m_change_assessments(entity_type, entity_id);
			CREATE TABLE IF NOT EXISTS p3m_readiness_assessments (
				id SERIAL PRIMARY KEY,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('project', 'programme')),
				entity_id INTEGER NOT NULL,
				questions TEXT NOT NULL,
				answers TEXT,
				assessed_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				outcome TEXT NOT NULL CHECK (outcome IN ('go', 'no_go', 'reassess')),
				reassessment_of INTEGER REFERENCES p3m_readiness_assessments(id) ON DELETE SET NULL,
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_readiness_entity ON p3m_readiness_assessments(entity_type, entity_id, assessed_at DESC);
		`,
	},
	{
		Version:       "20261115_p3m_benefits_profile",
		Name:          "Add P3M benefit profile fields and measurement schedules (BEN-003/007/008/009)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM pragma_table_info('p3m_benefits') WHERE name='measurement_method') * (SELECT COUNT(*) FROM pragma_table_info('p3m_benefits') WHERE name='status') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_benefit_measurements')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_benefits' AND column_name='measurement_method') * (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_benefits' AND column_name='status') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_benefit_measurements')`,
		SQLite: `
			-- SQLite's ALTER cannot attach a CHECK to the added columns, so the
			-- frequency/status/validation domains are enforced in the handlers.
			ALTER TABLE p3m_benefits ADD COLUMN measurement_method TEXT;
			ALTER TABLE p3m_benefits ADD COLUMN measurement_frequency TEXT;
			ALTER TABLE p3m_benefits ADD COLUMN status TEXT NOT NULL DEFAULT 'planned';
			ALTER TABLE p3m_benefits ADD COLUMN evidence TEXT;
			ALTER TABLE p3m_benefits ADD COLUMN finance_validator_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
			ALTER TABLE p3m_benefits ADD COLUMN validation_status TEXT NOT NULL DEFAULT 'not_required';
			ALTER TABLE p3m_benefits ADD COLUMN capability_ref TEXT;
			CREATE TABLE IF NOT EXISTS p3m_benefit_measurements (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				benefit_id INTEGER NOT NULL REFERENCES p3m_benefits(id) ON DELETE CASCADE,
				due_date DATE NOT NULL,
				completed_at DATETIME,
				value REAL,
				evidence TEXT,
				recorded_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_benefit_measurements_due ON p3m_benefit_measurements(due_date) WHERE completed_at IS NULL;
		`,
		Postgres: `
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS measurement_method TEXT;
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS measurement_frequency TEXT CHECK (measurement_frequency IN ('monthly', 'quarterly', 'annual', 'one_off'));
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'planned' CHECK (status IN ('planned', 'measuring', 'realised', 'shortfall', 'retired'));
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS evidence TEXT;
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS finance_validator_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS validation_status TEXT NOT NULL DEFAULT 'not_required' CHECK (validation_status IN ('not_required', 'pending', 'validated'));
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS capability_ref TEXT;
			CREATE TABLE IF NOT EXISTS p3m_benefit_measurements (
				id SERIAL PRIMARY KEY,
				benefit_id INTEGER NOT NULL REFERENCES p3m_benefits(id) ON DELETE CASCADE,
				due_date DATE NOT NULL,
				completed_at TIMESTAMPTZ,
				value REAL,
				evidence TEXT,
				recorded_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_benefit_measurements_due ON p3m_benefit_measurements(due_date) WHERE completed_at IS NULL;
		`,
	},
	{
		Version:       "20261116_p3m_report_snapshots",
		Name:          "Add P3M report snapshots and tolerance profiles (RPT-005/006/007/009)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_report_snapshots') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_tolerance_profiles')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_report_snapshots') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_tolerance_profiles')`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_report_snapshots (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('project', 'programme', 'portfolio')),
				entity_id INTEGER NOT NULL,
				period TEXT NOT NULL,
				overall_rag TEXT NOT NULL CHECK (overall_rag IN ('green', 'amber', 'red')),
				category_rags TEXT,
				suggested_category_rags TEXT,
				rag_override_reasons TEXT,
				commentary TEXT,
				escalations TEXT,
				metrics TEXT,
				captured_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				captured_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_snapshots_entity ON p3m_report_snapshots(entity_type, entity_id, captured_at DESC);
			CREATE TABLE IF NOT EXISTS p3m_tolerance_profiles (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				scope TEXT NOT NULL CHECK (scope IN ('portfolio', 'project')),
				entity_id INTEGER NOT NULL,
				schedule_days INTEGER NOT NULL DEFAULT 14,
				budget_pct REAL NOT NULL DEFAULT 10.0,
				risk_score INTEGER NOT NULL DEFAULT 3 CHECK (risk_score BETWEEN 1 AND 5),
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_p3m_tolerance_profiles ON p3m_tolerance_profiles(scope, entity_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_report_snapshots (
				id SERIAL PRIMARY KEY,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('project', 'programme', 'portfolio')),
				entity_id INTEGER NOT NULL,
				period TEXT NOT NULL,
				overall_rag TEXT NOT NULL CHECK (overall_rag IN ('green', 'amber', 'red')),
				category_rags TEXT,
				suggested_category_rags TEXT,
				rag_override_reasons TEXT,
				commentary TEXT,
				escalations TEXT,
				metrics TEXT,
				captured_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				captured_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_snapshots_entity ON p3m_report_snapshots(entity_type, entity_id, captured_at DESC);
			CREATE TABLE IF NOT EXISTS p3m_tolerance_profiles (
				id SERIAL PRIMARY KEY,
				scope TEXT NOT NULL CHECK (scope IN ('portfolio', 'project')),
				entity_id INTEGER NOT NULL,
				schedule_days INTEGER NOT NULL DEFAULT 14,
				budget_pct REAL NOT NULL DEFAULT 10.0,
				risk_score INTEGER NOT NULL DEFAULT 3 CHECK (risk_score BETWEEN 1 AND 5),
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_p3m_tolerance_profiles ON p3m_tolerance_profiles(scope, entity_id);
		`,
	},
	{
		Version:       "20261117_p3m_raid_rollup",
		Name:          "Add P3M RAID due dates and item subtypes (RAID-001/004/006)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM pragma_table_info('p3m_raid_items') WHERE name='due_date') * (SELECT COUNT(*) FROM pragma_table_info('p3m_raid_items') WHERE name='item_subtype')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_raid_items' AND column_name='due_date') * (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_raid_items' AND column_name='item_subtype')`,
		SQLite: `
			-- SQLite's ALTER cannot attach a CHECK to the added column, so the
			-- change_risk|adoption_risk domain is enforced in the handlers.
			ALTER TABLE p3m_raid_items ADD COLUMN due_date DATE;
			ALTER TABLE p3m_raid_items ADD COLUMN item_subtype TEXT;
		`,
		Postgres: `
			ALTER TABLE p3m_raid_items ADD COLUMN IF NOT EXISTS due_date DATE;
			ALTER TABLE p3m_raid_items ADD COLUMN IF NOT EXISTS item_subtype TEXT CHECK (item_subtype IN ('change_risk', 'adoption_risk'));
		`,
	},
	{
		Version:       "20261118_p3m_resource_scenarios",
		Name:          "Add P3M resource pools and BAU allocation class (RES-004/005/006)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM pragma_table_info('p3m_resources') WHERE name='pool') * (SELECT COUNT(*) FROM pragma_table_info('p3m_resource_allocations') WHERE name='allocation_class')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_resources' AND column_name='pool') * (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_resource_allocations' AND column_name='allocation_class')`,
		SQLite: `
			ALTER TABLE p3m_resources ADD COLUMN pool TEXT;
			-- SQLite's ALTER cannot attach a CHECK to the added column, so the
			-- project|bau domain is enforced in the handlers.
			ALTER TABLE p3m_resource_allocations ADD COLUMN allocation_class TEXT NOT NULL DEFAULT 'project';
		`,
		Postgres: `
			ALTER TABLE p3m_resources ADD COLUMN IF NOT EXISTS pool TEXT;
			ALTER TABLE p3m_resource_allocations ADD COLUMN IF NOT EXISTS allocation_class TEXT NOT NULL DEFAULT 'project' CHECK (allocation_class IN ('project', 'bau'));
		`,
	},
	{
		Version:       "20261119_p3m_prioritization",
		Name:          "Add P3M portfolio prioritization scoring (PO-003/004/008)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_scoring_criteria') * (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_investment_case_scores')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_scoring_criteria') * (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_investment_case_scores')`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_scoring_criteria (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name TEXT NOT NULL UNIQUE,
				weight REAL NOT NULL DEFAULT 1.0 CHECK (weight >= 0),
				direction TEXT NOT NULL DEFAULT 'higher_better' CHECK (direction IN ('higher_better', 'lower_better')),
				description TEXT,
				enabled INTEGER NOT NULL DEFAULT 1,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE IF NOT EXISTS p3m_investment_case_scores (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				ic_id INTEGER NOT NULL REFERENCES p3m_investment_cases(id) ON DELETE CASCADE,
				criterion_id INTEGER NOT NULL REFERENCES p3m_scoring_criteria(id) ON DELETE CASCADE,
				score REAL NOT NULL CHECK (score BETWEEN 1 AND 5),
				rationale TEXT,
				scored_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_p3m_ic_scores ON p3m_investment_case_scores(ic_id, criterion_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_scoring_criteria (
				id SERIAL PRIMARY KEY,
				name TEXT NOT NULL UNIQUE,
				weight REAL NOT NULL DEFAULT 1.0 CHECK (weight >= 0),
				direction TEXT NOT NULL DEFAULT 'higher_better' CHECK (direction IN ('higher_better', 'lower_better')),
				description TEXT,
				enabled BOOLEAN NOT NULL DEFAULT TRUE,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE IF NOT EXISTS p3m_investment_case_scores (
				id SERIAL PRIMARY KEY,
				ic_id INTEGER NOT NULL REFERENCES p3m_investment_cases(id) ON DELETE CASCADE,
				criterion_id INTEGER NOT NULL REFERENCES p3m_scoring_criteria(id) ON DELETE CASCADE,
				score REAL NOT NULL CHECK (score BETWEEN 1 AND 5),
				rationale TEXT,
				scored_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE UNIQUE INDEX IF NOT EXISTS uq_p3m_ic_scores ON p3m_investment_case_scores(ic_id, criterion_id);
		`,
	},
	{
		Version:       "20261120_p3m_finance_alerts",
		Name:          "Add P3M financial exception alert rules (FIN-009)",
		CheckSQLite:   `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_finance_alert_rules'`,
		CheckPostgres: `SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_finance_alert_rules'`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_finance_alert_rules (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				name TEXT NOT NULL,
				scope TEXT NOT NULL CHECK (scope IN ('portfolio', 'project')),
				portfolio_id INTEGER REFERENCES p3m_portfolios(id) ON DELETE CASCADE,
				project_id INTEGER REFERENCES p3m_projects(id) ON DELETE CASCADE,
				metric TEXT NOT NULL CHECK (metric IN ('forecast_overrun_pct', 'variance_vs_budget', 'commitment_vs_remaining')),
				comparator TEXT NOT NULL DEFAULT '>' CHECK (comparator IN ('>', '<', '>=', '<=')),
				threshold REAL NOT NULL,
				notify_email TEXT,
				enabled INTEGER NOT NULL DEFAULT 1,
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_finance_alert_rules_enabled ON p3m_finance_alert_rules(enabled);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_finance_alert_rules (
				id SERIAL PRIMARY KEY,
				name TEXT NOT NULL,
				scope TEXT NOT NULL CHECK (scope IN ('portfolio', 'project')),
				portfolio_id INTEGER REFERENCES p3m_portfolios(id) ON DELETE CASCADE,
				project_id INTEGER REFERENCES p3m_projects(id) ON DELETE CASCADE,
				metric TEXT NOT NULL CHECK (metric IN ('forecast_overrun_pct', 'variance_vs_budget', 'commitment_vs_remaining')),
				comparator TEXT NOT NULL DEFAULT '>' CHECK (comparator IN ('>', '<', '>=', '<=')),
				threshold REAL NOT NULL,
				notify_email TEXT,
				enabled BOOLEAN NOT NULL DEFAULT TRUE,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_finance_alert_rules_enabled ON p3m_finance_alert_rules(enabled);
		`,
	},
	{
		Version:       "20261121_p3m_closure_records",
		Name:          "Add P3M closure and handover records (CLS-001/002)",
		CheckSQLite:   `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_closure_records'`,
		CheckPostgres: `SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_closure_records'`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_closure_records (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				project_id INTEGER NOT NULL UNIQUE REFERENCES p3m_projects(id) ON DELETE CASCADE,
				closure_report_page_id TEXT,
				acceptance_signoff_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				acceptance_signoff_at DATETIME,
				outstanding_items TEXT,
				lessons_learned TEXT,
				cost_ownership TEXT,
				handover_to TEXT,
				status TEXT NOT NULL DEFAULT 'recommended' CHECK (status IN ('recommended', 'approved')),
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_closure_records (
				id SERIAL PRIMARY KEY,
				project_id INTEGER NOT NULL UNIQUE REFERENCES p3m_projects(id) ON DELETE CASCADE,
				closure_report_page_id TEXT,
				acceptance_signoff_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				acceptance_signoff_at TIMESTAMPTZ,
				outstanding_items TEXT,
				lessons_learned TEXT,
				cost_ownership TEXT,
				handover_to TEXT,
				status TEXT NOT NULL DEFAULT 'recommended' CHECK (status IN ('recommended', 'approved')),
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
		`,
	},
	{
		Version:       "20261122_p3m_procurement_decisions",
		Name:          "Add P3M procurement decision subtype and SRM contract link (GOV-007)",
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM pragma_table_info('p3m_raid_items') WHERE name='decision_subtype') * (SELECT COUNT(*) FROM pragma_table_info('p3m_raid_items') WHERE name='srm_contract_id')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_raid_items' AND column_name='decision_subtype') * (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_raid_items' AND column_name='srm_contract_id')`,
		SQLite: `
			-- SQLite's ALTER cannot attach a CHECK to the added column, so the
			-- subtype domain is enforced in the handlers. srm_contract_id has no
			-- FK because p3m.sql loads before srm.sql on fresh installs; the
			-- handler validates the reference.
			ALTER TABLE p3m_raid_items ADD COLUMN decision_subtype TEXT;
			ALTER TABLE p3m_raid_items ADD COLUMN srm_contract_id INTEGER;
		`,
		Postgres: `
			ALTER TABLE p3m_raid_items ADD COLUMN IF NOT EXISTS decision_subtype TEXT CHECK (decision_subtype IN ('governance', 'funding', 'procurement', 'plan', 'closure'));
			-- No FK to srm_contracts: p3m_postgres.sql loads before srm_postgres.sql.
			ALTER TABLE p3m_raid_items ADD COLUMN IF NOT EXISTS srm_contract_id INTEGER;
		`,
	},
	{
		Version: "20261124_p3m_portfolio_report",
		Name:    "Add OHP portfolio report dimensions, registers and change-calendar rebuilds",
		// CheckSQLite/CheckPostgres stamp retroactively when both the new
		// registers and the report columns are present; SQLite bodies run
		// through ApplySQLite (two table rebuilds need foreign_keys toggled
		// outside a transaction), so the SQLite field is the checksum marker.
		CheckSQLite:   `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='p3m_elt_decisions') * (SELECT COUNT(*) FROM pragma_table_info('p3m_projects') WHERE name='business_owner_group')`,
		CheckPostgres: `SELECT (SELECT COUNT(*) FROM information_schema.tables WHERE table_name='p3m_elt_decisions') * (SELECT COUNT(*) FROM information_schema.columns WHERE table_name='p3m_projects' AND column_name='business_owner_group')`,
		SQLite:        "p3m_portfolio_report_rebuilds:v1",
		ApplySQLite:   applySQLiteP3MPortfolioReport,
		Postgres: `
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS business_owner_group TEXT;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS responsible_group TEXT;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS delivery_complexity TEXT;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS investment_type TEXT;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS portfolio_value TEXT;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS priority TEXT;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS is_ce_kpi BOOLEAN NOT NULL DEFAULT FALSE;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS on_hold BOOLEAN NOT NULL DEFAULT FALSE;
			ALTER TABLE p3m_projects ADD COLUMN IF NOT EXISTS on_hold_reason TEXT;
			ALTER TABLE p3m_programmes ADD COLUMN IF NOT EXISTS business_owner_group TEXT;
			ALTER TABLE p3m_programmes ADD COLUMN IF NOT EXISTS responsible_group TEXT;
			ALTER TABLE p3m_intakes ADD COLUMN IF NOT EXISTS responsible_group TEXT;
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS strategic_objective TEXT;
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS benefit_category TEXT;
			ALTER TABLE p3m_benefits ADD COLUMN IF NOT EXISTS business_owner_group TEXT;
			-- Widen the benefit type domain (unspecified) in place.
			ALTER TABLE p3m_benefits DROP CONSTRAINT IF EXISTS p3m_benefits_benefit_type_check;
			ALTER TABLE p3m_benefits ADD CONSTRAINT p3m_benefits_benefit_type_check CHECK (benefit_type IN ('financial', 'non_financial', 'strategic', 'compliance', 'unspecified'));
			-- Change calendar: undated entries are legal (category buckets such
			-- as 'approved_timing_tbd'); impact level gains 0 (unknown).
			ALTER TABLE p3m_change_calendar_entries ALTER COLUMN start_week DROP NOT NULL;
			ALTER TABLE p3m_change_calendar_entries ALTER COLUMN end_week DROP NOT NULL;
			ALTER TABLE p3m_change_calendar_entries ADD COLUMN IF NOT EXISTS category TEXT;
			ALTER TABLE p3m_change_calendar_entries DROP CONSTRAINT IF EXISTS p3m_change_calendar_entries_impact_level_check;
			ALTER TABLE p3m_change_calendar_entries ADD CONSTRAINT p3m_change_calendar_entries_impact_level_check CHECK (impact_level BETWEEN 0 AND 5);

			CREATE TABLE IF NOT EXISTS p3m_rag_history (
				id SERIAL PRIMARY KEY,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('portfolio','programme','project')),
				entity_id INTEGER NOT NULL,
				rag_status TEXT NOT NULL CHECK (rag_status IN ('red','amber','green')),
				changed_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				changed_by INTEGER REFERENCES users(id) ON DELETE SET NULL
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_rag_history_entity ON p3m_rag_history(entity_type, entity_id, changed_at);

			CREATE TABLE IF NOT EXISTS p3m_project_status_reports (
				id SERIAL PRIMARY KEY,
				project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
				period TEXT NOT NULL,
				issue TEXT NOT NULL DEFAULT '',
				impact TEXT NOT NULL DEFAULT '',
				next_steps TEXT NOT NULL DEFAULT '',
				reported_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				reported_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (project_id, period)
			);

			CREATE TABLE IF NOT EXISTS p3m_change_calendar_group_impacts (
				id SERIAL PRIMARY KEY,
				entry_id INTEGER NOT NULL REFERENCES p3m_change_calendar_entries(id) ON DELETE CASCADE,
				business_group TEXT NOT NULL,
				impact_level INTEGER NOT NULL DEFAULT 3 CHECK (impact_level BETWEEN 0 AND 5),
				UNIQUE (entry_id, business_group)
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_cal_group_impacts_entry ON p3m_change_calendar_group_impacts(entry_id);

			CREATE TABLE IF NOT EXISTS p3m_change_capacity (
				id SERIAL PRIMARY KEY,
				business_group TEXT NOT NULL,
				month TEXT NOT NULL,
				posture TEXT NOT NULL DEFAULT 'proceed' CHECK (posture IN ('proceed','caution','pause','reduce')),
				notes TEXT,
				UNIQUE (business_group, month)
			);

			CREATE TABLE IF NOT EXISTS p3m_elt_decisions (
				id SERIAL PRIMARY KEY,
				portfolio_id INTEGER NOT NULL REFERENCES p3m_portfolios(id) ON DELETE CASCADE,
				project_id INTEGER REFERENCES p3m_projects(id) ON DELETE SET NULL,
				title TEXT NOT NULL,
				why TEXT NOT NULL DEFAULT '',
				decision_requested TEXT NOT NULL DEFAULT '',
				conditions_until_approved TEXT NOT NULL DEFAULT '',
				status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected','withdrawn')),
				decided_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				decided_at TIMESTAMPTZ,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_elt_decisions_portfolio ON p3m_elt_decisions(portfolio_id, status);

			CREATE TABLE IF NOT EXISTS p3m_portfolio_reports (
				id SERIAL PRIMARY KEY,
				portfolio_id INTEGER NOT NULL REFERENCES p3m_portfolios(id) ON DELETE CASCADE,
				period TEXT NOT NULL,
				executive_commentary TEXT NOT NULL DEFAULT '',
				key_pressures TEXT,
				delivery_confidence_pct REAL,
				confidence_lenses TEXT,
				programme_highlights TEXT,
				change_key_messages TEXT NOT NULL DEFAULT '',
				published_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				published_at TIMESTAMPTZ,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (portfolio_id, period)
			);

			CREATE TABLE IF NOT EXISTS p3m_reference_values (
				id SERIAL PRIMARY KEY,
				category TEXT NOT NULL,
				value TEXT NOT NULL,
				UNIQUE (category, value)
			);
		`,
	},
	{
		Version: "20261126_sms_node_taxonomy",
		Name:    "Add SMS node taxonomy (kinds, nodes, role-based stakeholder membership)",
		// Superseded advances installs stamped by pre-normalization builds;
		// the body now uses TRUE/FALSE instead of numeric boolean literals.
		Superseded: []string{
			"6297ccdd41bbb1250a9a72fd8d5929b1d12266c7c8a9a8e9596390a52e295e05", // sqlite
			"68e99028e9d9335d62c82eba331a939e970f8fa855a5b064e88326b22a57ca8e", // postgres
		},
		CheckSQLite: `
			SELECT CASE WHEN COUNT(*) = 4 THEN 1 ELSE 0 END
			FROM sqlite_master
			WHERE type = 'table' AND name IN (
				'sms_node_kinds',
				'sms_node_kind_roles',
				'sms_nodes',
				'sms_node_members'
			)
		`,
		CheckPostgres: `
			SELECT CASE WHEN COUNT(*) = 4 THEN 1 ELSE 0 END
			FROM information_schema.tables
			WHERE table_schema = current_schema() AND table_name IN (
				'sms_node_kinds',
				'sms_node_kind_roles',
				'sms_nodes',
				'sms_node_members'
			)
		`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS sms_node_kinds (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				key TEXT NOT NULL UNIQUE,
				label TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				allows_children BOOLEAN NOT NULL DEFAULT TRUE,
				child_kinds TEXT NOT NULL DEFAULT '',
				is_system BOOLEAN NOT NULL DEFAULT FALSE,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE IF NOT EXISTS sms_node_kind_roles (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				kind_id INTEGER NOT NULL REFERENCES sms_node_kinds(id) ON DELETE CASCADE,
				role_key TEXT NOT NULL,
				label TEXT NOT NULL DEFAULT '',
				sort_order INTEGER NOT NULL DEFAULT 0,
				UNIQUE (kind_id, role_key)
			);
			CREATE TABLE IF NOT EXISTS sms_nodes (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				external_id TEXT UNIQUE,
				kind_id INTEGER NOT NULL REFERENCES sms_node_kinds(id),
				parent_id INTEGER REFERENCES sms_nodes(id) ON DELETE CASCADE,
				name TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				location_lat REAL, location_lon REAL, location_text TEXT NOT NULL DEFAULT '',
				custom_fields TEXT NOT NULL DEFAULT '{}',
				entity_type TEXT, entity_id INTEGER,
				notes TEXT NOT NULL DEFAULT '',
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_sms_nodes_parent ON sms_nodes(parent_id);
			CREATE INDEX IF NOT EXISTS idx_sms_nodes_kind ON sms_nodes(kind_id);
			CREATE TABLE IF NOT EXISTS sms_node_members (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				node_id INTEGER NOT NULL REFERENCES sms_nodes(id) ON DELETE CASCADE,
				stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				role TEXT NOT NULL DEFAULT '',
				start_date DATE, end_date DATE,
				notes TEXT NOT NULL DEFAULT '',
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (node_id, stakeholder_id, role)
			);
			CREATE INDEX IF NOT EXISTS idx_sms_node_members_stakeholder ON sms_node_members(stakeholder_id);

			INSERT OR IGNORE INTO sms_node_kinds (key, label, description, allows_children, child_kinds, is_system) VALUES
				('area', 'Area', 'Top-level area or precinct grouping nodes.', 1, '', 1),
				('road_segment', 'Road segment', 'A stretch of road affected by works.', 1, 'building', 1),
				('building', 'Building', 'A building with occupants (owners and tenants).', 0, '', 1);

			INSERT OR IGNORE INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'affected_business', 'Affected business', 1 FROM sms_node_kinds WHERE key = 'road_segment';
			INSERT OR IGNORE INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'resident_representative', 'Resident representative', 2 FROM sms_node_kinds WHERE key = 'road_segment';
			INSERT OR IGNORE INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'owner', 'Owner', 1 FROM sms_node_kinds WHERE key = 'building';
			INSERT OR IGNORE INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'tenant', 'Tenant', 2 FROM sms_node_kinds WHERE key = 'building';
			INSERT OR IGNORE INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'lessee', 'Lessee', 3 FROM sms_node_kinds WHERE key = 'building';
			INSERT OR IGNORE INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'body_corporate_manager', 'Body corporate manager', 4 FROM sms_node_kinds WHERE key = 'building';
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS sms_node_kinds (
				id SERIAL PRIMARY KEY,
				key TEXT NOT NULL UNIQUE,
				label TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				allows_children BOOLEAN NOT NULL DEFAULT true,
				child_kinds TEXT NOT NULL DEFAULT '',
				is_system BOOLEAN NOT NULL DEFAULT false,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE IF NOT EXISTS sms_node_kind_roles (
				id SERIAL PRIMARY KEY,
				kind_id INTEGER NOT NULL REFERENCES sms_node_kinds(id) ON DELETE CASCADE,
				role_key TEXT NOT NULL,
				label TEXT NOT NULL DEFAULT '',
				sort_order INTEGER NOT NULL DEFAULT 0,
				UNIQUE (kind_id, role_key)
			);
			CREATE TABLE IF NOT EXISTS sms_nodes (
				id SERIAL PRIMARY KEY,
				external_id TEXT UNIQUE,
				kind_id INTEGER NOT NULL REFERENCES sms_node_kinds(id),
				parent_id INTEGER REFERENCES sms_nodes(id) ON DELETE CASCADE,
				name TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				location_lat REAL, location_lon REAL, location_text TEXT NOT NULL DEFAULT '',
				custom_fields TEXT NOT NULL DEFAULT '{}',
				entity_type TEXT, entity_id INTEGER,
				notes TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE INDEX IF NOT EXISTS idx_sms_nodes_parent ON sms_nodes(parent_id);
			CREATE INDEX IF NOT EXISTS idx_sms_nodes_kind ON sms_nodes(kind_id);
			CREATE TABLE IF NOT EXISTS sms_node_members (
				id SERIAL PRIMARY KEY,
				node_id INTEGER NOT NULL REFERENCES sms_nodes(id) ON DELETE CASCADE,
				stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				role TEXT NOT NULL DEFAULT '',
				start_date DATE, end_date DATE,
				notes TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (node_id, stakeholder_id, role)
			);
			CREATE INDEX IF NOT EXISTS idx_sms_node_members_stakeholder ON sms_node_members(stakeholder_id);

			INSERT INTO sms_node_kinds (key, label, description, allows_children, child_kinds, is_system) VALUES
				('area', 'Area', 'Top-level area or precinct grouping nodes.', true, '', true),
				('road_segment', 'Road segment', 'A stretch of road affected by works.', true, 'building', true),
				('building', 'Building', 'A building with occupants (owners and tenants).', false, '', true)
			ON CONFLICT (key) DO NOTHING;

			INSERT INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'affected_business', 'Affected business', 1 FROM sms_node_kinds WHERE key = 'road_segment' ON CONFLICT (kind_id, role_key) DO NOTHING;
			INSERT INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'resident_representative', 'Resident representative', 2 FROM sms_node_kinds WHERE key = 'road_segment' ON CONFLICT (kind_id, role_key) DO NOTHING;
			INSERT INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'owner', 'Owner', 1 FROM sms_node_kinds WHERE key = 'building' ON CONFLICT (kind_id, role_key) DO NOTHING;
			INSERT INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'tenant', 'Tenant', 2 FROM sms_node_kinds WHERE key = 'building' ON CONFLICT (kind_id, role_key) DO NOTHING;
			INSERT INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'lessee', 'Lessee', 3 FROM sms_node_kinds WHERE key = 'building' ON CONFLICT (kind_id, role_key) DO NOTHING;
			INSERT INTO sms_node_kind_roles (kind_id, role_key, label, sort_order) SELECT id, 'body_corporate_manager', 'Body corporate manager', 4 FROM sms_node_kinds WHERE key = 'building' ON CONFLICT (kind_id, role_key) DO NOTHING;
		`,
	},
	{
		Version: "20261127_sms_notification_campaigns",
		Name:    "Add SMS notification campaigns and widen channel enum with letter/sms_text",
		CheckSQLite: `
			SELECT CASE WHEN
				EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='sms_notification_campaigns')
				AND EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='sms_campaign_targets')
				AND EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='sms_notifications')
				AND EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='sms_communications' AND sql LIKE '%letter%')
				AND EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='sms_engagement_plans' AND sql LIKE '%letter%')
			THEN 1 ELSE 0 END
		`,
		CheckPostgres: `
			SELECT CASE WHEN
				EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='sms_notification_campaigns')
				AND EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='sms_campaign_targets')
				AND EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name='sms_notifications')
				AND EXISTS (SELECT 1 FROM pg_constraint c JOIN pg_class t ON t.oid = c.conrelid WHERE t.relname='sms_communications' AND c.contype='c' AND pg_get_constraintdef(c.oid) LIKE '%letter%')
				AND EXISTS (SELECT 1 FROM pg_constraint c JOIN pg_class t ON t.oid = c.conrelid WHERE t.relname='sms_engagement_plans' AND c.contype='c' AND pg_get_constraintdef(c.oid) LIKE '%letter%')
			THEN 1 ELSE 0 END
		`,
		SQLite:      "applySQLiteSMSCampaignChannelWiden:v1",
		ApplySQLite: applySQLiteSMSCampaignChannelWiden,
		Postgres: `
			CREATE TABLE IF NOT EXISTS sms_notification_campaigns (
				id SERIAL PRIMARY KEY,
				title TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				entity_type TEXT, entity_id INTEGER,
				channel TEXT NOT NULL DEFAULT 'email',
				scheduled_at TIMESTAMPTZ,
				due_by DATE,
				status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','scheduled','in_progress','completed','cancelled')),
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE IF NOT EXISTS sms_campaign_targets (
				id SERIAL PRIMARY KEY,
				campaign_id INTEGER NOT NULL REFERENCES sms_notification_campaigns(id) ON DELETE CASCADE,
				node_id INTEGER NOT NULL REFERENCES sms_nodes(id) ON DELETE CASCADE,
				include_descendants BOOLEAN NOT NULL DEFAULT false,
				UNIQUE (campaign_id, node_id)
			);
			CREATE TABLE IF NOT EXISTS sms_notifications (
				id SERIAL PRIMARY KEY,
				campaign_id INTEGER NOT NULL REFERENCES sms_notification_campaigns(id) ON DELETE CASCADE,
				stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
				node_id INTEGER REFERENCES sms_nodes(id) ON DELETE SET NULL,
				required_by DATE,
				status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','sent','read','acknowledged','failed','exempt')),
				channel TEXT NOT NULL DEFAULT '',
				sent_at TIMESTAMPTZ, acknowledged_at TIMESTAMPTZ,
				communication_id INTEGER REFERENCES sms_communications(id) ON DELETE SET NULL,
				notes TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (campaign_id, stakeholder_id)
			);
			CREATE INDEX IF NOT EXISTS idx_sms_notifications_campaign ON sms_notifications(campaign_id, status);

			ALTER TABLE sms_communications DROP CONSTRAINT IF EXISTS sms_communications_channel_check;
			ALTER TABLE sms_communications ADD CONSTRAINT sms_communications_channel_check CHECK (channel IN ('email','phone','meeting','in_person','slack','teams','letter','sms_text','other'));
			ALTER TABLE sms_engagement_plans DROP CONSTRAINT IF EXISTS sms_engagement_plans_channel_check;
			ALTER TABLE sms_engagement_plans ADD CONSTRAINT sms_engagement_plans_channel_check CHECK (channel IN ('email','phone','meeting','in_person','slack','teams','letter','sms_text','other'));
		`,
	},
	{
		Version: "20261128_sms_raci_work_packages",
		Name:    "Add SMS RACI matrices and work packages (contractor/site impact register)",
		// Superseded advances installs stamped by pre-normalization builds;
		// the body now uses TRUE/FALSE instead of numeric boolean literals.
		Superseded: []string{
			"ab442a8e05a243fd376f105f94fb086901ed5ad81c5e1243d751128f5bac6ecc", // sqlite
			"3e82203795c87ae8ff65dafa40b6c116316e5a8ea526f42859a5de00651004a2", // postgres
		},
		CheckSQLite: `
			SELECT CASE WHEN COUNT(*) = 4 THEN 1 ELSE 0 END
			FROM sqlite_master
			WHERE type = 'table' AND name IN (
				'sms_racis',
				'sms_raci_assignments',
				'sms_work_packages',
				'sms_work_package_nodes'
			)
		`,
		CheckPostgres: `
			SELECT CASE WHEN COUNT(*) = 4 THEN 1 ELSE 0 END
			FROM information_schema.tables
			WHERE table_schema = current_schema() AND table_name IN (
				'sms_racis',
				'sms_raci_assignments',
				'sms_work_packages',
				'sms_work_package_nodes'
			)
		`,
		SQLite: `
			CREATE TABLE IF NOT EXISTS sms_racis (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('portfolio','programme','project')),
				entity_id INTEGER NOT NULL,
				version INTEGER NOT NULL DEFAULT 1,
				status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','preliminary','under_discussion','agreed')),
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				agreed_at DATETIME, last_reviewed_at DATE,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (entity_type, entity_id, version)
			);
			CREATE TABLE IF NOT EXISTS sms_raci_assignments (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				raci_id INTEGER NOT NULL REFERENCES sms_racis(id) ON DELETE CASCADE,
				activity_code TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				stakeholder_id INTEGER REFERENCES sms_stakeholders(id) ON DELETE SET NULL,
				user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				value TEXT NOT NULL CHECK (value IN ('r','a','c','i'))
			);
			CREATE INDEX IF NOT EXISTS idx_sms_raci_assign ON sms_raci_assignments(raci_id, activity_code);
			CREATE TABLE IF NOT EXISTS sms_work_packages (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				title TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
				entity_type TEXT, entity_id INTEGER,
				contractor_stakeholder_id INTEGER REFERENCES sms_stakeholders(id) ON DELETE SET NULL,
				status TEXT NOT NULL DEFAULT 'planned' CHECK (status IN ('planned','in_progress','completed','cancelled')),
				planned_start DATE, planned_end DATE, actual_start DATETIME, completed_at DATETIME,
				notes TEXT NOT NULL DEFAULT '',
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE IF NOT EXISTS sms_work_package_nodes (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				work_package_id INTEGER NOT NULL REFERENCES sms_work_packages(id) ON DELETE CASCADE,
				node_id INTEGER NOT NULL REFERENCES sms_nodes(id) ON DELETE CASCADE,
				impact_notes TEXT NOT NULL DEFAULT '',
				UNIQUE (work_package_id, node_id)
			);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS sms_racis (
				id SERIAL PRIMARY KEY,
				entity_type TEXT NOT NULL CHECK (entity_type IN ('portfolio','programme','project')),
				entity_id INTEGER NOT NULL,
				version INTEGER NOT NULL DEFAULT 1,
				status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','preliminary','under_discussion','agreed')),
				created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
				agreed_at TIMESTAMPTZ, last_reviewed_at DATE,
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (entity_type, entity_id, version)
			);
			CREATE TABLE IF NOT EXISTS sms_raci_assignments (
				id SERIAL PRIMARY KEY,
				raci_id INTEGER NOT NULL REFERENCES sms_racis(id) ON DELETE CASCADE,
				activity_code TEXT NOT NULL,
				description TEXT NOT NULL DEFAULT '',
				stakeholder_id INTEGER REFERENCES sms_stakeholders(id) ON DELETE SET NULL,
				user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
				value TEXT NOT NULL CHECK (value IN ('r','a','c','i'))
			);
			CREATE INDEX IF NOT EXISTS idx_sms_raci_assign ON sms_raci_assignments(raci_id, activity_code);
			CREATE TABLE IF NOT EXISTS sms_work_packages (
				id SERIAL PRIMARY KEY,
				title TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
				entity_type TEXT, entity_id INTEGER,
				contractor_stakeholder_id INTEGER REFERENCES sms_stakeholders(id) ON DELETE SET NULL,
				status TEXT NOT NULL DEFAULT 'planned' CHECK (status IN ('planned','in_progress','completed','cancelled')),
				planned_start DATE, planned_end DATE, actual_start TIMESTAMPTZ, completed_at TIMESTAMPTZ,
				notes TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
				updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP
			);
			CREATE TABLE IF NOT EXISTS sms_work_package_nodes (
				id SERIAL PRIMARY KEY,
				work_package_id INTEGER NOT NULL REFERENCES sms_work_packages(id) ON DELETE CASCADE,
				node_id INTEGER NOT NULL REFERENCES sms_nodes(id) ON DELETE CASCADE,
				impact_notes TEXT NOT NULL DEFAULT '',
				UNIQUE (work_package_id, node_id)
			);
		`,
	},
	{
		Version:       "20261201_p3m_brief_sections",
		Name:          "P3M project delivery brief: per-section page links",
		CheckSQLite:   sqliteTableCheck("p3m_brief_sections"),
		CheckPostgres: pgTableCheck("p3m_brief_sections"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS p3m_brief_sections (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
				section_key TEXT NOT NULL,
				page_id INTEGER REFERENCES pages(id) ON DELETE SET NULL,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (project_id, section_key)
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_brief_page ON p3m_brief_sections(page_id);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS p3m_brief_sections (
				id SERIAL PRIMARY KEY,
				project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
				section_key TEXT NOT NULL,
				page_id INTEGER REFERENCES pages(id) ON DELETE SET NULL,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				UNIQUE (project_id, section_key)
			);
			CREATE INDEX IF NOT EXISTS idx_p3m_brief_page ON p3m_brief_sections(page_id);
		`,
	},
	{
		Version:       "20261212_wag_workload_identities",
		Name:          "WAG: JIT workload identity mapping (iss, sub -> agent user)",
		CheckSQLite:   sqliteTableCheck("workload_identities"),
		CheckPostgres: pgTableCheck("workload_identities"),
		SQLite: `
			CREATE TABLE IF NOT EXISTS workload_identities (
				iss TEXT NOT NULL,
				sub TEXT NOT NULL,
				user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
				created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
				UNIQUE (iss, sub)
			);
		`,
		Postgres: `
			CREATE TABLE IF NOT EXISTS workload_identities (
				iss TEXT NOT NULL,
				sub TEXT NOT NULL,
				user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				UNIQUE (iss, sub)
			);
		`,
	},
	{
		Version:       "20261224_itsm_module",
		Name:          "Add ITSM ticket management module tables",
		CheckSQLite:   sqliteTableCheck("itsm_tickets"),
		CheckPostgres: pgTableCheck("itsm_tickets"),
		// ReconcileChecksum: the phase-2 intake edits (nullable created_by /
		// author_id, source + triage columns, settings seeds) changed the
		// embedded itsm.sql / itsm_postgres.sql bodies after this migration
		// shipped; already-stamped rows advance their checksum instead of
		// mismatching. The body itself is unchanged and never reruns.
		ReconcileChecksum: true,
		// The permission rows are seeded BEFORE the module schema: itsm.sql's
		// built-in ITSM group grants join on itsm.view / itsm.manage. Fresh
		// installs skip this entry via the table check and get the rows from
		// the permissions schema files instead.
		SQLite: `
			INSERT OR IGNORE INTO permissions (permission_key, permission_name, description, scope) VALUES
				('itsm.view', 'View ITSM Module', 'Can view the ITSM ticket module and log tickets', 'global'),
				('itsm.manage', 'Manage ITSM Module', 'Can triage, assign, and manage ITSM tickets and ticket types', 'global');` + itsmSchema,
		Postgres: `
			INSERT INTO permissions (permission_key, permission_name, description, scope, is_system) VALUES
				('itsm.view', 'View ITSM Module', 'Can view the ITSM ticket module and log tickets', 'global', false),
				('itsm.manage', 'Manage ITSM Module', 'Can triage, assign, and manage ITSM tickets and ticket types', 'global', false)
			ON CONFLICT (permission_key) DO NOTHING;` + itsmSchemaPostgres,
	},
	{
		// Phase 2: public intake + AI triage. SQLite cannot drop NOT NULL or
		// add CHECK-constrained columns in place safely, so both itsm tables
		// are rebuilt with foreign_keys toggled outside the transaction;
		// Postgres alters in place. The settings seed is idempotent on both.
		Version:         "20261224_itsm_public_intake",
		Name:            "ITSM: public intake, AI triage columns, and module settings",
		CheckSQLiteFn:   checkITSMPublicIntakeSQLite,
		CheckPostgresFn: checkITSMPublicIntakePostgres,
		SQLite:          "applySQLiteITSMPublicIntake:v1",
		ApplySQLite:     applySQLiteITSMPublicIntake,
		Postgres: `
			ALTER TABLE itsm_tickets ALTER COLUMN created_by DROP NOT NULL;
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT 'internal' CHECK (source IN ('internal', 'public'));
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS triage_state TEXT NOT NULL DEFAULT 'none' CHECK (triage_state IN ('none', 'pending', 'triaged', 'failed'));
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS triage_summary TEXT NOT NULL DEFAULT '';
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS triage_at TIMESTAMPTZ;
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS triage_stepflow_status TEXT NOT NULL DEFAULT '';
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS triage_error TEXT NOT NULL DEFAULT '';
			CREATE INDEX IF NOT EXISTS idx_itsm_tickets_triage_state ON itsm_tickets(triage_state);
			ALTER TABLE itsm_ticket_comments ALTER COLUMN author_id DROP NOT NULL;
			INSERT INTO system_settings(key, value, value_type, description, category) VALUES
				('itsm.public_enabled', 'false', 'boolean', 'Serve the unauthenticated public ITSM intake page', 'itsm'),
				('itsm.ai_triage_enabled', 'false', 'boolean', 'Run AI triage on public tickets (manual run and background poller)', 'itsm'),
				('itsm.ai_triage_prompt', '', 'string', 'Custom system prompt for the ITSM triage agent (empty = built-in default)', 'itsm'),
				('itsm.stepflow_url', '', 'string', 'StepFlowBuilder webhook URL that receives itsm.ticket.triaged events', 'itsm'),
				('itsm.stepflow_token', '', 'string', 'Bearer token for the StepFlow webhook (write-only, never serialized)', 'itsm')
			ON CONFLICT (key) DO NOTHING;`,
	},
	{
		// Phase 3: link tickets to CMDB assets (configuration items). The
		// column is added in place on both dialects; fresh installs already
		// have it from the schema files, so the column check skips them.
		Version:       "20261225_itsm_ticket_asset",
		Name:          "ITSM: link tickets to CMDB assets",
		CheckSQLite:   sqliteColumnCheck("itsm_tickets", "asset_id"),
		CheckPostgres: pgColumnCheck("itsm_tickets", "asset_id"),
		SQLite: `
			ALTER TABLE itsm_tickets ADD COLUMN asset_id INTEGER REFERENCES assets(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_itsm_tickets_asset ON itsm_tickets(asset_id);`,
		Postgres: `
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS asset_id INTEGER REFERENCES assets(id) ON DELETE SET NULL;
			CREATE INDEX IF NOT EXISTS idx_itsm_tickets_asset ON itsm_tickets(asset_id);`,
	},
	{
		// Phase 3b: scope the CI picker per ticket type via join tables to
		// the CMDB asset types / categories. Fresh installs get the tables
		// from the schema files, so the table check skips them.
		Version:       "20261226_itsm_ticket_type_assets",
		Name:          "ITSM: scope ticket types to CMDB asset types and categories",
		CheckSQLite:   sqliteTableCheck("itsm_ticket_type_asset_types"),
		CheckPostgres: pgTableCheck("itsm_ticket_type_asset_types"),
		SQLite: `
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
			);`,
		Postgres: `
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
			);`,
	},
	{
		// Phase 4: change management. Three new tables plus the built-in
		// itsm-change-management workflow seeded into the shared workflow
		// tables. The seed SQL is rendered from the same Go data the
		// fresh-install seeder uses (itsmChangeWorkflowSeedSQL), so upgraded
		// and fresh databases carry identical rows. Fresh installs get the
		// tables from the schema files and the workflow from seedDefaultData,
		// so the table check skips them.
		Version:       "20261225_itsm_changes",
		Name:          "ITSM: change management tables and built-in change workflow",
		CheckSQLite:   sqliteTableCheck("itsm_changes"),
		CheckPostgres: pgTableCheck("itsm_changes"),
		SQLite:        itsmChangesSchema + itsmChangeWorkflowSeedSQL(),
		Postgres:      itsmChangesSchemaPostgres + itsmChangeWorkflowSeedSQL(),
	},
	{
		// Phase 5: group-aware assignee + optional backlog-task assignment.
		// Three nullable columns on itsm_tickets: the owning group, the
		// workspace a backlog task is filed in, and the filed item itself
		// (no FK — items may outlive references). The module setting
		// itsm.backlog_assignment_enabled gates backlog task creation.
		// Fresh installs get the columns and setting from the schema files,
		// so the column check skips them.
		Version:       "20261225_itsm_assignee_groups",
		Name:          "ITSM: assignee group and backlog task columns",
		CheckSQLite:   sqliteColumnCheck("itsm_tickets", "assignee_group_id"),
		CheckPostgres: pgColumnCheck("itsm_tickets", "assignee_group_id"),
		SQLite: `
			ALTER TABLE itsm_tickets ADD COLUMN assignee_group_id INTEGER REFERENCES groups(id) ON DELETE SET NULL;
			ALTER TABLE itsm_tickets ADD COLUMN backlog_workspace_id INTEGER REFERENCES workspaces(id) ON DELETE SET NULL;
			ALTER TABLE itsm_tickets ADD COLUMN backlog_item_id INTEGER;
			CREATE INDEX IF NOT EXISTS idx_itsm_tickets_assignee_group ON itsm_tickets(assignee_group_id);
			CREATE INDEX IF NOT EXISTS idx_itsm_tickets_backlog_workspace ON itsm_tickets(backlog_workspace_id);
			INSERT OR IGNORE INTO system_settings(key, value, value_type, description, category) VALUES
				('itsm.backlog_assignment_enabled', 'false', 'boolean', 'Allow ITSM tickets to file backlog tasks in a workspace', 'itsm');`,
		Postgres: `
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS assignee_group_id INTEGER REFERENCES groups(id) ON DELETE SET NULL;
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS backlog_workspace_id INTEGER REFERENCES workspaces(id) ON DELETE SET NULL;
			ALTER TABLE itsm_tickets ADD COLUMN IF NOT EXISTS backlog_item_id INTEGER;
			CREATE INDEX IF NOT EXISTS idx_itsm_tickets_assignee_group ON itsm_tickets(assignee_group_id);
			CREATE INDEX IF NOT EXISTS idx_itsm_tickets_backlog_workspace ON itsm_tickets(backlog_workspace_id);
			INSERT INTO system_settings(key, value, value_type, description, category) VALUES
				('itsm.backlog_assignment_enabled', 'false', 'boolean', 'Allow ITSM tickets to file backlog tasks in a workspace', 'itsm')
			ON CONFLICT (key) DO NOTHING;`,
	},
	{
		// Phase 6: notification channels. Settings-only migration — the five
		// itsm.notify_* rows seed the per-channel toggles and the write-only
		// Teams/Slack webhook URLs. Fresh installs get them from the schema
		// files, so the row check skips them.
		Version:       "20261227_itsm_notify_channels",
		Name:          "ITSM: notification channel settings",
		CheckSQLite:   "SELECT COUNT(*) FROM system_settings WHERE key = 'itsm.notify_email_enabled'",
		CheckPostgres: "SELECT COUNT(*) FROM system_settings WHERE key = 'itsm.notify_email_enabled'",
		SQLite: `
			INSERT OR IGNORE INTO system_settings(key, value, value_type, description, category) VALUES
				('itsm.notify_email_enabled', 'false', 'boolean', 'Email the ticket requester on ticket events (created, status change, comment)', 'itsm'),
				('itsm.notify_teams_enabled', 'false', 'boolean', 'Post ITSM ticket events to a Microsoft Teams incoming webhook', 'itsm'),
				('itsm.notify_teams_webhook', '', 'string', 'Teams incoming-webhook URL for ITSM notifications (write-only, never serialized)', 'itsm'),
				('itsm.notify_slack_enabled', 'false', 'boolean', 'Post ITSM ticket events to a Slack incoming webhook', 'itsm'),
				('itsm.notify_slack_webhook', '', 'string', 'Slack incoming-webhook URL for ITSM notifications (write-only, never serialized)', 'itsm');`,
		Postgres: `
			INSERT INTO system_settings(key, value, value_type, description, category) VALUES
				('itsm.notify_email_enabled', 'false', 'boolean', 'Email the ticket requester on ticket events (created, status change, comment)', 'itsm'),
				('itsm.notify_teams_enabled', 'false', 'boolean', 'Post ITSM ticket events to a Microsoft Teams incoming webhook', 'itsm'),
				('itsm.notify_teams_webhook', '', 'string', 'Teams incoming-webhook URL for ITSM notifications (write-only, never serialized)', 'itsm'),
				('itsm.notify_slack_enabled', 'false', 'boolean', 'Post ITSM ticket events to a Slack incoming webhook', 'itsm'),
				('itsm.notify_slack_webhook', '', 'string', 'Slack incoming-webhook URL for ITSM notifications (write-only, never serialized)', 'itsm')
			ON CONFLICT (key) DO NOTHING;`,
	},
}

// checkITSMPublicIntakeSQLite reports whether the ITSM phase-2 effect is
// present: itsm_tickets carries the source column. Fresh installs get every
// phase-2 column from the schema files, so they stamp without running.
func checkITSMPublicIntakeSQLite(db Database) (bool, error) {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('itsm_tickets') WHERE name = 'source'`).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// checkITSMPublicIntakePostgres is the PostgreSQL counterpart of
// checkITSMPublicIntakeSQLite.
func checkITSMPublicIntakePostgres(db Database) (bool, error) {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'itsm_tickets' AND column_name = 'source'`).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// applySQLiteITSMPublicIntake rebuilds itsm_tickets and itsm_ticket_comments
// for SQLite: created_by / author_id become nullable, the six triage/source
// columns are added with their CHECK constraints, the indexes are restored,
// and the module settings are seeded. SQLite cannot drop NOT NULL or widen a
// CHECK in place, and DROP TABLE under an enabled foreign_keys pragma would
// cascade through the comments FK, so the rebuild runs with foreign_keys
// disabled outside its transaction (same pattern as applySQLiteSRMBusinessID).
func applySQLiteITSMPublicIntake(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin itsm public intake rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE itsm_tickets_phase2 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			ticket_type_id INTEGER NOT NULL REFERENCES itsm_ticket_types(id) ON DELETE RESTRICT,
			status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'in_progress', 'pending', 'resolved', 'closed', 'cancelled')),
			priority TEXT NOT NULL DEFAULT 'medium' CHECK (priority IN ('low', 'medium', 'high', 'critical')),
			requester_name TEXT NOT NULL DEFAULT '',
			requester_email TEXT NOT NULL DEFAULT '',
			assignee_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			created_by INTEGER REFERENCES users(id) ON DELETE RESTRICT,
			source TEXT NOT NULL DEFAULT 'internal' CHECK (source IN ('internal', 'public')),
			triage_state TEXT NOT NULL DEFAULT 'none' CHECK (triage_state IN ('none', 'pending', 'triaged', 'failed')),
			triage_summary TEXT NOT NULL DEFAULT '',
			triage_at DATETIME,
			triage_stepflow_status TEXT NOT NULL DEFAULT '',
			triage_error TEXT NOT NULL DEFAULT '',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO itsm_tickets_phase2 (id, title, description, ticket_type_id, status, priority,
			requester_name, requester_email, assignee_id, created_by,
			source, triage_state, triage_summary, triage_at, triage_stepflow_status, triage_error,
			created_at, updated_at)
		SELECT id, title, description, ticket_type_id, status, priority,
			requester_name, requester_email, assignee_id, created_by,
			'internal', 'none', '', NULL, '', '',
			created_at, updated_at FROM itsm_tickets`,
		`DROP TABLE itsm_tickets`,
		`ALTER TABLE itsm_tickets_phase2 RENAME TO itsm_tickets`,
		`CREATE INDEX IF NOT EXISTS idx_itsm_tickets_status ON itsm_tickets(status)`,
		`CREATE INDEX IF NOT EXISTS idx_itsm_tickets_type ON itsm_tickets(ticket_type_id)`,
		`CREATE INDEX IF NOT EXISTS idx_itsm_tickets_assignee ON itsm_tickets(assignee_id)`,
		`CREATE INDEX IF NOT EXISTS idx_itsm_tickets_triage_state ON itsm_tickets(triage_state)`,
		`CREATE TABLE itsm_ticket_comments_phase2 (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ticket_id INTEGER NOT NULL REFERENCES itsm_tickets(id) ON DELETE CASCADE,
			author_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
			body TEXT NOT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO itsm_ticket_comments_phase2 (id, ticket_id, author_id, body, created_at)
			SELECT id, ticket_id, author_id, body, created_at FROM itsm_ticket_comments`,
		`DROP TABLE itsm_ticket_comments`,
		`ALTER TABLE itsm_ticket_comments_phase2 RENAME TO itsm_ticket_comments`,
		`CREATE INDEX IF NOT EXISTS idx_itsm_comments_ticket ON itsm_ticket_comments(ticket_id)`,
		`INSERT OR IGNORE INTO system_settings(key, value, value_type, description, category) VALUES
			('itsm.public_enabled', 'false', 'boolean', 'Serve the unauthenticated public ITSM intake page', 'itsm'),
			('itsm.ai_triage_enabled', 'false', 'boolean', 'Run AI triage on public tickets (manual run and background poller)', 'itsm'),
			('itsm.ai_triage_prompt', '', 'string', 'Custom system prompt for the ITSM triage agent (empty = built-in default)', 'itsm'),
			('itsm.stepflow_url', '', 'string', 'StepFlowBuilder webhook URL that receives itsm.ticket.triaged events', 'itsm'),
			('itsm.stepflow_token', '', 'string', 'Bearer token for the StepFlow webhook (write-only, never serialized)', 'itsm')`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("apply itsm public intake rebuild: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit itsm public intake rebuild: %w", err)
	}
	return nil
}

// checkP3MDecisionARBSQLite reports whether the P3M decision/ARB migration's
// effect is fully present: p3m_raid_items carries item_id, its item_type CHECK
// admits 'decision', and p3m_architecture_reviews exists. Fresh installs get
// all three from the schema files, so this stamps them as applied.
func checkP3MDecisionARBSQLite(db Database) (bool, error) {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('p3m_raid_items') WHERE name = 'item_id'`).Scan(&count); err != nil || count == 0 {
		return false, err
	}
	var tableSQL string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'p3m_raid_items'`).Scan(&tableSQL); err != nil {
		return false, err
	}
	if !strings.Contains(tableSQL, "'decision'") {
		return false, nil
	}
	var tables int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'p3m_architecture_reviews'`).Scan(&tables); err != nil || tables == 0 {
		return false, err
	}
	return true, nil
}

// checkP3MDecisionARBPostgres is the PostgreSQL counterpart of
// checkP3MDecisionARBSQLite.
func checkP3MDecisionARBPostgres(db Database) (bool, error) {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'p3m_raid_items' AND column_name = 'item_id'`).Scan(&count); err != nil || count == 0 {
		return false, err
	}
	var def string
	if err := db.QueryRow(`SELECT pg_get_constraintdef(c.oid) FROM pg_constraint c JOIN pg_class t ON t.oid = c.conrelid WHERE t.relname = 'p3m_raid_items' AND c.contype = 'c' AND pg_get_constraintdef(c.oid) LIKE '%item_type%'`).Scan(&def); err != nil {
		return false, err
	}
	if !strings.Contains(def, "'decision'") {
		return false, nil
	}
	var tables int
	if err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'p3m_architecture_reviews'`).Scan(&tables); err != nil || tables == 0 {
		return false, err
	}
	return true, nil
}

// isNumericJSONKey reports whether a custom-field value key is a numeric field
// id (the canonical form) rather than a legacy name key.
func isNumericJSONKey(key string) bool {
	_, err := strconv.Atoi(key)
	return err == nil
}

// checkCustomerCFVNumericKeys reports whether every stored customer custom-field
// value is already keyed by numeric field id (nothing left to migrate). Fresh
// installs have no rows, so the migration is stamped without running.
func checkCustomerCFVNumericKeys(db Database) (bool, error) {
	for _, table := range []string{"portal_customers", "customer_organisations"} {
		rows, err := db.Query(fmt.Sprintf(`SELECT custom_field_values FROM %s
			WHERE custom_field_values IS NOT NULL
			  AND CAST(custom_field_values AS TEXT) != ''`, table))
		if err != nil {
			return false, fmt.Errorf("check %s custom field values: %w", table, err)
		}
		for rows.Next() {
			var raw sql.NullString
			if err := rows.Scan(&raw); err != nil {
				_ = rows.Close()
				return false, fmt.Errorf("scan %s custom field values: %w", table, err)
			}
			if !raw.Valid || raw.String == "" {
				continue
			}
			decoder := json.NewDecoder(strings.NewReader(raw.String))
			decoder.UseNumber()
			var cfv map[string]any
			if err := decoder.Decode(&cfv); err != nil {
				continue
			}
			for key := range cfv {
				if !isNumericJSONKey(key) {
					_ = rows.Close()
					return false, nil
				}
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return false, fmt.Errorf("iterate %s custom field values: %w", table, err)
		}
		_ = rows.Close()
	}
	return true, nil
}

// applyCustomerCFVNumericKeys rewrites portal_customers.custom_field_values and
// customer_organisations.custom_field_values from name keys to numeric field-id
// keys (WI-2025). The legacy name key is kept as a downgrade mirror for fields
// whose name is unique in the scope; ambiguous and orphan names are left
// untouched. Idempotent: a second pass finds only numeric keys and no-ops.
func applyCustomerCFVNumericKeys(db Database) error {
	indexByTable := map[string]map[string][]int{
		"portal_customers":       {},
		"customer_organisations": {},
	}
	nameByID := map[int]string{}

	rows, err := db.Query(`SELECT id, name, applies_to_portal_customers, applies_to_customer_organisations FROM custom_field_definitions`)
	if err != nil {
		return fmt.Errorf("load custom fields: %w", err)
	}
	for rows.Next() {
		var id int
		var name string
		var portal, org sql.NullBool
		if err := rows.Scan(&id, &name, &portal, &org); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan custom field: %w", err)
		}
		nameByID[id] = name
		lower := strings.ToLower(name)
		if portal.Valid && portal.Bool {
			indexByTable["portal_customers"][lower] = append(indexByTable["portal_customers"][lower], id)
		}
		if org.Valid && org.Bool {
			indexByTable["customer_organisations"][lower] = append(indexByTable["customer_organisations"][lower], id)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate custom fields: %w", err)
	}
	_ = rows.Close()

	for _, table := range []string{"portal_customers", "customer_organisations"} {
		if err := migrateCustomerCFVTable(db, table, indexByTable[table], nameByID); err != nil {
			return err
		}
	}
	return nil
}

// migrateCustomerCFVTable migrates one JSON column in keyset-paginated batches.
func migrateCustomerCFVTable(db Database, table string, index map[string][]int, nameByID map[int]string) error {
	const batchSize = 500
	lastID := 0
	for {
		rows, err := db.Query(fmt.Sprintf(`SELECT id, custom_field_values FROM %s
			WHERE id > ? AND custom_field_values IS NOT NULL
			  AND CAST(custom_field_values AS TEXT) != ''
			ORDER BY id ASC LIMIT ?`, table), lastID, batchSize)
		if err != nil {
			return fmt.Errorf("read %s custom field values: %w", table, err)
		}

		type update struct {
			id    int
			value string
		}
		var updates []update
		batch := 0
		for rows.Next() {
			var id int
			var raw sql.NullString
			if err := rows.Scan(&id, &raw); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan %s row: %w", table, err)
			}
			batch++
			lastID = id
			if !raw.Valid || raw.String == "" {
				continue
			}

			decoder := json.NewDecoder(strings.NewReader(raw.String))
			decoder.UseNumber()
			var cfv map[string]any
			if err := decoder.Decode(&cfv); err != nil {
				// Malformed JSON is left for the read path to skip.
				continue
			}

			changed := false
			// 1. Legacy name keys become id keys; the name key stays as the mirror.
			for key, value := range cfv {
				if isNumericJSONKey(key) {
					continue
				}
				ids := index[strings.ToLower(key)]
				switch len(ids) {
				case 0:
					// Orphan (renamed/deleted field): leave alone.
				case 1:
					idKey := strconv.Itoa(ids[0])
					if _, exists := cfv[idKey]; !exists {
						cfv[idKey] = value
						changed = true
					}
				default:
					slog.Warn("customer cfv migration: ambiguous custom field name",
						"table", table, "id", id, "name", key)
				}
			}
			// 2. Refresh unique-name mirrors from the authoritative id keys.
			for key, value := range cfv {
				fieldID, err := strconv.Atoi(key)
				if err != nil {
					continue
				}
				name, ok := nameByID[fieldID]
				if !ok || len(index[strings.ToLower(name)]) != 1 {
					continue
				}
				if existing, exists := cfv[name]; !exists || !reflect.DeepEqual(existing, value) {
					cfv[name] = value
					changed = true
				}
			}

			if !changed {
				continue
			}
			encoded, err := json.Marshal(cfv)
			if err != nil {
				_ = rows.Close()
				return fmt.Errorf("encode %s row %d: %w", table, id, err)
			}
			updates = append(updates, update{id: id, value: string(encoded)})
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("iterate %s rows: %w", table, err)
		}
		_ = rows.Close()

		for _, u := range updates {
			if _, err := db.Exec(fmt.Sprintf(`UPDATE %s SET custom_field_values = ? WHERE id = ?`, table), u.value, u.id); err != nil {
				return fmt.Errorf("update %s row %d: %w", table, u.id, err)
			}
		}

		if batch < batchSize {
			return nil
		}
	}
}

// dropTimeWorklogCustomerSQLite rebuilds time_worklogs without the customer_id
// column and its foreign key for SQLite, which cannot drop a column referenced
// by a foreign key in place.
func dropTimeWorklogCustomerSQLite(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin time_worklogs rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE time_worklogs_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			project_id INTEGER NOT NULL,
			user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			item_id INTEGER REFERENCES items(id) ON DELETE SET NULL,
			description TEXT NOT NULL,
			date INTEGER NOT NULL,
			start_time INTEGER NOT NULL,
			end_time INTEGER NOT NULL,
			duration_minutes INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			FOREIGN KEY (project_id) REFERENCES time_projects(id) ON DELETE CASCADE
		)`,
		`INSERT INTO time_worklogs_migration (id, project_id, user_id, item_id, description, date, start_time, end_time, duration_minutes, created_at, updated_at)
			SELECT id, project_id, user_id, item_id, description, date, start_time, end_time, duration_minutes, created_at, updated_at FROM time_worklogs`,
		`DROP TABLE time_worklogs`,
		`ALTER TABLE time_worklogs_migration RENAME TO time_worklogs`,
		`CREATE INDEX IF NOT EXISTS idx_time_worklogs_project_id ON time_worklogs(project_id)`,
		`CREATE INDEX IF NOT EXISTS idx_time_worklogs_date ON time_worklogs(date)`,
		`CREATE INDEX IF NOT EXISTS idx_time_worklogs_item_id ON time_worklogs(item_id)`,
		`CREATE INDEX IF NOT EXISTS idx_time_worklogs_user_id ON time_worklogs(user_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild time_worklogs: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit time_worklogs rebuild: %w", err)
	}
	return nil
}

// itemSearchIndexName is the PostgreSQL GIN index backing token-prefix item
// search. The index and the query must use the identical expression.
const itemSearchIndexName = "idx_items_search"

// itemSearchExpression is the exact text expression the PostgreSQL GIN index
// indexes. itemTextSearchPredicate in the repository reproduces it verbatim so
// the planner can use the index. Punctuation is collapsed to spaces because the
// default parser keeps hyphenated numbers ("2026-09-18") and dotted versions
// ("v1.2.3") as single tokens, which would not match the per-word terms the
// query builder emits.
const itemSearchExpression = `regexp_replace(ws_unaccent(coalesce(title,'') || ' ' || coalesce(description,'')), '[[:space:][:punct:]]+', ' ', 'g')`

// applyItemSearchFTS creates the SQLite FTS5 index over item title and
// description and rebuilds it from existing rows. External-content FTS keeps
// only the inverted index; the triggers keep it in sync with items.
func applyItemSearchFTS(db Database) error {
	statements := []string{
		`CREATE VIRTUAL TABLE IF NOT EXISTS items_fts USING fts5(
			title, description,
			content='items', content_rowid='id',
			tokenize='unicode61'
		)`,
		`CREATE TRIGGER IF NOT EXISTS items_fts_ai AFTER INSERT ON items BEGIN
			INSERT INTO items_fts(rowid, title, description)
			VALUES (new.id, new.title, new.description);
		END`,
		`CREATE TRIGGER IF NOT EXISTS items_fts_ad AFTER DELETE ON items BEGIN
			INSERT INTO items_fts(items_fts, rowid, title, description)
			VALUES ('delete', old.id, old.title, old.description);
		END`,
		// Only reindex when the indexed columns change; item updates touch
		// last_active_at and other columns far more often than the text.
		`CREATE TRIGGER IF NOT EXISTS items_fts_au AFTER UPDATE OF title, description ON items BEGIN
			INSERT INTO items_fts(items_fts, rowid, title, description)
			VALUES ('delete', old.id, old.title, old.description);
			INSERT INTO items_fts(rowid, title, description)
			VALUES (new.id, new.title, new.description);
		END`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return fmt.Errorf("item search FTS ddl: %w", err)
		}
	}
	// Idempotent: rebuilds the whole index from the content table, so a retry
	// after a partial failure (or a large upgrade) converges on the same state.
	if _, err := db.Exec(`INSERT INTO items_fts(items_fts) VALUES ('rebuild')`); err != nil {
		return fmt.Errorf("rebuild item search FTS index: %w", err)
	}
	return nil
}

// itemSearchUnaccentBody returns the SQL body of the immutable ws_unaccent
// wrapper: a schema-qualified unaccent call when the extension is available,
// otherwise a bare lower(). The extension can already be installed in a schema
// outside search_path (managed Postgres often keeps extensions in a dedicated
// schema), where CREATE EXTENSION IF NOT EXISTS is a no-op and the unqualified
// name does not resolve, so the call is qualified with the extension's actual
// schema. The single-argument form is used because the two-argument form would
// additionally need the 'unaccent' text-search dictionary on search_path.
func itemSearchUnaccentBody(db Database) string {
	if _, err := db.Exec(`CREATE EXTENSION IF NOT EXISTS unaccent`); err != nil {
		slog.Warn("unaccent extension unavailable; item search will not fold accents",
			slog.String("component", "database"), slog.Any("error", err))
		return "lower($1)"
	}
	var schema string
	if err := db.QueryRow(`
		SELECT n.nspname FROM pg_extension e
		JOIN pg_namespace n ON n.oid = e.extnamespace
		WHERE e.extname = 'unaccent'
	`).Scan(&schema); err != nil {
		slog.Warn("unaccent extension schema unresolved; item search will not fold accents",
			slog.String("component", "database"), slog.Any("error", err))
		return "lower($1)"
	}
	return fmt.Sprintf("lower(%s.unaccent($1))", pq.QuoteIdentifier(schema))
}

// applyItemSearchIndexPostgres builds the GIN index over item title and
// description. It is created concurrently so a large items table is not locked
// for the duration of the build. Accent folding is enabled when the unaccent
// extension is installable; otherwise the same immutable wrapper degrades to
// lowercasing only, keeping the index and query expressions identical.
func applyItemSearchIndexPostgres(db Database) error {
	body := itemSearchUnaccentBody(db)
	if _, err := db.Exec(`CREATE OR REPLACE FUNCTION ws_unaccent(text) RETURNS text
		LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $$ SELECT ` + body + ` $$`); err != nil {
		return fmt.Errorf("create ws_unaccent: %w", err)
	}

	// Drop an invalid leftover from a previously failed concurrent build;
	// CREATE INDEX CONCURRENTLY IF NOT EXISTS would otherwise keep it.
	var invalid int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relname = ? AND n.nspname = current_schema() AND NOT i.indisvalid
	`, itemSearchIndexName).Scan(&invalid); err != nil {
		return fmt.Errorf("check item search index: %w", err)
	}
	if invalid > 0 {
		if _, err := db.Exec(`DROP INDEX IF EXISTS ` + itemSearchIndexName); err != nil {
			return fmt.Errorf("drop invalid item search index: %w", err)
		}
	}

	indexSQL := fmt.Sprintf(
		`CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON items USING gin (to_tsvector('simple', %s))`,
		itemSearchIndexName, itemSearchExpression,
	)
	if _, err := db.Exec(indexSQL); err != nil {
		return fmt.Errorf("create item search index: %w", err)
	}
	return nil
}

// applyAssetReportsWorkspacePinned backfills form-mode asset reports that have
// no workspace and changes the asset_reports FKs so a workspace delete removes
// the report (CASCADE) and an item-type delete is refused (RESTRICT) instead of
// silently unpinning the report.
func applyAssetReportsWorkspacePinned(db Database) error {
	if err := backfillAssetReportWorkspaces(db); err != nil {
		return err
	}
	if db.GetDriverName() == driverPostgres {
		for _, constraint := range []string{"asset_reports_item_type_id_fkey", "asset_reports_workspace_id_fkey"} {
			if _, err := db.Exec(fmt.Sprintf("ALTER TABLE asset_reports DROP CONSTRAINT IF EXISTS %q", constraint)); err != nil {
				return fmt.Errorf("drop asset_reports constraint %s: %w", constraint, err)
			}
		}
		if _, err := db.Exec(`
			ALTER TABLE asset_reports
				ADD CONSTRAINT asset_reports_item_type_id_fkey FOREIGN KEY (item_type_id) REFERENCES item_types(id) ON DELETE RESTRICT,
				ADD CONSTRAINT asset_reports_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE`); err != nil {
			return fmt.Errorf("pin asset_reports FKs: %w", err)
		}
		return nil
	}
	return rebuildAssetReportsWorkspacePinned(db)
}

// backfillAssetReportWorkspaces pins every form-mode asset report that has no
// workspace to the portal's first served workspace. A report whose channel
// serves no workspace stays NULL and is rejected at runtime rather than
// deleted.
func backfillAssetReportWorkspaces(db Database) error {
	rows, err := db.Query(`
		SELECT ar.id, COALESCE(c.config, '{}')
		FROM asset_reports ar
		JOIN channels c ON c.id = ar.channel_id
		WHERE ar.run_mode = 'form' AND ar.workspace_id IS NULL
	`)
	if err != nil {
		return fmt.Errorf("list unpinned asset reports: %w", err)
	}
	type unpinned struct {
		id         int
		configJSON string
	}
	var pending []unpinned
	for rows.Next() {
		var row unpinned
		if err := rows.Scan(&row.id, &row.configJSON); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan unpinned asset report: %w", err)
		}
		pending = append(pending, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate unpinned asset reports: %w", err)
	}
	_ = rows.Close()

	for _, row := range pending {
		var cfg struct {
			PortalWorkspaceIDs []int `json:"portal_workspace_ids"`
		}
		if err := json.Unmarshal([]byte(row.configJSON), &cfg); err != nil {
			return fmt.Errorf("parse channel config for asset report %d: %w", row.id, err)
		}
		if len(cfg.PortalWorkspaceIDs) == 0 {
			slog.Warn("asset report has no workspace to pin; leaving it unpinned",
				"component", "migrations", "asset_report_id", row.id)
			continue
		}
		if _, err := db.ExecWrite(`UPDATE asset_reports SET workspace_id = ? WHERE id = ?`, cfg.PortalWorkspaceIDs[0], row.id); err != nil {
			return fmt.Errorf("pin asset report %d: %w", row.id, err)
		}
	}
	return nil
}

// rebuildAssetReportsWorkspacePinned rebuilds asset_reports for SQLite, which
// cannot alter a foreign-key action in place.
func rebuildAssetReportsWorkspacePinned(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin asset_reports rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE asset_reports_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			channel_id INTEGER NOT NULL,
			asset_set_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			description TEXT DEFAULT '',
			cql_query TEXT DEFAULT '',
			icon TEXT DEFAULT 'Table2',
			color TEXT DEFAULT '#6b7280',
			display_order INTEGER DEFAULT 0,
			is_active BOOLEAN DEFAULT TRUE,
			column_config TEXT DEFAULT NULL,
			visibility_group_ids TEXT DEFAULT NULL,
			visibility_org_ids TEXT DEFAULT NULL,
			run_mode TEXT NOT NULL DEFAULT 'direct',
			item_type_id INTEGER DEFAULT NULL,
			workspace_id INTEGER DEFAULT NULL,
			config TEXT DEFAULT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (channel_id) REFERENCES channels(id) ON DELETE CASCADE,
			FOREIGN KEY (asset_set_id) REFERENCES asset_management_sets(id) ON DELETE CASCADE,
			FOREIGN KEY (item_type_id) REFERENCES item_types(id) ON DELETE RESTRICT,
			FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
		)`,
		`INSERT INTO asset_reports_migration (id, channel_id, asset_set_id, name, description, cql_query, icon, color, display_order, is_active, column_config, visibility_group_ids, visibility_org_ids, run_mode, item_type_id, workspace_id, config, created_at, updated_at)
			SELECT id, channel_id, asset_set_id, name, description, cql_query, icon, color, display_order, is_active, column_config, visibility_group_ids, visibility_org_ids, run_mode, item_type_id, workspace_id, config, created_at, updated_at FROM asset_reports`,
		`DROP TABLE asset_reports`,
		`ALTER TABLE asset_reports_migration RENAME TO asset_reports`,
		`CREATE INDEX IF NOT EXISTS idx_asset_reports_channel_id ON asset_reports(channel_id)`,
		`CREATE INDEX IF NOT EXISTS idx_asset_reports_asset_set_id ON asset_reports(asset_set_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild asset_reports: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit asset_reports rebuild: %w", err)
	}
	return nil
}

// applyRequestTypeWorkspacePinned removes the implicit "first served
// workspace" fallback for request types. It backfills legacy NULL routes from
// the channel's configured workspaces and changes the workspace FK from
// ON DELETE SET NULL to ON DELETE CASCADE so deleting a workspace can never
// leave a route unpinned. A route whose channel serves no workspace is left
// NULL and rejected at runtime rather than deleted.
func applyRequestTypeWorkspacePinned(db Database) error {
	if err := backfillRequestTypeWorkspaces(db); err != nil {
		return err
	}
	if db.GetDriverName() == driverPostgres {
		var constraintName string
		err := db.QueryRow(`SELECT conname FROM pg_constraint
			WHERE conrelid = 'request_types'::regclass AND contype = 'f'
				AND pg_get_constraintdef(oid) LIKE '%workspace_id%'`).Scan(&constraintName)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("find request_types workspace constraint: %w", err)
		}
		if constraintName != "" {
			if _, err := db.Exec(fmt.Sprintf("ALTER TABLE request_types DROP CONSTRAINT %q", constraintName)); err != nil {
				return fmt.Errorf("drop request_types workspace constraint: %w", err)
			}
		}
		if _, err := db.Exec(`ALTER TABLE request_types ADD CONSTRAINT request_types_workspace_id_fkey
			FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE`); err != nil {
			return fmt.Errorf("cascade request_types workspace: %w", err)
		}
		return nil
	}
	return rebuildRequestTypesWorkspacePinned(db)
}

// backfillRequestTypeWorkspaces assigns a concrete workspace to every legacy
// NULL route that can have one. A single-workspace channel is unambiguous; a
// multi-workspace channel keeps today's behavior by pinning the first
// configured workspace. A route whose channel serves no workspace stays NULL
// and is rejected at runtime instead of being deleted.
func backfillRequestTypeWorkspaces(db Database) error {
	rows, err := db.Query(`
		SELECT rt.id, c.type, COALESCE(c.config, '{}')
		FROM request_types rt
		JOIN channels c ON c.id = rt.channel_id
		WHERE rt.workspace_id IS NULL
	`)
	if err != nil {
		return fmt.Errorf("list unpinned request types: %w", err)
	}
	type unpinned struct {
		id          int
		channelType string
		configJSON  string
	}
	var pending []unpinned
	for rows.Next() {
		var row unpinned
		if err := rows.Scan(&row.id, &row.channelType, &row.configJSON); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan unpinned request type: %w", err)
		}
		pending = append(pending, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate unpinned request types: %w", err)
	}
	_ = rows.Close()

	for _, row := range pending {
		var cfg struct {
			PortalWorkspaceIDs []int `json:"portal_workspace_ids"`
			FormWorkspaceIDs   []int `json:"form_workspace_ids"`
		}
		if err := json.Unmarshal([]byte(row.configJSON), &cfg); err != nil {
			return fmt.Errorf("parse channel config for request type %d: %w", row.id, err)
		}
		served := cfg.PortalWorkspaceIDs
		if row.channelType == "form" {
			served = cfg.FormWorkspaceIDs
		}
		if len(served) == 0 {
			slog.Warn("request type has no workspace to pin; leaving it unpinned",
				"component", "migrations", "request_type_id", row.id)
			continue
		}
		if _, err := db.ExecWrite(`UPDATE request_types SET workspace_id = ? WHERE id = ?`, served[0], row.id); err != nil {
			return fmt.Errorf("pin request type %d: %w", row.id, err)
		}
	}
	return nil
}

// rebuildRequestTypesWorkspacePinned rebuilds request_types for SQLite, which
// cannot alter a foreign-key action in place.
func rebuildRequestTypesWorkspacePinned(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin request_types rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE request_types_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			channel_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			description TEXT DEFAULT '',
			item_type_id INTEGER NOT NULL,
			icon TEXT DEFAULT 'FileText',
			color TEXT DEFAULT '#6b7280',
			display_order INTEGER DEFAULT 0,
			is_active BOOLEAN DEFAULT TRUE,
			config TEXT DEFAULT NULL,
			visibility_group_ids TEXT DEFAULT NULL,
			visibility_org_ids TEXT DEFAULT NULL,
			workspace_id INTEGER DEFAULT NULL,
			title_template TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT '',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (channel_id) REFERENCES channels(id) ON DELETE CASCADE,
			FOREIGN KEY (item_type_id) REFERENCES item_types(id) ON DELETE RESTRICT,
			FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE
		)`,
		`INSERT INTO request_types_migration (id, channel_id, name, description, item_type_id, icon, color, display_order, is_active, config, visibility_group_ids, visibility_org_ids, workspace_id, title_template, kind, created_at, updated_at)
			SELECT id, channel_id, name, description, item_type_id, icon, color, display_order, is_active, config, visibility_group_ids, visibility_org_ids, workspace_id, title_template, kind, created_at, updated_at FROM request_types`,
		`DROP TABLE request_types`,
		`ALTER TABLE request_types_migration RENAME TO request_types`,
		`CREATE INDEX IF NOT EXISTS idx_request_types_name ON request_types(name)`,
		`CREATE INDEX IF NOT EXISTS idx_request_types_display_order ON request_types(display_order)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild request_types: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit request_types rebuild: %w", err)
	}
	return nil
}

// checkEmailTrackingCompletedBackfill reports whether the completed_at backfill
// has nothing left to do. A fresh install (empty table) and an already-migrated
// database both return true, so the UPDATE only runs on an upgrade that still
// has legacy rows. The predicate mirrors the UPDATE exactly.
func checkEmailTrackingCompletedBackfill(db Database) (bool, error) {
	stale := "datetime('now', '-1 hour')"
	if db.GetDriverName() == driverPostgres {
		stale = "NOW() - INTERVAL '1 hour'"
	}
	var pending int
	err := db.QueryRow(`
		SELECT COUNT(*) FROM email_message_tracking
		WHERE completed_at IS NULL
		  AND rate_limited_at IS NULL
		  AND (item_id IS NOT NULL
		       OR comment_id IS NOT NULL
		       OR processed_at < ` + stale + `)
	`).Scan(&pending)
	if err != nil {
		return false, err
	}
	return pending == 0, nil
}

// checkNotificationDigestLinksMigration reports the migration as already
// applied when the digest template already renders the action URL. Trivially
// true on fresh installs, where the table is empty at migration time.
func checkNotificationDigestLinksMigration(db Database) (bool, error) {
	var stale int
	err := db.QueryRow(`
		SELECT COUNT(*) FROM notification_templates
		WHERE name = 'notification_batch' AND content NOT LIKE '%ActionURL%'
	`).Scan(&stale)
	if err != nil {
		return false, err
	}
	return stale == 0, nil
}

// notificationDigestLinksMigration rewrites the shipped digest template so the
// action URL the sender now provides becomes a clickable link. Each REPLACE is
// scoped to the exact shipped markup, so admin edits elsewhere survive and
// re-running is a no-op.
const notificationDigestLinksMigration = `
UPDATE notification_templates
SET content = REPLACE(
    REPLACE(
        content,
        '<div style="font-weight:600;font-size:14px;color:#0f172a;margin-bottom:4px;">{{.Title}}</div>',
        '<div style="font-weight:600;font-size:14px;color:#0f172a;margin-bottom:4px;">{{if .ActionURL}}<a href="{{.ActionURL}}" style="color:#0f172a;text-decoration:none;">{{.Title}}</a>{{else}}{{.Title}}{{end}}</div>'
    ),
    '<div style="font-size:12px;color:#9ca3af;margin-top:8px;">{{.FormattedTime}}</div>
</td>',
    '<div style="font-size:12px;color:#9ca3af;margin-top:8px;">{{.FormattedTime}}</div>{{if .ActionURL}}<div style="font-size:13px;margin-top:8px;"><a href="{{.ActionURL}}" style="color:#2874bb;text-decoration:underline;">View in Windshift</a></div>{{end}}
</td>'
)
WHERE name = 'notification_batch';
UPDATE notification_templates
SET text_body = REPLACE(
    text_body,
    '  {{.FormattedTime}}

{{end}}',
    '  {{.FormattedTime}}{{if .ActionURL}}
  View: {{.ActionURL}}{{end}}

{{end}}'
)
WHERE name = 'notification_batch';
`

// checkPortalReplyMarkdownMigration reports the migration as already applied
// when the portal reply template no longer renders raw {{.Content}}. Trivially
// true on fresh installs, where the table is empty at migration time.
func checkPortalReplyMarkdownMigration(db Database) (bool, error) {
	var stale int
	err := db.QueryRow(`
		SELECT COUNT(*) FROM notification_templates
		WHERE name = 'portal_reply' AND content LIKE '%{{.Content}}%'
	`).Scan(&stale)
	if err != nil {
		return false, err
	}
	return stale == 0, nil
}

// portalReplyMarkdownCSS styles the rendered Markdown block for email clients.
// Kept quote-free so it embeds cleanly in the migration's SQL string literal.
const portalReplyMarkdownCSS = `<style>
.ws-md p{margin:0 0 12px;}
.ws-md p:last-child{margin-bottom:0;}
.ws-md a{color:#2874bb;text-decoration:underline;}
.ws-md h1,.ws-md h2,.ws-md h3{margin:16px 0 8px;color:#0f172a;}
.ws-md ul,.ws-md ol{margin:0 0 12px;padding-left:22px;}
.ws-md li{margin:0 0 4px;}
.ws-md table{border-collapse:collapse;width:100%;margin:0 0 12px;}
.ws-md th,.ws-md td{border:1px solid #d1d5db;padding:6px 10px;text-align:left;vertical-align:top;}
.ws-md th{background:#f3f4f6;font-weight:600;}
.ws-md code{font-family:ui-monospace,monospace;font-size:13px;background:#f3f4f6;padding:1px 4px;border-radius:3px;}
.ws-md pre{background:#f3f4f6;padding:12px;border-radius:6px;overflow-x:auto;}
.ws-md pre code{background:none;padding:0;}
.ws-md blockquote{margin:0 0 12px;padding:0 12px;border-left:3px solid #d1d5db;color:#4b5563;}
</style>`

// portalReplyMarkdownMigration switches the shipped portal reply template to
// render Markdown as HTML, and injects the matching styles into templates that
// predate the shared shell's <style> block. Both statements are idempotent and
// scoped so admin edits elsewhere survive.
const portalReplyMarkdownMigration = `
UPDATE notification_templates
SET content = REPLACE(content, '<title>{{.Subject}}</title>', '<title>{{.Subject}}</title>` + portalReplyMarkdownCSS + `')
WHERE content LIKE '%<title>{{.Subject}}</title>%' AND content NOT LIKE '%ws-md table%';
UPDATE notification_templates
SET content = REPLACE(REPLACE(content, '{{.Content}}', '{{markdown .Content}}'), 'white-space:pre-wrap;', '')
WHERE name = 'portal_reply';
`

// checkTransactionalEmailCopyMigration reports the migration as already applied
// when no shipped template still carries the old copy. Trivially true on fresh
// installs, where the table is empty at migration time (templates are seeded
// afterwards).
func checkTransactionalEmailCopyMigration(db Database) (bool, error) {
	var stale int
	err := db.QueryRow(`
		SELECT COUNT(*) FROM notification_templates
		WHERE (name IN ('magic_link', 'approval_requested') AND (content LIKE '%valid for 15 minutes%' OR text_body LIKE '%valid for 15 minutes%'))
		   OR (name = 'email_verification' AND (content LIKE '%expires in 24 hours%' OR text_body LIKE '%expires in 24 hours%'))
		   OR (name = 'invitation' AND (content LIKE '%expires in 7 days%' OR text_body LIKE '%expires in 7 days%'))
		   OR (name = 'portal_reply' AND content LIKE '%please do not reply%')
	`).Scan(&stale)
	if err != nil {
		return false, err
	}
	return stale == 0, nil
}

// transactionalEmailCopyMigration rewrites the shipped transactional email copy
// in place. Each REPLACE targets only the exact phrase the default used to
// contain, so admin edits to other parts of a template survive and re-running is
// a no-op. Templates that no longer carry the phrase are left untouched.
const transactionalEmailCopyMigration = `
UPDATE notification_templates SET content = REPLACE(content, 'The link is valid for 15 minutes.', 'The link is valid for {{.ExpiresIn}}.'), text_body = REPLACE(text_body, 'The link is valid for 15 minutes:', 'The link is valid for {{.ExpiresIn}}:') WHERE name = 'magic_link';
UPDATE notification_templates SET content = REPLACE(content, 'The link is valid for 15 minutes.', 'The link is valid for {{.ExpiresIn}}.'), text_body = REPLACE(text_body, 'The link is valid for 15 minutes:', 'The link is valid for {{.ExpiresIn}}:') WHERE name = 'approval_requested';
UPDATE notification_templates SET content = REPLACE(content, 'This link expires in 24 hours.', 'This link expires in {{.ExpiresIn}}.'), text_body = REPLACE(text_body, 'This link expires in 24 hours.', 'This link expires in {{.ExpiresIn}}.') WHERE name = 'email_verification';
UPDATE notification_templates SET content = REPLACE(content, 'This invitation expires in 7 days.', 'This invitation expires in {{.ExpiresIn}}.'), text_body = REPLACE(text_body, 'This invitation expires in 7 days.', 'This invitation expires in {{.ExpiresIn}}.') WHERE name = 'invitation';
UPDATE notification_templates SET content = REPLACE(content, 'This is an automated email — please do not reply.', 'You''re receiving this because you have an open request with us.') WHERE name = 'portal_reply';
`

// viewSettingsToolsBackfillIDs lists the workspace tools ids as they existed
// when the migration shipped. The list is deliberately frozen: later id
// additions must not change what this one-time backfill does.
var viewSettingsToolsBackfillIDs = []string{
	"queue", "agents", "iterations", "milestones", "analytics", "actions", "pages",
}

// checkViewSettingsToolsBackfill reports the migration as already applied
// when no workspace-scope override lacks the tools ids — trivially true on
// fresh installs, where no board configuration rows exist yet.
func checkViewSettingsToolsBackfill(db Database) (bool, error) {
	rows, err := db.Query(
		`SELECT view_settings FROM board_configurations WHERE workspace_id IS NOT NULL AND view_settings IS NOT NULL`,
	)
	if err != nil {
		return false, fmt.Errorf("read board configuration view settings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false, fmt.Errorf("scan view settings: %w", err)
		}
		var settings struct {
			EnabledViews *[]string `json:"enabled_views"`
		}
		if err := json.Unmarshal([]byte(raw), &settings); err != nil {
			continue
		}
		if settings.EnabledViews == nil || len(*settings.EnabledViews) == 0 {
			continue
		}
		needsBackfill := !slices.ContainsFunc(*settings.EnabledViews, func(id string) bool {
			return slices.Contains(viewSettingsToolsBackfillIDs, id)
		})
		if needsBackfill {
			return false, nil
		}
	}
	return rows.Err() == nil, rows.Err()
}

// applyViewSettingsToolsBackfill appends the tools ids to workspace-scope
// view-visibility overrides that predate toggleable tools entries. Such
// overrides can only hold the six collection views; without the backfill the
// tools entries would read as deliberately disabled. Idempotent: rows that
// already name any tools id are left alone.
func applyViewSettingsToolsBackfill(db Database) error {
	rows, err := db.Query(
		`SELECT id, view_settings FROM board_configurations WHERE workspace_id IS NOT NULL AND view_settings IS NOT NULL`,
	)
	if err != nil {
		return fmt.Errorf("read board configuration view settings: %w", err)
	}
	defer rows.Close()

	type backfill struct {
		id   int
		next string
	}
	var updates []backfill
	for rows.Next() {
		var id int
		var raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return fmt.Errorf("scan view settings: %w", err)
		}
		var settings struct {
			EnabledViews *[]string `json:"enabled_views"`
		}
		if err := json.Unmarshal([]byte(raw), &settings); err != nil {
			// Unreadable legacy payload: read-side normalization already
			// tolerates it, so there is nothing to backfill.
			continue
		}
		if settings.EnabledViews == nil || len(*settings.EnabledViews) == 0 {
			continue
		}
		hasTools := slices.ContainsFunc(*settings.EnabledViews, func(id string) bool {
			return slices.Contains(viewSettingsToolsBackfillIDs, id)
		})
		if hasTools {
			continue
		}
		merged := append(slices.Clone(*settings.EnabledViews), viewSettingsToolsBackfillIDs...)
		out, err := json.Marshal(struct {
			EnabledViews []string `json:"enabled_views"`
		}{merged})
		if err != nil {
			return fmt.Errorf("marshal backfilled view settings: %w", err)
		}
		updates = append(updates, backfill{id: id, next: string(out)})
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate view settings: %w", err)
	}
	for _, u := range updates {
		if _, err := db.Exec(
			`UPDATE board_configurations SET view_settings = ? WHERE id = ?`, u.next, u.id,
		); err != nil {
			return fmt.Errorf("backfill view settings for configuration %d: %w", u.id, err)
		}
	}
	return nil
}

func applySQLiteEmailReplyOutboxPerRecipient(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin email_reply_outbox rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE email_reply_outbox_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			comment_id INTEGER NOT NULL,
			channel_id INTEGER NOT NULL,
			item_id INTEGER NOT NULL,
			to_email TEXT NOT NULL,
			to_name TEXT NOT NULL DEFAULT '',
			subject TEXT NOT NULL,
			html_body TEXT NOT NULL,
			text_body TEXT NOT NULL,
			message_id TEXT NOT NULL,
			in_reply_to TEXT NOT NULL DEFAULT '',
			references_json TEXT NOT NULL DEFAULT '[]',
			from_email TEXT NOT NULL,
			from_name TEXT NOT NULL DEFAULT '',
			attempt_count INTEGER NOT NULL DEFAULT 0,
			next_attempt_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			lease_owner TEXT,
			last_error TEXT,
			delivered_at DATETIME,
			discarded_at DATETIME,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (comment_id) REFERENCES comments(id) ON DELETE CASCADE,
			FOREIGN KEY (channel_id) REFERENCES channels(id) ON DELETE CASCADE,
			FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
		)`,
		`INSERT INTO email_reply_outbox_migration (
			id, comment_id, channel_id, item_id, to_email, to_name, subject, html_body, text_body,
			message_id, in_reply_to, references_json, from_email, from_name, attempt_count,
			next_attempt_at, lease_owner, last_error, delivered_at, discarded_at, created_at, updated_at
		)
		SELECT id, comment_id, channel_id, item_id, to_email, to_name, subject, html_body, text_body,
			message_id, in_reply_to, references_json, from_email, from_name, attempt_count,
			next_attempt_at, lease_owner, last_error, delivered_at, discarded_at, created_at, updated_at
		FROM email_reply_outbox`,
		`DROP TABLE email_reply_outbox`,
		`ALTER TABLE email_reply_outbox_migration RENAME TO email_reply_outbox`,
		`CREATE INDEX idx_email_reply_outbox_pending ON email_reply_outbox(delivered_at, next_attempt_at)`,
		`CREATE UNIQUE INDEX uq_email_reply_outbox_comment_recipient ON email_reply_outbox(comment_id, to_email)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild email_reply_outbox: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit email_reply_outbox rebuild: %w", err)
	}
	return nil
}

// applySQLiteSMSPlanChannelCheck rebuilds sms_engagement_plans with the
// channel CHECK constraint that mirrors sms_communications. SQLite cannot add
// a CHECK to an existing column in place, so rows are copied into a new table
// and swapped. Legacy rows whose channel is outside the enum (possible before
// backend validation existed) are normalized to the 'email' default rather
// than aborting startup.
func applySQLiteSMSPlanChannelCheck(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin sms_engagement_plans rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE sms_engagement_plans_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			stakeholder_id INTEGER NOT NULL,
			strategy TEXT NOT NULL DEFAULT '',
			frequency TEXT NOT NULL DEFAULT 'monthly' CHECK (frequency IN ('daily','weekly','biweekly','monthly','quarterly','annual','as_needed')),
			channel TEXT NOT NULL DEFAULT 'email' CHECK (channel IN ('email','phone','meeting','in_person','slack','teams','other')),
			status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('draft','active','paused','completed')),
			start_date DATETIME,
			end_date DATETIME,
			notes TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (stakeholder_id) REFERENCES sms_stakeholders(id) ON DELETE CASCADE
		)`,
		`INSERT INTO sms_engagement_plans_migration (
			id, stakeholder_id, strategy, frequency, channel, status, start_date, end_date, notes, created_at, updated_at
		)
		SELECT id, stakeholder_id, strategy, frequency,
			CASE WHEN channel IN ('email','phone','meeting','in_person','slack','teams','other') THEN channel ELSE 'email' END,
			status, start_date, end_date, notes, created_at, updated_at
		FROM sms_engagement_plans`,
		`DROP TABLE sms_engagement_plans`,
		`ALTER TABLE sms_engagement_plans_migration RENAME TO sms_engagement_plans`,
		`CREATE INDEX idx_sms_engagement_plans_stakeholder ON sms_engagement_plans(stakeholder_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild sms_engagement_plans: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit sms_engagement_plans rebuild: %w", err)
	}
	return nil
}

// applySQLiteSMSCampaignChannelWiden creates the notification-campaign tables
// and rebuilds sms_communications / sms_engagement_plans with the widened
// channel CHECK (letter, sms_text). SQLite cannot add a value to an existing
// column's CHECK in place, so rows are copied into new tables and swapped.
func applySQLiteSMSCampaignChannelWiden(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin sms campaign channel widen: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE IF NOT EXISTS sms_notification_campaigns (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			entity_type TEXT, entity_id INTEGER,
			channel TEXT NOT NULL DEFAULT 'email',
			scheduled_at DATETIME,
			due_by DATE,
			status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','scheduled','in_progress','completed','cancelled')),
			created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS sms_campaign_targets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			campaign_id INTEGER NOT NULL REFERENCES sms_notification_campaigns(id) ON DELETE CASCADE,
			node_id INTEGER NOT NULL REFERENCES sms_nodes(id) ON DELETE CASCADE,
			include_descendants BOOLEAN NOT NULL DEFAULT FALSE,
			UNIQUE (campaign_id, node_id)
		)`,
		`CREATE TABLE IF NOT EXISTS sms_notifications (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			campaign_id INTEGER NOT NULL REFERENCES sms_notification_campaigns(id) ON DELETE CASCADE,
			stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			node_id INTEGER REFERENCES sms_nodes(id) ON DELETE SET NULL,
			required_by DATE,
			status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','sent','read','acknowledged','failed','exempt')),
			channel TEXT NOT NULL DEFAULT '',
			sent_at DATETIME, acknowledged_at DATETIME,
			communication_id INTEGER REFERENCES sms_communications(id) ON DELETE SET NULL,
			notes TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (campaign_id, stakeholder_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_notifications_campaign ON sms_notifications(campaign_id, status)`,

		// Rebuild sms_communications with the widened channel enum.
		`CREATE TABLE sms_communications_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			channel TEXT NOT NULL DEFAULT 'email' CHECK (channel IN ('email','phone','meeting','in_person','slack','teams','letter','sms_text','other')),
			direction TEXT NOT NULL DEFAULT 'outbound' CHECK (direction IN ('outbound','inbound')),
			subject TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			sentiment TEXT CHECK (sentiment IS NULL OR sentiment IN ('positive','neutral','negative')),
			created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO sms_communications_migration (
			id, stakeholder_id, channel, direction, subject, body, sentiment, created_by, created_at
		)
		SELECT id, stakeholder_id,
			CASE WHEN channel IN ('email','phone','meeting','in_person','slack','teams','letter','sms_text','other') THEN channel ELSE 'other' END,
			direction, subject, body, sentiment, created_by, created_at
		FROM sms_communications`,
		`DROP TABLE sms_communications`,
		`ALTER TABLE sms_communications_migration RENAME TO sms_communications`,
		`CREATE INDEX idx_sms_communications_stakeholder ON sms_communications(stakeholder_id, created_at DESC)`,

		// Rebuild sms_engagement_plans with the widened channel enum.
		`CREATE TABLE sms_engagement_plans_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			strategy TEXT NOT NULL DEFAULT '',
			objective TEXT NOT NULL DEFAULT '',
			approach TEXT CHECK (approach IS NULL OR approach IN ('inform','consult','involve','collaborate','partner')),
			key_messages TEXT NOT NULL DEFAULT '',
			success_measures TEXT NOT NULL DEFAULT '',
			frequency TEXT NOT NULL DEFAULT 'monthly' CHECK (frequency IN ('daily','weekly','biweekly','monthly','quarterly','annual','as_needed')),
			channel TEXT NOT NULL DEFAULT 'email' CHECK (channel IN ('email','phone','meeting','in_person','slack','teams','letter','sms_text','other')),
			status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('draft','active','paused','completed')),
			entity_type TEXT,
			entity_id INTEGER,
			start_date DATETIME,
			end_date DATETIME,
			notes TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO sms_engagement_plans_migration (
			id, stakeholder_id, strategy, objective, approach, key_messages, success_measures, frequency, channel, status, entity_type, entity_id, start_date, end_date, notes, created_at, updated_at
		)
		SELECT id, stakeholder_id, strategy, objective, approach, key_messages, success_measures, frequency,
			CASE WHEN channel IN ('email','phone','meeting','in_person','slack','teams','letter','sms_text','other') THEN channel ELSE 'email' END,
			status, entity_type, entity_id, start_date, end_date, notes, created_at, updated_at
		FROM sms_engagement_plans`,
		`DROP TABLE sms_engagement_plans`,
		`ALTER TABLE sms_engagement_plans_migration RENAME TO sms_engagement_plans`,
		`CREATE INDEX idx_sms_engagement_plans_stakeholder ON sms_engagement_plans(stakeholder_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("sms campaign channel widen: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit sms campaign channel widen: %w", err)
	}
	return nil
}

// applySQLiteP3MPortfolioReport applies the OHP portfolio report migration on
// SQLite: the report columns and the seven new registers in one transaction,
// then the two table rebuilds (benefit type widening, change-calendar
// nullable weeks) which need foreign_keys toggled outside their transaction.
func applySQLiteP3MPortfolioReport(db Database) error {
	statements := []string{
		`ALTER TABLE p3m_projects ADD COLUMN business_owner_group TEXT`,
		`ALTER TABLE p3m_projects ADD COLUMN responsible_group TEXT`,
		`ALTER TABLE p3m_projects ADD COLUMN delivery_complexity TEXT`,
		`ALTER TABLE p3m_projects ADD COLUMN investment_type TEXT`,
		`ALTER TABLE p3m_projects ADD COLUMN portfolio_value TEXT`,
		`ALTER TABLE p3m_projects ADD COLUMN priority TEXT`,
		`ALTER TABLE p3m_projects ADD COLUMN is_ce_kpi INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE p3m_projects ADD COLUMN on_hold INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE p3m_projects ADD COLUMN on_hold_reason TEXT`,
		`ALTER TABLE p3m_programmes ADD COLUMN business_owner_group TEXT`,
		`ALTER TABLE p3m_programmes ADD COLUMN responsible_group TEXT`,
		`ALTER TABLE p3m_intakes ADD COLUMN responsible_group TEXT`,

		`CREATE TABLE IF NOT EXISTS p3m_rag_history (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entity_type TEXT NOT NULL CHECK (entity_type IN ('portfolio','programme','project')),
			entity_id INTEGER NOT NULL,
			rag_status TEXT NOT NULL CHECK (rag_status IN ('red','amber','green')),
			changed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			changed_by INTEGER REFERENCES users(id) ON DELETE SET NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_p3m_rag_history_entity ON p3m_rag_history(entity_type, entity_id, changed_at)`,

		`CREATE TABLE IF NOT EXISTS p3m_project_status_reports (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
			period TEXT NOT NULL,
			issue TEXT NOT NULL DEFAULT '',
			impact TEXT NOT NULL DEFAULT '',
			next_steps TEXT NOT NULL DEFAULT '',
			reported_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
			reported_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (project_id, period)
		)`,

		`CREATE TABLE IF NOT EXISTS p3m_change_calendar_group_impacts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entry_id INTEGER NOT NULL REFERENCES p3m_change_calendar_entries(id) ON DELETE CASCADE,
			business_group TEXT NOT NULL,
			impact_level INTEGER NOT NULL DEFAULT 3 CHECK (impact_level BETWEEN 0 AND 5),
			UNIQUE (entry_id, business_group)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_p3m_cal_group_impacts_entry ON p3m_change_calendar_group_impacts(entry_id)`,

		`CREATE TABLE IF NOT EXISTS p3m_change_capacity (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			business_group TEXT NOT NULL,
			month TEXT NOT NULL,
			posture TEXT NOT NULL DEFAULT 'proceed' CHECK (posture IN ('proceed','caution','pause','reduce')),
			notes TEXT,
			UNIQUE (business_group, month)
		)`,

		`CREATE TABLE IF NOT EXISTS p3m_elt_decisions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			portfolio_id INTEGER NOT NULL REFERENCES p3m_portfolios(id) ON DELETE CASCADE,
			project_id INTEGER REFERENCES p3m_projects(id) ON DELETE SET NULL,
			title TEXT NOT NULL,
			why TEXT NOT NULL DEFAULT '',
			decision_requested TEXT NOT NULL DEFAULT '',
			conditions_until_approved TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected','withdrawn')),
			decided_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
			decided_at DATETIME,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_p3m_elt_decisions_portfolio ON p3m_elt_decisions(portfolio_id, status)`,

		`CREATE TABLE IF NOT EXISTS p3m_portfolio_reports (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			portfolio_id INTEGER NOT NULL REFERENCES p3m_portfolios(id) ON DELETE CASCADE,
			period TEXT NOT NULL,
			executive_commentary TEXT NOT NULL DEFAULT '',
			key_pressures TEXT,
			delivery_confidence_pct REAL,
			confidence_lenses TEXT,
			programme_highlights TEXT,
			change_key_messages TEXT NOT NULL DEFAULT '',
			published_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
			published_at DATETIME,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (portfolio_id, period)
		)`,

		`CREATE TABLE IF NOT EXISTS p3m_reference_values (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			category TEXT NOT NULL,
			value TEXT NOT NULL,
			UNIQUE (category, value)
		)`,
	}
	if err := WithTx(db, func(tx Tx) error {
		for _, statement := range statements {
			if _, err := tx.ExecContext(context.Background(), statement); err != nil {
				return fmt.Errorf("p3m portfolio report columns/tables: %w", err)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := applySQLiteP3MPortfolioReportBenefitsRebuild(db); err != nil {
		return err
	}
	return applySQLiteP3MPortfolioReportChangeCalendarRebuild(db)
}

// applySQLiteP3MPortfolioReportBenefitsRebuild rebuilds p3m_benefits with the
// widened benefit_type CHECK (unspecified) and the three report-dimension
// columns. SQLite cannot alter a column CHECK in place, so rows are copied
// into a fresh table and swapped. Child tables keep their name-based FKs.
func applySQLiteP3MPortfolioReportBenefitsRebuild(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin p3m_benefits rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE p3m_benefits_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			project_id INTEGER REFERENCES p3m_projects(id) ON DELETE CASCADE,
			programme_id INTEGER REFERENCES p3m_programmes(id) ON DELETE CASCADE,
			title TEXT NOT NULL,
			benefit_type TEXT NOT NULL CHECK (benefit_type IN ('financial', 'non_financial', 'strategic', 'compliance', 'unspecified')),
			target_value REAL NOT NULL DEFAULT 0,
			unit_of_measure TEXT NOT NULL DEFAULT '',
			baseline_value REAL NOT NULL DEFAULT 0,
			target_realization_date DATE NOT NULL,
			owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
			measurement_method TEXT,
			measurement_frequency TEXT CHECK (measurement_frequency IN ('monthly', 'quarterly', 'annual', 'one_off')),
			status TEXT NOT NULL DEFAULT 'planned' CHECK (status IN ('planned', 'measuring', 'realised', 'shortfall', 'retired')),
			evidence TEXT,
			finance_validator_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			validation_status TEXT NOT NULL DEFAULT 'not_required' CHECK (validation_status IN ('not_required', 'pending', 'validated')),
			capability_ref TEXT,
			strategic_objective TEXT,
			benefit_category TEXT,
			business_owner_group TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			CHECK ((project_id IS NOT NULL AND programme_id IS NULL) OR (project_id IS NULL AND programme_id IS NOT NULL))
		)`,
		`INSERT INTO p3m_benefits_migration (
			id, project_id, programme_id, title, benefit_type, target_value, unit_of_measure, baseline_value,
			target_realization_date, owner_id, measurement_method, measurement_frequency, status, evidence,
			finance_validator_id, validation_status, capability_ref, created_at
		)
		SELECT id, project_id, programme_id, title, benefit_type, target_value, unit_of_measure, baseline_value,
			target_realization_date, owner_id, measurement_method, measurement_frequency, status, evidence,
			finance_validator_id, validation_status, capability_ref, created_at
		FROM p3m_benefits`,
		`DROP TABLE p3m_benefits`,
		`ALTER TABLE p3m_benefits_migration RENAME TO p3m_benefits`,
		`CREATE INDEX idx_p3m_benefits_project ON p3m_benefits(project_id)`,
		`CREATE INDEX idx_p3m_benefits_programme ON p3m_benefits(programme_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild p3m_benefits: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit p3m_benefits rebuild: %w", err)
	}
	return nil
}

// applySQLiteP3MPortfolioReportChangeCalendarRebuild rebuilds
// p3m_change_calendar_entries with nullable start/end weeks (undated entries
// are legal) and the widened 0..5 impact-level CHECK, adding the free-text
// category column. SQLite cannot drop NOT NULL in place, so rows are copied
// into a fresh table and swapped.
func applySQLiteP3MPortfolioReportChangeCalendarRebuild(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin p3m_change_calendar_entries rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE p3m_change_calendar_entries_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			entity_type TEXT CHECK (entity_type IN ('portfolio', 'programme', 'project')),
			entity_id INTEGER,
			activity TEXT NOT NULL,
			business_unit TEXT,
			start_week TEXT,
			end_week TEXT,
			impact_level INTEGER NOT NULL DEFAULT 3 CHECK (impact_level BETWEEN 0 AND 5),
			source TEXT NOT NULL DEFAULT 'local' CHECK (source IN ('corporate_project', 'corporate_activity', 'bau', 'local')),
			category TEXT,
			notes TEXT,
			created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO p3m_change_calendar_entries_migration (
			id, entity_type, entity_id, activity, business_unit, start_week, end_week, impact_level, source, notes, created_by, created_at, updated_at
		)
		SELECT id, entity_type, entity_id, activity, business_unit, start_week, end_week, impact_level, source, notes, created_by, created_at, updated_at
		FROM p3m_change_calendar_entries`,
		`DROP TABLE p3m_change_calendar_entries`,
		`ALTER TABLE p3m_change_calendar_entries_migration RENAME TO p3m_change_calendar_entries`,
		`CREATE INDEX idx_p3m_change_cal_weeks ON p3m_change_calendar_entries(start_week, end_week)`,
		`CREATE INDEX idx_p3m_change_cal_bu ON p3m_change_calendar_entries(business_unit)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild p3m_change_calendar_entries: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit p3m_change_calendar_entries rebuild: %w", err)
	}
	return nil
}

// applySQLiteEmailReplyOutboxConfirmation rebuilds email_reply_outbox with a
// nullable comment_id, a kind discriminator, and the partial unique indexes
// that keep replies and intake receipts idempotent (WI-1769). SQLite cannot
// drop a NOT NULL constraint in place, so the rows are copied into a fresh
// table and swapped. Existing rows are comment replies.
func applySQLiteEmailReplyOutboxConfirmation(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin email_reply_outbox confirmation rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE email_reply_outbox_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL DEFAULT 'reply',
			comment_id INTEGER,
			channel_id INTEGER NOT NULL,
			item_id INTEGER NOT NULL,
			to_email TEXT NOT NULL,
			to_name TEXT NOT NULL DEFAULT '',
			subject TEXT NOT NULL,
			html_body TEXT NOT NULL,
			text_body TEXT NOT NULL,
			message_id TEXT NOT NULL,
			in_reply_to TEXT NOT NULL DEFAULT '',
			references_json TEXT NOT NULL DEFAULT '[]',
			from_email TEXT NOT NULL,
			from_name TEXT NOT NULL DEFAULT '',
			reply_to_email TEXT NOT NULL DEFAULT '',
			reply_to_name TEXT NOT NULL DEFAULT '',
			attempt_count INTEGER NOT NULL DEFAULT 0,
			next_attempt_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			lease_owner TEXT,
			last_error TEXT,
			delivered_at DATETIME,
			discarded_at DATETIME,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (comment_id) REFERENCES comments(id) ON DELETE CASCADE,
			FOREIGN KEY (channel_id) REFERENCES channels(id) ON DELETE CASCADE,
			FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE
		)`,
		`INSERT INTO email_reply_outbox_migration (
			id, kind, comment_id, channel_id, item_id, to_email, to_name, subject, html_body, text_body,
			message_id, in_reply_to, references_json, from_email, from_name, reply_to_email, reply_to_name,
			attempt_count, next_attempt_at, lease_owner, last_error, delivered_at, discarded_at, created_at, updated_at
		)
		SELECT id, 'reply', comment_id, channel_id, item_id, to_email, to_name, subject, html_body, text_body,
			message_id, in_reply_to, references_json, from_email, from_name, reply_to_email, reply_to_name,
			attempt_count, next_attempt_at, lease_owner, last_error, delivered_at, discarded_at, created_at, updated_at
		FROM email_reply_outbox`,
		`DROP TABLE email_reply_outbox`,
		`ALTER TABLE email_reply_outbox_migration RENAME TO email_reply_outbox`,
		`CREATE INDEX idx_email_reply_outbox_pending ON email_reply_outbox(delivered_at, next_attempt_at)`,
		`CREATE UNIQUE INDEX uq_email_reply_outbox_comment_recipient ON email_reply_outbox(comment_id, to_email) WHERE comment_id IS NOT NULL`,
		`CREATE UNIQUE INDEX uq_email_reply_outbox_confirmation ON email_reply_outbox(item_id) WHERE kind = 'intake_confirmation'`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild email_reply_outbox for confirmations: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit email_reply_outbox confirmation rebuild: %w", err)
	}
	return nil
}

// applySQLiteItemHistoryPortalActors rebuilds item_history with a nullable
// user_id plus the actor_kind / actor_portal_customer_id columns. SQLite
// cannot drop a NOT NULL constraint in place, so the rows are copied into a
// fresh table and swapped. Existing rows all had a user actor, so they keep
// user_id and the default actor_kind 'user'.
func applySQLiteItemHistoryPortalActors(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin item_history rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE item_history_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			item_id INTEGER NOT NULL,
			user_id INTEGER,
			actor_kind TEXT NOT NULL DEFAULT 'user',
			actor_portal_customer_id INTEGER,
			changed_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			field_name TEXT NOT NULL,
			old_value TEXT,
			new_value TEXT,
			FOREIGN KEY (item_id) REFERENCES items(id) ON DELETE CASCADE,
			FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE RESTRICT,
			FOREIGN KEY (actor_portal_customer_id) REFERENCES portal_customers(id) ON DELETE SET NULL
		)`,
		`INSERT INTO item_history_migration (id, item_id, user_id, actor_kind, changed_at, field_name, old_value, new_value)
			SELECT id, item_id, user_id, 'user', changed_at, field_name, old_value, new_value FROM item_history`,
		`DROP TABLE item_history`,
		`ALTER TABLE item_history_migration RENAME TO item_history`,
		`CREATE INDEX idx_item_history_item_id_changed_at ON item_history(item_id, changed_at DESC)`,
		`CREATE INDEX idx_item_history_current_status_latest
			ON item_history(item_id, new_value, changed_at DESC)
			WHERE field_name = 'status_id'`,
		`CREATE INDEX idx_item_history_user_id ON item_history(user_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild item_history: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit item_history rebuild: %w", err)
	}

	return nil
}

func applySQLiteSSOAttributeMappingDefault(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin SSO provider rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE sso_providers_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			slug TEXT UNIQUE NOT NULL,
			name TEXT NOT NULL,
			provider_type TEXT NOT NULL DEFAULT 'oidc',
			enabled BOOLEAN DEFAULT FALSE,
			is_default BOOLEAN DEFAULT FALSE,
			issuer_url TEXT,
			client_id TEXT,
			client_secret_encrypted TEXT,
			scopes TEXT DEFAULT 'openid email profile',
			auto_provision_users BOOLEAN DEFAULT FALSE,
			require_verified_email BOOLEAN DEFAULT TRUE,
			attribute_mapping TEXT DEFAULT '{"email":"email","name":"name","given_name":"given_name","family_name":"family_name","username":"preferred_username","email_verified":"email_verified"}',
			saml_idp_metadata_url TEXT,
			saml_idp_sso_url TEXT,
			saml_idp_certificate TEXT,
			saml_sp_entity_id TEXT,
			saml_sign_requests BOOLEAN DEFAULT FALSE,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO sso_providers_migration (
			id, slug, name, provider_type, enabled, is_default,
			issuer_url, client_id, client_secret_encrypted, scopes,
			auto_provision_users, require_verified_email, attribute_mapping,
			saml_idp_metadata_url, saml_idp_sso_url, saml_idp_certificate,
			saml_sp_entity_id, saml_sign_requests, created_at, updated_at
		) SELECT
			id, slug, name, provider_type, enabled, is_default,
			issuer_url, client_id, client_secret_encrypted, scopes,
			auto_provision_users, require_verified_email, attribute_mapping,
			saml_idp_metadata_url, saml_idp_sso_url, saml_idp_certificate,
			saml_sp_entity_id, saml_sign_requests, created_at, updated_at
		FROM sso_providers`,
		`DROP TABLE sso_providers`,
		`ALTER TABLE sso_providers_migration RENAME TO sso_providers`,
		`CREATE INDEX idx_sso_providers_slug ON sso_providers(slug)`,
		`CREATE INDEX idx_sso_providers_enabled ON sso_providers(enabled)`,
		`CREATE INDEX idx_sso_providers_default ON sso_providers(is_default)`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild sso_providers: %w", err)
		}
	}

	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return fmt.Errorf("check foreign keys after SSO provider rebuild: %w", err)
	}
	if rows.Next() {
		var table, parent string
		var rowID any
		var foreignKeyID int
		if err := rows.Scan(&table, &rowID, &parent, &foreignKeyID); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read foreign key violation after SSO provider rebuild: %w", err)
		}
		_ = rows.Close()
		return fmt.Errorf("foreign key violation after SSO provider rebuild: table %s row %v references %s constraint %d", table, rowID, parent, foreignKeyID)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("check foreign keys after SSO provider rebuild: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close foreign key check after SSO provider rebuild: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit SSO provider rebuild: %w", err)
	}

	return nil
}

// checkIntakeSplitMigration reports whether the intake split has been applied.
func checkIntakeSplitMigration(db Database) (bool, error) {
	var tableCheck, trackingCol, itemsCol string
	if db.GetDriverName() == driverPostgres {
		tableCheck = pgTableCheck("intakes")
		trackingCol = pgColumnCheck("email_message_tracking", "intake_id")
		itemsCol = pgColumnCheck("items", "intake_id")
	} else {
		tableCheck = sqliteTableCheck("intakes")
		trackingCol = sqliteColumnCheck("email_message_tracking", "intake_id")
		itemsCol = sqliteColumnCheck("items", "intake_id")
	}
	for _, q := range []string{tableCheck, trackingCol, itemsCol} {
		var n int
		if err := db.QueryRow(q).Scan(&n); err != nil {
			return false, err
		}
		if n == 0 {
			return false, nil
		}
	}
	return true, nil
}

const intakesTableSQLite = `CREATE TABLE IF NOT EXISTS intakes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	mailbox_id INTEGER NOT NULL,
	folder TEXT NOT NULL DEFAULT 'INBOX',
	target_type TEXT NOT NULL,
	target_id INTEGER NOT NULL,
	request_type_id INTEGER,
	item_type_id INTEGER,
	rate_limit_per_hour INTEGER,
	processing_disposition TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'enabled',
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY (mailbox_id) REFERENCES channels(id) ON DELETE CASCADE
)`

const intakesTablePostgres = `CREATE TABLE IF NOT EXISTS intakes (
	id SERIAL PRIMARY KEY,
	mailbox_id INTEGER NOT NULL,
	folder TEXT NOT NULL DEFAULT 'INBOX',
	target_type TEXT NOT NULL,
	target_id INTEGER NOT NULL,
	request_type_id INTEGER,
	item_type_id INTEGER,
	rate_limit_per_hour INTEGER,
	processing_disposition TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'enabled',
	created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
	updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY (mailbox_id) REFERENCES channels(id) ON DELETE CASCADE
)`

const intakeStateTableSQLite = `CREATE TABLE IF NOT EXISTS email_intake_state (
	intake_id INTEGER PRIMARY KEY,
	last_uid INTEGER DEFAULT 0,
	uid_validity INTEGER DEFAULT 0,
	failed_message_uid INTEGER NOT NULL DEFAULT 0,
	failed_message_uid_validity INTEGER NOT NULL DEFAULT 0,
	failed_message_count INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY (intake_id) REFERENCES intakes(id) ON DELETE CASCADE
)`

const intakeStateTablePostgres = `CREATE TABLE IF NOT EXISTS email_intake_state (
	intake_id INTEGER PRIMARY KEY,
	last_uid INTEGER DEFAULT 0,
	uid_validity BIGINT DEFAULT 0,
	failed_message_uid INTEGER NOT NULL DEFAULT 0,
	failed_message_uid_validity BIGINT NOT NULL DEFAULT 0,
	failed_message_count INTEGER NOT NULL DEFAULT 0,
	created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY (intake_id) REFERENCES intakes(id) ON DELETE CASCADE
)`

// applyIntakeSplitMigration creates the intake tables, adds provenance columns,
// and mints one intake per existing email channel from its routing config. The
// legacy routing fields stay in the channel config but are no longer read; the
// watermark moves to the per-intake state.
func applyIntakeSplitMigration(db Database) error {
	statements := make([]string, 0, 7)
	if db.GetDriverName() == driverPostgres {
		statements = append(statements,
			intakesTablePostgres,
			intakeStateTablePostgres,
			`ALTER TABLE email_message_tracking ADD COLUMN IF NOT EXISTS intake_id INTEGER`,
			`ALTER TABLE items ADD COLUMN IF NOT EXISTS intake_id INTEGER`,
		)
	} else {
		statements = append(statements,
			intakesTableSQLite,
			intakeStateTableSQLite,
			`ALTER TABLE email_message_tracking ADD COLUMN intake_id INTEGER`,
			`ALTER TABLE items ADD COLUMN intake_id INTEGER`,
		)
	}
	statements = append(statements,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_intakes_mailbox_folder ON intakes(mailbox_id, folder)`,
		`CREATE INDEX IF NOT EXISTS idx_intakes_target ON intakes(target_type, target_id)`,
		`CREATE INDEX IF NOT EXISTS idx_items_intake_id ON items(intake_id)`,
	)
	for _, stmt := range statements {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("intake split ddl: %w", err)
		}
	}
	return backfillIntakesFromChannels(db)
}

// applyIntakeWorkspacePortalMigration reshapes intakes from the
// portal-XOR-workspace target into explicit workspace routing plus an optional
// portal link. Existing rows are preserved: workspace intakes keep their target
// workspace, and portal intakes keep the portal while gaining the workspace and
// item type their system Email request type already resolved. The apply is
// idempotent so a partial run can be retried without a transaction.
func applyIntakeWorkspacePortalMigration(db Database) error {
	pg := db.GetDriverName() == driverPostgres
	addColumn := func(column, typ string) error {
		if pg {
			if _, err := db.Exec(fmt.Sprintf("ALTER TABLE intakes ADD COLUMN IF NOT EXISTS %s %s", column, typ)); err != nil {
				return fmt.Errorf("add intakes.%s: %w", column, err)
			}
			return nil
		}
		exists, err := intakeColumnExists(db, column)
		if err != nil {
			return err
		}
		if exists {
			return nil
		}
		if _, err := db.Exec(fmt.Sprintf("ALTER TABLE intakes ADD COLUMN %s %s", column, typ)); err != nil {
			return fmt.Errorf("add intakes.%s: %w", column, err)
		}
		return nil
	}

	for _, col := range []struct{ name, typ string }{
		{"workspace_id", "INTEGER"},
		{"portal_channel_id", "INTEGER"},
		{"status_reason", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumn(col.name, col.typ); err != nil {
			return err
		}
	}

	if err := backfillIntakeWorkspacePortal(db); err != nil {
		return err
	}

	if _, err := db.Exec(`DROP INDEX IF EXISTS idx_intakes_target`); err != nil {
		return fmt.Errorf("drop idx_intakes_target: %w", err)
	}
	for _, column := range []string{"target_type", "target_id"} {
		exists, err := intakeColumnExists(db, column)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		if _, err := db.Exec("ALTER TABLE intakes DROP COLUMN " + column); err != nil {
			return fmt.Errorf("drop intakes.%s: %w", column, err)
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_intakes_portal ON intakes(portal_channel_id)`); err != nil {
		return fmt.Errorf("create idx_intakes_portal: %w", err)
	}
	return nil
}

// checkIntakeWorkspacePortalMigration reports whether the reshape is complete:
// the new columns exist and the legacy target columns are gone. A partial run
// leaves it false so the apply is retried instead of stamped.
func checkIntakeWorkspacePortalMigration(db Database) (bool, error) {
	workspace, err := intakeColumnExists(db, "workspace_id")
	if err != nil {
		return false, err
	}
	portal, err := intakeColumnExists(db, "portal_channel_id")
	if err != nil {
		return false, err
	}
	targetType, err := intakeColumnExists(db, "target_type")
	if err != nil {
		return false, err
	}
	targetID, err := intakeColumnExists(db, "target_id")
	if err != nil {
		return false, err
	}
	return workspace && portal && !targetType && !targetID, nil
}

func intakeColumnExists(db Database, column string) (bool, error) {
	var count int
	query := sqliteColumnCheck("intakes", column)
	if db.GetDriverName() == driverPostgres {
		query = pgColumnCheck("intakes", column)
	}
	if err := db.QueryRow(query).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// backfillIntakeWorkspacePortal copies the legacy target into the new columns.
// Workspace intakes keep their workspace; portal intakes keep the portal and
// inherit the workspace and item type of the portal's system Email request
// type. Rows that cannot be resolved are parked as needs_attention rather than
// silently dropped or routed somewhere wrong.
func backfillIntakeWorkspacePortal(db Database) error {
	rows, err := db.Query(`SELECT id, target_type, target_id FROM intakes`)
	if err != nil {
		return fmt.Errorf("list intakes for workspace/portal backfill: %w", err)
	}
	type legacyIntake struct {
		id         int
		targetType string
		targetID   int
	}
	var legacy []legacyIntake
	for rows.Next() {
		var in legacyIntake
		if err := rows.Scan(&in.id, &in.targetType, &in.targetID); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan intake for workspace/portal backfill: %w", err)
		}
		legacy = append(legacy, in)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate intakes for workspace/portal backfill: %w", err)
	}
	_ = rows.Close()

	for _, in := range legacy {
		switch in.targetType {
		case "workspace":
			if _, err := db.ExecWrite(`UPDATE intakes SET workspace_id = ? WHERE id = ?`, in.targetID, in.id); err != nil {
				return fmt.Errorf("backfill workspace intake %d: %w", in.id, err)
			}
		case "portal":
			workspaceID, itemTypeID, ok := migrationLegacyPortalRouting(db, in.targetID)
			if !ok {
				if _, err := db.ExecWrite(`
					UPDATE intakes
					SET portal_channel_id = ?, status = 'needs_attention',
					    status_reason = 'Portal no longer resolves a workspace; re-point this intake'
					WHERE id = ?
				`, in.targetID, in.id); err != nil {
					return fmt.Errorf("flag portal intake %d: %w", in.id, err)
				}
				continue
			}
			if _, err := db.ExecWrite(`
				UPDATE intakes
				SET portal_channel_id = ?, workspace_id = ?, item_type_id = COALESCE(item_type_id, ?)
				WHERE id = ?
			`, in.targetID, workspaceID, itemTypeID, in.id); err != nil {
				return fmt.Errorf("backfill portal intake %d: %w", in.id, err)
			}
		default:
			if _, err := db.ExecWrite(`
				UPDATE intakes SET status = 'needs_attention',
					status_reason = 'Unknown legacy intake target; re-point this intake'
				WHERE id = ?
			`, in.id); err != nil {
				return fmt.Errorf("flag legacy intake %d: %w", in.id, err)
			}
		}
	}
	return nil
}

// migrationLegacyPortalRouting resolves the workspace and item type a legacy
// portal intake was routing to, preferring the portal's system Email request
// type and falling back to the portal's single served workspace default.
func migrationLegacyPortalRouting(db Database, portalID int) (workspaceID, itemTypeID int, ok bool) {
	var rtWorkspace, rtItemType sql.NullInt64
	err := db.QueryRow(`
		SELECT workspace_id, item_type_id FROM request_types
		WHERE channel_id = ? AND kind = 'email'
		ORDER BY id
		LIMIT 1
	`, portalID).Scan(&rtWorkspace, &rtItemType)
	if err == nil && rtWorkspace.Valid && rtItemType.Valid {
		return int(rtWorkspace.Int64), int(rtItemType.Int64), true
	}

	var configJSON string
	if err := db.QueryRow(`SELECT COALESCE(config, '{}') FROM channels WHERE id = ?`, portalID).Scan(&configJSON); err != nil {
		return 0, 0, false
	}
	var cfg struct {
		PortalWorkspaceIDs []int `json:"portal_workspace_ids"`
	}
	if json.Unmarshal([]byte(configJSON), &cfg) != nil || len(cfg.PortalWorkspaceIDs) != 1 {
		return 0, 0, false
	}
	itemType, err := migrationDefaultItemTypeForWorkspace(db, cfg.PortalWorkspaceIDs[0])
	if err != nil {
		return 0, 0, false
	}
	return cfg.PortalWorkspaceIDs[0], itemType, true
}

func migrationDefaultItemTypeForWorkspace(db Database, workspaceID int) (int, error) {
	var itemTypeID int
	err := db.QueryRow(`
		SELECT cs.default_item_type_id FROM configuration_sets cs
		INNER JOIN workspace_configuration_sets wcs ON cs.id = wcs.configuration_set_id
		INNER JOIN configuration_set_item_types csit
			ON csit.configuration_set_id = cs.id AND csit.item_type_id = cs.default_item_type_id
		WHERE wcs.workspace_id = ? AND cs.default_item_type_id IS NOT NULL
		ORDER BY cs.is_default DESC
		LIMIT 1
	`, workspaceID).Scan(&itemTypeID)
	if err != nil {
		err = db.QueryRow(`
			SELECT csit.item_type_id FROM configuration_set_item_types csit
			INNER JOIN workspace_configuration_sets wcs ON wcs.configuration_set_id = csit.configuration_set_id
			WHERE wcs.workspace_id = ?
			ORDER BY csit.item_type_id
			LIMIT 1
		`, workspaceID).Scan(&itemTypeID)
	}
	if err != nil {
		err = db.QueryRow(`SELECT id FROM item_types WHERE is_default = true ORDER BY id LIMIT 1`).Scan(&itemTypeID)
	}
	return itemTypeID, err
}

// backfillIntakesFromChannels creates one intake per inbound email channel and
// copies the channel's watermark into the new per-intake state so no mail is
// refetched.
func backfillIntakesFromChannels(db Database) error {
	rows, err := db.Query(`
		SELECT id, COALESCE(config, '{}') FROM channels
		WHERE type = 'email' AND direction = 'inbound'
	`)
	if err != nil {
		return fmt.Errorf("list email channels for intake backfill: %w", err)
	}
	type created struct {
		channelID int
		intakeID  int
	}
	var createdIntakes []created
	for rows.Next() {
		var channelID int
		var configJSON string
		if err := rows.Scan(&channelID, &configJSON); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan email channel for intake backfill: %w", err)
		}
		var cfg struct {
			EmailConnectedPortalID     *int   `json:"email_connected_portal_id"`
			EmailWorkspaceID           int    `json:"email_workspace_id"`
			EmailItemTypeID            *int   `json:"email_item_type_id"`
			EmailMailbox               string `json:"email_mailbox"`
			EmailRateLimitPerHour      *int   `json:"email_rate_limit_per_hour"`
			EmailProcessingDisposition string `json:"email_processing_disposition"`
			EmailMarkAsRead            bool   `json:"email_mark_as_read"`
			EmailDeleteAfterProcess    bool   `json:"email_delete_after_process"`
		}
		if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
			continue
		}

		var targetType string
		var targetID int
		var itemTypeID *int
		switch {
		case cfg.EmailConnectedPortalID != nil:
			targetType = "portal"
			targetID = *cfg.EmailConnectedPortalID
		case cfg.EmailWorkspaceID > 0:
			targetType = "workspace"
			targetID = cfg.EmailWorkspaceID
			itemTypeID = cfg.EmailItemTypeID
		default:
			continue
		}
		folder := cfg.EmailMailbox
		if folder == "" {
			folder = "INBOX"
		}
		disposition := cfg.EmailProcessingDisposition
		if disposition == "" {
			switch {
			case cfg.EmailDeleteAfterProcess:
				disposition = "delete"
			case cfg.EmailMarkAsRead:
				disposition = "mark_read"
			default:
				disposition = "leave"
			}
		}

		var intakeID int
		err := db.QueryRow(`
			INSERT INTO intakes (
				mailbox_id, folder, target_type, target_id, request_type_id, item_type_id,
				rate_limit_per_hour, processing_disposition, status, created_at, updated_at
			) VALUES (?, ?, ?, ?, NULL, ?, ?, ?, 'enabled', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
			RETURNING id
		`, channelID, folder, targetType, targetID, itemTypeID, cfg.EmailRateLimitPerHour, disposition).Scan(&intakeID)
		if err != nil {
			_ = rows.Close()
			return fmt.Errorf("create intake for channel %d: %w", channelID, err)
		}
		createdIntakes = append(createdIntakes, created{channelID: channelID, intakeID: intakeID})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate email channels for intake backfill: %w", err)
	}
	_ = rows.Close()

	for _, c := range createdIntakes {
		if _, err := db.ExecWrite(`
			INSERT INTO email_intake_state (
				intake_id, last_uid, uid_validity,
				failed_message_uid, failed_message_uid_validity, failed_message_count,
				created_at, updated_at
			)
			SELECT ?, last_uid, uid_validity,
			       failed_message_uid, failed_message_uid_validity, failed_message_count,
			       CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
			FROM email_channel_state WHERE channel_id = ?
			ON CONFLICT(intake_id) DO NOTHING
		`, c.intakeID, c.channelID); err != nil {
			return fmt.Errorf("copy channel %d watermark to intake %d: %w", c.channelID, c.intakeID, err)
		}
	}

	// Provenance for already-ingested mail: attribute historical rows to the
	// single intake that now represents their channel.
	if _, err := db.ExecWrite(`
		UPDATE email_message_tracking SET intake_id = (
			SELECT i.id FROM intakes i WHERE i.mailbox_id = email_message_tracking.channel_id ORDER BY i.id LIMIT 1
		)
		WHERE intake_id IS NULL AND channel_id IN (SELECT id FROM channels WHERE type = 'email')
	`); err != nil {
		return fmt.Errorf("backfill tracking intake_id: %w", err)
	}
	if _, err := db.ExecWrite(`
		UPDATE items SET intake_id = (
			SELECT i.id FROM intakes i WHERE i.mailbox_id = items.channel_id ORDER BY i.id LIMIT 1
		)
		WHERE intake_id IS NULL AND channel_id IN (SELECT id FROM channels WHERE type = 'email')
	`); err != nil {
		return fmt.Errorf("backfill item intake_id: %w", err)
	}
	return nil
}

func (m Migration) checksum(driver string) string {
	var body string
	switch driver {
	case driverSQLite:
		body = m.SQLite
	case driverPostgres:
		body = m.Postgres
	}
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// runPendingMigrations applies catalog entries that aren't yet stamped in
// schema_migrations. For each pending migration: if its backend-specific
// Check predicate reports the effect is already present, the row is stamped
// without re-running the DDL (retroactive backfill); otherwise the DDL runs
// inside a transaction that ends with the stamp INSERT so the pair is
// atomic.
//
// Errors abort startup. There is no log-and-continue.
func runPendingMigrations(db Database, catalog []Migration) error {
	driver := db.GetDriverName()

	applied, err := loadAppliedMigrations(db)
	if err != nil {
		return fmt.Errorf("load applied migrations: %w", err)
	}

	for _, m := range catalog {
		if checksum, ok := applied[m.Version]; ok {
			expected := m.checksum(driver)
			if checksum != "" && checksum != expected && !m.ReconcileChecksum && !m.acceptsSuperseded(checksum) {
				return fmt.Errorf(
					"migration %s (%s): checksum mismatch: stored %s, expected %s",
					m.Version, m.Name, checksum, expected,
				)
			}
			// Backfill an unstamped row and bring recognized historical or
			// intentionally mutable checksums forward to the current value.
			if checksum != expected {
				if _, err := db.Exec(
					"UPDATE schema_migrations SET name = ?, checksum = ? WHERE version = ?",
					m.Name, expected, m.Version,
				); err != nil {
					return fmt.Errorf("migration %s (%s): restamp checksum: %w", m.Version, m.Name, err)
				}
			}
			continue
		}
		if err := applyMigration(db, driver, m); err != nil {
			return fmt.Errorf("migration %s (%s): %w", m.Version, m.Name, err)
		}
	}
	return nil
}

func loadAppliedMigrations(db Database) (map[string]string, error) {
	rows, err := db.Query("SELECT version, checksum FROM schema_migrations")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := map[string]string{}
	for rows.Next() {
		var version, checksum string
		if err := rows.Scan(&version, &checksum); err != nil {
			return nil, err
		}
		out[version] = checksum
	}
	return out, rows.Err()
}

func applyMigration(db Database, driver string, m Migration) error {
	var checkSQL, body string
	var check func(Database) (bool, error)
	var apply func(Database) error
	switch driver {
	case driverSQLite:
		checkSQL, check, body, apply = m.CheckSQLite, m.CheckSQLiteFn, m.SQLite, m.ApplySQLite
	case driverPostgres:
		checkSQL, check, body, apply = m.CheckPostgres, m.CheckPostgresFn, m.Postgres, m.ApplyPostgres
	default:
		return fmt.Errorf("unknown driver %q", driver)
	}

	// Migration is a no-op on this backend — stamp without running anything.
	if body == "" {
		return stampMigration(db, m, driver)
	}

	// Retroactive backfill: if the effect is already present, stamp without
	// re-running. Migrations with no Check always run.
	if check != nil {
		alreadyApplied, err := check(db)
		if err != nil {
			return fmt.Errorf("check: %w", err)
		}
		if alreadyApplied {
			return stampMigration(db, m, driver)
		}
	} else if checkSQL != "" {
		var count int
		if err := db.QueryRow(checkSQL).Scan(&count); err != nil {
			return fmt.Errorf("check: %w", err)
		}
		if count > 0 {
			return stampMigration(db, m, driver)
		}
	}
	if apply != nil {
		if err := apply(db); err != nil {
			return fmt.Errorf("apply: %w", err)
		}
		return stampMigration(db, m, driver)
	}

	return WithTx(db, func(tx Tx) error {
		if _, err := tx.Exec(body); err != nil {
			return fmt.Errorf("apply: %w", err)
		}
		_, err := tx.Exec(
			"INSERT INTO schema_migrations(version, name, checksum) VALUES(?, ?, ?)",
			m.Version, m.Name, m.checksum(driver),
		)
		return err
	})
}

func stampMigration(db Database, m Migration, driver string) error {
	_, err := db.Exec(
		"INSERT INTO schema_migrations(version, name, checksum) VALUES(?, ?, ?)",
		m.Version, m.Name, m.checksum(driver),
	)
	return err
}

// applySQLiteQueuesCollectionScope rebuilds queues with a nullable
// workspace_id so a collection that spans multiple workspaces can own saved
// views, and adds the collection-scope index. A collection scope is keyed by
// collection_id alone; workspace_id only identifies the workspace default
// view. SQLite cannot drop a NOT NULL constraint in place, so the rows are
// copied into a fresh table and swapped.
func applySQLiteQueuesCollectionScope(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin queues scope rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := []string{
		`CREATE TABLE queues_scope_rebuild (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			workspace_id INTEGER,
			collection_id INTEGER,
			name TEXT NOT NULL,
			ql_query TEXT NOT NULL,
			filter_state TEXT,
			position INTEGER NOT NULL DEFAULT 0,
			created_by INTEGER,
			builtin_key TEXT,
			is_hidden BOOLEAN NOT NULL DEFAULT false,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (workspace_id) REFERENCES workspaces(id) ON DELETE CASCADE,
			FOREIGN KEY (collection_id) REFERENCES collections(id) ON DELETE CASCADE,
			FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL
		)`,
		`INSERT INTO queues_scope_rebuild (id, workspace_id, collection_id, name, ql_query, filter_state, position, created_by, builtin_key, is_hidden, created_at, updated_at)
			SELECT id, workspace_id, collection_id, name, ql_query, filter_state, position, created_by, builtin_key, is_hidden, created_at, updated_at FROM queues`,
		`DROP TABLE queues`,
		`ALTER TABLE queues_scope_rebuild RENAME TO queues`,
		`CREATE INDEX IF NOT EXISTS idx_queues_workspace_scope ON queues(workspace_id, collection_id, position)`,
		`CREATE INDEX IF NOT EXISTS idx_queues_collection_scope ON queues(collection_id, position)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_queues_ws_builtin ON queues(workspace_id, builtin_key) WHERE collection_id IS NULL AND builtin_key IS NOT NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_queues_coll_builtin ON queues(collection_id, builtin_key) WHERE collection_id IS NOT NULL AND builtin_key IS NOT NULL`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("rebuild queues for collection scope: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit queues scope rebuild: %w", err)
	}
	return nil
}

// checkSMSRegisterV2SQLite reports whether the SMS register v2 migration's
// effect is fully present: sms_stakeholders carries external_id and all
// relationship-entity tables exist. Fresh installs get everything from the
// schema files, so this stamps them as applied.
func checkSMSRegisterV2SQLite(db Database) (bool, error) {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('sms_stakeholders') WHERE name = 'external_id'`).Scan(&count); err != nil || count == 0 {
		return false, err
	}
	return sqliteAllTablesCheck(
		"sms_engagement_plan_stakeholders", "sms_commitments", "sms_grievances", "sms_decisions",
		"sms_stakeholder_groups", "sms_stakeholder_group_members", "sms_stakeholder_links",
		"sms_ownership_transfers", "sms_pilot_baselines",
	)(db)
}

// checkSMSRegisterV2Postgres is the Postgres twin of checkSMSRegisterV2SQLite.
func checkSMSRegisterV2Postgres(db Database) (bool, error) {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM information_schema.columns WHERE table_name = 'sms_stakeholders' AND column_name = 'external_id'`).Scan(&count); err != nil || count == 0 {
		return false, err
	}
	return pgAllTablesCheck(
		"sms_engagement_plan_stakeholders", "sms_commitments", "sms_grievances", "sms_decisions",
		"sms_stakeholder_groups", "sms_stakeholder_group_members", "sms_stakeholder_links",
		"sms_ownership_transfers", "sms_pilot_baselines",
	)(db)
}

// applySQLiteSMSRegisterV2 rebuilds sms_stakeholders with the register v2
// columns (SQLite cannot add a CHECK to an existing column in place), maps
// legacy relationship_status values onto the five-point scale, upgrades
// engagement plans and issues, creates the relationship-entity tables, and
// seeds the permission split. IDs are preserved so every referencing row stays
// valid; smsRegisterV2Statements returns the DDL/DML statements applied by
// applySQLiteSMSRegisterV2, in order.
func smsRegisterV2Statements() []string {
	return []string{
		`CREATE TABLE sms_stakeholders_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			external_id TEXT UNIQUE,
			name TEXT NOT NULL,
			title TEXT NOT NULL DEFAULT '',
			organization TEXT NOT NULL DEFAULT '',
			email TEXT NOT NULL DEFAULT '',
			phone TEXT NOT NULL DEFAULT '',
			stakeholder_type TEXT CHECK (stakeholder_type IS NULL OR stakeholder_type IN ('mana_whenua','elected_member','government_agency','regional_authority','regulatory_partner','infrastructure_partner','business','developer','business_association','strategic_supplier','utility_provider','community_organisation','industry_group','advocacy_group','educational_institution','major_landowner','project_stakeholder','other')),
			category TEXT NOT NULL DEFAULT '',
			tier TEXT NOT NULL DEFAULT 'tier_3' CHECK (tier IN ('tier_1','tier_2','tier_3','tier_4')),
			business_unit TEXT NOT NULL DEFAULT '',
			role_classification TEXT NOT NULL DEFAULT 'support' CHECK (role_classification IN ('key','decision_maker','support','influencer','observer')),
			influence_level INTEGER NOT NULL DEFAULT 3 CHECK (influence_level BETWEEN 1 AND 5),
			interest_level INTEGER NOT NULL DEFAULT 3 CHECK (interest_level BETWEEN 1 AND 5),
			interests TEXT NOT NULL DEFAULT '',
			engagement_status TEXT NOT NULL DEFAULT 'passive' CHECK (engagement_status IN ('passive','engaged','active','disengaged')),
			lifecycle_stage TEXT NOT NULL DEFAULT 'onboarding' CHECK (lifecycle_stage IN ('onboarding','active','retained','exited')),
			relationship_status TEXT NOT NULL DEFAULT 'neutral' CHECK (relationship_status IN ('advocate','supportive','neutral','concerned','opposed')),
			trust_level TEXT CHECK (trust_level IS NULL OR trust_level IN ('very_high','high','moderate','low','critical')),
			risk_rating TEXT CHECK (risk_rating IS NULL OR risk_rating IN ('low','medium','high','critical')),
			communication_preferences TEXT NOT NULL DEFAULT '',
			owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			backup_owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			executive_sponsor_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			last_engagement_at DATETIME,
			next_engagement_at DATETIME,
			info_classification TEXT NOT NULL DEFAULT 'internal' CHECK (info_classification IN ('public','internal','confidential','restricted')),
			consent_status TEXT NOT NULL DEFAULT 'not_required' CHECK (consent_status IN ('not_required','granted','declined','withdrawn','unknown')),
			retention_category TEXT NOT NULL DEFAULT '',
			last_reviewed_at DATETIME,
			review_cadence TEXT NOT NULL DEFAULT 'quarterly' CHECK (review_cadence IN ('monthly','quarterly','semi_annual','annual')),
			location_lat REAL,
			location_lon REAL,
			location_text TEXT NOT NULL DEFAULT '',
			custom_fields TEXT NOT NULL DEFAULT '{}',
			notes TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO sms_stakeholders_migration (
			id, name, title, organization, email, phone, role_classification, influence_level, interest_level, interests,
			engagement_status, lifecycle_stage, relationship_status, communication_preferences, owner_user_id, custom_fields, notes, created_at, updated_at
		)
		SELECT id, name, title, organization, email, phone, role_classification, influence_level, interest_level, interests,
			engagement_status, lifecycle_stage,
			CASE relationship_status WHEN 'positive' THEN 'supportive' WHEN 'tense' THEN 'concerned' ELSE relationship_status END,
			communication_preferences, owner_user_id, custom_fields, notes, created_at, updated_at
		FROM sms_stakeholders`,
		`DROP TABLE sms_stakeholders`,
		`ALTER TABLE sms_stakeholders_migration RENAME TO sms_stakeholders`,
		`CREATE INDEX IF NOT EXISTS idx_sms_stakeholders_classification ON sms_stakeholders(role_classification)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_stakeholders_owner ON sms_stakeholders(owner_user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_stakeholders_tier ON sms_stakeholders(tier)`,
		// Engagement plan upgrade (Std §14).
		`ALTER TABLE sms_engagement_plans ADD COLUMN objective TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE sms_engagement_plans ADD COLUMN approach TEXT CHECK (approach IS NULL OR approach IN ('inform','consult','involve','collaborate','partner'))`,
		`ALTER TABLE sms_engagement_plans ADD COLUMN key_messages TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE sms_engagement_plans ADD COLUMN success_measures TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE sms_engagement_plans ADD COLUMN entity_type TEXT`,
		`ALTER TABLE sms_engagement_plans ADD COLUMN entity_id INTEGER`,
		`CREATE TABLE IF NOT EXISTS sms_engagement_plan_stakeholders (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			plan_id INTEGER NOT NULL REFERENCES sms_engagement_plans(id) ON DELETE CASCADE,
			stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			UNIQUE (plan_id, stakeholder_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_plan_stakeholders_stakeholder ON sms_engagement_plan_stakeholders(stakeholder_id)`,
		// Migrate existing per-stakeholder plans into single-member plans.
		// (INSERT OR IGNORE: SQLite's parser rejects ON CONFLICT after a
		// SELECT ... FROM source.)
		`INSERT OR IGNORE INTO sms_engagement_plan_stakeholders (plan_id, stakeholder_id) SELECT id, stakeholder_id FROM sms_engagement_plans`,
		// Issue/risk category taxonomy (Std §15).
		`ALTER TABLE sms_issues ADD COLUMN category TEXT NOT NULL DEFAULT 'other' CHECK (category IN ('relationship','reputation','delivery','communication','dependency','knowledge_loss','commitment','other'))`,
		`ALTER TABLE sms_issues ADD COLUMN escalation_path TEXT NOT NULL DEFAULT ''`,
		// Relationship entities.
		`CREATE TABLE IF NOT EXISTS sms_commitments (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			direction TEXT NOT NULL DEFAULT 'from_them' CHECK (direction IN ('from_us','from_them','mutual')),
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			owner_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			due_date DATETIME,
			status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','in_progress','at_risk','completed','cancelled')),
			escalated BOOLEAN NOT NULL DEFAULT false,
			escalation_level INTEGER NOT NULL DEFAULT 0,
			source_communication_id INTEGER REFERENCES sms_communications(id) ON DELETE SET NULL,
			linked_issue_id INTEGER REFERENCES sms_issues(id) ON DELETE SET NULL,
			notes TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_commitments_stakeholder ON sms_commitments(stakeholder_id)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_commitments_due ON sms_commitments(due_date)`,
		`CREATE TABLE IF NOT EXISTS sms_grievances (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			category TEXT NOT NULL DEFAULT '',
			severity TEXT NOT NULL DEFAULT 'medium' CHECK (severity IN ('low','medium','high','critical')),
			status TEXT NOT NULL DEFAULT 'received' CHECK (status IN ('received','acknowledged','investigating','responded','closed')),
			escalated BOOLEAN NOT NULL DEFAULT false,
			escalation_level INTEGER NOT NULL DEFAULT 0,
			acknowledged_at DATETIME,
			response_due_at DATETIME,
			response TEXT NOT NULL DEFAULT '',
			resolution TEXT NOT NULL DEFAULT '',
			created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_grievances_stakeholder ON sms_grievances(stakeholder_id)`,
		`CREATE TABLE IF NOT EXISTS sms_decisions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			title TEXT NOT NULL,
			decision TEXT NOT NULL DEFAULT '',
			context TEXT NOT NULL DEFAULT '',
			decided_at DATETIME,
			decided_by_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			entity_type TEXT,
			entity_id INTEGER,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_decisions_stakeholder ON sms_decisions(stakeholder_id)`,
		`CREATE TABLE IF NOT EXISTS sms_stakeholder_groups (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL UNIQUE,
			description TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS sms_stakeholder_group_members (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			group_id INTEGER NOT NULL REFERENCES sms_stakeholder_groups(id) ON DELETE CASCADE,
			stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			UNIQUE (group_id, stakeholder_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_group_members_stakeholder ON sms_stakeholder_group_members(stakeholder_id)`,
		`CREATE TABLE IF NOT EXISTS sms_stakeholder_links (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			target_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			relation_type TEXT NOT NULL DEFAULT '',
			notes TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE (source_id, target_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_links_target ON sms_stakeholder_links(target_id)`,
		`CREATE TABLE IF NOT EXISTS sms_ownership_transfers (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			stakeholder_id INTEGER NOT NULL REFERENCES sms_stakeholders(id) ON DELETE CASCADE,
			from_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			to_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			reason TEXT NOT NULL DEFAULT '',
			history_reviewed BOOLEAN NOT NULL DEFAULT false,
			risks_reviewed BOOLEAN NOT NULL DEFAULT false,
			commitments_reviewed BOOLEAN NOT NULL DEFAULT false,
			notes TEXT NOT NULL DEFAULT '',
			completed_at DATETIME,
			created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sms_transfers_stakeholder ON sms_ownership_transfers(stakeholder_id)`,
		`CREATE TABLE IF NOT EXISTS sms_pilot_baselines (
			metric_key TEXT PRIMARY KEY,
			baseline_value REAL,
			target_value REAL,
			set_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)`,
		// Permission split: sms.view stays read; writes move to sms.manage.
		`INSERT OR IGNORE INTO permissions (permission_key, permission_name, description, scope) VALUES ('sms.manage', 'Manage SMS Module', 'Can create and modify Stakeholder Management System records', 'global')`,
		`INSERT OR IGNORE INTO permissions (permission_key, permission_name, description, scope) VALUES ('sms.sensitive.view', 'View Sensitive SMS Data', 'Can view restricted stakeholder fields and communications in the SMS module', 'global')`,
	}
}

// applySQLiteSMSRegisterV2 rebuilds sms_stakeholders with the register v2
// columns (SQLite cannot add a CHECK to an existing column in place), maps
// legacy relationship_status values onto the five-point scale, upgrades
// engagement plans and issues, creates the relationship-entity tables, and
// seeds the permission split. IDs are preserved so every referencing row stays
// valid; foreign_keys is disabled for the rebuild window only.
func applySQLiteSMSRegisterV2(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin sms_stakeholders rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statements := smsRegisterV2Statements()
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("apply sms register v2: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit sms_stakeholders rebuild: %w", err)
	}
	return nil
}

// srmBusinessIDStatements rebuilds srm_suppliers so the legacy nzbn column
// (carrying a 9-digit CHECK) becomes a vendor-neutral business_id with no
// format constraint. IDs are preserved so every referencing row (contacts,
// contracts, metrics, disputes, ...) stays valid.
func srmBusinessIDStatements() []string {
	return []string{
		`CREATE TABLE srm_suppliers_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			company_name TEXT NOT NULL,
			business_id TEXT UNIQUE,
			tax_id_number TEXT UNIQUE,
			website TEXT DEFAULT '',
			tier TEXT NOT NULL DEFAULT 'tier_3' CHECK (tier IN ('tier_1','tier_2','tier_3','tier_4')),
			relationship_state TEXT NOT NULL DEFAULT 'registered' CHECK (relationship_state IN ('registered','segmented','planning_ready','implementation_ready','kicked_off','jbp_formalised','monitoring_active','closed')),
			is_active BOOLEAN NOT NULL DEFAULT true,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO srm_suppliers_migration (id, company_name, business_id, tax_id_number, website, tier, relationship_state, is_active, created_at, updated_at)
			SELECT id, company_name, nzbn, tax_id_number, website, tier, relationship_state, is_active, created_at, updated_at FROM srm_suppliers`,
		`DROP TABLE srm_suppliers`,
		`ALTER TABLE srm_suppliers_migration RENAME TO srm_suppliers`,
	}
}

// applySQLiteSRMBusinessID renames srm_suppliers.nzbn to business_id for
// pre-existing SQLite databases by rebuilding the table (a plain RENAME
// COLUMN would keep the legacy 9-digit CHECK constraint). foreign_keys is
// disabled for the rebuild window only.
func applySQLiteSRMBusinessID(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin srm_suppliers rebuild: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, statement := range srmBusinessIDStatements() {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("apply srm business_id rename: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit srm_suppliers rebuild: %w", err)
	}
	return nil
}

// p3mLifecycleStageRemap rewrites the legacy four-stage values into the
// proportional lifecycle keys (BRD §5.2).
const p3mLegacyStageCase = `CASE current_stage WHEN 'initiation' THEN 'front_door' WHEN 'planning' THEN 'proposal' WHEN 'execution' THEN 'implement_deliver' WHEN 'closure' THEN 'close' ELSE current_stage END`

// p3mConfigurableLifecycleStatements rebuilds p3m_projects and
// p3m_stage_gate_reviews without the legacy stage CHECK constraints, adds the
// work_type/external_ref/template_id columns, creates the lifecycle config
// tables, and seeds the default stages and gate templates. Runs with
// foreign_keys disabled (toggled by applySQLiteP3MConfigurableLifecycle).
func p3mConfigurableLifecycleStatements() []string {
	return []string{
		`CREATE TABLE p3m_projects_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			portfolio_id INTEGER REFERENCES p3m_portfolios(id) ON DELETE CASCADE,
			programme_id INTEGER REFERENCES p3m_programmes(id) ON DELETE SET NULL,
			title TEXT NOT NULL,
			description TEXT DEFAULT '',
			manager_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			time_project_id INTEGER REFERENCES time_projects(id) ON DELETE SET NULL,
			work_type TEXT,
			external_ref TEXT UNIQUE,
			current_stage TEXT NOT NULL DEFAULT 'front_door',
			budget_approved REAL NOT NULL DEFAULT 0,
			budget_actual REAL NOT NULL DEFAULT 0,
			progress_percent INTEGER NOT NULL DEFAULT 0 CHECK (progress_percent BETWEEN 0 AND 100),
			start_date DATE,
			target_completion_date DATE,
			rag_status TEXT NOT NULL DEFAULT 'green' CHECK (rag_status IN ('red', 'amber', 'green')),
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO p3m_projects_new (id, portfolio_id, programme_id, title, description, manager_id, time_project_id, current_stage, budget_approved, budget_actual, progress_percent, start_date, target_completion_date, rag_status, created_at, updated_at)
			SELECT id, portfolio_id, programme_id, title, description, manager_id, time_project_id, current_stage, budget_approved, budget_actual, progress_percent, start_date, target_completion_date, rag_status, created_at, updated_at FROM p3m_projects`,
		`DROP TABLE p3m_projects`,
		`ALTER TABLE p3m_projects_new RENAME TO p3m_projects`,
		`CREATE INDEX IF NOT EXISTS idx_p3m_projects_portfolio ON p3m_projects(portfolio_id)`,
		`CREATE INDEX IF NOT EXISTS idx_p3m_projects_programme ON p3m_projects(programme_id)`,
		`CREATE INDEX IF NOT EXISTS idx_p3m_projects_time_project_id ON p3m_projects(time_project_id)`,
		"UPDATE p3m_projects SET current_stage = " + p3mLegacyStageCase,
		`UPDATE p3m_stage_gate_reviews SET from_stage = CASE from_stage WHEN 'initiation' THEN 'front_door' WHEN 'planning' THEN 'proposal' WHEN 'execution' THEN 'implement_deliver' WHEN 'closure' THEN 'close' ELSE from_stage END`,
		`UPDATE p3m_stage_gate_reviews SET to_stage = CASE to_stage WHEN 'initiation' THEN 'front_door' WHEN 'planning' THEN 'proposal' WHEN 'execution' THEN 'implement_deliver' WHEN 'closure' THEN 'close' ELSE to_stage END`,
		`CREATE TABLE IF NOT EXISTS p3m_lifecycle_stages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			stage_key TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			description TEXT DEFAULT '',
			sort_order INTEGER NOT NULL UNIQUE,
			is_entry INTEGER NOT NULL DEFAULT 0,
			is_exit INTEGER NOT NULL DEFAULT 0,
			gate_required INTEGER NOT NULL DEFAULT 1,
			skippable INTEGER NOT NULL DEFAULT 1,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS p3m_stage_gate_templates (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			from_stage_key TEXT,
			to_stage_key TEXT NOT NULL REFERENCES p3m_lifecycle_stages(stage_key) ON DELETE RESTRICT,
			mandatory INTEGER NOT NULL DEFAULT 1,
			work_type TEXT,
			required_artifacts TEXT DEFAULT '[]',
			description TEXT DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`CREATE INDEX IF NOT EXISTS idx_p3m_gate_templates_to ON p3m_stage_gate_templates(to_stage_key, enabled)`,
		`CREATE TABLE p3m_stage_gate_reviews_new (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
			from_stage TEXT NOT NULL,
			to_stage TEXT NOT NULL,
			template_id INTEGER REFERENCES p3m_stage_gate_templates(id) ON DELETE SET NULL,
			passed BOOLEAN NOT NULL DEFAULT false,
			reviewer_id INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
			review_date DATE,
			comments TEXT DEFAULT '',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`,
		`INSERT INTO p3m_stage_gate_reviews_new (id, project_id, from_stage, to_stage, passed, reviewer_id, review_date, comments, created_at)
			SELECT id, project_id, from_stage, to_stage, passed, reviewer_id, review_date, comments, created_at FROM p3m_stage_gate_reviews`,
		`DROP TABLE p3m_stage_gate_reviews`,
		`ALTER TABLE p3m_stage_gate_reviews_new RENAME TO p3m_stage_gate_reviews`,
		`CREATE INDEX IF NOT EXISTS idx_p3m_stage_gates_project ON p3m_stage_gate_reviews(project_id)`,
		`CREATE TABLE IF NOT EXISTS p3m_project_stage_skips (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			project_id INTEGER NOT NULL REFERENCES p3m_projects(id) ON DELETE CASCADE,
			stage_key TEXT NOT NULL REFERENCES p3m_lifecycle_stages(stage_key) ON DELETE RESTRICT,
			reason TEXT NOT NULL,
			decided_by INTEGER NOT NULL,
			decided_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			UNIQUE(project_id, stage_key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_p3m_stage_skips_project ON p3m_project_stage_skips(project_id)`,
		`INSERT OR IGNORE INTO p3m_lifecycle_stages (stage_key, name, description, sort_order, is_entry, is_exit, gate_required, skippable, enabled) VALUES
			('front_door', 'Idea / Front Door', 'Intake and initial assessment of the idea or request.', 0, 1, 0, 0, 0, 1),
			('proposal', 'Proposal', 'Business proposal with indicative cost and strategic alignment.', 1, 0, 0, 1, 1, 1),
			('define_planning', 'Define / Planning', 'Detailed definition, planning and baseline approval.', 2, 0, 0, 1, 0, 1),
			('implement_deliver', 'Implement / Deliver & Monitor', 'Delivery execution with monitoring against the baseline.', 3, 0, 0, 1, 0, 1),
			('close', 'Close', 'Delivery acceptance and financial close-out.', 4, 0, 0, 1, 0, 1),
			('benefits_realisation', 'Benefits Realisation', 'Post-implementation review and benefit tracking to target.', 5, 0, 1, 1, 1, 1)`,
		`INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Front Door assessment', 'front_door', 'proposal', 1, NULL, '[{"name":"Classification","required":true},{"name":"Initial assessment","required":true}]', 'Mandatory intake gate: classify the idea and record the initial assessment.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Front Door assessment' AND from_stage_key IS 'front_door' AND to_stage_key = 'proposal')`,
		`INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Governance go/no-go', 'proposal', 'define_planning', 1, NULL, '[{"name":"Governance go/no-go decision","required":true},{"name":"Financial endorsement","required":true}]', 'Governance go/no-go with financial endorsement before detailed planning.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Governance go/no-go' AND from_stage_key IS 'proposal' AND to_stage_key = 'define_planning')`,
		`INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Baseline & sponsor approval', 'define_planning', 'implement_deliver', 1, NULL, '[{"name":"Approved baseline","required":true},{"name":"Sponsor approval","required":true}]', 'Baseline (scope/schedule/cost) approved by the sponsor before delivery starts.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Baseline & sponsor approval' AND from_stage_key IS 'define_planning' AND to_stage_key = 'implement_deliver')`,
		`INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Delivery acceptance & financial close-out', 'implement_deliver', 'close', 1, NULL, '[{"name":"Delivery acceptance","required":true},{"name":"Financial close-out","required":true}]', 'Delivered scope accepted and finances closed out before closure.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Delivery acceptance & financial close-out' AND from_stage_key IS 'implement_deliver' AND to_stage_key = 'close')`,
		`INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Post-implementation review (PIR)', 'close', 'benefits_realisation', 1, NULL, '[{"name":"PIR report","required":true}]', 'Mandatory-but-skippable PIR gate into benefits realisation; projects may remain at Close when the skip is recorded.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Post-implementation review (PIR)' AND from_stage_key IS 'close' AND to_stage_key = 'benefits_realisation')`,
		`INSERT INTO p3m_stage_gate_templates (name, from_stage_key, to_stage_key, mandatory, work_type, required_artifacts, description)
			SELECT 'Return for information', 'proposal', 'front_door', 0, NULL, '[]', 'Optional return-to-intake path when a proposal needs more information.'
			WHERE NOT EXISTS (SELECT 1 FROM p3m_stage_gate_templates WHERE name = 'Return for information' AND from_stage_key IS 'proposal' AND to_stage_key = 'front_door')`,
	}
}

// applySQLiteP3MConfigurableLifecycle migrates pre-existing SQLite databases
// to the configurable P3M lifecycle. The two table rebuilds require
// foreign_keys disabled for the window, so it follows the raw-connection
// pattern of applySQLiteSRMBusinessID.
func applySQLiteP3MConfigurableLifecycle(db Database) (retErr error) {
	sqliteDB, ok := db.(*SQLiteDB)
	if !ok {
		return fmt.Errorf("expected SQLite database, got %T", db)
	}

	ctx := context.Background()
	conn, err := sqliteDB.writeConn.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire SQLite write connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var foreignKeysEnabled bool
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeysEnabled); err != nil {
		return fmt.Errorf("read foreign_keys pragma: %w", err)
	}
	if foreignKeysEnabled {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return fmt.Errorf("disable foreign keys: %w", err)
		}
		defer func() {
			if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); retErr == nil && err != nil {
				retErr = fmt.Errorf("restore foreign keys: %w", err)
			}
		}()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin p3m lifecycle migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, statement := range p3mConfigurableLifecycleStatements() {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("apply p3m configurable lifecycle: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit p3m lifecycle migration: %w", err)
	}
	return nil
}
