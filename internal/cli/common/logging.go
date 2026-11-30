package common

import (
	"github.com/spf13/viper"

	"github.com/cuihairu/croupier/core/logx"
)

// Logger setup was consolidated into core/logx (agent-core K1, no behavior change):
// this file keeps only type aliases and forwarding. The existing config (LogConfig
// fields are logx.LogConfig) and call sites stay unchanged; use core/logx directly.

// LogConfig is the logging config (core/logx alias, serialization tags follow the source type).
type LogConfig = logx.LogConfig

// SetupLoggerWithFile forwards to core/logx setup (std log + slog default logger).
func SetupLoggerWithFile(level, format, filePath string, maxSizeMB, maxBackups, maxAgeDays int, compress bool) {
	logx.SetupLoggerWithFile(level, format, filePath, maxSizeMB, maxBackups, maxAgeDays, compress)
}

// GetLogCounters forwards core/logx per-level counters.
func GetLogCounters() map[string]int64 { return logx.GetLogCounters() }

// MergeLogSection flattens a nested "log" section into top-level log.* keys.
func MergeLogSection(v *viper.Viper) {
	if sub := v.Sub("log"); sub != nil {
		for _, k := range []string{"level", "format", "file", "max_size", "max_backups", "max_age", "compress", "output"} {
			if sub.IsSet(k) {
				v.Set("log."+k, sub.Get(k))
			}
		}
	}
}
