package svc

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/pressly/goose/v3"
)

// announcementTablesMigration adds the two announcement tables to legacy DBs
// (0019); fresh DBs get them from baseline AutoMigrate. Idempotent: skips
// tables that already exist.
func announcementTablesMigration() *goose.Migration {
	return goose.NewGoMigration(19,
		&goose.GoFunc{RunDB: createAnnouncementTables},
		nil,
	)
}

func createAnnouncementTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	for _, m := range []interface{}{&model.Announcement{}, &model.AnnouncementRead{}} {
		if db.Migrator().HasTable(m) {
			continue
		}
		if err := db.Migrator().CreateTable(m); err != nil {
			return fmt.Errorf("migrate: 0019 create announcement tables: %w", err)
		}
	}
	return nil
}

// addContractTimeoutColumn is the migration body for 0016 (extracted for
// direct testing): adds function_contracts.timeout_ms to legacy DBs;
// idempotent; skips missing tables.
func addContractTimeoutColumn(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.FunctionContract{}) {
		return nil
	}
	if db.Migrator().HasColumn(&model.FunctionContract{}, "TimeoutMs") {
		return nil
	}
	if err := db.Migrator().AddColumn(&model.FunctionContract{}, "TimeoutMs"); err != nil {
		return fmt.Errorf("migrate: 0016 add function_contracts.timeout_ms: %w", err)
	}
	return nil
}

// softDeleteResidueCleanupMigration is 0024: physically purges soft-deleted
// rows left over before delete paths switched to hard deletes (Unscoped).
// The unique indexes on these tables are physical, so soft-deleted rows
// occupying index slots cause same-key recreations to fail with duplicate-key
// 500s (confirmed in production: page_specs id=60, 5 component_templates
// rows). Pure DELETE, no schema changes, idempotent; skips missing tables.
// Note: published_page_specs / page_versions have no DeletedAt column (they
// have always used hard deletes) and are not in this list.
func softDeleteResidueCleanupMigration() *goose.Migration {
	return goose.NewGoMigration(24,
		&goose.GoFunc{RunDB: migrateSoftDeleteResidue},
		nil,
	)
}

// migrateSoftDeleteResidue is the migration body for 0024 (extracted for
// direct testing): DELETEs rows with deleted_at IS NOT NULL table by table.
func migrateSoftDeleteResidue(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	// The migration only performs per-table DELETEs (lesson from 0023:
	// whole-model AutoMigrate panics on legacy postgres due to constraint-name
	// drift). A missing table or deleted_at column means this DB has no
	// soft-delete shape for that model, so skip it.
	targets := []struct {
		table string
		model interface{}
	}{
		{"page_specs", &model.PageSpec{}},
		{"page_proposals", &model.PageProposal{}},
		{"component_templates", &model.ComponentTemplate{}},
		{"openapi_source_bindings", &model.OpenAPISourceBinding{}},
		{"registration_warnings", &model.RegistrationWarningDB{}},
	}
	for _, target := range targets {
		if !db.Migrator().HasTable(target.model) {
			continue
		}
		if !db.Migrator().HasColumn(target.model, "DeletedAt") {
			continue
		}
		if err := db.Exec(fmt.Sprintf("DELETE FROM %s WHERE deleted_at IS NOT NULL", target.table)).Error; err != nil {
			return fmt.Errorf("migrate: 0024 purge soft-deleted rows from %s: %w", target.table, err)
		}
	}
	return nil
}

// announcementGamesTableMigration is 0036: creates the announcement_games
// table (announcement↔game many-to-many bindings, #45: one announcement can
// bind to multiple games, unbound = visible on all servers). A new table has
// no legacy data: HasTable check then CreateTable (same pattern as the 0019
// announcement tables; no whole-model AutoMigrate — lesson from 0023).
func announcementGamesTableMigration() *goose.Migration {
	return goose.NewGoMigration(36,
		&goose.GoFunc{RunDB: migrateAnnouncementGamesTable},
		nil,
	)
}

// migrateAnnouncementGamesTable is the migration body for 0036 (extracted
// for direct testing).
func migrateAnnouncementGamesTable(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if db.Migrator().HasTable(&model.AnnouncementGame{}) {
		return nil
	}
	if err := db.Migrator().CreateTable(&model.AnnouncementGame{}); err != nil {
		return fmt.Errorf("migrate: 0036 create announcement_games: %w", err)
	}
	return nil
}

// menuItemTablesMigration is 0027: when the menu management system
// (T-M1/T-M4) landed, only the model changed (MenuItem table +
// PageSpec.MenuID column); legacy DBs stop running AutoMigrate after
// baseline and lack both: the menu_items table (menus API all 500s) and the
// page_specs.menu_id column (GORM's all-column INSERT fails with SQLSTATE
// 42703, breaking page save/publish chains). Add both idempotently:
// CreateTable for the missing table (a new table, with indexes created
// together — no legacy constraint-name drift, the 0023 lesson applies only
// to altering existing tables), AddColumn for the missing column (same
// pattern as 0015/0016/0021/0023/0025, without touching existing
// constraints). The plain index on menu_id is not added: cascade-cleanup
// queries are low-frequency and page_specs is small, so a full scan is
// imperceptible, and avoiding CreateIndex prevents a new risk surface from
// index-name alignment with existing indexes.
func menuItemTablesMigration() *goose.Migration {
	return goose.NewGoMigration(27,
		&goose.GoFunc{RunDB: migrateMenuItemTables},
		nil,
	)
}

// migrateMenuItemTables is the migration body for 0027 (extracted for direct
// testing).
func migrateMenuItemTables(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if !db.Migrator().HasTable(&model.MenuItem{}) {
		if err := db.Migrator().CreateTable(&model.MenuItem{}); err != nil {
			return fmt.Errorf("migrate: 0027 create menu_items: %w", err)
		}
	}
	if db.Migrator().HasTable(&model.PageSpec{}) {
		if !db.Migrator().HasColumn(&model.PageSpec{}, "MenuID") {
			if err := db.Migrator().AddColumn(&model.PageSpec{}, "MenuID"); err != nil {
				return fmt.Errorf("migrate: 0027 add page_specs.menu_id: %w", err)
			}
		}
	}
	return nil
}

// pageExecuteIdempotencyTableMigration is 0048: the server-side idempotency
// placeholder table for page-bound executions (D4 safe retries). A new table
// has no legacy data or constraint-name drift: HasTable check then
// CreateTable (0027/0038 create-table pattern); under multiGame the migration
// fans out to each game's physical DB, and the skip-missing-table semantics
// are guaranteed by this function's HasTable check.
func pageExecuteIdempotencyTableMigration() *goose.Migration {
	return goose.NewGoMigration(48,
		&goose.GoFunc{RunDB: migratePageExecuteIdempotencyTable},
		nil,
	)
}

func migratePageExecuteIdempotencyTable(ctx context.Context, sqlDB *sql.DB) error {
	db, err := wrapGorm(sqlDB)
	if err != nil {
		return err
	}
	if db.Migrator().HasTable(&model.PageExecuteIdempotency{}) {
		return nil
	}
	if err := db.Migrator().CreateTable(&model.PageExecuteIdempotency{}); err != nil {
		return fmt.Errorf("migrate: 0048 create page_execute_idempotencies: %w", err)
	}
	return nil
}
