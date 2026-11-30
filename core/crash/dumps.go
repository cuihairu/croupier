package crash

import (
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Snapshot is a read-only description of a dump artifact.
type Snapshot struct {
	Name    string
	Path    string
	Size    int64
	ModTime time.Time
}

// DumpStore is the root of agent-managed dump artifacts: one subdirectory per
// managed process (root/<process/>); panel list/download/sweep are bounded by it (#67 S3 wiring).
type DumpStore struct {
	root string
}

// NewDumpStore declares the artifact root (created lazily on first write, not eagerly).
func NewDumpStore(root string) *DumpStore { return &DumpStore{root: root} }

// Root returns the artifact root directory.
func (s *DumpStore) Root() string { return s.root }

// DirFor returns the artifact subdirectory of a managed process.
func (s *DumpStore) DirFor(processName string) string {
	return filepath.Join(s.root, processName)
}

// List lists a process's dumps, newest to oldest; returns an empty table if absent.
func (s *DumpStore) List(processName string) ([]Snapshot, error) {
	dir := s.DirFor(processName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Snapshot
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // removed during the polling gap; skip
		}
		out = append(out, Snapshot{
			Name:    e.Name(),
			Path:    filepath.Join(dir, e.Name()),
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out, nil
}

// SweepDefaults: default retention and quota values (approved research §8: 72h / 2GiB).
const (
	DefaultRetention = 72 * time.Hour
	DefaultQuota     = int64(2 << 30) // 2GiB
)

// Sweep applies retention + quota cleanup to one process's artifacts: delete
// expired files first, then oldest-first until within quota. Returns files removed; a missing dir is a no-op.
func (s *DumpStore) Sweep(processName string, retention time.Duration, quotaBytes int64) (int, error) {
	snaps, err := s.List(processName)
	if err != nil || len(snaps) == 0 {
		return 0, err
	}
	if retention <= 0 {
		retention = DefaultRetention
	}
	if quotaBytes <= 0 {
		quotaBytes = DefaultQuota
	}
	removed := 0
	cutoff := time.Now().Add(-retention)
	var total int64
	kept := snaps[:0]
	for _, sn := range snaps {
		if sn.ModTime.Before(cutoff) {
			if os.Remove(sn.Path) == nil {
				removed++
			}
			continue
		}
		total += sn.Size
		kept = append(kept, sn)
	}
	// kept is newest-first; delete the over-quota portion from the tail (oldest).
	for i := len(kept) - 1; i >= 0 && total > quotaBytes; i-- {
		if os.Remove(kept[i].Path) == nil {
			removed++
			total -= kept[i].Size
		}
	}
	return removed, nil
}
