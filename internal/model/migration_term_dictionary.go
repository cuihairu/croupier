package model

import (
	"fmt"
	"log/slog"

	"gorm.io/gorm"
)

// MigrateTermDictionaryDisplay backfills the legacy display_zh/display_en columns into the
// display JSON column (keys normalized to BCP47), then drops the legacy columns.
// Idempotent: returns immediately when the legacy columns do not exist.
//
// Implementation notes:
//   - Row-by-row backfill instead of SQL JSON functions: SQLite/MySQL/Postgres/SQLServer have
//     inconsistent JSON function families, assembling on the Go side is most portable.
//   - legacyRow holds the raw display JSON text with *string rather than a map --
//     GORM reports "unsupported data type" for plain map fields without a
//     serializer and skips the field.
//   - Some drivers (glebarez/sqlite) have a silent no-op DropColumn: leftover legacy columns are
//     harmless (no longer mapped by the model), backfill is idempotent (display is already
//     authoritative), so a drop failure is not treated as a migration failure.
func MigrateTermDictionaryDisplay(db *gorm.DB) error {
	if db == nil || db.Migrator() == nil {
		return nil
	}
	migrator := db.Migrator()
	if !migrator.HasTable(&TermDictionary{}) {
		return nil
	}

	hasZh := migrator.HasColumn(&TermDictionary{}, "display_zh")
	hasEn := migrator.HasColumn(&TermDictionary{}, "display_en")
	if !hasZh && !hasEn {
		return nil
	}

	selectCols := "id"
	if migrator.HasColumn(&TermDictionary{}, "display") {
		selectCols += ", display"
	}
	if hasZh {
		selectCols += ", display_zh"
	}
	if hasEn {
		selectCols += ", display_en"
	}

	type legacyRow struct {
		ID        uint
		Display   *string // Raw JSON text, may be NULL
		DisplayZh string
		DisplayEn string
	}
	var rows []legacyRow
	if err := db.Table("term_dictionary").Select(selectCols).Find(&rows).Error; err != nil {
		return fmt.Errorf("scan legacy term_dictionary rows: %w", err)
	}

	for _, row := range rows {
		merged := map[string]string{}
		if row.Display != nil {
			merged = UnmarshalTermDisplayText(*row.Display)
		}
		for k, v := range merged {
			merged[NormalizeLocaleKey(k)] = v
		}
		if row.DisplayZh != "" {
			merged["zh-CN"] = row.DisplayZh
		}
		if row.DisplayEn != "" {
			merged["en-US"] = row.DisplayEn
		}
		normalized := NormalizeTermDisplay(merged)
		displayVal := marshalTermDisplay(normalized)
		if err := db.Table("term_dictionary").Where("id = ?", row.ID).
			Update("display", displayVal).Error; err != nil {
			return fmt.Errorf("backfill term_dictionary id=%d: %w", row.ID, err)
		}
	}

	// Use raw ALTER TABLE instead of migrator.DropColumn to drop legacy columns: GORM's sqlite
	// migrator takes a "create new table - copy - rename" rebuild path that, in testing, clears
	// data in serializer columns. Raw DROP COLUMN is supported on SQLite 3.35+/MySQL/PG/SQLServer;
	// when an older driver does not support it, fall back to keeping the legacy columns (harmless:
	// no longer mapped by the model, backfill is idempotent, display is already authoritative).
	if hasZh {
		if err := db.Exec("ALTER TABLE term_dictionary DROP COLUMN display_zh").Error; err != nil {
			slog.Default().Warn("term_dictionary: drop legacy column display_zh failed, keeping it", "error", err)
		}
	}
	if hasEn {
		if err := db.Exec("ALTER TABLE term_dictionary DROP COLUMN display_en").Error; err != nil {
			slog.Default().Warn("term_dictionary: drop legacy column display_en failed, keeping it", "error", err)
		}
	}
	return nil
}
