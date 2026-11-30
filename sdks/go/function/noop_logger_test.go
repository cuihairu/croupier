package function

import "testing"

// All four NoOpLogger methods should be safe no-ops (any panic means failure).
func TestNoOpLoggerMethodsAreSafe(t *testing.T) {
	logger := &NoOpLogger{}
	logger.Debug("debug", "key", "value")
	logger.Info("info", "key", "value")
	logger.Warn("warn", "key", "value")
	logger.Error("error", "key", "value")
}
