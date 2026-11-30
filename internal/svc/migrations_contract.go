package svc

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/pressly/goose/v3"
	gmysql "gorm.io/driver/mysql"
	gpostgres "gorm.io/driver/postgres"
	gsqlserver "gorm.io/driver/sqlserver"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openapiBackfillMigration() *goose.Migration {
	return goose.NewGoMigration(2,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			return model.MigrateFunctionOpenAPIColumns(db)
		}},
		nil,
	)
}

func legacyCleanupMigration() *goose.Migration {
	return goose.NewGoMigration(3,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			if err := model.RenameLegacyTables(db); err != nil {
				return err
			}
			if err := model.DropLegacyPageUniqueIndexes(db); err != nil {
				return err
			}
			return model.CleanupAllLegacy(db)
		}},
		nil,
	)
}

func enumColumnsMigration() *goose.Migration {
	return goose.NewGoMigration(4,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			return model.MigrateEnumColumns(db)
		}},
		nil,
	)
}

// supportContextColumns lists the game-support P1 columns added by migration
// 0005 (table model → column). GORM's AddColumn(model, columnName) emits the
// dialect-appropriate DDL from the model tags; HasColumn keeps it idempotent.
var supportContextColumns = []struct {
	model  func() interface{}
	column string
}{
	{func() interface{} { return &model.FAQ{} }, "slug"},
	{func() interface{} { return &model.FAQ{} }, "summary"},
	{func() interface{} { return &model.FAQ{} }, "helpful_count"},
	{func() interface{} { return &model.FAQ{} }, "unhelpful_count"},
	{func() interface{} { return &model.Ticket{} }, "server_id"},
	{func() interface{} { return &model.Ticket{} }, "player_level"},
	{func() interface{} { return &model.Ticket{} }, "device_os"},
	{func() interface{} { return &model.Ticket{} }, "device_model"},
	{func() interface{} { return &model.Ticket{} }, "language"},
	{func() interface{} { return &model.Ticket{} }, "extra"},
}

func supportContextMigration() *goose.Migration {
	return goose.NewGoMigration(5,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			migrator := db.Migrator()
			for _, col := range supportContextColumns {
				mdl := col.model()
				table := mdl.(interface{ TableName() string }).TableName()
				if migrator.HasTable(table) && !migrator.HasColumn(mdl, col.column) {
					if err := migrator.AddColumn(mdl, col.column); err != nil {
						return fmt.Errorf("migrate: 0005 add %s.%s: %w", table, col.column, err)
					}
				}
			}
			return nil
		}},
		nil,
	)
}

// bugTrackerMigration creates the bugs table for the defect tracker
// (0006). HasTable keeps it idempotent; fresh databases already get the
// table from the AutoMigrate baseline.
func bugTrackerMigration() *goose.Migration {
	return goose.NewGoMigration(6,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			if !db.Migrator().HasTable(&model.Bug{}) {
				if err := db.Migrator().CreateTable(&model.Bug{}); err != nil {
					return fmt.Errorf("migrate: 0006 create bugs: %w", err)
				}
			}
			return nil
		}},
		nil,
	)
}

// agentSessionAddrMigration adds the agent_sessions.addr column to existing databases
// (0015): the HA cross-instance node view depends on this column for IPs; fresh databases get it
// directly from the baseline AutoMigrate. Idempotent: skipped when the column already exists.
func agentSessionAddrMigration() *goose.Migration {
	return goose.NewGoMigration(15,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			// agent_sessions is a meta/single-database table — fanout replays numbered migrations
			// onto every game database, so databases without the table skip directly (AddColumn would conjure up
			// an empty shell table, breaking the table-shape expectations of later enum migrations).
			if !db.Migrator().HasTable(&reg.AgentSessionDB{}) {
				return nil
			}
			if db.Migrator().HasColumn(&reg.AgentSessionDB{}, "Addr") {
				return nil
			}
			if err := db.Migrator().AddColumn(&reg.AgentSessionDB{}, "Addr"); err != nil {
				return fmt.Errorf("migrate: 0015 add agent_sessions.addr: %w", err)
			}
			return nil
		}},
		nil,
	)
}

// contractTimeoutMigration adds the function_contracts.timeout_ms column to existing databases
// (0016): the contract storage for declarative sync-call budgets; fresh databases get it from the baseline AutoMigrate.
// Idempotent: skipped when the column already exists.
func contractTimeoutMigration() *goose.Migration {
	return goose.NewGoMigration(16,
		&goose.GoFunc{RunDB: addContractTimeoutColumn},
		nil,
	)
}

// contractPrevSchemaMigration adds the prev schema columns of function_contracts to existing databases
// (0021): sync-selectors use the prev→new field diff for precise rename
// inference. Fresh databases get them from the baseline AutoMigrate. Idempotent: skipped when the columns already exist.
func contractPrevSchemaMigration() *goose.Migration {
	return goose.NewGoMigration(21,
		&goose.GoFunc{RunDB: addContractPrevSchemaColumns},
		nil,
	)
}

// addContractPrevSchemaColumns is the 0021 migration body (extracted for direct testing):
// adds prev_input_schema/prev_output_schema to existing databases; idempotent; missing-table skip.
func addContractPrevSchemaColumns(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.FunctionContract{}) {
		return nil
	}
	for _, col := range []string{"PrevInputSchema", "PrevOutputSchema"} {
		if db.Migrator().HasColumn(&model.FunctionContract{}, col) {
			continue
		}
		if err := db.Migrator().AddColumn(&model.FunctionContract{}, col); err != nil {
			return fmt.Errorf("migrate: 0021 add function_contracts.%s: %w", col, err)
		}
	}
	return nil
}

// termDictionaryDisplayMigration adds the term_dictionary.display JSON column to existing databases
// and backfills the legacy two columns (0022). MigrateTermDictionaryDisplay does not create the display column
// (it assumes AutoMigrate brought it in), and existing databases past the baseline no longer run AutoMigrate,
// so this adds the column first and then reuses the same backfill implementation — shared with the baseline path, the two
// paths cannot drift. Idempotent; missing-table skip.
func termDictionaryDisplayMigration() *goose.Migration {
	return goose.NewGoMigration(22,
		&goose.GoFunc{RunDB: migrateTermDictionaryDisplayColumn},
		nil,
	)
}

// migrateTermDictionaryDisplayColumn is the 0022 migration body (extracted for direct testing).
func migrateTermDictionaryDisplayColumn(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.TermDictionary{}) {
		return nil
	}
	if !db.Migrator().HasColumn(&model.TermDictionary{}, "Display") {
		if err := db.Migrator().AddColumn(&model.TermDictionary{}, "Display"); err != nil {
			return fmt.Errorf("migrate: 0022 add term_dictionary.display: %w", err)
		}
	}
	return model.MigrateTermDictionaryDisplay(db)
}

// componentTemplateColumnsMigration adds the params (U6 template parameterization) and digest
// (U11 update reminder) columns of component_templates to existing game databases (0023). Neither column shipped
// with a numbered migration when it joined the model, and existing databases past the baseline no longer run AutoMigrate — template creation/
// updates keep failing with column "params" does not exist. Per-column AddColumn (same pattern as 0015/0016/
// 0021); AutoMigrating the whole model is **forbidden**: the unique constraint name of the key column in existing databases is the old
// creation-time style (component_templates_key_key), which does not match the model's uniqueIndex default name
// (uni_component_templates_key); AutoMigrate's index alignment panics on postgres with
// constraint "uni_component_templates_key" does not exist.
func componentTemplateColumnsMigration() *goose.Migration {
	return goose.NewGoMigration(23,
		&goose.GoFunc{RunDB: migrateComponentTemplateColumns},
		nil,
	)
}

// migrateComponentTemplateColumns is the 0023 migration body (extracted for direct testing):
// adds the params/digest columns to existing databases; idempotent; missing-table skip.
func migrateComponentTemplateColumns(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.ComponentTemplate{}) {
		return nil
	}
	for _, col := range []string{"Params", "Digest"} {
		if db.Migrator().HasColumn(&model.ComponentTemplate{}, col) {
			continue
		}
		if err := db.Migrator().AddColumn(&model.ComponentTemplate{}, col); err != nil {
			return fmt.Errorf("migrate: 0023 add component_templates.%s: %w", col, err)
		}
	}
	return nil
}

// contractExecutionStateMigration adds the function_contracts.execution_state column to existing databases
// (0025, D2/T3 contract/binding orthogonality): bound = executable, unbound = pure material. The column carries
// DEFAULT 'bound', so existing rows are backfilled to bound directly by ALTER TABLE (postgres/mysql both behave this way,
// and sqlite also supports backfilling via a constant default), exactly matching pre-migration behavior. Fresh databases get it from the baseline
// AutoMigrate. Per-column AddColumn (same pattern as 0015/0016/0021/0023); idempotent;
// missing-table skip.
func contractExecutionStateMigration() *goose.Migration {
	return goose.NewGoMigration(25,
		&goose.GoFunc{RunDB: addContractExecutionStateColumn},
		nil,
	)
}

// addContractExecutionStateColumn is the 0025 migration body (extracted for direct testing).
func addContractExecutionStateColumn(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.FunctionContract{}) {
		return nil
	}
	if db.Migrator().HasColumn(&model.FunctionContract{}, "ExecutionState") {
		return nil
	}
	if err := db.Migrator().AddColumn(&model.FunctionContract{}, "ExecutionState"); err != nil {
		return fmt.Errorf("migrate: 0025 add function_contracts.execution_state: %w", err)
	}
	return nil
}

// sdkVersionHighwatermarkMigration is 0028: the high-watermark table for the SDK sliding version floor.
// New-table CreateTable (indexes created in one pass with the table, no legacy constraint-name drift — the 0023 lesson only
// applies to altering existing tables), idempotent: skipped when it already exists.
func sdkVersionHighwatermarkMigration() *goose.Migration {
	return goose.NewGoMigration(28,
		&goose.GoFunc{RunDB: migrateSDKVersionHighwatermark},
		nil,
	)
}

// migrateSDKVersionHighwatermark is the 0028 migration body (extracted for direct testing).
func migrateSDKVersionHighwatermark(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.SDKVersionHighwatermark{}) {
		if err := db.Migrator().CreateTable(&model.SDKVersionHighwatermark{}); err != nil {
			return fmt.Errorf("migrate: 0028 create sdk_version_highwatermarks: %w", err)
		}
	}
	return nil
}

// contractVersionTableMigration is 0029: the B2 function contract change history table.
// New-table CreateTable (indexes created in one pass with the table, no legacy constraint-name drift — same pattern as 0028),
// idempotent: skipped when it already exists.
func contractVersionTableMigration() *goose.Migration {
	return goose.NewGoMigration(29,
		&goose.GoFunc{RunDB: migrateFunctionContractVersionTable},
		nil,
	)
}

// migrateFunctionContractVersionTable is the 0029 migration body (extracted for direct testing).
func migrateFunctionContractVersionTable(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.FunctionContractVersion{}) {
		if err := db.Migrator().CreateTable(&model.FunctionContractVersion{}); err != nil {
			return fmt.Errorf("migrate: 0029 create function_contract_versions: %w", err)
		}
	}
	return nil
}

// functionVersionFloorTableMigration is 0030: the function-level minimum SDK version floor table
// (the platform-side setting is independent of registry materialization and is not clobbered by descriptor write-back). New-table CreateTable
// (indexes created in one pass with the table, no legacy constraint-name drift — same pattern as 0028/0029), idempotent:
// skipped when it already exists.
func functionVersionFloorTableMigration() *goose.Migration {
	return goose.NewGoMigration(30,
		&goose.GoFunc{RunDB: migrateFunctionVersionFloorTable},
		nil,
	)
}

// migrateFunctionVersionFloorTable is the 0030 migration body (extracted for direct testing).
func migrateFunctionVersionFloorTable(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.FunctionVersionFloor{}) {
		if err := db.Migrator().CreateTable(&model.FunctionVersionFloor{}); err != nil {
			return fmt.Errorf("migrate: 0030 create function_version_floors: %w", err)
		}
	}
	return nil
}

// providerMetadataTableMigration is 0034: the EAV table for provider self-reported metadata
// (OPEN-ISSUES #11). Metadata was previously purely in-memory (agent agentlocal + the server
// registry snapshot, lost on restart); once persisted it survives restarts and aggregation APIs have a source. New-table
// CreateTable (indexes created in one pass with the table, no legacy constraint-name drift — the 0023 lesson only applies to
// altering existing tables), idempotent: skipped when it already exists.
func providerMetadataTableMigration() *goose.Migration {
	return goose.NewGoMigration(34,
		&goose.GoFunc{RunDB: migrateProviderMetadataTable},
		nil,
	)
}

// migrateProviderMetadataTable is the 0034 migration body (extracted for direct testing).
func migrateProviderMetadataTable(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.ProviderMetadata{}) {
		if err := db.Migrator().CreateTable(&model.ProviderMetadata{}); err != nil {
			return fmt.Errorf("migrate: 0034 create provider_metadata: %w", err)
		}
	}
	return nil
}

// bugTicketLinkMigration is 0035: creates the bug_ticket_links table (bug↔ticket many-to-many
// association, #25). New table with no legacy data constraints; idempotent (skipped when the table exists).
// Same pattern as 0028/0030/0032: no whole-model AutoMigrate — on existing databases it would panic on legacy constraint
// name drift (0023 lesson). 0034 was already taken by provider_metadata, hence the number shift.
func bugTicketLinkMigration() *goose.Migration {
	return goose.NewGoMigration(35,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			migrator := db.Migrator()
			if migrator.HasTable(&model.BugTicketLink{}) {
				return nil
			}
			if err := migrator.CreateTable(&model.BugTicketLink{}); err != nil {
				return fmt.Errorf("migrate: 0035 create bug_ticket_links: %w", err)
			}
			return nil
		}},
		nil,
	)
}

// contractRemovalPendingColumnMigration is 0031: adds the removal_pending_at column to function_contracts
// plus a sweep-candidate filtering index (removal grace — transient removals are not hard-deleted
// immediately, they are swept when expired). Altering an existing table goes through per-column HasColumn+AddColumn
// (same pattern as 0021/0025; whole-model AutoMigrate would panic on legacy constraint name drift — the 0023 lesson),
// idempotent: skipped when the column/index already exists.
func contractRemovalPendingColumnMigration() *goose.Migration {
	return goose.NewGoMigration(31,
		&goose.GoFunc{RunDB: migrateContractRemovalPendingColumn},
		nil,
	)
}

// migrateContractRemovalPendingColumn is the 0031 migration body (extracted for direct testing).
func migrateContractRemovalPendingColumn(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.FunctionContract{}) {
		return nil // databases without this table (fanout replay) skip; no empty shell
	}
	if !db.Migrator().HasColumn(&model.FunctionContract{}, "RemovalPendingAt") {
		if err := db.Migrator().AddColumn(&model.FunctionContract{}, "RemovalPendingAt"); err != nil {
			return fmt.Errorf("migrate: 0031 add function_contracts.removal_pending_at: %w", err)
		}
	}
	// The sweep loop filters candidates by removal_pending_at IS NOT NULL every 5 minutes;
	// once the contract table grows, full table scans amplify; a plain (non-partial) index keeps this portable across the three dialects.
	if !db.Migrator().HasIndex(&model.FunctionContract{}, "idx_function_contracts_removal_pending") {
		if err := db.Migrator().CreateIndex(&model.FunctionContract{}, "idx_function_contracts_removal_pending"); err != nil {
			return fmt.Errorf("migrate: 0031 index function_contracts.removal_pending_at: %w", err)
		}
	}
	return nil
}

// dbSourceMigration creates the db_sources registry table (0012).
func dbSourceMigration() *goose.Migration {
	return goose.NewGoMigration(12,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			if !db.Migrator().HasTable(&model.DBSource{}) {
				if err := db.Migrator().CreateTable(&model.DBSource{}); err != nil {
					return fmt.Errorf("migrate: 0012 create db_sources: %w", err)
				}
			}
			return nil
		}},
		nil,
	)
}

// hotpatchMigration creates the hotpatches table (0011).
func hotpatchMigration() *goose.Migration {
	return goose.NewGoMigration(11,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			if !db.Migrator().HasTable(&model.Hotpatch{}) {
				if err := db.Migrator().CreateTable(&model.Hotpatch{}); err != nil {
					return fmt.Errorf("migrate: 0011 create hotpatches: %w", err)
				}
			}
			return nil
		}},
		nil,
	)
}

// configNamespaceMigration adds the namespace column to config_versions
// (0009) and backfills existing rows to the runtime default.
func configNamespaceMigration() *goose.Migration {
	return goose.NewGoMigration(9,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			migrator := db.Migrator()
			if migrator.HasTable(&model.ConfigVersion{}) && !migrator.HasColumn(&model.ConfigVersion{}, "namespace") {
				if err := migrator.AddColumn(&model.ConfigVersion{}, "namespace"); err != nil {
					return fmt.Errorf("migrate: 0009 add config_versions.namespace: %w", err)
				}
				if err := db.Model(&model.ConfigVersion{}).
					Where("namespace IS NULL OR namespace = ''").
					Update("namespace", model.ConfigNamespaceDefault).Error; err != nil {
					return fmt.Errorf("migrate: 0009 backfill namespace: %w", err)
				}
			}
			return nil
		}},
		nil,
	)
}

// toolRegistryMigration creates the tool_links table (0007, toolbox).
func toolRegistryMigration() *goose.Migration {
	return goose.NewGoMigration(7,
		&goose.GoFunc{RunDB: func(ctx context.Context, sqlDB *sql.DB) error {
			db, err := wrapGorm(sqlDB)
			if err != nil {
				return err
			}
			if !db.Migrator().HasTable(&model.ToolLink{}) {
				if err := db.Migrator().CreateTable(&model.ToolLink{}); err != nil {
					return fmt.Errorf("migrate: 0007 create tool_links: %w", err)
				}
			}
			return nil
		}},
		nil,
	)
}

// wrapGorm builds a *gorm.DB on top of the *sql.DB goose hands to Go
// migrations. The dialect is probed with cheap SQL pings because database/sql
// does not expose the driver name.
func wrapGorm(sqlDB *sql.DB) (*gorm.DB, error) {
	dialect, err := probeDialect(sqlDB)
	if err != nil {
		return nil, err
	}
	var dialector gorm.Dialector
	switch dialect {
	case "mysql":
		dialector = gmysql.New(gmysql.Config{Conn: sqlDB, SkipInitializeWithVersion: true})
	case "postgres":
		dialector = gpostgres.New(gpostgres.Config{Conn: sqlDB})
	case "mssql":
		dialector = gsqlserver.New(gsqlserver.Config{Conn: sqlDB})
	default:
		dialector = gsqlite.Dialector{Conn: sqlDB}
	}
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, fmt.Errorf("svc: wrap gorm for migration: %w", err)
	}
	return db, nil
}

func probeDialect(sqlDB *sql.DB) (string, error) {
	var n int
	// SQLite: sqlite_master exists only on SQLite (COUNT works on empty DBs).
	if err := sqlDB.QueryRow("SELECT COUNT(1) FROM sqlite_master").Scan(&n); err == nil {
		return "sqlite", nil
	}
	// Postgres: CURRENT_SETTING is not a MySQL function.
	var s string
	if err := sqlDB.QueryRow("SELECT CURRENT_SETTING('server_version')").Scan(&s); err == nil {
		return "postgres", nil
	}
	// MySQL: server-side version comment.
	if err := sqlDB.QueryRow("SELECT @@version_comment LIMIT 1").Scan(&s); err == nil {
		return "mysql", nil
	}
	// SQL Server: @@VERSION is T-SQL only (MySQL uses @@version_comment,
	// postgres has no system-variable syntax; both were already tried above).
	if err := sqlDB.QueryRow("SELECT @@VERSION").Scan(&s); err == nil {
		return "mssql", nil
	}
	return "", fmt.Errorf("svc: probe dialect: unsupported database")
}

// dbSourceOwnerMigration is 0045: adds the owner_agent_id column to db_sources (R4: periodic DB-source
// probing is delegated to the owning agent, M3 must be able to point a DB source at a specific agent; empty = unassigned,
// the server diagnostics endpoint is the fallback). HasTable skip, HasColumn idempotence, no backfill of existing rows
// (historical sources have no owner = unassigned, left honestly empty). No index added: the table is small (tens of registered sources),
// ownership queries filter by the ID primary key before a row scan, so no legacy index-drift surface is introduced for it.
func dbSourceOwnerMigration() *goose.Migration {
	return goose.NewGoMigration(45,
		&goose.GoFunc{RunDB: migrateDBSourceOwnerColumn},
		nil,
	)
}

func migrateDBSourceOwnerColumn(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	migrator := db.Migrator()
	if !migrator.HasTable(&model.DBSource{}) {
		return nil
	}
	if migrator.HasColumn(&model.DBSource{}, "OwnerAgentID") {
		return nil
	}
	if err := migrator.AddColumn(&model.DBSource{}, "OwnerAgentID"); err != nil {
		return fmt.Errorf("migrate: 0045 add db_sources.owner_agent_id: %w", err)
	}
	return nil
}
