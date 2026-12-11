package store_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/store"
)

// The snapshot-diff commit prunes the rows a WriteSet leaves out: a keyed row
// is kept, every other row is pruned, and a set without keys clears its
// tables. This pins the prune contract that the ban batch/unban chain relies
// on (a wrong prune there made batch unban answer lifted=0 success=true).
func TestCommitOpPruneWithUnkeyedWriteSet(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "prune.db")
	seed, err := seededBackend(t, dsn)
	if err != nil {
		t.Fatal(err)
	}
	bansBefore := listTotal(t, seed.BanList)
	if bansBefore == 0 {
		t.Fatal("seed produced no bans")
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}

	// The in-memory store is untouched by a raw CommitOp (it commits the
	// caller's in-memory snapshot), so the commit runs on its own backend and
	// the assertions re-read the database afterwards.
	writeBackend, err := store.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer writeBackend.Close()
	target := store.Ban{ID: "ban-prune-keep", PlayerID: "20027", Status: "active"}
	commitPruneWriteSet(t, "keep", writeBackend, store.WriteSet{Bans: []store.Ban{target}})

	// Rebuilding the store flush-loads from the database so the snapshot is
	// current before the next commit (a commit writes the whole snapshot).
	reopened, err := store.NewStore("demo-game", "demo", writeBackend)
	if err != nil {
		t.Fatal(err)
	}
	kept := listItems(t, reopened.BanList)
	if len(kept) != 1 || kept[0].ID != target.ID {
		t.Fatalf("bans after a keyed write set = %v, want only %q (the %d seeded rows must be pruned)", kept, target.ID, bansBefore)
	}

	commitPruneWriteSet(t, "clear", writeBackend, store.WriteSet{})
	reopened, err = store.NewStore("demo-game", "demo", writeBackend)
	if err != nil {
		t.Fatal(err)
	}
	if got := listItems(t, reopened.BanList); len(got) != 0 {
		t.Fatalf("bans after a keyless write set = %v, want the table cleared", got)
	}
}

type listedRow struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

func listItems(t *testing.T, fn func(context.Context, []byte) ([]byte, error)) []listedRow {
	t.Helper()
	out, err := fn(context.Background(), []byte(`{"current":1,"pageSize":1000}`))
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		Items []listedRow `json:"items"`
	}
	if err := json.Unmarshal(out, &view); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	return view.Items
}

func seededBackend(t *testing.T, dsn string) (*store.Store, error) {
	t.Helper()
	backend, err := store.Open(dsn)
	if err != nil {
		return nil, err
	}
	s, err := store.NewStore("demo-game", "demo", backend)
	if err != nil {
		return nil, err
	}
	if _, err := s.EnsureSeed(1, store.DefaultSeedAnchor.UnixMilli(), false); err != nil {
		return nil, err
	}
	return s, nil
}

func commitPruneWriteSet(t *testing.T, name string, backend store.Backend, set store.WriteSet) {
	t.Helper()
	key := store.IdemKey{GameID: "demo-game", Env: "demo", Op: "regression.prune", OperationID: name}
	begun, err := backend.BeginOp(key, "fp")
	if err != nil || begun.Decision != store.BeginProceed {
		t.Fatalf("begin: decision=%v err=%v", begun.Decision, err)
	}
	if err := backend.CommitOp(key, []byte(`{"ok":true}`), set); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

func listTotal(t *testing.T, fn func(context.Context, []byte) ([]byte, error)) int {
	t.Helper()
	out, err := fn(context.Background(), []byte(`{"current":1,"pageSize":1000}`))
	if err != nil {
		t.Fatal(err)
	}
	var view struct {
		Total *int `json:"total"`
	}
	if err := json.Unmarshal(out, &view); err != nil || view.Total == nil {
		t.Fatalf("decode list: %v (%s)", err, string(out))
	}
	return *view.Total
}
