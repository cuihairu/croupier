//go:build linux

package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// listServicesPlatform lists Linux systemd services.
func listServicesPlatform(state, namePattern string, limit int) ([]ServiceInfo, error) {
	// Try systemd first
	services, err := listSystemdServices(state, namePattern, limit)
	if err == nil && len(services) > 0 {
		return services, nil
	}

	// Fallback to empty list with explanation
	return nil, fmt.Errorf("no service manager found (systemd not available)")
}

// getServiceStatusPlatform gets detailed Linux service status.
func getServiceStatusPlatform(name string) (*ServiceStatusDetail, error) {
	// Try systemd first
	status, err := getSystemdServiceStatus(name)
	if err == nil {
		return status, nil
	}

	return nil, fmt.Errorf("service %q not found or service manager unavailable", name)
}

// listCronJobsPlatform lists Linux cron jobs.
func listCronJobsPlatform() ([]CronJob, error) {
	var jobs []CronJob

	// List user crontabs
	cronDirs := []string{
		"/var/spool/cron/crontabs",
		"/var/spool/cron",
	}

	// List system crontabs
	systemCronFiles := []string{
		"/etc/crontab",
		"/etc/cron.d/",
	}

	// Also check for cron.{daily,weekly,monthly,hourly} directories
	cronFreqDirs := []string{
		"/etc/cron.daily",
		"/etc/cron.weekly",
		"/etc/cron.monthly",
		"/etc/cron.hourly",
	}

	for _, dir := range cronFreqDirs {
		if entries, err := os.ReadDir(dir); err == nil {
			for _, entry := range entries {
				jobs = append(jobs, CronJob{
					Schedule:   "periodic",
					Command:    filepath.Join(dir, entry.Name()),
					User:       "root",
					SourceFile: filepath.Join(dir, entry.Name()),
					Enabled:    true,
				})
			}
		}
	}

	// Read system crontab
	for _, cronPath := range systemCronFiles {
		if info, err := os.Stat(cronPath); err == nil {
			if info.IsDir() {
				// Read all files in cron.d
				entries, _ := os.ReadDir(cronPath)
				for _, entry := range entries {
					fileJobs := parseCronFile(filepath.Join(cronPath, entry.Name()), "root")
					jobs = append(jobs, fileJobs...)
				}
			} else {
				// Read /etc/crontab
				fileJobs := parseCronFile(cronPath, "root")
				jobs = append(jobs, fileJobs...)
			}
		}
	}

	// Read user crontabs
	for _, dir := range cronDirs {
		if entries, err := os.ReadDir(dir); err == nil {
			for _, entry := range entries {
				userJobs := parseCronFile(filepath.Join(dir, entry.Name()), entry.Name())
				jobs = append(jobs, userJobs...)
			}
		}
	}

	return jobs, nil
}

// systemdCmdTimeout caps how long a single systemctl invocation may take.
// systemctl normally returns quickly, but a wedged unit or D-Bus hang should
// not block the agent's sysinfo collection indefinitely.
const systemdCmdTimeout = 5 * time.Second

func init() {
	// On Linux we wire the systemd runner to a real exec.CommandContext call.
	// Other platforms keep the default stub declared in systemd_parse.go.
	systemdRunner = func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), systemdCmdTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "systemctl", args...)
		return cmd.CombinedOutput()
	}
}
