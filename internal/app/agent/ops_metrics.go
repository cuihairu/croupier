package agent

import (
	"os"
	"runtime"
	"sync"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"

	"github.com/cuihairu/croupier/core/metrics"
)

// Metrics collection has moved up to core/metrics (agent-core K3): the sidecar keeps type aliases, constructor
// forwarding and GetSystemInfo (OpsConfig/supervisor state belongs to the sidecar surface and was not moved); the collector itself
// (gopsutil CPU/memory/disk/network + supervised process snapshot folding + incremental event cursor) lives in
// core/metrics and can be reused independently by core-family agents such as capture/devops.

type (
	// MetricsCollector is the system metrics collector (alias of core/metrics.Collector).
	MetricsCollector = metrics.Collector
	// SupervisorSampler is the supervised process snapshot provider interface (alias of core/metrics.Sampler,
	// implemented by OpsServer).
	SupervisorSampler = metrics.Sampler
	// ProbeStatsSampler is the probe statistics provider interface (alias of core/metrics.ProbeStatsSampler,
	// implemented by ProbeManager).
	ProbeStatsSampler = metrics.ProbeStatsSampler
)

// NewMetricsCollector creates a new metrics collector.
func NewMetricsCollector(agentID string) *metrics.Collector {
	return metrics.NewCollector(agentID)
}

var (
	selfFingerprintOnce sync.Once
	selfFingerprintVal  string
)

// SelfBinaryFingerprint returns the sha256 of the agent's own binary contents (lowercase hex). §10.5
// The fingerprint can land early: it rides with SystemInfo as an anchor for lost-connection diagnosis and as the wire prerequisite for the self-upgrade fingerprint surface.
// Cached once per process lifetime (running-instance fingerprint semantics, same as §10.4 — replacing the file does not change the value,
// only a restart with a new instance does); returns an empty string when unreadable, never fabricates a value.
func SelfBinaryFingerprint() string {
	selfFingerprintOnce.Do(func() {
		if exe, err := os.Executable(); err == nil {
			selfFingerprintVal = sha256HexFile(exe)
		}
	})
	return selfFingerprintVal
}

// GetSystemInfo collects detailed system information.
func GetSystemInfo(agentID, agentVersion string, opsConfig *OpsConfig) *opsv1.SystemInfo {
	info := &opsv1.SystemInfo{
		Arch:              runtime.GOARCH,
		CpuCores:          int32(runtime.NumCPU()),
		AgentVersion:      agentVersion,
		AgentBinarySha256: SelfBinaryFingerprint(),
	}

	// Ops status
	if opsConfig != nil {
		managedNames := make([]string, 0, len(opsConfig.ManagedProcesses))
		for name := range opsConfig.ManagedProcesses {
			managedNames = append(managedNames, name)
		}
		info.OpsStatus = &opsv1.OpsStatus{
			Enabled:          opsConfig.Enabled,
			AllowRestart:     opsConfig.AllowRestart,
			AllowExec:        opsConfig.AllowExec,
			ManagedProcesses: managedNames,
		}
	} else {
		info.OpsStatus = &opsv1.OpsStatus{
			Enabled: false,
		}
	}

	return info
}
