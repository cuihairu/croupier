package runner

// Extra tests for alert_spool.go: legacy map format recovery, skipping empty
// and duplicate keys in entries, hitForKey found and miss, enqueue rollback
// when the writer is nil, and MkdirAll / rename failure injection in
// writeFileAtomic.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/cuihairu/croupier/agents/capture/gate"
	"github.com/stretchr/testify/require"
)

func spoolHit(rule string) gate.Hit {
	return gate.Hit{
		Rule: rule, Table: "game.items", Key: "9001",
		Event: connector.ChangeEvent{
			Position: connector.Position{Kind: "gtid", Value: "g-" + rule},
			TsUnixMs: 1_700_000_000_000,
		},
	}
}

func TestAlertSpool_RecoversLegacyMapFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "alerts.json")
	// legacy format: map[string]gate.Hit; keys deliberately out of order to verify sorting by key after recovery
	legacy := map[string]gate.Hit{
		"b-key": spoolHit("rule-b"),
		"a-key": spoolHit("rule-a"),
	}
	data, err := json.Marshal(legacy)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o644))

	s := newAlertSpool(path)
	got, ok := s.next()
	require.True(t, ok)
	require.Equal(t, "rule-a", got.Rule, "order must sort by key after legacy recovery")
	require.Equal(t, 2, s.spoolCountOn(t))

	// after recovery, enqueueing again must rewrite the file in entries form and include the legacy entries
	require.NoError(t, s.enqueue(spoolHit("rule-c")))
	var file alertSpoolFile
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &file))
	require.Len(t, file.Entries, 3)
	require.Equal(t, "a-key", file.Entries[0].Key, "persisted order stays sorted")
}

func TestAlertSpool_SkipsEmptyAndDuplicateKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "alerts.json")
	file := alertSpoolFile{Entries: []alertSpoolEntry{
		{Key: "", Hit: spoolHit("rule-empty")}, // empty key dropped
		{Key: "k-b", Hit: spoolHit("rule-b1")}, // first occurrence kept
		{Key: "k-b", Hit: spoolHit("rule-b2")}, // duplicate key skipped
		{Key: "k-a", Hit: spoolHit("rule-a1")}, // appended after
	}}
	data, err := json.Marshal(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o644))

	s := newAlertSpool(path)
	require.Equal(t, 2, s.spoolCountOn(t))
	require.Equal(t, []string{"k-b", "k-a"}, s.order)
	got, ok := s.next()
	require.True(t, ok)
	require.Equal(t, "rule-b1", got.Rule, "duplicate keeps first occurrence")
}

func TestAlertSpool_HitForKeyFoundAndMiss(t *testing.T) {
	s := newAlertSpool(filepath.Join(t.TempDir(), "alerts.json"))
	hit := spoolHit("rule-x")
	require.NoError(t, s.enqueue(hit))

	found := s.hitForKey(s.key(hit))
	require.Equal(t, "rule-x", found.Rule)
	require.Equal(t, "9001", found.Key)

	var miss = s.hitForKey("no-such-key")
	require.Empty(t, miss.Rule)
	require.Empty(t, miss.Key)
}

func (s *alertSpool) spoolCountOn(t *testing.T) int {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.pending)
}

func TestAlertSpool_NilWriterRollsBackEnqueue(t *testing.T) {
	s := newAlertSpool(filepath.Join(t.TempDir(), "alerts.json"))
	first := spoolHit("rule-1")
	require.NoError(t, s.enqueue(first))

	// write handle unavailable: the second enqueue errors and rolls back, first stays pending
	s.writeFile = nil
	err := s.enqueue(spoolHit("rule-2"))
	require.ErrorContains(t, err, "writer unavailable")
	require.Equal(t, 1, s.spoolCountOn(t))
	require.Equal(t, []string{s.key(first)}, s.order)
}

func TestWriteFileAtomic_MkdirAllFailure(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o644))
	// a path component is a regular file → MkdirAll fails
	require.Error(t, writeFileAtomic(filepath.Join(blocker, "sub", "alerts.json"), []byte("{}")))
}

func TestWriteFileAtomic_CreateTempFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores dir permissions, cannot force CreateTemp failure")
	}
	ro := filepath.Join(t.TempDir(), "ro")
	require.NoError(t, os.Mkdir(ro, 0o500))
	require.Error(t, writeFileAtomic(filepath.Join(ro, "alerts.json"), []byte("{}")))
}

func TestWriteFileAtomic_RenameFailure(t *testing.T) {
	dir := t.TempDir()
	// target path is an existing directory: renaming a file onto it fails, temp file must be cleaned up
	target := filepath.Join(dir, "occupied")
	require.NoError(t, os.Mkdir(target, 0o755))
	require.Error(t, writeFileAtomic(target, []byte("{}")))
	leftovers, err := filepath.Glob(filepath.Join(dir, ".alerts-*"))
	require.NoError(t, err)
	require.Empty(t, leftovers, "temp file must be removed on rename failure")
}
