package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/test.db"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func mapFS(files map[string]string) fs.FS {
	out := fstest.MapFS{}
	for name, content := range files {
		out[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return out
}

// probeFSThrough builds the same synthetic migration set the literal mapFS
// fixtures below spell out: 0001 is the baseline marker and 0002..n each
// create one probe table. Generated programmatically so the context tests can
// reach MinimumRequiredVersion without a fourth 70-entry literal.
func probeFSThrough(n int64) fs.FS {
	files := map[string]string{
		"0001_baseline.sql": "-- +goose Up\nSELECT 1;\n\n-- +goose Down\nSELECT 1;\n",
	}
	for i := int64(2); i <= n; i++ {
		body := fmt.Sprintf("-- +goose Up\nCREATE TABLE probe%d (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe%d;\n", i, i)
		files[fmt.Sprintf("%04d_add_probe%d.sql", i, i)] = body
	}
	return mapFS(files)
}

// baselineProbe creates a probe table so tests can verify the baseline bridge
// executed exactly when no version table existed.
func baselineProbe(db *gorm.DB) error {
	return db.Exec("CREATE TABLE IF NOT EXISTS probe (id INTEGER PRIMARY KEY)").Error
}

func probeExists(t *testing.T, db *gorm.DB) bool {
	t.Helper()
	var count int
	if err := db.Raw("SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='probe'").Scan(&count).Error; err != nil {
		t.Fatalf("probe check: %v", err)
	}
	return count > 0
}

func TestEnsureUpToDate_FreshDatabaseRunsBaselineAndMigrations(t *testing.T) {
	db := openTestDB(t)
	fsys := mapFS(map[string]string{
		"0001_baseline.sql":    "-- +goose Up\nSELECT 1;\n\n-- +goose Down\nSELECT 1;\n",
		"0002_add_probe2.sql":  "-- +goose Up\nCREATE TABLE probe2 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe2;\n",
		"0003_add_probe3.sql":  "-- +goose Up\nCREATE TABLE probe3 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe3;\n",
		"0004_add_probe4.sql":  "-- +goose Up\nCREATE TABLE probe4 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe4;\n",
		"0005_add_probe5.sql":  "-- +goose Up\nCREATE TABLE probe5 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe5;\n",
		"0006_add_probe6.sql":  "-- +goose Up\nCREATE TABLE probe6 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe6;\n",
		"0007_add_probe7.sql":  "-- +goose Up\nCREATE TABLE probe7 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe7;\n",
		"0008_add_probe8.sql":  "-- +goose Up\nCREATE TABLE probe8 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe8;\n",
		"0009_add_probe9.sql":  "-- +goose Up\nCREATE TABLE probe9 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe9;\n",
		"0010_add_probe10.sql": "-- +goose Up\nCREATE TABLE probe10 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe10;\n",
		"0011_add_probe11.sql": "-- +goose Up\nCREATE TABLE probe11 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe11;\n",
		"0012_add_probe12.sql": "-- +goose Up\nCREATE TABLE probe12 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe12;\n",
		"0013_add_probe13.sql": "-- +goose Up\nCREATE TABLE probe13 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe13;\n",
		"0014_add_probe14.sql": "-- +goose Up\nCREATE TABLE probe14 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe14;\n",
		"0015_add_probe15.sql": "-- +goose Up\nCREATE TABLE probe15 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe15;\n",
		"0016_add_probe16.sql": "-- +goose Up\nCREATE TABLE probe16 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe16;\n",
		"0017_add_probe17.sql": "-- +goose Up\nCREATE TABLE probe17 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe17;\n",
		"0018_add_probe18.sql": "-- +goose Up\nCREATE TABLE probe18 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe18;\n",
		"0019_add_probe19.sql": "-- +goose Up\nCREATE TABLE probe19 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe19;\n",
		"0020_add_probe20.sql": "-- +goose Up\nCREATE TABLE probe20 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe20;\n",
		"0021_add_probe21.sql": "-- +goose Up\nCREATE TABLE probe21 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe21;\n",
		"0022_add_probe22.sql": "-- +goose Up\nCREATE TABLE probe22 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe22;\n",
		"0023_add_probe23.sql": "-- +goose Up\nCREATE TABLE probe23 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe23;\n",
		"0024_add_probe24.sql": "-- +goose Up\nCREATE TABLE probe24 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe24;\n",
		"0025_add_probe25.sql": "-- +goose Up\nCREATE TABLE probe25 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe25;\n",
		"0026_add_probe26.sql": "-- +goose Up\nCREATE TABLE probe26 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe26;\n",
		"0027_add_probe27.sql": "-- +goose Up\nCREATE TABLE probe27 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe27;\n",
		"0028_add_probe28.sql": "-- +goose Up\nCREATE TABLE probe28 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe28;\n",
		"0029_add_probe29.sql": "-- +goose Up\nCREATE TABLE probe29 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe29;\n",
		"0030_add_probe30.sql": "-- +goose Up\nCREATE TABLE probe30 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe30;\n",
		"0031_add_probe31.sql": "-- +goose Up\nCREATE TABLE probe31 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe31;\n",
		"0032_add_probe32.sql": "-- +goose Up\nCREATE TABLE probe32 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe32;\n",
		"0033_add_probe33.sql": "-- +goose Up\nCREATE TABLE probe33 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe33;\n",
		"0034_add_probe34.sql": "-- +goose Up\nCREATE TABLE probe34 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe34;\n",
		"0035_add_probe35.sql": "-- +goose Up\nCREATE TABLE probe35 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe35;\n",
		"0036_add_probe36.sql": "-- +goose Up\nCREATE TABLE probe36 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe36;\n",
		"0037_add_probe37.sql": "-- +goose Up\nCREATE TABLE probe37 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe37;\n",
		"0038_add_probe38.sql": "-- +goose Up\nCREATE TABLE probe38 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe38;\n",
		"0039_add_probe39.sql": "-- +goose Up\nCREATE TABLE probe39 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe39;\n",
		"0040_add_probe40.sql": "-- +goose Up\nCREATE TABLE probe40 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe40;\n",
		"0041_add_probe41.sql": "-- +goose Up\nCREATE TABLE probe41 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe41;\n",
		"0042_add_probe42.sql": "-- +goose Up\nCREATE TABLE probe42 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe42;\n",
		"0043_add_probe43.sql": "-- +goose Up\nCREATE TABLE probe43 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe43;\n",
		"0044_add_probe44.sql": "-- +goose Up\nCREATE TABLE probe44 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe44;\n",
		"0046_add_probe46.sql": "-- +goose Up\nCREATE TABLE probe46 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe46;\n",
		"0047_add_probe47.sql": "-- +goose Up\nCREATE TABLE probe47 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe47;\n",
		"0048_add_probe48.sql": "-- +goose Up\nCREATE TABLE probe48 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe48;\n",
		"0049_add_probe49.sql": "-- +goose Up\nCREATE TABLE probe49 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe49;\n",
		"0050_add_probe50.sql": "-- +goose Up\nCREATE TABLE probe50 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe50;\n",
		"0051_add_probe51.sql": "-- +goose Up\nCREATE TABLE probe51 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe51;\n",
		"0052_add_probe52.sql": "-- +goose Up\nCREATE TABLE probe52 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe52;\n",
		"0053_add_probe53.sql": "-- +goose Up\nCREATE TABLE probe53 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe53;\n",
		"0054_add_probe54.sql": "-- +goose Up\nCREATE TABLE probe54 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe54;\n",
		"0055_add_probe55.sql": "-- +goose Up\nCREATE TABLE probe55 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe55;\n",
		"0056_add_probe56.sql": "-- +goose Up\nCREATE TABLE probe56 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe56;\n",
		"0057_add_probe57.sql": "-- +goose Up\nCREATE TABLE probe57 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe57;\n",
		"0058_add_probe58.sql": "-- +goose Up\nCREATE TABLE probe58 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe58;\n",
		"0059_add_probe59.sql": "-- +goose Up\nCREATE TABLE probe59 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe59;\n",
		"0060_add_probe60.sql": "-- +goose Up\nCREATE TABLE probe60 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe60;\n",
		"0061_add_probe61.sql": "-- +goose Up\nCREATE TABLE probe61 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe61;\n",
		"0062_add_probe62.sql": "-- +goose Up\nCREATE TABLE probe62 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe62;\n",
		"0063_add_probe63.sql": "-- +goose Up\nCREATE TABLE probe63 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe63;\n",
		"0064_add_probe64.sql": "-- +goose Up\nCREATE TABLE probe64 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe64;\n",
		"0065_add_probe65.sql": "-- +goose Up\nCREATE TABLE probe65 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe65;\n",
		"0066_add_probe66.sql": "-- +goose Up\nCREATE TABLE probe66 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe66;\n",
		"0067_add_probe67.sql": "-- +goose Up\nCREATE TABLE probe67 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe67;\n",
		"0068_add_probe68.sql": "-- +goose Up\nCREATE TABLE probe68 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe68;\n",
		"0069_add_probe69.sql": "-- +goose Up\nCREATE TABLE probe69 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe69;\n",
		"0070_add_probe70.sql": "-- +goose Up\nCREATE TABLE probe70 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe70;\n",
		"0071_add_probe71.sql": "-- +goose Up\nCREATE TABLE probe71 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe71;\n",
		"0072_add_probe72.sql": "-- +goose Up\nCREATE TABLE probe72 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe72;\n",
	})

	version, err := ensureUpToDate(context.Background(), db, fsys, ScopeMeta, baselineProbe)
	if err != nil {
		t.Fatalf("ensureUpToDate: %v", err)
	}
	if version < 16 {
		t.Fatalf("version = %d, want >= 14", version)
	}
	if !probeExists(t, db) {
		t.Fatal("baseline did not run")
	}
	for _, table := range []string{"probe2", "probe3", "probe4", "probe5", "probe6", "probe7", "probe8", "probe9", "probe10", "probe11", "probe12", "probe13", "probe14", "probe15"} {
		if !tableExists(t, db, table) {
			t.Fatalf("migration table %s missing", table)
		}
	}
	if !versionTableExistsFor(t, db) {
		t.Fatal("version table missing")
	}
}

func TestEnsureUpToDate_LegacyDatabaseBridgesOnceThenCatchesUp(t *testing.T) {
	db := openTestDB(t)
	// Simulate a pre-versioning database: tables exist, no version table.
	if err := db.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY)").Error; err != nil {
		t.Fatalf("seed legacy table: %v", err)
	}

	fsys := mapFS(map[string]string{
		"0001_baseline.sql":    "-- +goose Up\nSELECT 1;\n\n-- +goose Down\nSELECT 1;\n",
		"0002_add_probe2.sql":  "-- +goose Up\nCREATE TABLE probe2 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe2;\n",
		"0003_add_probe3.sql":  "-- +goose Up\nCREATE TABLE probe3 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe3;\n",
		"0004_add_probe4.sql":  "-- +goose Up\nCREATE TABLE probe4 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe4;\n",
		"0005_add_probe5.sql":  "-- +goose Up\nCREATE TABLE probe5 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe5;\n",
		"0006_add_probe6.sql":  "-- +goose Up\nCREATE TABLE probe6 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe6;\n",
		"0007_add_probe7.sql":  "-- +goose Up\nCREATE TABLE probe7 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe7;\n",
		"0008_add_probe8.sql":  "-- +goose Up\nCREATE TABLE probe8 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe8;\n",
		"0009_add_probe9.sql":  "-- +goose Up\nCREATE TABLE probe9 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe9;\n",
		"0010_add_probe10.sql": "-- +goose Up\nCREATE TABLE probe10 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe10;\n",
		"0011_add_probe11.sql": "-- +goose Up\nCREATE TABLE probe11 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe11;\n",
		"0012_add_probe12.sql": "-- +goose Up\nCREATE TABLE probe12 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe12;\n",
		"0013_add_probe13.sql": "-- +goose Up\nCREATE TABLE probe13 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe13;\n",
		"0014_add_probe14.sql": "-- +goose Up\nCREATE TABLE probe14 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe14;\n",
		"0015_add_probe15.sql": "-- +goose Up\nCREATE TABLE probe15 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe15;\n",
		"0016_add_probe16.sql": "-- +goose Up\nCREATE TABLE probe16 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe16;\n",
		"0017_add_probe17.sql": "-- +goose Up\nCREATE TABLE probe17 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe17;\n",
		"0018_add_probe18.sql": "-- +goose Up\nCREATE TABLE probe18 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe18;\n",
		"0019_add_probe19.sql": "-- +goose Up\nCREATE TABLE probe19 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe19;\n",
		"0020_add_probe20.sql": "-- +goose Up\nCREATE TABLE probe20 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe20;\n",
		"0021_add_probe21.sql": "-- +goose Up\nCREATE TABLE probe21 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe21;\n",
		"0022_add_probe22.sql": "-- +goose Up\nCREATE TABLE probe22 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe22;\n",
		"0023_add_probe23.sql": "-- +goose Up\nCREATE TABLE probe23 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe23;\n",
		"0024_add_probe24.sql": "-- +goose Up\nCREATE TABLE probe24 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe24;\n",
		"0025_add_probe25.sql": "-- +goose Up\nCREATE TABLE probe25 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe25;\n",
		"0026_add_probe26.sql": "-- +goose Up\nCREATE TABLE probe26 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe26;\n",
		"0027_add_probe27.sql": "-- +goose Up\nCREATE TABLE probe27 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe27;\n",
		"0028_add_probe28.sql": "-- +goose Up\nCREATE TABLE probe28 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe28;\n",
		"0029_add_probe29.sql": "-- +goose Up\nCREATE TABLE probe29 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe29;\n",
		"0030_add_probe30.sql": "-- +goose Up\nCREATE TABLE probe30 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe30;\n",
		"0031_add_probe31.sql": "-- +goose Up\nCREATE TABLE probe31 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe31;\n",
		"0032_add_probe32.sql": "-- +goose Up\nCREATE TABLE probe32 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe32;\n",
		"0033_add_probe33.sql": "-- +goose Up\nCREATE TABLE probe33 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe33;\n",
		"0034_add_probe34.sql": "-- +goose Up\nCREATE TABLE probe34 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe34;\n",
		"0035_add_probe35.sql": "-- +goose Up\nCREATE TABLE probe35 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe35;\n",
		"0036_add_probe36.sql": "-- +goose Up\nCREATE TABLE probe36 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe36;\n",
		"0037_add_probe37.sql": "-- +goose Up\nCREATE TABLE probe37 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe37;\n",
		"0038_add_probe38.sql": "-- +goose Up\nCREATE TABLE probe38 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe38;\n",
		"0039_add_probe39.sql": "-- +goose Up\nCREATE TABLE probe39 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe39;\n",
		"0040_add_probe40.sql": "-- +goose Up\nCREATE TABLE probe40 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe40;\n",
		"0041_add_probe41.sql": "-- +goose Up\nCREATE TABLE probe41 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe41;\n",
		"0042_add_probe42.sql": "-- +goose Up\nCREATE TABLE probe42 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe42;\n",
		"0043_add_probe43.sql": "-- +goose Up\nCREATE TABLE probe43 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe43;\n",
		"0044_add_probe44.sql": "-- +goose Up\nCREATE TABLE probe44 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe44;\n",
		"0046_add_probe46.sql": "-- +goose Up\nCREATE TABLE probe46 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe46;\n",
		"0047_add_probe47.sql": "-- +goose Up\nCREATE TABLE probe47 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe47;\n",
		"0048_add_probe48.sql": "-- +goose Up\nCREATE TABLE probe48 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe48;\n",
		"0049_add_probe49.sql": "-- +goose Up\nCREATE TABLE probe49 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe49;\n",
		"0050_add_probe50.sql": "-- +goose Up\nCREATE TABLE probe50 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe50;\n",
		"0051_add_probe51.sql": "-- +goose Up\nCREATE TABLE probe51 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe51;\n",
		"0052_add_probe52.sql": "-- +goose Up\nCREATE TABLE probe52 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe52;\n",
		"0053_add_probe53.sql": "-- +goose Up\nCREATE TABLE probe53 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe53;\n",
		"0054_add_probe54.sql": "-- +goose Up\nCREATE TABLE probe54 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe54;\n",
		"0055_add_probe55.sql": "-- +goose Up\nCREATE TABLE probe55 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe55;\n",
		"0056_add_probe56.sql": "-- +goose Up\nCREATE TABLE probe56 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe56;\n",
		"0057_add_probe57.sql": "-- +goose Up\nCREATE TABLE probe57 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe57;\n",
		"0058_add_probe58.sql": "-- +goose Up\nCREATE TABLE probe58 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe58;\n",
		"0059_add_probe59.sql": "-- +goose Up\nCREATE TABLE probe59 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe59;\n",
		"0060_add_probe60.sql": "-- +goose Up\nCREATE TABLE probe60 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe60;\n",
		"0061_add_probe61.sql": "-- +goose Up\nCREATE TABLE probe61 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe61;\n",
		"0062_add_probe62.sql": "-- +goose Up\nCREATE TABLE probe62 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe62;\n",
		"0063_add_probe63.sql": "-- +goose Up\nCREATE TABLE probe63 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe63;\n",
		"0064_add_probe64.sql": "-- +goose Up\nCREATE TABLE probe64 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe64;\n",
		"0065_add_probe65.sql": "-- +goose Up\nCREATE TABLE probe65 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe65;\n",
		"0066_add_probe66.sql": "-- +goose Up\nCREATE TABLE probe66 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe66;\n",
		"0067_add_probe67.sql": "-- +goose Up\nCREATE TABLE probe67 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe67;\n",
		"0068_add_probe68.sql": "-- +goose Up\nCREATE TABLE probe68 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe68;\n",
		"0069_add_probe69.sql": "-- +goose Up\nCREATE TABLE probe69 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe69;\n",
		"0070_add_probe70.sql": "-- +goose Up\nCREATE TABLE probe70 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe70;\n",
		"0071_add_probe71.sql": "-- +goose Up\nCREATE TABLE probe71 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe71;\n",
		"0072_add_probe72.sql": "-- +goose Up\nCREATE TABLE probe72 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe72;\n",
	})
	if _, err := ensureUpToDate(context.Background(), db, fsys, ScopeGame, baselineProbe); err != nil {
		t.Fatalf("ensureUpToDate: %v", err)
	}
	if !tableExists(t, db, "probe2") {
		t.Fatal("catch-up migration not applied on legacy database")
	}

	// Second boot must be a no-op catch-up (idempotent).
	fsys2 := mapFS(map[string]string{
		"0001_baseline.sql":    "-- +goose Up\nSELECT 1;\n\n-- +goose Down\nSELECT 1;\n",
		"0002_add_probe2.sql":  "-- +goose Up\nCREATE TABLE probe2 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe2;\n",
		"0003_add_probe3.sql":  "-- +goose Up\nCREATE TABLE probe3 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe3;\n",
		"0004_add_probe4.sql":  "-- +goose Up\nCREATE TABLE probe4 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe4;\n",
		"0005_add_probe5.sql":  "-- +goose Up\nCREATE TABLE probe5 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe5;\n",
		"0006_add_probe6.sql":  "-- +goose Up\nCREATE TABLE probe6 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe6;\n",
		"0007_add_probe7.sql":  "-- +goose Up\nCREATE TABLE probe7 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe7;\n",
		"0008_add_probe8.sql":  "-- +goose Up\nCREATE TABLE probe8 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe8;\n",
		"0009_add_probe9.sql":  "-- +goose Up\nCREATE TABLE probe9 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe9;\n",
		"0010_add_probe10.sql": "-- +goose Up\nCREATE TABLE probe10 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe10;\n",
		"0011_add_probe11.sql": "-- +goose Up\nCREATE TABLE probe11 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe11;\n",
		"0012_add_probe12.sql": "-- +goose Up\nCREATE TABLE probe12 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe12;\n",
		"0013_add_probe13.sql": "-- +goose Up\nCREATE TABLE probe13 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe13;\n",
		"0014_add_probe14.sql": "-- +goose Up\nCREATE TABLE probe14 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe14;\n",
		"0015_add_probe15.sql": "-- +goose Up\nCREATE TABLE probe15 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe15;\n",
		"0016_add_probe16.sql": "-- +goose Up\nCREATE TABLE probe16 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe16;\n",
		"0017_add_probe17.sql": "-- +goose Up\nCREATE TABLE probe17 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe17;\n",
		"0018_add_probe18.sql": "-- +goose Up\nCREATE TABLE probe18 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe18;\n",
		"0019_add_probe19.sql": "-- +goose Up\nCREATE TABLE probe19 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe19;\n",
		"0020_add_probe20.sql": "-- +goose Up\nCREATE TABLE probe20 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe20;\n",
		"0021_add_probe21.sql": "-- +goose Up\nCREATE TABLE probe21 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe21;\n",
		"0022_add_probe22.sql": "-- +goose Up\nCREATE TABLE probe22 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe22;\n",
		"0023_add_probe23.sql": "-- +goose Up\nCREATE TABLE probe23 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe23;\n",
		"0024_add_probe24.sql": "-- +goose Up\nCREATE TABLE probe24 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe24;\n",
		"0025_add_probe25.sql": "-- +goose Up\nCREATE TABLE probe25 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe25;\n",
		"0026_add_probe26.sql": "-- +goose Up\nCREATE TABLE probe26 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe26;\n",
		"0027_add_probe27.sql": "-- +goose Up\nCREATE TABLE probe27 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe27;\n",
		"0028_add_probe28.sql": "-- +goose Up\nCREATE TABLE probe28 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe28;\n",
		"0029_add_probe29.sql": "-- +goose Up\nCREATE TABLE probe29 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe29;\n",
		"0030_add_probe30.sql": "-- +goose Up\nCREATE TABLE probe30 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe30;\n",
		"0031_add_probe31.sql": "-- +goose Up\nCREATE TABLE probe31 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe31;\n",
		"0032_add_probe32.sql": "-- +goose Up\nCREATE TABLE probe32 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe32;\n",
		"0033_add_probe33.sql": "-- +goose Up\nCREATE TABLE probe33 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe33;\n",
		"0034_add_probe34.sql": "-- +goose Up\nCREATE TABLE probe34 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe34;\n",
		"0035_add_probe35.sql": "-- +goose Up\nCREATE TABLE probe35 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe35;\n",
		"0036_add_probe36.sql": "-- +goose Up\nCREATE TABLE probe36 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe36;\n",
		"0037_add_probe37.sql": "-- +goose Up\nCREATE TABLE probe37 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe37;\n",
		"0038_add_probe38.sql": "-- +goose Up\nCREATE TABLE probe38 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe38;\n",
		"0039_add_probe39.sql": "-- +goose Up\nCREATE TABLE probe39 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe39;\n",
		"0040_add_probe40.sql": "-- +goose Up\nCREATE TABLE probe40 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe40;\n",
		"0041_add_probe41.sql": "-- +goose Up\nCREATE TABLE probe41 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe41;\n",
		"0042_add_probe42.sql": "-- +goose Up\nCREATE TABLE probe42 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe42;\n",
		"0043_add_probe43.sql": "-- +goose Up\nCREATE TABLE probe43 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe43;\n",
		"0044_add_probe44.sql": "-- +goose Up\nCREATE TABLE probe44 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe44;\n",
		"0046_add_probe46.sql": "-- +goose Up\nCREATE TABLE probe46 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe46;\n",
		"0047_add_probe47.sql": "-- +goose Up\nCREATE TABLE probe47 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe47;\n",
		"0048_add_probe48.sql": "-- +goose Up\nCREATE TABLE probe48 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe48;\n",
		"0049_add_probe49.sql": "-- +goose Up\nCREATE TABLE probe49 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe49;\n",
		"0050_add_probe50.sql": "-- +goose Up\nCREATE TABLE probe50 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe50;\n",
		"0051_add_probe51.sql": "-- +goose Up\nCREATE TABLE probe51 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe51;\n",
		"0052_add_probe52.sql": "-- +goose Up\nCREATE TABLE probe52 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe52;\n",
		"0053_add_probe53.sql": "-- +goose Up\nCREATE TABLE probe53 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe53;\n",
		"0054_add_probe54.sql": "-- +goose Up\nCREATE TABLE probe54 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe54;\n",
		"0055_add_probe55.sql": "-- +goose Up\nCREATE TABLE probe55 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe55;\n",
		"0056_add_probe56.sql": "-- +goose Up\nCREATE TABLE probe56 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe56;\n",
		"0057_add_probe57.sql": "-- +goose Up\nCREATE TABLE probe57 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe57;\n",
		"0058_add_probe58.sql": "-- +goose Up\nCREATE TABLE probe58 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe58;\n",
		"0059_add_probe59.sql": "-- +goose Up\nCREATE TABLE probe59 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe59;\n",
		"0060_add_probe60.sql": "-- +goose Up\nCREATE TABLE probe60 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe60;\n",
		"0061_add_probe61.sql": "-- +goose Up\nCREATE TABLE probe61 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe61;\n",
		"0062_add_probe62.sql": "-- +goose Up\nCREATE TABLE probe62 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe62;\n",
		"0063_add_probe63.sql": "-- +goose Up\nCREATE TABLE probe63 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe63;\n",
		"0064_add_probe64.sql": "-- +goose Up\nCREATE TABLE probe64 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe64;\n",
		"0065_add_probe65.sql": "-- +goose Up\nCREATE TABLE probe65 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe65;\n",
		"0066_add_probe66.sql": "-- +goose Up\nCREATE TABLE probe66 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe66;\n",
		"0067_add_probe67.sql": "-- +goose Up\nCREATE TABLE probe67 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe67;\n",
		"0068_add_probe68.sql": "-- +goose Up\nCREATE TABLE probe68 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe68;\n",
		"0069_add_probe69.sql": "-- +goose Up\nCREATE TABLE probe69 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe69;\n",
		"0070_add_probe70.sql": "-- +goose Up\nCREATE TABLE probe70 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe70;\n",
		"0071_add_probe71.sql": "-- +goose Up\nCREATE TABLE probe71 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe71;\n",
		"0072_add_probe72.sql": "-- +goose Up\nCREATE TABLE probe72 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe72;\n",
	})
	version, err := ensureUpToDate(context.Background(), db, fsys2, ScopeGame, nil)
	if err != nil {
		t.Fatalf("second ensureUpToDate: %v", err)
	}
	// Kept in sync with MinimumRequiredVersion: both change together when migrations are added
	if version != MinimumRequiredVersion {
		t.Fatalf("version = %d, want %d", version, MinimumRequiredVersion)
	}
}

func TestEnsureUpToDate_UpToDateDatabaseSkipsBaseline(t *testing.T) {
	db := openTestDB(t)
	fsys := mapFS(map[string]string{
		"0001_baseline.sql":    "-- +goose Up\nSELECT 1;\n\n-- +goose Down\nSELECT 1;\n",
		"0002_add_probe2.sql":  "-- +goose Up\nCREATE TABLE probe2 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe2;\n",
		"0003_add_probe3.sql":  "-- +goose Up\nCREATE TABLE probe3 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe3;\n",
		"0004_add_probe4.sql":  "-- +goose Up\nCREATE TABLE probe4 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe4;\n",
		"0005_add_probe5.sql":  "-- +goose Up\nCREATE TABLE probe5 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe5;\n",
		"0006_add_probe6.sql":  "-- +goose Up\nCREATE TABLE probe6 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe6;\n",
		"0007_add_probe7.sql":  "-- +goose Up\nCREATE TABLE probe7 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe7;\n",
		"0008_add_probe8.sql":  "-- +goose Up\nCREATE TABLE probe8 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe8;\n",
		"0009_add_probe9.sql":  "-- +goose Up\nCREATE TABLE probe9 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe9;\n",
		"0010_add_probe10.sql": "-- +goose Up\nCREATE TABLE probe10 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe10;\n",
		"0011_add_probe11.sql": "-- +goose Up\nCREATE TABLE probe11 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe11;\n",
		"0012_add_probe12.sql": "-- +goose Up\nCREATE TABLE probe12 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe12;\n",
		"0013_add_probe13.sql": "-- +goose Up\nCREATE TABLE probe13 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe13;\n",
		"0014_add_probe14.sql": "-- +goose Up\nCREATE TABLE probe14 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe14;\n",
		"0015_add_probe15.sql": "-- +goose Up\nCREATE TABLE probe15 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe15;\n",
		"0016_add_probe16.sql": "-- +goose Up\nCREATE TABLE probe16 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe16;\n",
		"0017_add_probe17.sql": "-- +goose Up\nCREATE TABLE probe17 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe17;\n",
		"0018_add_probe18.sql": "-- +goose Up\nCREATE TABLE probe18 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe18;\n",
		"0019_add_probe19.sql": "-- +goose Up\nCREATE TABLE probe19 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe19;\n",
		"0020_add_probe20.sql": "-- +goose Up\nCREATE TABLE probe20 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe20;\n",
		"0021_add_probe21.sql": "-- +goose Up\nCREATE TABLE probe21 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe21;\n",
		"0022_add_probe22.sql": "-- +goose Up\nCREATE TABLE probe22 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe22;\n",
		"0023_add_probe23.sql": "-- +goose Up\nCREATE TABLE probe23 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe23;\n",
		"0024_add_probe24.sql": "-- +goose Up\nCREATE TABLE probe24 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe24;\n",
		"0025_add_probe25.sql": "-- +goose Up\nCREATE TABLE probe25 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe25;\n",
		"0026_add_probe26.sql": "-- +goose Up\nCREATE TABLE probe26 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe26;\n",
		"0027_add_probe27.sql": "-- +goose Up\nCREATE TABLE probe27 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe27;\n",
		"0028_add_probe28.sql": "-- +goose Up\nCREATE TABLE probe28 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe28;\n",
		"0029_add_probe29.sql": "-- +goose Up\nCREATE TABLE probe29 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe29;\n",
		"0030_add_probe30.sql": "-- +goose Up\nCREATE TABLE probe30 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe30;\n",
		"0031_add_probe31.sql": "-- +goose Up\nCREATE TABLE probe31 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe31;\n",
		"0032_add_probe32.sql": "-- +goose Up\nCREATE TABLE probe32 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe32;\n",
		"0033_add_probe33.sql": "-- +goose Up\nCREATE TABLE probe33 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe33;\n",
		"0034_add_probe34.sql": "-- +goose Up\nCREATE TABLE probe34 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe34;\n",
		"0035_add_probe35.sql": "-- +goose Up\nCREATE TABLE probe35 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe35;\n",
		"0036_add_probe36.sql": "-- +goose Up\nCREATE TABLE probe36 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe36;\n",
		"0037_add_probe37.sql": "-- +goose Up\nCREATE TABLE probe37 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe37;\n",
		"0038_add_probe38.sql": "-- +goose Up\nCREATE TABLE probe38 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe38;\n",
		"0039_add_probe39.sql": "-- +goose Up\nCREATE TABLE probe39 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe39;\n",
		"0040_add_probe40.sql": "-- +goose Up\nCREATE TABLE probe40 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe40;\n",
		"0041_add_probe41.sql": "-- +goose Up\nCREATE TABLE probe41 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe41;\n",
		"0042_add_probe42.sql": "-- +goose Up\nCREATE TABLE probe42 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe42;\n",
		"0043_add_probe43.sql": "-- +goose Up\nCREATE TABLE probe43 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe43;\n",
		"0044_add_probe44.sql": "-- +goose Up\nCREATE TABLE probe44 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe44;\n",
		"0046_add_probe46.sql": "-- +goose Up\nCREATE TABLE probe46 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe46;\n",
		"0047_add_probe47.sql": "-- +goose Up\nCREATE TABLE probe47 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe47;\n",
		"0048_add_probe48.sql": "-- +goose Up\nCREATE TABLE probe48 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe48;\n",
		"0049_add_probe49.sql": "-- +goose Up\nCREATE TABLE probe49 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe49;\n",
		"0050_add_probe50.sql": "-- +goose Up\nCREATE TABLE probe50 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe50;\n",
		"0051_add_probe51.sql": "-- +goose Up\nCREATE TABLE probe51 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe51;\n",
		"0052_add_probe52.sql": "-- +goose Up\nCREATE TABLE probe52 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe52;\n",
		"0053_add_probe53.sql": "-- +goose Up\nCREATE TABLE probe53 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe53;\n",
		"0054_add_probe54.sql": "-- +goose Up\nCREATE TABLE probe54 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe54;\n",
		"0055_add_probe55.sql": "-- +goose Up\nCREATE TABLE probe55 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe55;\n",
		"0056_add_probe56.sql": "-- +goose Up\nCREATE TABLE probe56 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe56;\n",
		"0057_add_probe57.sql": "-- +goose Up\nCREATE TABLE probe57 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe57;\n",
		"0058_add_probe58.sql": "-- +goose Up\nCREATE TABLE probe58 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe58;\n",
		"0059_add_probe59.sql": "-- +goose Up\nCREATE TABLE probe59 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe59;\n",
		"0060_add_probe60.sql": "-- +goose Up\nCREATE TABLE probe60 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe60;\n",
		"0061_add_probe61.sql": "-- +goose Up\nCREATE TABLE probe61 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe61;\n",
		"0062_add_probe62.sql": "-- +goose Up\nCREATE TABLE probe62 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe62;\n",
		"0063_add_probe63.sql": "-- +goose Up\nCREATE TABLE probe63 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe63;\n",
		"0064_add_probe64.sql": "-- +goose Up\nCREATE TABLE probe64 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe64;\n",
		"0065_add_probe65.sql": "-- +goose Up\nCREATE TABLE probe65 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe65;\n",
		"0066_add_probe66.sql": "-- +goose Up\nCREATE TABLE probe66 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe66;\n",
		"0067_add_probe67.sql": "-- +goose Up\nCREATE TABLE probe67 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe67;\n",
		"0068_add_probe68.sql": "-- +goose Up\nCREATE TABLE probe68 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe68;\n",
		"0069_add_probe69.sql": "-- +goose Up\nCREATE TABLE probe69 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe69;\n",
		"0070_add_probe70.sql": "-- +goose Up\nCREATE TABLE probe70 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe70;\n",
		"0071_add_probe71.sql": "-- +goose Up\nCREATE TABLE probe71 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe71;\n",
		"0072_add_probe72.sql": "-- +goose Up\nCREATE TABLE probe72 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe72;\n",
	})
	if _, err := ensureUpToDate(context.Background(), db, fsys, ScopeMeta, baselineProbe); err != nil {
		t.Fatalf("first ensureUpToDate: %v", err)
	}

	// Drop the probe table; an up-to-date database must NOT re-run baseline.
	if err := db.Exec("DROP TABLE probe").Error; err != nil {
		t.Fatalf("drop probe: %v", err)
	}
	calls := 0
	wrapped := func(db *gorm.DB) error {
		calls++
		return baselineProbe(db)
	}
	if _, err := ensureUpToDate(context.Background(), db, fsys, ScopeMeta, wrapped); err != nil {
		t.Fatalf("second ensureUpToDate: %v", err)
	}
	if calls != 0 {
		t.Fatalf("baseline ran %d times on up-to-date database, want 0", calls)
	}
	if probeExists(t, db) {
		t.Fatal("baseline re-ran on already-migrated database")
	}
}

func TestCurrentVersion_NoTable(t *testing.T) {
	db := openTestDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	version, ok, err := CurrentVersion(context.Background(), sqlDB, "sqlite")
	if err != nil {
		t.Fatalf("CurrentVersion: %v", err)
	}
	if ok || version != 0 {
		t.Fatalf("version=%d ok=%v, want zero/false on unmigrated database", version, ok)
	}
}

func TestDialectOf(t *testing.T) {
	cases := map[string]string{
		"mysql":      "mysql",
		"MariaDB":    "mysql",
		"postgres":   "postgres",
		"sqlite":     "sqlite3",
		"sqlite3":    "sqlite3",
		"clickhouse": "",
		"":           "",
	}
	for in, want := range cases {
		if got := dialectOf(in); got != want {
			t.Errorf("dialectOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEmbeddedMigrationsIncludeBaseline(t *testing.T) {
	sub, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		t.Fatalf("sub fs: %v", err)
	}
	entries, err := fs.ReadDir(sub, ".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("no embedded migrations found")
	}
	found := false
	for _, e := range entries {
		if filepath.Base(e.Name()) == "0001_baseline.sql" {
			found = true
		}
	}
	if !found {
		t.Fatal("0001_baseline.sql missing from embedded migrations")
	}
}

func tableExists(t *testing.T, db *gorm.DB, name string) bool {
	t.Helper()
	var count int
	if err := db.Raw("SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&count).Error; err != nil {
		t.Fatalf("table exists check: %v", err)
	}
	return count > 0
}

func versionTableExistsFor(t *testing.T, db *gorm.DB) bool {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	exists, err := versionTableExists(context.Background(), sqlDB, "sqlite3")
	if err != nil {
		t.Fatalf("versionTableExists: %v", err)
	}
	_ = sqlDB

	return exists
}

// AUD-090: the baseline bridge must inherit the caller's migration context —
// the version probe and the goose Up run already do.

func TestEnsureUpToDate_ExpiredContextFailsBeforeBaseline(t *testing.T) {
	db := openTestDB(t)
	fsys := probeFSThrough(MinimumRequiredVersion)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // expire before the migration pass starts

	calls := 0
	baseline := func(*gorm.DB) error {
		calls++
		return nil
	}
	_, err := ensureUpToDate(ctx, db, fsys, ScopeMeta, baseline)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	// Fail fast: whichever guard observes the expiry first (usually the
	// context-bound version probe, otherwise the pre-baseline ctx check) must
	// stop the pass with a context error before any bridge statement runs.
	if !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("err = %v, want a context-canceled message", err)
	}
	if calls != 0 {
		t.Fatalf("baseline ran %d times with an expired context, want 0", calls)
	}
	if versionTableExistsFor(t, db) {
		t.Fatal("version table recorded despite cancelled baseline pass; a retry would skip the bridge")
	}
}

func TestEnsureUpToDate_CancelMidBaselinePropagates(t *testing.T) {
	db := openTestDB(t)
	fsys := mapFS(map[string]string{
		"0001_baseline.sql":   "-- +goose Up\nSELECT 1;\n\n-- +goose Down\nSELECT 1;\n",
		"0002_add_probe2.sql": "-- +goose Up\nCREATE TABLE probe2 (id INTEGER PRIMARY KEY);\n\n-- +goose Down\nDROP TABLE probe2;\n",
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var inner error
	baseline := func(handle *gorm.DB) error {
		// Simulate cancellation arriving mid-baseline, then prove the handle
		// handed to the bridge honors it: the statement must fail instead of
		// silently succeeding like the pre-AUD-090 context-free handle.
		cancel()
		inner = handle.Exec("SELECT 1").Error
		return inner
	}
	_, err := ensureUpToDate(ctx, db, fsys, ScopeMeta, baseline)
	if inner == nil {
		t.Fatal("baseline handle ignored the caller context: statement succeeded after cancellation")
	}
	if !errors.Is(inner, context.Canceled) {
		t.Fatalf("baseline statement error = %v, want context.Canceled", inner)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ensureUpToDate error = %v, want wrapped context.Canceled", err)
	}
	if !strings.Contains(err.Error(), "baseline") {
		t.Fatalf("err = %v, want a baseline-scoped message", err)
	}
	// Baseline failed → goose Up never ran → no version recorded, so the
	// existing restart-retry policy re-runs the bridge on the next boot.
	if versionTableExistsFor(t, db) {
		t.Fatal("version table recorded despite mid-baseline cancellation")
	}
}

func TestEnsureUpToDate_CancelledBaselineConvergesOnRetry(t *testing.T) {
	db := openTestDB(t)
	fsys := probeFSThrough(MinimumRequiredVersion)

	// First boot: context expires before the bridge → fail fast, nothing recorded.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ensureUpToDate(ctx, db, fsys, ScopeMeta, baselineProbe); !errors.Is(err, context.Canceled) {
		t.Fatalf("first boot err = %v, want context.Canceled", err)
	}

	// Second boot (the existing retry policy): fresh context, the bridge
	// re-runs and catch-up advances the version to the required floor.
	version, err := ensureUpToDate(context.Background(), db, fsys, ScopeMeta, baselineProbe)
	if err != nil {
		t.Fatalf("retry boot: %v", err)
	}
	if version != MinimumRequiredVersion {
		t.Fatalf("version = %d, want %d", version, MinimumRequiredVersion)
	}
	if !probeExists(t, db) {
		t.Fatal("baseline did not run on retry boot")
	}
	if !tableExists(t, db, fmt.Sprintf("probe%d", MinimumRequiredVersion)) {
		t.Fatalf("catch-up migration probe%d missing on retry boot", MinimumRequiredVersion)
	}
}
