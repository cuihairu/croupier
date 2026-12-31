// Package agent provides system information collection capabilities.
package agent

import (
	"os"
	"runtime"
)

// ServiceInfo contains information about a system service.
type ServiceInfo struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Status      string `json:"status"`    // running, stopped, paused
	StartType   string `json:"startType"` // auto, manual, disabled
	ProcessID   uint32 `json:"processId,omitempty"`
}

// ServiceStatusDetail contains detailed service status.
type ServiceStatusDetail struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Status      string `json:"status"`
	StartType   string `json:"startType"`
	ProcessID   uint32 `json:"processId,omitempty"`
	BinaryPath  string `json:"binaryPath,omitempty"`
	Description string `json:"description,omitempty"`
}

// CronJob represents a cron job entry.
type CronJob struct {
	Schedule   string `json:"schedule"`   // cron expression
	Command    string `json:"command"`    // command to execute
	User       string `json:"user"`       // user who runs the job
	SourceFile string `json:"sourceFile"` // file where this job is defined
	Enabled    bool   `json:"enabled"`    // whether the job is active
}

// Like listCronJobs, keep the platform queries injectable for service API tests.
var (
	listServices     = listServicesPlatform
	getServiceStatus = getServiceStatusPlatform
)

// ListServices returns system services based on the platform.
func ListServices(state, namePattern string, limit int) ([]ServiceInfo, error) {
	return listServices(state, namePattern, limit)
}

// GetServiceStatus returns detailed status of a specific service.
func GetServiceStatus(name string) (*ServiceStatusDetail, error) {
	return getServiceStatus(name)
}

// GetPlatformInfo returns platform-specific system information.
// runtimeGOOS is the package-level seam for runtime.GOOS: in production it is
// always the real value (a compile-time constant); tests inject "windows" to
// drive the platform branch of GetPlatformInfo (under a linux build that branch
// is decided by the compile-time constant and is unreachable).
var runtimeGOOS = runtime.GOOS

func GetPlatformInfo() map[string]interface{} {
	info := make(map[string]interface{})
	info["os"] = runtime.GOOS
	info["arch"] = runtime.GOARCH

	// Add platform-specific info (see the comment at the runtimeGOOS declaration for the seam).
	switch runtimeGOOS {
	case "windows":
		info["service_manager"] = "Windows Service Manager (SCM)"
	case "linux":
		info["service_manager"] = detectLinuxServiceManager()
	}

	return info
}

// listCronJobs is the package-level seam for the platform implementation
// listCronJobsPlatform: in production it is always the real implementation;
// tests inject an error to drive the error branch of ListCronJobs callers (the
// linux implementation always returns nil error, so the err branch is only
// reachable in production on windows/stub platforms).
var listCronJobs = listCronJobsPlatform

// ListCronJobs returns cron jobs on Linux systems.
func ListCronJobs() ([]CronJob, error) {
	return listCronJobs()
}

// systemdDetectPath is the systemd runtime directory probed by
// detectLinuxServiceManager, hoisted into a package-level variable so tests can
// inject a nonexistent path to cover the non-systemd branch.
var systemdDetectPath = "/run/systemd"

// detectLinuxServiceManager detects which service manager is in use.
func detectLinuxServiceManager() string {
	// Simple heuristic: check for systemd directory
	if _, err := os.Stat(systemdDetectPath); err == nil {
		return "systemd"
	}
	// Default to unknown for other init systems
	return "unknown"
}
