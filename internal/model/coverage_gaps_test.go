package model

import (
	"context"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newModelTestDB(t *testing.T, models ...interface{}) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(models...))
	return db
}

// ---- PlatformSettingModel (previously 0%) ----

func TestPlatformSettingModelMethods(t *testing.T) {
	db := newModelTestDB(t, &PlatformSetting{})
	m := NewPlatformSettingModel(db)
	ctx := context.Background()

	// Get not-found -> ok=false, no error
	_, ok, err := m.Get(ctx, "site.name")
	require.NoError(t, err)
	assert.False(t, ok)

	// Set empty value -> error
	require.Error(t, m.Set(ctx, "site.name", []byte("  "), "admin"))

	// Set → Get → List
	require.NoError(t, m.Set(ctx, "site.name", []byte(`"demo"`), "admin"))
	raw, ok, err := m.Get(ctx, "site.name")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, `"demo"`, string(raw))

	// Set the same key again -> upsert overwrite
	require.NoError(t, m.Set(ctx, "site.name", []byte(`"v2"`), "admin2"))
	raw, _, err = m.Get(ctx, "site.name")
	require.NoError(t, err)
	assert.Equal(t, `"v2"`, string(raw))

	require.NoError(t, m.Set(ctx, "features.dev", []byte(`true`), "admin"))
	all, err := m.List(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 2)

	// Clear existing/non-existing
	require.NoError(t, m.Clear(ctx, "site.name"))
	require.ErrorIs(t, m.Clear(ctx, "site.name"), gorm.ErrRecordNotFound)
}

// ---- ToolLink validation and listing (previously 0%) ----

func TestValidateToolLink(t *testing.T) {
	assert.ErrorContains(t, ValidateToolLink(&ToolLink{Name: "", URL: "https://x"}), "name")
	assert.ErrorContains(t, ValidateToolLink(&ToolLink{Name: "n", URL: "ftp://x"}), "http")
	assert.ErrorContains(t, ValidateToolLink(&ToolLink{Name: "n", URL: "https://x", Category: "bogus"}), "category")

	tool := &ToolLink{Name: "  jenkins  ", URL: "  https://ci.example.com  "}
	require.NoError(t, ValidateToolLink(tool))
	assert.Equal(t, "jenkins", tool.Name)
	assert.Equal(t, "other", tool.Category) // default category
}

func TestToolLinkModelListScopes(t *testing.T) {
	db := newModelTestDB(t, &ToolLink{})
	m := NewToolLinkModel(db)
	ctx := context.Background()

	require.NoError(t, db.Create(&ToolLink{Name: "global-tool", URL: "https://g", Category: "ci", Enabled: true}).Error)
	require.NoError(t, db.Create(&ToolLink{Name: "scoped-tool", URL: "https://s", Category: "repo", GameID: "demo", Env: "prod", Enabled: true}).Error)
	// gorm default:true turns a zero-value false into true -- use an explicit Update to disable
	require.NoError(t, db.Create(&ToolLink{Name: "disabled-tool", URL: "https://d", Category: "ci"}).Error)
	require.NoError(t, db.Model(&ToolLink{}).Where("name = ?", "disabled-tool").Update("enabled", false).Error)

	// with game scope: global + this game
	items, err := m.List(ctx, ToolQueryOptions{GameID: "demo", Env: "prod"})
	require.NoError(t, err)
	assert.Len(t, items, 2)

	// no scope: global only
	items, err = m.List(ctx, ToolQueryOptions{})
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "global-tool", items[0].Name)
}

// ---- FAQ Vote / SlugExists (previously 0%) ----

func TestFAQModelVoteAndSlugExists(t *testing.T) {
	db := newModelTestDB(t, &FAQ{})
	m := NewFAQModel(db)
	ctx := context.Background()

	faq := &FAQ{Question: "q", Answer: "a", Slug: "how-to"}
	require.NoError(t, db.Create(faq).Error)

	// empty slug -> false
	exists, err := m.SlugExists(ctx, "", 0)
	require.NoError(t, err)
	assert.False(t, exists)

	exists, err = m.SlugExists(ctx, "how-to", 0)
	require.NoError(t, err)
	assert.True(t, exists)

	// exclude self
	exists, err = m.SlugExists(ctx, "how-to", faq.ID)
	require.NoError(t, err)
	assert.False(t, exists)

	require.NoError(t, m.Vote(ctx, faq.ID, true))
	require.NoError(t, m.Vote(ctx, faq.ID, true))
	require.NoError(t, m.Vote(ctx, faq.ID, false))
	var got FAQ
	require.NoError(t, db.First(&got, faq.ID).Error)
	assert.Equal(t, 2, got.HelpfulCount)
	assert.Equal(t, 1, got.UnhelpfulCount)

	// non-existent FAQ -> ErrRecordNotFound
	require.ErrorIs(t, m.Vote(ctx, 9999, true), gorm.ErrRecordNotFound)
}

// ---- Hotpatch: FindOne/Create/BucketHit/NormalizeFramework (previously 0%) ----

func TestHotpatchModelAndBucketHit(t *testing.T) {
	db := newModelTestDB(t, &Hotpatch{})
	m := NewHotpatchModel(db)
	ctx := context.Background()

	// FindOne not-found
	_, err := m.FindOne(ctx, 42)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	hp := &Hotpatch{GameID: "demo", Env: "prod", Framework: "skynet", Status: "draft", RolloutPercent: 100, RolloutSeed: "s1"}
	require.NoError(t, m.Create(ctx, hp))
	got, err := m.FindOne(ctx, hp.ID)
	require.NoError(t, err)
	assert.Equal(t, "skynet", got.Framework)

	// Update partial fields
	require.NoError(t, m.Update(ctx, hp.ID, map[string]interface{}{"status": "testing"}))

	// BucketHit boundaries
	assert.True(t, (&Hotpatch{RolloutPercent: 100}).BucketHit("any"))
	assert.False(t, (&Hotpatch{RolloutPercent: 0, RolloutSeed: "s"}).BucketHit("any"))
	assert.True(t, (&Hotpatch{RolloutPercent: 99, RolloutSeed: "seed"}).BucketHit("n1")) // hash almost certainly hits

	// NormalizeHotpatchFramework
	n, ok := NormalizeHotpatchFramework("  SKYNET ")
	assert.True(t, ok)
	assert.Equal(t, "skynet", n)
	_, ok = NormalizeHotpatchFramework("nope")
	assert.False(t, ok)
}

// ---- GameRelease Create/Update (previously 0%) ----

func TestGameReleaseModelCreateUpdate(t *testing.T) {
	db := newModelTestDB(t, &GameRelease{})
	m := NewGameReleaseModel(db)
	ctx := context.Background()

	rel := &GameRelease{GameID: "demo", Env: "prod", Channel: "official", Platform: "android", Version: "1.0.0", Type: ReleaseTypeFull, Status: ReleaseStatusDraft}
	require.NoError(t, m.Create(ctx, rel))
	require.NotZero(t, rel.ID)

	require.NoError(t, m.Update(ctx, rel.ID, map[string]interface{}{"status": ReleaseStatusUploading}))
	got, err := m.FindOne(ctx, rel.ID)
	require.NoError(t, err)
	assert.Equal(t, ReleaseStatusUploading, got.Status)
}

// ---- TaskSchedule: LastRunStatus branches + ListRunLogs (previously 0%) ----

func TestTaskScheduleLastRunStatusAndRunLogs(t *testing.T) {
	db := newModelTestDB(t, &TaskRun{}, &TaskScheduleRunLog{})
	m := NewTaskScheduleModel(db)
	ctx := context.Background()

	// empty ID -> ""
	status, err := m.LastRunStatus(ctx, "demo", "prod", "")
	require.NoError(t, err)
	assert.Equal(t, "", status)

	// not-found -> ""
	status, err = m.LastRunStatus(ctx, "demo", "prod", "nope")
	require.NoError(t, err)
	assert.Equal(t, "", status)

	// non-terminal -> ""
	require.NoError(t, db.Create(&TaskRun{TaskID: "t-run", Status: "running"}).Error)
	status, err = m.LastRunStatus(ctx, "demo", "prod", "t-run")
	require.NoError(t, err)
	assert.Equal(t, "", status)

	// terminal -> as-is
	require.NoError(t, db.Model(&TaskRun{}).Where("task_id = ?", "t-run").Update("status", "succeeded").Error)
	status, err = m.LastRunStatus(ctx, "demo", "prod", "t-run")
	require.NoError(t, err)
	assert.Equal(t, "succeeded", status)

	// ListRunLogs pagination: each planned occurrence needs a distinct slot,
	// even when several inserts fit in a single wall-clock tick.
	firstSlot := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		slot := firstSlot.Add(time.Duration(i) * time.Minute)
		require.NoError(t, db.Create(&TaskScheduleRunLog{ScheduleID: 7, Slot: slot, Status: "dispatched"}).Error)
	}
	logs, total, err := m.ListRunLogs(ctx, 7, 1, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	assert.Len(t, logs, 2)
	logs, total, err = m.ListRunLogs(ctx, 7, 0, 0) // no pagination -> full set
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	assert.Len(t, logs, 3)
}

// ---- pure functions / accessors ----

func TestUnmarshalTermDisplayText(t *testing.T) {
	assert.Nil(t, UnmarshalTermDisplayText(""))
	assert.Nil(t, UnmarshalTermDisplayText("not json"))
	m := UnmarshalTermDisplayText(`{"zh-CN":"玩家"}`)
	assert.Equal(t, "玩家", m["zh-CN"])
}

func TestBackupUpdateByBackupID(t *testing.T) {
	db := newModelTestDB(t, &Backup{})
	m := NewBackupModel(db)
	ctx := context.Background()

	b := &Backup{BackupID: "bk-1", Name: "n", Type: "full", Status: "running"}
	require.NoError(t, db.Create(b).Error)
	require.NoError(t, m.UpdateByBackupID(ctx, "bk-1", map[string]interface{}{"status": "completed"}))

	var got Backup
	require.NoError(t, db.Where("backup_id = ?", "bk-1").First(&got).Error)
	assert.Equal(t, "completed", got.Status)
}

func TestModelDBAccessors(t *testing.T) {
	db := newModelTestDB(t, &ConfigVersion{}, &Ticket{})
	assert.Same(t, db, NewConfigVersionModel(db).DB())
	assert.Same(t, db, NewTicketModel(db).DB())
}
