package svc

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/pressly/goose/v3"
)

// gameSoftDeleteResidueCleanupMigration is 0039: after the games deletion path switched to hard
// delete (Unscoped), physically purge the existing soft-deleted game rows of the 0024/0026 family.
// games.game_id and games.alias_name are physical unique indexes that include soft-deleted rows; tombstone rows
// occupying index slots make recreation of a same-named game fail with a duplicate-key 500 (proven in production: after deleting
// e2e_walkthrough_tmp, recreation reported an idx_games_game_id conflict). Pure DELETE,
// no schema changes, idempotent; skip when the table/column is missing.
func gameSoftDeleteResidueCleanupMigration() *goose.Migration {
	return goose.NewGoMigration(39,
		&goose.GoFunc{RunDB: migrateGameSoftDeleteResidue},
		nil,
	)
}

// migrateGameSoftDeleteResidue is the 0039 migration body (extracted for direct testing).
func migrateGameSoftDeleteResidue(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.Game{}) {
		return nil
	}
	if !db.Migrator().HasColumn(&model.Game{}, "DeletedAt") {
		return nil
	}
	if err := db.Exec("DELETE FROM games WHERE deleted_at IS NOT NULL").Error; err != nil {
		return fmt.Errorf("migrate: 0039 purge soft-deleted rows from games: %w", err)
	}
	return nil
}

// incidentTablesMigration is 0040: incident report system batch 1 (docs/design/
// incident-reports.md) — create incident_categories + incidents tables (HasTable
// check then CreateTable, the 0019/0038 new-table pattern, no legacy constraint-name drift) + add
// category_id/subcategory columns to bugs (HasColumn+AddColumn, the 0025 add-column pattern) +
// seed the default seven category rows (uncategorized fallback + six functional domains, idempotent by slug, insert only when missing;
// existing rows are not rewritten).
func incidentTablesMigration() *goose.Migration {
	return goose.NewGoMigration(40,
		&goose.GoFunc{RunDB: migrateIncidentTables},
		nil,
	)
}

// migrateIncidentTables is the 0040 migration body (extracted for direct testing).
func migrateIncidentTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	m := db.Migrator()
	if !m.HasTable(&model.IncidentCategory{}) {
		if err := m.CreateTable(&model.IncidentCategory{}); err != nil {
			return fmt.Errorf("migrate: 0040 create incident_categories: %w", err)
		}
	}
	if !m.HasTable(&model.Incident{}) {
		if err := m.CreateTable(&model.Incident{}); err != nil {
			return fmt.Errorf("migrate: 0040 create incidents: %w", err)
		}
	}
	// Databases missing the bugs table (multiGame fanout replay onto game databases) skip this whole section: no empty shell
	if m.HasTable(&model.Bug{}) {
		for _, col := range []string{"CategoryID", "Subcategory"} {
			if !m.HasColumn(&model.Bug{}, col) {
				if err := m.AddColumn(&model.Bug{}, col); err != nil {
					return fmt.Errorf("migrate: 0040 add bugs.%s: %w", col, err)
				}
			}
		}
	}
	if err := model.SeedIncidentCategories(ctx, db); err != nil {
		return fmt.Errorf("migrate: 0040 seed incident categories: %w", err)
	}
	return nil
}

// reportDistributionMigration is 0041: incident report system batch 4 (docs/design/
// incident-reports.md §2.4/§2.5) — create incident_reports + external_tokens
// tables (HasTable check then CreateTable; new tables have no legacy constraint-name drift) + add the
// level/source/ref_type/ref_id/scope columns to messages (HasColumn+AddColumn, 0025
// pattern; legacy level rows backfilled to info) + add the kind column to task_schedules (backfilled to function,
// all existing rows are of the function shape). Schedule row seeding stays out of the migration: before the Manager supports kind
// routing (batch 4c), inserted rows would be mis-dispatched to the placeholder function_id and land in dead_letter.
func reportDistributionMigration() *goose.Migration {
	return goose.NewGoMigration(41,
		&goose.GoFunc{RunDB: migrateReportDistribution},
		nil,
	)
}

// migrateReportDistribution is the 0041 migration body (extracted for direct testing).
func migrateReportDistribution(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	m := db.Migrator()
	if !m.HasTable(&model.IncidentReport{}) {
		if err := m.CreateTable(&model.IncidentReport{}); err != nil {
			return fmt.Errorf("migrate: 0041 create incident_reports: %w", err)
		}
	}
	if !m.HasTable(&model.ExternalToken{}) {
		if err := m.CreateTable(&model.ExternalToken{}); err != nil {
			return fmt.Errorf("migrate: 0041 create external_tokens: %w", err)
		}
	}
	// Databases missing the table (multiGame fanout replay onto game databases) skip this whole section: no empty shell
	if m.HasTable(&model.Message{}) {
		for _, col := range []string{"Level", "Source", "RefType", "RefID", "Scope"} {
			if !m.HasColumn(&model.Message{}, col) {
				if err := m.AddColumn(&model.Message{}, col); err != nil {
					return fmt.Errorf("migrate: 0041 add messages.%s: %w", col, err)
				}
			}
		}
		// level backfill: the ADD COLUMN default only covers new rows; this UPDATE is the cross-driver safety net for existing rows
		if err := db.WithContext(ctx).Exec(
			"UPDATE messages SET level = ? WHERE level IS NULL OR level = ''",
			model.MessageLevelInfo,
		).Error; err != nil {
			return fmt.Errorf("migrate: 0041 backfill messages.level: %w", err)
		}
	}
	if m.HasTable(&model.TaskSchedule{}) {
		if !m.HasColumn(&model.TaskSchedule{}, "Kind") {
			if err := m.AddColumn(&model.TaskSchedule{}, "Kind"); err != nil {
				return fmt.Errorf("migrate: 0041 add task_schedules.kind: %w", err)
			}
		}
		if err := db.WithContext(ctx).Exec(
			"UPDATE task_schedules SET kind = ? WHERE kind IS NULL OR kind = ''",
			model.ScheduleKindFunction,
		).Error; err != nil {
			return fmt.Errorf("migrate: 0041 backfill task_schedules.kind: %w", err)
		}
	}
	return nil
}

// externalTokenScopeColumnsMigration is 0066: bind external incident tokens to a
// game/env allow surface (AUD-036) — add game_allowlist/env_allowlist
// columns to external_tokens (JSON arrays). NULL in both columns on existing rows = unrestricted, matching current behavior (backward compatible);
// the AddColumn add-column pattern (0025/0043/0053); missing-table skip (fanout replay onto databases without the
// table neither errors nor creates empty shells).
func externalTokenScopeColumnsMigration() *goose.Migration {
	return goose.NewGoMigration(66,
		&goose.GoFunc{RunDB: migrateExternalTokenScopeColumns},
		nil,
	)
}

// migrateExternalTokenScopeColumns is the 0066 migration body (extracted for direct testing).
func migrateExternalTokenScopeColumns(ctx context.Context, sqlDB *sql.DB) error {
	_ = ctx
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	// Databases missing the table (multiGame fanout replay onto game databases) skip this whole section: no empty shell
	if !db.Migrator().HasTable(&model.ExternalToken{}) {
		return nil
	}
	m := db.Migrator()
	for _, col := range []string{"GameAllowlist", "EnvAllowlist"} {
		if !m.HasColumn(&model.ExternalToken{}, col) {
			if err := m.AddColumn(&model.ExternalToken{}, col); err != nil {
				return fmt.Errorf("migrate: 0066 add external_tokens.%s: %w", col, err)
			}
		}
	}
	return nil
}

func provisionRunsTableMigration() *goose.Migration {
	return goose.NewGoMigration(52,
		&goose.GoFunc{RunDB: migrateProvisionRunsTable},
		nil,
	)
}

func migrateProvisionRunsTable(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	// New-table CreateTable: indexes are created in one pass with the table, no legacy constraint-name drift (0023 lesson).
	// Missing-table skip (fanout replay onto databases without this feature neither errors nor creates empty shells).
	if !db.Migrator().HasTable(&model.ProvisionRun{}) {
		if err := db.Migrator().CreateTable(&model.ProvisionRun{}); err != nil {
			return fmt.Errorf("migrate: 0052 create provision_runs: %w", err)
		}
	}
	return nil
}

// provisionRunDestroyProtectionMigration adds the OPS-002 data-disk guard
// column to provision_runs: destroy_protected=true rejects automatic destroy.
// AddColumn add-column pattern (0025/0043/0044/0049/0051); missing-table skip (fanout replay onto
// databases without the table neither errors nor creates empty shells); existing rows default to false = ungated, matching current behavior.
func provisionRunDestroyProtectionMigration() *goose.Migration {
	return goose.NewGoMigration(53,
		&goose.GoFunc{RunDB: migrateProvisionRunDestroyProtection},
		nil,
	)
}

func migrateProvisionRunDestroyProtection(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	// The provisioning feature is not in this database (fanout replay onto databases without the table): no error, no empty shell.
	if !db.Migrator().HasTable(&model.ProvisionRun{}) {
		return nil
	}
	if db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_protected") {
		return nil
	}
	if err := db.Migrator().AddColumn(&model.ProvisionRun{}, "DestroyProtected"); err != nil {
		return fmt.Errorf("migrate: 0053 add provision_runs.destroy_protected: %w", err)
	}
	return nil
}

// provisionRunDestroyApprovalMigration adds the OPS-003 destroy-approval link
// column to provision_runs: destroy_approval_id links the workflow-mode destroy
// ticket. AddColumn add-column pattern (0025/0043/0044/0049/0051); missing-table skip (fanout
// replay onto databases without the table neither errors nor creates empty shells); empty on existing rows = no destroy approval requested, matching current behavior.
func provisionRunDestroyApprovalMigration() *goose.Migration {
	return goose.NewGoMigration(54,
		&goose.GoFunc{RunDB: migrateProvisionRunDestroyApproval},
		nil,
	)
}

// provisionRunCloudInitExtraMigration adds the non-sensitive cloud-init extra
// snapshot column so ticket-mode runs can resume with the submitted fragment.
// AddColumn add-column pattern (0025/0053/0054); missing-table skip (fanout replay onto databases without this feature
// neither errors nor creates empty shells); empty on existing rows = not provided, matching current behavior.
func provisionRunCloudInitExtraMigration() *goose.Migration {
	return goose.NewGoMigration(59,
		&goose.GoFunc{RunDB: migrateProvisionRunCloudInitExtra},
		nil,
	)
}

func migrateProvisionRunDestroyApproval(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	// The provisioning feature is not in this database (fanout replay onto databases without the table): no error, no empty shell.
	if !db.Migrator().HasTable(&model.ProvisionRun{}) {
		return nil
	}
	if db.Migrator().HasColumn(&model.ProvisionRun{}, "destroy_approval_id") {
		return nil
	}
	if err := db.Migrator().AddColumn(&model.ProvisionRun{}, "DestroyApprovalID"); err != nil {
		return fmt.Errorf("migrate: 0054 add provision_runs.destroy_approval_id: %w", err)
	}
	return nil
}

func migrateProvisionRunCloudInitExtra(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.ProvisionRun{}) {
		return nil
	}
	if db.Migrator().HasColumn(&model.ProvisionRun{}, "cloud_init_extra") {
		return nil
	}
	if err := db.Migrator().AddColumn(&model.ProvisionRun{}, "CloudInitExtra"); err != nil {
		return fmt.Errorf("migrate: 0059 add provision_runs.cloud_init_extra: %w", err)
	}
	return nil
}

// backupScopeColumnsMigration adds game/env/source ownership columns to backups
// (OPS-008). Game-database backups (ops/backups) are attributed via the data source seen by capture; platform-level
// backups (meta DB) leave the three columns empty. AddColumn add-column pattern (0025/0053/0054/0059); missing-table skip
// (fanout replay onto databases without the table neither errors nor creates empty shells); empty three columns on existing rows = platform-level backup,
// matching current behavior. The composite index is created via CreateIndex after a HasIndex guard.
func backupScopeColumnsMigration() *goose.Migration {
	return goose.NewGoMigration(60,
		&goose.GoFunc{RunDB: migrateBackupScopeColumns},
		nil,
	)
}

func migrateBackupScopeColumns(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.Backup{}) {
		return nil
	}
	cols := []struct {
		column string
		field  string
	}{
		{column: "game_id", field: "GameID"},
		{column: "env", field: "Env"},
		{column: "source_id", field: "SourceID"},
		{column: "source_name", field: "SourceName"},
	}
	for _, c := range cols {
		if db.Migrator().HasColumn(&model.Backup{}, c.column) {
			continue
		}
		if err := db.Migrator().AddColumn(&model.Backup{}, c.field); err != nil {
			return fmt.Errorf("migrate: 0060 add backups.%s: %w", c.column, err)
		}
	}
	if !db.Migrator().HasIndex(&model.Backup{}, "idx_backup_scope") {
		if err := db.Migrator().CreateIndex(&model.Backup{}, "idx_backup_scope"); err != nil {
			return fmt.Errorf("migrate: 0060 add backups.idx_backup_scope: %w", err)
		}
	}
	return nil
}

// deployTablesMigration creates the OPS-004 deploy_packages + deployments tables
// (package repo + release orders + per-batch target snapshot). New-table CreateTable: indexes are created in one pass with the table, no
// legacy constraint-name drift (0023 lesson). Missing-table skip (fanout replay onto databases without this feature neither errors
// nor creates empty shells).
func deployTablesMigration() *goose.Migration {
	return goose.NewGoMigration(55,
		&goose.GoFunc{RunDB: migrateDeployTables},
		nil,
	)
}

func migrateDeployTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.DeployPackage{}) {
		if err := db.Migrator().CreateTable(&model.DeployPackage{}); err != nil {
			return fmt.Errorf("migrate: 0055 create deploy_packages: %w", err)
		}
	}
	if !db.Migrator().HasTable(&model.Deployment{}) {
		if err := db.Migrator().CreateTable(&model.Deployment{}); err != nil {
			return fmt.Errorf("migrate: 0055 create deployments: %w", err)
		}
	}
	return nil
}

// agentLogTablesMigration creates the OPS-005 agent_log_entries table.
// New table CreateTable: indexes are created with the table (no legacy name
// drift). Missing-table skip follows the deploy pattern.
func agentLogTablesMigration() *goose.Migration {
	return goose.NewGoMigration(56,
		&goose.GoFunc{RunDB: migrateAgentLogTables},
		nil,
	)
}

func migrateAgentLogTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&reg.AgentLogEntryRecord{}) {
		if err := db.Migrator().CreateTable(&reg.AgentLogEntryRecord{}); err != nil {
			return fmt.Errorf("migrate: 0056 create agent_log_entries: %w", err)
		}
	}
	return nil
}

// batchOpTablesMigration creates the OPS-006 batch_ops table.
func batchOpTablesMigration() *goose.Migration {
	return goose.NewGoMigration(57,
		&goose.GoFunc{RunDB: migrateBatchOpTables},
		nil,
	)
}

func migrateBatchOpTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.BatchOp{}) {
		if err := db.Migrator().CreateTable(&model.BatchOp{}); err != nil {
			return fmt.Errorf("migrate: 0057 create batch_ops: %w", err)
		}
	}
	return nil
}

// costBudgetTablesMigration creates the OPS-007 cost_budgets table.
func costBudgetTablesMigration() *goose.Migration {
	return goose.NewGoMigration(58,
		&goose.GoFunc{RunDB: migrateCostBudgetTables},
		nil,
	)
}

func migrateCostBudgetTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.CostBudget{}) {
		if err := db.Migrator().CreateTable(&model.CostBudget{}); err != nil {
			return fmt.Errorf("migrate: 0058 create cost_budgets: %w", err)
		}
	}
	return nil
}

// runbookTablesMigration creates the OPS-009 runbooks + runbook_runs tables
// (parameterized step sequences referencing the OPS-004 deploy / OPS-006 batch capabilities). New-table CreateTable:
// indexes are created in one pass with the table, no legacy constraint-name drift (0019 announcements precedent).
func runbookTablesMigration() *goose.Migration {
	return goose.NewGoMigration(62,
		&goose.GoFunc{RunDB: migrateRunbookTables},
		nil,
	)
}

func migrateRunbookTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.Runbook{}) {
		if err := db.Migrator().CreateTable(&model.Runbook{}); err != nil {
			return fmt.Errorf("migrate: 0062 create runbooks: %w", err)
		}
	}
	if !db.Migrator().HasTable(&model.RunbookRun{}) {
		if err := db.Migrator().CreateTable(&model.RunbookRun{}); err != nil {
			return fmt.Errorf("migrate: 0062 create runbook_runs: %w", err)
		}
	}
	return nil
}

// powerRequestTablesMigration creates the OPS power management tables:
// power_requests (approval-gated request header with state machine) +
// power_request_targets (per-machine outcome rows). New-table CreateTable:
// indexes are created in one pass with the table, no legacy constraint-name drift (0019 announcements precedent).
// Missing-table skip (fanout replay onto databases without this feature neither errors nor creates empty shells) — these tables belong to
// the same optional-feature family as provision_runs, so creating directly is fine (no existing database carries them).
func powerRequestTablesMigration() *goose.Migration {
	return goose.NewGoMigration(64,
		&goose.GoFunc{RunDB: migratePowerRequestTables},
		nil,
	)
}

func migratePowerRequestTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	m := db.Migrator()
	if !m.HasTable(&model.PowerRequest{}) {
		if err := m.CreateTable(&model.PowerRequest{}); err != nil {
			return fmt.Errorf("migrate: 0064 create power_requests: %w", err)
		}
	}
	if !m.HasTable(&model.PowerRequestTarget{}) {
		if err := m.CreateTable(&model.PowerRequestTarget{}); err != nil {
			return fmt.Errorf("migrate: 0064 create power_request_targets: %w", err)
		}
	}
	return nil
}

// powerRequestTargetStatusMigration adds power_request_targets.status (PWR-003):
// the per-machine progress marker driving crash recovery. AddColumn add-column pattern
// (0025/0053/0054/0059/0060); missing-table skip (fanout replay onto databases without the table neither errors nor
// creates empty shells). Existing rows were all written after actions completed (in the 0064 era rows landed only after the whole batch), so backfill done;
// the column default 'done' makes AddColumn yield done for existing rows immediately, and the backfill UPDATE is the cross-driver safety net
// (0041 messages.level precedent — under legacy MySQL semantics the ADD COLUMN default only covers new rows).
func powerRequestTargetStatusMigration() *goose.Migration {
	return goose.NewGoMigration(65,
		&goose.GoFunc{RunDB: migratePowerRequestTargetStatus},
		nil,
	)
}

func migratePowerRequestTargetStatus(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	m := db.Migrator()
	if !m.HasTable(&model.PowerRequestTarget{}) {
		return nil
	}
	if m.HasColumn(&model.PowerRequestTarget{}, "status") {
		return nil
	}
	if err := m.AddColumn(&model.PowerRequestTarget{}, "Status"); err != nil {
		return fmt.Errorf("migrate: 0065 add power_request_targets.status: %w", err)
	}
	if err := db.WithContext(ctx).Exec(
		"UPDATE power_request_targets SET status = ? WHERE status IS NULL OR status = ''",
		"done",
	).Error; err != nil {
		return fmt.Errorf("migrate: 0065 backfill power_request_targets.status: %w", err)
	}
	return nil
}

// adminRefreshTokenTableMigration is 0067: the admin_refresh_tokens table (durable state for AUD-052
// refresh token rotation — reuse detection needs server-side redeemed/revoked records,
// which a stateless pure-JWT scheme cannot provide). New-table CreateTable: indexes are created in one pass with the table, no legacy
// constraint-name drift (0023 lesson, 0052/0064 precedent); re-runs are idempotent (HasTable checked first).
func adminRefreshTokenTableMigration() *goose.Migration {
	return goose.NewGoMigration(67,
		&goose.GoFunc{RunDB: migrateAdminRefreshTokenTable},
		nil,
	)
}

func migrateAdminRefreshTokenTable(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	// New-table CreateTable: indexes are created in one pass with the table, no legacy constraint-name drift (0023 lesson).
	if !db.Migrator().HasTable(&model.AdminRefreshToken{}) {
		if err := db.Migrator().CreateTable(&model.AdminRefreshToken{}); err != nil {
			return fmt.Errorf("migrate: 0067 create admin_refresh_tokens: %w", err)
		}
	}
	return nil
}

// backupIdempotencyKeyMigration is 0068: the backups.idempotency_key column + unique
// index (AUD-053 backup-creation idempotency key). Add-column 0025/0066 pattern; the column is a pointer column — rows
// without a key store NULL, and multiple NULLs do not conflict on any of the three dialects; the unique index catches concurrent double writes with the same key (the
// later writer falls back to the existing row on conflict); missing-table skip (fanout replay onto databases without the table neither errors nor creates empty shells).
func backupIdempotencyKeyMigration() *goose.Migration {
	return goose.NewGoMigration(68,
		&goose.GoFunc{RunDB: migrateBackupIdempotencyKey},
		nil,
	)
}

func migrateBackupIdempotencyKey(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	m := db.Migrator()
	if !m.HasTable(&model.Backup{}) {
		return nil
	}
	if !m.HasColumn(&model.Backup{}, "idempotency_key") {
		if err := m.AddColumn(&model.Backup{}, "IdempotencyKey"); err != nil {
			return fmt.Errorf("migrate: 0068 add backups.idempotency_key: %w", err)
		}
	}
	if !m.HasIndex(&model.Backup{}, "IdempotencyKey") {
		if err := m.CreateIndex(&model.Backup{}, "IdempotencyKey"); err != nil {
			return fmt.Errorf("migrate: 0068 create backups.idempotency_key unique index: %w", err)
		}
	}
	return nil
}

// migrateBusinessOperationCredentials is 0069: the business_operation_credentials
// table (GAME-009 approval protocol D2, game-side execution credentials for high-risk business operations). New tables have no legacy
// data and no legacy constraint-name drift (same pattern as 0028/0030); CreateTable after a HasTable check,
// indexes created in one pass with the table; re-runs are idempotent; missing-table skip (fanout replay onto databases without the table neither errors
// nor creates empty shells).
func migrateBusinessOperationCredentials(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	m := db.Migrator()
	if !m.HasTable(&model.BusinessOperationCredential{}) {
		if err := m.CreateTable(&model.BusinessOperationCredential{}); err != nil {
			return fmt.Errorf("migrate: 0069 create business_operation_credentials: %w", err)
		}
	}
	return nil
}

func businessOperationCredentialsTableMigration() *goose.Migration {
	return goose.NewGoMigration(69,
		&goose.GoFunc{RunDB: migrateBusinessOperationCredentials},
		nil,
	)
}

// migrateBusinessOperationCredentialPayloadColumn is 0070:
// the business_operation_credentials.request_payload JSON column (GAME-009 approval protocol
// D4 parameter snapshot for auto-retry: replay with the same operationId and the same snapshot). Add-column 0025 pattern —
// HasTable check + HasColumn → AddColumn, idempotent; missing-table skip (fanout replay onto
// databases without the table neither errors nor creates empty shells); NULL on existing rows = no snapshot, no auto-retry (left honestly empty,
// only credentials registered after 0070 carry a snapshot).
func migrateBusinessOperationCredentialPayloadColumn(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	m := db.Migrator()
	if !m.HasTable(&model.BusinessOperationCredential{}) {
		return nil
	}
	if m.HasColumn(&model.BusinessOperationCredential{}, "request_payload") {
		return nil
	}
	if err := m.AddColumn(&model.BusinessOperationCredential{}, "request_payload"); err != nil {
		return fmt.Errorf("migrate: 0070 add business_operation_credentials.request_payload: %w", err)
	}
	return nil
}

func businessOperationCredentialPayloadColumnMigration() *goose.Migration {
	return goose.NewGoMigration(70,
		&goose.GoFunc{RunDB: migrateBusinessOperationCredentialPayloadColumn},
		nil,
	)
}

// migrateRetentionCohortWindowStates is 0071: retention_cohorts gains
// window_states / timezone / computed_at (DATA-005). window_states carries the
// per-window state array so a reader can tell "immature" or "unavailable" from
// a genuine computed zero (D6); timezone records the business timezone the
// cohort days were bucketed in (D4); computed_at records the last backfill
// write. Same idempotent add-column pattern as 0070: HasTable skip, per-column
// HasColumn guard.
func migrateRetentionCohortWindowStates(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	m := db.Migrator()
	if !m.HasTable(&model.RetentionCohort{}) {
		return nil
	}
	for _, col := range []string{"window_states", "timezone", "computed_at"} {
		if m.HasColumn(&model.RetentionCohort{}, col) {
			continue
		}
		if err := m.AddColumn(&model.RetentionCohort{}, col); err != nil {
			return fmt.Errorf("migrate: 0071 add retention_cohorts.%s: %w", col, err)
		}
	}
	return nil
}

func retentionCohortWindowStatesMigration() *goose.Migration {
	return goose.NewGoMigration(71,
		&goose.GoFunc{RunDB: migrateRetentionCohortWindowStates},
		nil,
	)
}

// migrateGameSupportSecretColumns is 0072: games gains support_secret /
// support_secret_previous / support_secret_version (AUD-041 player-support
// token registry). The two secret columns are write-only (json:"-" on the
// model); support_secret_version is the current kid, default 1 on existing
// rows. Same idempotent add-column pattern as 0070/0071; missing-table skip.
func migrateGameSupportSecretColumns(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	m := db.Migrator()
	if !m.HasTable(&model.Game{}) {
		return nil
	}
	for _, col := range []string{"support_secret", "support_secret_previous", "support_secret_version"} {
		if m.HasColumn(&model.Game{}, col) {
			continue
		}
		if err := m.AddColumn(&model.Game{}, col); err != nil {
			return fmt.Errorf("migrate: 0072 add games.%s: %w", col, err)
		}
	}
	return nil
}

func gameSupportSecretColumnsMigration() *goose.Migration {
	return goose.NewGoMigration(72,
		&goose.GoFunc{RunDB: migrateGameSupportSecretColumns},
		nil,
	)
}
