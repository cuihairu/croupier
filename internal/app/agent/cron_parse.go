package agent

import (
	"bufio"
	"os"
	"strings"
)

// parseCronFile parses a crontab file.
func parseCronFile(filePath, user string) []CronJob {
	var jobs []CronJob

	file, err := os.Open(filePath)
	if err != nil {
		return jobs
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Parse cron line: schedule user command (system crontab)
		// or schedule command (user crontab)
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}

		var schedule, command string
		if len(fields) >= 6 && looksLikeCronSchedule(fields[0:5]) {
			// System crontab format: schedule user command
			schedule = strings.Join(fields[0:5], " ")
			command = strings.Join(fields[6:], " ")
		} else if len(fields) >= 5 && looksLikeCronSchedule(fields[0:5]) {
			// User crontab format: schedule command
			schedule = strings.Join(fields[0:5], " ")
			command = strings.Join(fields[5:], " ")
		} else {
			continue
		}

		// Handle @hourly, @daily, etc.
		if strings.HasPrefix(fields[0], "@") {
			schedule = fields[0]
			if len(fields) > 1 {
				command = strings.Join(fields[1:], " ")
			}
		}

		if command != "" {
			jobs = append(jobs, CronJob{
				Schedule:   schedule,
				Command:    command,
				User:       user,
				SourceFile: filePath,
				Enabled:    true,
			})
		}
	}

	return jobs
}

// looksLikeCronSchedule checks if fields look like a cron schedule.
func looksLikeCronSchedule(fields []string) bool {
	if len(fields) != 5 {
		return false
	}

	// Check if first 5 fields look like cron schedule
	// minute hour day month weekday
	for _, f := range fields {
		if f == "*" || f == "?" {
			continue
		}
		// Check for numeric ranges
		if strings.ContainsAny(f, "0123456789,-*/") {
			continue
		}
		return false
	}

	return true
}
