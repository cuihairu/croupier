package metrics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// --- gopsutil error branches (HOST_PROC pointing at a fake /proc, moved up from sidecar) ---

func TestCollectDisksPartitionsError(t *testing.T) {
	// HOST_PROC points at an empty dir: mountinfo/mounts are missing -> Partitions errors and returns early.
	t.Setenv("HOST_PROC", t.TempDir())

	c := NewCollector("agent-disk-err")
	assert.Empty(t, c.collectDisks())
}

func TestCollectDisksUsageErrorSkipsMount(t *testing.T) {
	root := t.TempDir()
	procDir := filepath.Join(root, "proc")
	pidDir := filepath.Join(procDir, "1")
	require.NoError(t, os.MkdirAll(pidDir, 0o755))

	// The filesystems file must exist (with all=false, a missing file errors directly).
	require.NoError(t, os.WriteFile(filepath.Join(procDir, "filesystems"), []byte("ext4\n"), 0o644))

	realMount := t.TempDir()
	missingMount := filepath.Join(root, "definitely-missing-mount")
	require.NoError(t, os.WriteFile(filepath.Join(pidDir, "mountinfo"), []byte(fmt.Sprintf(
		"36 35 98:0 / %s rw,relatime - ext4 /dev/root rw\n"+
			"37 36 99:1 / %s rw,relatime - ext4 /dev/root rw\n",
		missingMount, realMount,
	)), 0o644))

	t.Setenv("HOST_PROC", procDir)

	c := NewCollector("agent-disk-usage")
	disks := c.collectDisks()
	require.Len(t, disks, 1, "unstatable mountpoint must be skipped, real one kept")
	assert.Equal(t, realMount, disks[0].MountPoint)
}

func TestCollectNetworksIOCountersError(t *testing.T) {
	// HOST_PROC points at an empty dir: net/dev is missing -> IOCounters errors and returns early.
	t.Setenv("HOST_PROC", t.TempDir())

	c := NewCollector("agent-net-err")
	assert.Empty(t, c.collectNetworks())
}

// --- collection and reporting loop ---

func TestCollectBasic(t *testing.T) {
	c := NewCollector("agent-collect")
	report := c.Collect(context.Background())
	require.NotNil(t, report)
	assert.Equal(t, "agent-collect", report.AgentId)
	assert.NotZero(t, report.Timestamp)
	assert.NotEmpty(t, report.Custom)
	assert.Contains(t, report.Custom, "go_num_goroutines")
	// No supervised-process fields without a sampler
	assert.Empty(t, report.SupervisedProcesses)
}

func TestStartReportingImmediateAndPeriodic(t *testing.T) {
	c := NewCollector("agent-mc")
	ctx, cancel := context.WithCancel(context.Background())

	reports := make(chan *opsv1.MetricsReport, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.StartReporting(ctx, 50*time.Millisecond, func(r *opsv1.MetricsReport) {
			reports <- r
		})
	}()

	select {
	case r := <-reports:
		require.NotNil(t, r)
		assert.Equal(t, "agent-mc", r.AgentId)
	case <-time.After(10 * time.Second):
		t.Fatal("no immediate report received")
	}

	select {
	case r := <-reports:
		require.NotNil(t, r)
	case <-time.After(10 * time.Second):
		t.Fatal("no periodic report received")
	}

	// Stop and wait for the loop to actually exit: cancel alone returns while
	// the goroutine may still be inside Collect reading the listPids seam —
	// a later test's stubPids swap then races that read (-race proven in the
	// nightly deep suite, 2026-12-03, attributed to the NEXT test writing
	// listPids). Waiting here orders the seam restore after the last read.
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("reporting loop did not stop")
	}
}

type fakeSampler struct {
	snaps  []*opsv1.SupervisedProcessSnapshot
	events []*opsv1.SupervisorEvent
}

func (f *fakeSampler) SampleSupervisedProcesses() []*opsv1.SupervisedProcessSnapshot {
	return f.snaps
}

func (f *fakeSampler) SupervisorEventsSince(lastSeq int64) []*opsv1.SupervisorEvent {
	var out []*opsv1.SupervisorEvent
	for _, e := range f.events {
		if e.Seq > lastSeq {
			out = append(out, e)
		}
	}
	return out
}

func TestCollectFoldsSamplerSnapshotAndEvents(t *testing.T) {
	s := &fakeSampler{
		snaps:  []*opsv1.SupervisedProcessSnapshot{{Name: "sleeper"}},
		events: []*opsv1.SupervisorEvent{{Seq: 7}},
	}
	c := NewCollector("agent-1").WithSampler(s)
	report := c.Collect(context.Background())
	require.NotEmpty(t, report.SupervisedProcesses)
	assert.Equal(t, "sleeper", report.SupervisedProcesses[0].Name)
	require.Len(t, report.SupervisorEvents, 1)
	assert.Equal(t, int64(7), report.SupervisorEvents[0].Seq)
	assert.Equal(t, int64(7), c.lastSamplerSeq()) // cursor advanced

	// No new events after the cursor: nothing carried
	report2 := c.Collect(context.Background())
	assert.Empty(t, report2.SupervisorEvents)
}

// fakeProbeSampler Drain semantics: empties after the first batch (simulating report-window reset).
type fakeProbeSampler struct {
	batches [][]*opsv1.ProbeStats
	calls   int
}

func (f *fakeProbeSampler) DrainProbeStats() []*opsv1.ProbeStats {
	f.calls++
	if len(f.batches) == 0 {
		return nil
	}
	out := f.batches[0]
	f.batches = f.batches[1:]
	return out
}

func TestCollectFoldsProbeStats(t *testing.T) {
	ps := &fakeProbeSampler{batches: [][]*opsv1.ProbeStats{
		{{Target: "redis:6379", Checked: 5, Failed: 1}},
	}}
	c := NewCollector("agent-1").WithProbeSampler(ps)
	report := c.Collect(context.Background())
	require.Len(t, report.ProbeStats, 1)
	assert.Equal(t, "redis:6379", report.ProbeStats[0].Target)
	assert.EqualValues(t, 1, report.ProbeStats[0].Failed)

	// Drain already reset: the next report window has no data and must not carry empty elements.
	report2 := c.Collect(context.Background())
	assert.Empty(t, report2.ProbeStats)
	assert.Equal(t, 2, ps.calls)
}

func TestCollectWithoutProbeSampler(t *testing.T) {
	c := NewCollector("agent-1")
	assert.Empty(t, c.Collect(context.Background()).ProbeStats)
}

func TestNilCollectorSafe(t *testing.T) {
	var c *Collector
	assert.Nil(t, c.WithSampler(nil))
	assert.Nil(t, c.WithProbeSampler(nil))
	// All nil-receiver calls are safe no-ops: reading the cursor gives 0; writing neither panics nor takes effect.
	assert.Equal(t, int64(0), c.lastSamplerSeq())
	c.setLastSamplerSeq(3)
	assert.Equal(t, int64(0), c.lastSamplerSeq())
}
