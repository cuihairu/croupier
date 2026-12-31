// Coverage: Scheduler periodic backup scheduling — enumerate registered enabled sources to trigger
// real backups, skip disabled sources, report a missing store, guard in-flight runs, and fire RunOnce on Loop ticks.
package backupexec

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/objstore"
	"github.com/cuihairu/croupier/internal/testdb"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// newSchedulerTestEnv builds a file-backed metadata DB, a real sqlite source, and a file object store.
func newSchedulerTestEnv(t *testing.T) (*Scheduler, *model.BackupModel, *model.DBSourceModel, string) {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "meta.db")), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&model.Backup{}, &model.DBSource{}))

	srcPath := filepath.Join(t.TempDir(), "src.db")
	srcDB, err := gorm.Open(gsqlite.Open(srcPath), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, srcDB)
	require.NoError(t, srcDB.Exec("CREATE TABLE t (id integer)").Error)
	require.NoError(t, srcDB.Exec("INSERT INTO t VALUES (1)").Error)
	require.NoError(t, srcDB.Exec("INSERT INTO t VALUES (2)").Error)

	store, err := objstore.OpenFile(context.Background(), objstore.Config{BaseDir: t.TempDir()})
	require.NoError(t, err)

	backups := model.NewBackupModel(db)
	sources := model.NewDBSourceModel(db)
	return NewScheduler(backups, sources, store), backups, sources, srcPath
}

// insertSource creates a data source. Note: the Enabled column has gorm default:true; passing
// false to Create treats it as a zero value and omits it (stored as true), so disabling must force
// the write via Update(map).
func insertSource(t *testing.T, sources *model.DBSourceModel, name, driver, dsn, game, env string, enabled bool) uint {
	t.Helper()
	src := &model.DBSource{
		Name: name, Driver: driver, DSN: dsn, GameID: game, Env: env, Enabled: true,
	}
	require.NoError(t, sources.Create(context.Background(), src))
	if !enabled {
		require.NoError(t, sources.Update(context.Background(), src.ID, map[string]interface{}{"enabled": false}))
	}
	return src.ID
}

// TestScheduler_RunOnce_BacksUpEnabledSources enumerates enabled sources, triggers real backups,
// and checks for succeeded; disabled sources produce no backup record.
func TestScheduler_RunOnce_BacksUpEnabledSources(t *testing.T) {
	ctx := context.Background()
	sched, backups, sources, srcPath := newSchedulerTestEnv(t)
	insertSource(t, sources, "g1-prod", "sqlite", srcPath, "game1", "prod", true)
	insertSource(t, sources, "g2-staging", "sqlite", srcPath, "game2", "staging", false)

	require.NoError(t, sched.RunOnce(ctx))

	require.Eventually(t, func() bool {
		items, _, lerr := backups.List(ctx, model.ListBackupsOptions{
			PaginationOptions: model.NewPagination(1, 100),
			GameID:            "game1",
			Env:               "prod",
		})
		return lerr == nil && len(items) > 0 && items[0].Status == "succeeded"
	}, 10*time.Second, 100*time.Millisecond)

	// Disabled sources produce no backup records.
	items, _, err := backups.List(ctx, model.ListBackupsOptions{
		PaginationOptions: model.NewPagination(1, 100),
		GameID:            "game2",
		Env:               "staging",
	})
	require.NoError(t, err)
	assert.Empty(t, items, "disabled source must not be backed up")

	// Successful backup records carry ownership and the source name.
	got, _, err := backups.List(ctx, model.ListBackupsOptions{
		PaginationOptions: model.NewPagination(1, 100),
		GameID:            "game1",
		Env:               "prod",
	})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "game1", got[0].GameID)
	assert.Equal(t, "prod", got[0].Env)
	assert.Equal(t, "g1-prod", got[0].SourceName)
	assert.NotEmpty(t, got[0].Location)
	assert.NotEmpty(t, got[0].Checksum)
}

// TestScheduler_RunOnce_NotInitialized reports an error with no sources or no store.
func TestScheduler_RunOnce_NotInitialized(t *testing.T) {
	ctx := context.Background()
	err := (*Scheduler)(nil).RunOnce(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not initialized")

	s := NewScheduler(nil, nil, nil)
	err = s.RunOnce(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not initialized")
}

// TestScheduler_RunOnce_NoStore reports an error when no object store is configured (not wired).
func TestScheduler_RunOnce_NoStore(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "meta.db")), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&model.Backup{}, &model.DBSource{}))
	s := NewScheduler(model.NewBackupModel(db), model.NewDBSourceModel(db), nil)
	err = s.RunOnce(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "object store not configured")
}

// TestScheduler_InflightGuard covers begin/end duplicate-run prevention.
func TestScheduler_InflightGuard(t *testing.T) {
	s := NewScheduler(nil, nil, nil)
	require.True(t, s.begin("game1/prod"))
	require.False(t, s.begin("game1/prod"), "already in-flight must be rejected")
	s.end("game1/prod")
	require.True(t, s.begin("game1/prod"), "after end must be accepted again")
}

// TestScheduler_Loop_TickFires fires RunOnce at least once on a Loop tick, then exits on cancel.
func TestScheduler_Loop_TickFires(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sched, backups, sources, srcPath := newSchedulerTestEnv(t)
	insertSource(t, sources, "g1-prod", "sqlite", srcPath, "game1", "prod", true)

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		sched.Loop(ctx, time.Millisecond)
	}()

	require.Eventually(t, func() bool {
		items, _, lerr := backups.List(context.Background(), model.ListBackupsOptions{
			PaginationOptions: model.NewPagination(1, 100),
			GameID:            "game1",
			Env:               "prod",
		})
		return lerr == nil && len(items) > 0
	}, 5*time.Second, 20*time.Millisecond)

	cancel()
	<-stopped
	// When the backup row is persisted (pending), the pass goroutine is still writing snapshot files
	// into TempDir — returning at this point races t.TempDir's RemoveAll with it (observed in CI as
	// spurious "directory not empty" failures). Wait for in-flight passes to drain (end runs after the
	// pass finishes); Loop has already stopped dispatching on cancel, so a full drain means all files
	// have been written.
	require.Eventually(t, func() bool {
		sched.mu.Lock()
		defer sched.mu.Unlock()
		return len(sched.inflight) == 0
	}, 10*time.Second, 5*time.Millisecond)
}
