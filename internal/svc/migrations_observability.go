package svc

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/pressly/goose/v3"
	"gorm.io/gorm"
)

// executionLogsTableMigration creates the execution_logs table (0020, R1
// execution logging): persists payload-level requests/responses. Fresh databases get it from the baseline AutoMigrate
// (GameModels already registered); existing databases are backfilled by this migration. Idempotent: skipped when the table exists.
// Both single-database and multi-game modes run this migration on the corresponding scope.
func executionLogsTableMigration() *goose.Migration {
	return goose.NewGoMigration(20,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			if db.Migrator().HasTable(&model.ExecutionLog{}) {
				return nil
			}
			if err := db.Migrator().CreateTable(&model.ExecutionLog{}); err != nil {
				return fmt.Errorf("migrate: 0020 create execution_logs: %w", err)
			}
			return nil
		}},
		nil,
	)
}

// cicdTablesMigration is 0038: creates the cicd_integrations + cicd_builds tables (CI/CD
// pluggable provider integration, #58). Both are new tables (no legacy constraint-name drift),
// CreateTable after a HasTable check, idempotent; both single-database and multi-game modes run this
// migration on the corresponding scope (same pattern as 0020 execution_logs).
func cicdTablesMigration() *goose.Migration {
	return goose.NewGoMigration(38,
		&goose.GoFunc{RunDB: migrateCicdTables},
		nil,
	)
}

// migrateCicdTables is the 0038 migration body (extracted for direct testing).
func migrateCicdTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	migrator := db.Migrator()
	if !migrator.HasTable(&model.CicdIntegration{}) {
		if err := migrator.CreateTable(&model.CicdIntegration{}); err != nil {
			return fmt.Errorf("migrate: 0038 create cicd_integrations: %w", err)
		}
	}
	if !migrator.HasTable(&model.CicdBuild{}) {
		if err := migrator.CreateTable(&model.CicdBuild{}); err != nil {
			return fmt.Errorf("migrate: 0038 create cicd_builds: %w", err)
		}
	}
	return nil
}

// alertHandlingMigration is 0042: the four risk-event workflow state columns of alerts
// (handle_status/handled_by/handled_remark/handled_at; the risk-event extension in the
// risk-control-panel design §3.3). HandleStatus is independent of the existing status column — the latter is taken by
// the AlertManager inbound lifecycle (firing/resolved); mixing manual handling state into it would
// overwrite either. Per-column HasColumn+AddColumn (same pattern as 0033; no whole-model
// AutoMigrate — the 0023 lesson); missing-table skip (fanout creates no empty shells); existing rows backfill
// handle_status='pending' (aligned with the model default; NULL carries no semantics).
func alertHandlingMigration() *goose.Migration {
	return goose.NewGoMigration(42,
		&goose.GoFunc{RunDB: migrateAlertHandlingColumns},
		nil,
	)
}

// migrateAlertHandlingColumns is the 0042 migration body (extracted for direct testing).
func migrateAlertHandlingColumns(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	migrator := db.Migrator()
	if !migrator.HasTable(&model.Alert{}) {
		return nil
	}
	for _, col := range []string{"HandleStatus", "HandledBy", "HandledRemark", "HandledAt"} {
		if migrator.HasColumn(&model.Alert{}, col) {
			continue
		}
		if err := migrator.AddColumn(&model.Alert{}, col); err != nil {
			return fmt.Errorf("migrate: 0042 add alerts.%s: %w", col, err)
		}
	}
	// Backfill existing rows: pending is the only honest initial state (idempotent, NULL rows only).
	if err := db.WithContext(ctx).Model(&model.Alert{}).
		Where("handle_status IS NULL OR handle_status = ''").
		Update("handle_status", model.AlertHandlePending).Error; err != nil {
		return fmt.Errorf("migrate: 0042 backfill alerts.handle_status: %w", err)
	}
	return nil
}

// alertScopeMigration is 0043: the two alerts scope columns game_id/env (4862 ops alert
// list filtered by game/env). Empty = platform level (globally visible), non-empty = game/env level.
// Per-column HasColumn+AddColumn (same pattern as 0042); missing-table skip; existing rows are not backfilled —
// historical alerts have no scope ownership, left honestly empty (platform level).
func alertScopeMigration() *goose.Migration {
	return goose.NewGoMigration(43,
		&goose.GoFunc{RunDB: migrateAlertScopeColumns},
		nil,
	)
}

// migrateAlertScopeColumns is the 0043 migration body (extracted for direct testing).
func migrateAlertScopeColumns(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	migrator := db.Migrator()
	if !migrator.HasTable(&model.Alert{}) {
		return nil
	}
	for _, col := range []string{"GameID", "Env"} {
		if migrator.HasColumn(&model.Alert{}, col) {
			continue
		}
		if err := migrator.AddColumn(&model.Alert{}, col); err != nil {
			return fmt.Errorf("migrate: 0043 add alerts.%s: %w", col, err)
		}
	}
	// Existing rows are not backfilled: historical alerts have no scope ownership, left empty (platform level).
	return nil
}

func agentMetricsProbeJSONMigration() *goose.Migration {
	return goose.NewGoMigration(44,
		&goose.GoFunc{RunDB: migrateAgentMetricsProbeJSON},
		nil,
	)
}

// migrateAgentMetricsProbeJSON is 0044: adds the probe_json column to agent_metrics_history
// (probe statistics persistence, review brief §13.1). The model is defined in platform/registry (svc
// can import it, no cycle). Existing rows are not backfilled — historical windows never had probe statistic snapshots anyway, left empty.
func migrateAgentMetricsProbeJSON(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	migrator := db.Migrator()
	if !migrator.HasTable(&reg.AgentMetricsHistory{}) {
		return nil
	}
	if migrator.HasColumn(&reg.AgentMetricsHistory{}, "ProbeJSON") {
		return nil
	}
	if err := migrator.AddColumn(&reg.AgentMetricsHistory{}, "ProbeJSON"); err != nil {
		return fmt.Errorf("migrate: 0044 add agent_metrics_history.probe_json: %w", err)
	}
	return nil
}

// probeEventsTableMigration is 0046: creates the probe_events table (synthetics probe event
// persistence; since model 998e79f delivered in items 31/36 the table was only created on the AutoMigrate path, so production
// postgres never had it — proven 2026-10-20 that information_schema has no probe_events,
// probe event writes necessarily error in production and the page side can never query data). New tables have no legacy constraint-name
// drift; CreateTable after a HasTable check; for the payload column type see the
// comments on model.ProbeEvent (no MySQL-specific `type:blob`).
func probeEventsTableMigration() *goose.Migration {
	return goose.NewGoMigration(46,
		&goose.GoFunc{RunDB: migrateProbeEventsTable},
		nil,
	)
}

func migrateProbeEventsTable(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if db.Migrator().HasTable(&model.ProbeEvent{}) {
		return nil
	}
	if err := db.Migrator().CreateTable(&model.ProbeEvent{}); err != nil {
		return fmt.Errorf("migrate: 0046 create probe_events: %w", err)
	}
	return nil
}

// probeEventTargetCategoryMigration is 0047: adds the target category column to existing
// probe_events tables. Tables created new by 0046 via GORM CreateTable already include the model field; skipped after HasColumn.
func probeEventTargetCategoryMigration() *goose.Migration {
	return goose.NewGoMigration(47,
		&goose.GoFunc{RunDB: migrateProbeEventTargetCategory},
		nil,
	)
}

func migrateProbeEventTargetCategory(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.ProbeEvent{}) {
		return nil
	}
	if !db.Migrator().HasColumn(&model.ProbeEvent{}, "TargetCategory") {
		if err := db.Migrator().AddColumn(&model.ProbeEvent{}, "TargetCategory"); err != nil {
			return fmt.Errorf("migrate: 0047 add probe_events.target_category: %w", err)
		}
	}
	return nil
}

// auditChainVersionMigration adds audit_records.chain_version (ARCH-008):
// pins the hash algorithm/field set per row (1 = legacy DJB2 over the
// 7-field subset, 2 = canonical SHA-256 over the full record). Existing rows
// backfill to 1 via the column DEFAULT; existing hashes are never rewritten
// because each later row's chain_prev_hash references the previous hash
// value. AddColumn add-column pattern (0015/0016/0021/0025/0027); multiGame fanout
// onto databases without the audit_records table is skipped by HasTable.
func auditChainVersionMigration() *goose.Migration {
	return goose.NewGoMigration(49,
		&goose.GoFunc{RunDB: migrateAuditChainVersionColumn},
		nil,
	)
}

func migrateAuditChainVersionColumn(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	migrator := db.Migrator()
	if !migrator.HasTable(&audit.AuditModel{}) {
		return nil
	}
	if migrator.HasColumn(&audit.AuditModel{}, "ChainVersion") {
		return nil
	}
	if err := migrator.AddColumn(&audit.AuditModel{}, "ChainVersion"); err != nil {
		return fmt.Errorf("migrate: 0049 add audit_records.chain_version: %w", err)
	}
	return nil
}

// approvalDispatchClaimColumnsMigration creates the approvals table when it is
// missing and adds the durable dispatch-claim columns used by ARCH-002. This
// migration is included in both meta and game fan-out because the approvals
// store is scoped by game_id/env on the same server database.
func approvalDispatchClaimColumnsMigration() *goose.Migration {
	return goose.NewGoMigration(50,
		&goose.GoFunc{RunDB: migrateApprovalDispatchClaimColumns},
		nil,
	)
}

func migrateApprovalDispatchClaimColumns(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	migrator := db.Migrator()
	if !migrator.HasTable(&approvals.ApprovalModel{}) {
		if err := migrator.CreateTable(&approvals.ApprovalModel{}); err != nil {
			return fmt.Errorf("migrate: 0050 create approvals: %w", err)
		}
		return nil
	}
	columns := map[string]string{
		"ClaimStatus":   "claim_status",
		"ClaimToken":    "claim_token",
		"ClaimedAt":     "claimed_at",
		"PayloadDigest": "payload_digest",
	}
	for field, column := range columns {
		if migrator.HasColumn(&approvals.ApprovalModel{}, column) {
			continue
		}
		if err := migrator.AddColumn(&approvals.ApprovalModel{}, field); err != nil {
			return fmt.Errorf("migrate: 0050 add approvals.%s: %w", column, err)
		}
	}
	return nil
}

// agentMetricsHistoryEnrichmentMigration adds the OPS-010 faces to the raw
// metrics history table and creates the 90-day hourly rollup table. Included
// in meta scope only — agent_metrics_history lives in the meta database.
func agentMetricsHistoryEnrichmentMigration() *goose.Migration {
	return goose.NewGoMigration(51,
		&goose.GoFunc{RunDB: migrateAgentMetricsHistoryEnrichment},
		nil,
	)
}

func migrateAgentMetricsHistoryEnrichment(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	migrator := db.Migrator()

	// The metrics feature is not in this database (fanout replay onto databases without the table): no error, no empty shell.
	if !migrator.HasTable(&reg.AgentMetricsHistory{}) {
		return nil
	}

	columns := map[string]string{
		"NetworksJSON":  "networks_json",
		"ProcessesJSON": "processes_json",
		"PortsJSON":     "ports_json",
	}
	for field, column := range columns {
		if migrator.HasColumn(&reg.AgentMetricsHistory{}, column) {
			continue
		}
		if err := migrator.AddColumn(&reg.AgentMetricsHistory{}, field); err != nil {
			return fmt.Errorf("migrate: 0051 add agent_metrics_history.%s: %w", column, err)
		}
	}

	if !migrator.HasTable(&reg.AgentMetricsHourly{}) {
		if err := migrator.CreateTable(&reg.AgentMetricsHourly{}); err != nil {
			return fmt.Errorf("migrate: 0051 create agent_metrics_hourly: %w", err)
		}
	}
	return nil
}

// agentMetricsHourlyUniqueIndexMigration converts the OPS-010 hourly rollup's
// (agent_id, hour_start) index from non-unique to unique. RollupHourly
// previously used non-atomic find-or-create; concurrent servers could insert
// duplicate rows and corrupt 90-day aggregates. Existing duplicate rows are
// collapsed deterministically before the unique index is created.
func agentMetricsHourlyUniqueIndexMigration() *goose.Migration {
	return goose.NewGoMigration(61,
		&goose.GoFunc{RunDB: migrateAgentMetricsHourlyUniqueIndex},
		nil,
	)
}

func migrateAgentMetricsHourlyUniqueIndex(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	return ensureAgentMetricsHourlyConverged(ctx, db)
}

// ensureAgentMetricsHourlyConverged converges an existing agent_metrics_hourly
// table to the current schema: backfills agent_id to VARCHAR(64), collapses
// duplicate (agent_id, hour_start) rows, and ensures the unique index exists.
// Shared by 0061 (new install) and 0063 (already-upgraded instances, where
// editing 0061 in place never re-runs). Idempotent and skips a missing table.
func ensureAgentMetricsHourlyConverged(ctx context.Context, db *gorm.DB) error {
	migrator := db.Migrator()
	if !migrator.HasTable(&reg.AgentMetricsHourly{}) {
		return nil
	}
	// Convergence (column backfill + dedupe + index rebuild) must avoid the window where
	// "the dedupe took effect but the unique index is gone": create the unique index uidx_agent_hour first, then drop the old non-unique index idx_agent_hour,
	// so an index on (agent_id, hour_start) exists at every moment. SQLite's AlterColumn rebuilds the
	// table and drops its original indexes, so the whole thing is wrapped in a single transaction; any step failing rolls back, leaving the original indexes and data unchanged;
	// MySQL/PostgreSQL DDL (ALTER/CREATE/DROP INDEX) implicitly commits and transactions are not atomic over DDL,
	// so there safety relies on the "create before drop" order + propagating failures (a migration failure is a startup failure,
	// never silently leaving a state without the unique constraint).
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// On existing databases (tables created by 0051) agent_id is unsized (the database default), diverging in schema from
		// fresh databases (0051 CreateTable builds VARCHAR(64) per size:64); moreover on MySQL
		// TEXT without a prefix cannot be indexed, so creating uidx_agent_hour in 0061 would fail on existing databases. Uniformly backfill
		// to VARCHAR(64): column type migration first (idempotent), then the unique index.
		if err := alterAgentMetricsHourlyAgentID(ctx, tx); err != nil {
			return fmt.Errorf("migrate: agent_metrics_hourly alter agent_id: %w", err)
		}
		if err := tx.Exec(`
DELETE FROM agent_metrics_hourly
WHERE id NOT IN (
  SELECT keep_id FROM (
    SELECT MIN(id) AS keep_id FROM agent_metrics_hourly GROUP BY agent_id, hour_start
  ) AS keep_rows
)`).Error; err != nil {
			return fmt.Errorf("migrate: agent_metrics_hourly dedupe: %w", err)
		}
		// Injection point found in review: simulate a crash/failure after dedupe and before index rebuild to verify the full rollback.
		if agentMetricsHourlyConvergeAfterDedupe != nil {
			if err := agentMetricsHourlyConvergeAfterDedupe(); err != nil {
				return err
			}
		}
		txMigrator := tx.Migrator()
		// Create the unique index first (on failure the old idx_agent_hour remains; no index-less window).
		if !txMigrator.HasIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour") {
			if err := txMigrator.CreateIndex(&reg.AgentMetricsHourly{}, "uidx_agent_hour"); err != nil {
				return fmt.Errorf("migrate: agent_metrics_hourly create uidx_agent_hour: %w", err)
			}
		}
		// Drop the old non-unique index only after the unique index is in place.
		if txMigrator.HasIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour") {
			if err := txMigrator.DropIndex(&reg.AgentMetricsHourly{}, "idx_agent_hour"); err != nil {
				return fmt.Errorf("migrate: agent_metrics_hourly drop idx_agent_hour: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

// agentMetricsHourlyConvergeAfterDedupe is the test injection point: invoked after the dedupe and before
// the index rebuild. Tests use it to simulate the window where "the table was rebuilt, the unique index is gone, and a crash
// happened before index creation", asserting that the whole convergence rolls back in a single transaction and the original unique index and data are not lost. Always nil in production.
var agentMetricsHourlyConvergeAfterDedupe func() error

// alterAgentMetricsHourlyAgentID converges agent_metrics_hourly.agent_id to
// VARCHAR(64) (the schema tag) unless existing rows already contain longer
// values: narrowing past the longest value would fail on strict databases
// (PostgreSQL) and prevent startup. In that case it widens to fit the longest
// value instead, preserving legacy data; new registrations are capped at 64 by
// the register handler, so the column never grows further.
func alterAgentMetricsHourlyAgentID(ctx context.Context, db *gorm.DB) error {
	var maxLen sql.NullInt64
	lengthFn := "CHAR_LENGTH"
	switch db.Dialector.Name() {
	case "sqlite":
		lengthFn = "LENGTH"
	case "sqlserver":
		// SQL Server has no CHAR_LENGTH; its string length function is LEN.
		lengthFn = "LEN"
	}
	if err := db.WithContext(ctx).Raw(
		"SELECT MAX(" + lengthFn + "(agent_id)) FROM agent_metrics_hourly",
	).Scan(&maxLen).Error; err != nil {
		return fmt.Errorf("probe agent_metrics_hourly max agent_id length: %w", err)
	}
	required := int64(64)
	if maxLen.Valid && maxLen.Int64 > required {
		required = maxLen.Int64
	}

	migrator := db.Migrator()
	columnTypes, err := migrator.ColumnTypes(&reg.AgentMetricsHourly{})
	if err != nil {
		return fmt.Errorf("read agent_metrics_hourly column types: %w", err)
	}
	for _, col := range columnTypes {
		if col.Name() != "agent_id" {
			continue
		}
		currentLen, _ := col.Length()
		if currentLen >= required {
			return nil
		}
		if required > 64 {
			switch db.Dialector.Name() {
			case "mysql":
				err = db.WithContext(ctx).Exec(
					"ALTER TABLE agent_metrics_hourly MODIFY agent_id VARCHAR(?) NOT NULL",
					required,
				).Error
			case "postgres":
				err = db.WithContext(ctx).Exec(
					"ALTER TABLE agent_metrics_hourly ALTER COLUMN agent_id TYPE VARCHAR(?)",
					required,
				).Error
			default:
				// Engines that do not enforce VARCHAR length (e.g. SQLite): narrowing to size:64 cannot fail on
				// over-long existing rows (length is not validated), so the regular AlterColumn suffices.
				return migrator.AlterColumn(&reg.AgentMetricsHourly{}, "AgentID")
			}
			return err
		}
	}
	return migrator.AlterColumn(&reg.AgentMetricsHourly{}, "AgentID")
}

// agentMetricsHourlyAgentIDSizeMigration backfills agent_metrics_hourly.agent_id
// to VARCHAR(64) on databases that already ran migration 0061. The original
// 0061 added the AlterColumn inside the existing migration, which never re-runs
// on upgraded instances: their agent_id remains an unsized column, diverging
// from fresh databases created after 0051 (which already used size:64), and
// breaking the MySQL unique index creation. A new version migration covers
// those already-upgraded instances (idempotent, skips missing table).
func agentMetricsHourlyAgentIDSizeMigration() *goose.Migration {
	return goose.NewGoMigration(63,
		&goose.GoFunc{RunDB: migrateAgentMetricsHourlyAgentIDSize},
		nil,
	)
}

func migrateAgentMetricsHourlyAgentIDSize(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	return ensureAgentMetricsHourlyConverged(ctx, db)
}
