// Package agent provides Ops server implementation.
// This replaces the gRPC-based Ops server with a lightweight implementation.
package agent

import (
	"os/exec"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	processcore "github.com/cuihairu/croupier/core/process"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func restartConfig(config ManagedProcessConfig) processcore.RestartConfig {
	return processcore.RestartConfig{
		InitialBackoff: config.RestartBackoffInitial,
		MaxBackoff:     config.RestartBackoffMax,
		BreakerLimit:   config.RestartBreakerLimit,
	}
}

// OpsServer implements ops functionality for the agent.
// It provides system info, process management, and command execution capabilities.
//
// Ops-domain boundary: this is the Agent-side executor (gRPC surface on the
// agent host). The Server-side counterpart is internal/api/ops (REST DTO +
// orchestration, forwarding over the control tunnel) — same domain name,
// disjoint responsibilities and stores.
type OpsServer struct {
	mu      sync.RWMutex
	config  *OpsConfig
	agentID string
	version string

	// Managed process tracking
	processes map[string]*managedProcess

	// supLog is the supervisor event ring plus rotated files (the agent-side truth of the S2 dual channel).
	supLog *supervisorEventLog

	// desired is the managed-process management state (§10.3 management state surface): the operator's manual start/stop
	// desire survives agent restarts, and boot autostart no longer wrongly starts a process that was intentionally stopped.
	desired *desiredStateStore

	// schedPause is the schedule pause state (§10.2 pause and resume; the pause subject is the schedule): the operator's
	// cron freeze intent for a maintenance window survives agent restarts; scheduleTick skips paused processes.
	schedPause *schedulePauseStore

	// Schedule state (§10.6): scheds is compiled at construction time (unchanged after config construction; read by both snapshots and
	// the loop); schedStop is closed by Stop; schedFired belongs only to the schedule loop goroutine;
	// schedTick defaults to 30s (a test hook, lengthened when driving scheduleTick directly).
	scheds     map[string][]processScheduleEntry
	schedStop  chan struct{}
	schedFired map[string]string
	schedTick  time.Duration

	// updateStabilityWindow is the update stability window (§10.4): defaults to 5s (the zero value uses the default constant;
	// tests inject a short window).
	updateStabilityWindow time.Duration

	// hintOnce ensures the core_pattern read-only hint (S3 medium tier) is emitted only once.
	hintOnce sync.Once
}

// managedProcess represents a managed process state
type managedProcess struct {
	name      string
	cmd       *exec.Cmd
	state     opsv1.ProcessState
	pid       int32
	restarts  int32
	lastStart *timestamppb.Timestamp
	config    ManagedProcessConfig
	stopCh    chan struct{}
	// waitDone is closed by monitorProcess after cmd.Wait() returns —
	// monitorProcess is the sole owner of Wait; after killing the process stopProcess waits for it to reap it,
	// eliminating the concurrent double-Wait DATA RACE.
	waitDone chan struct{}
	// supervisor sampling cache and gopsutil handle (CPUPercent relies on the same handle for
	// interval differencing). Both are protected by p.mu.
	proc      *process.Process
	lastRSS   int64
	lastCPU   float64
	lastFlags []string
	// S2 supervisor state machine fields (protected by p.mu): consecutiveFails is the consecutive failure count
	// (reset once survival exceeds the backoff cap); nextRestartAt is the next launch time
	// in the BACKOFF state; lastEventUnix/lastSampleUnix feed the snapshot's last_event_unix and
	// the event context's last_heartbeat.
	consecutiveFails int
	nextRestartAt    *time.Time
	supervisor       *processcore.SupervisorState
	lastEventUnix    int64
	lastSampleUnix   int64
	// snapshotDir is this instance's crash snapshot directory (S3 light tier, created at startProcess);
	// if directory creation fails it is an empty string (the env-tier switch is still injected, just with no on-disk location).
	snapshotDir string
	// fingerprint is the sha256 of the binary when this instance started (§10.4 hard fingerprint requirement). It is computed once at spawn and cached:
	// a running instance still executes the old inode, so after the file is replaced this field still reflects what the process is actually
	// running; empty string = not running or content unreadable (the snapshot field is empty for non-running instances).
	fingerprint string
	mu          sync.RWMutex
}

// NewOpsServer creates a new Ops server instance.
func NewOpsServer(config *OpsConfig, agentID, version string, _ interface{}) *OpsServer {
	if config == nil {
		config = DefaultOpsConfig()
	}
	return &OpsServer{
		config:     config,
		agentID:    agentID,
		version:    version,
		processes:  make(map[string]*managedProcess),
		supLog:     newSupervisorEventLog(config.SupervisorLog),
		desired:    newDesiredStateStore(config.SupervisorLog),
		scheds:     compileProcessSchedules(config.ManagedProcesses),
		schedPause: newSchedulePauseStore(config.SupervisorLog),
	}
}
