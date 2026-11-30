package croupier

import "testing"

// All four NoOpLogger methods should be safe no-ops (a panic counts as failure).
func TestNoOpLoggerMethodsAreSafe(t *testing.T) {
	logger := &NoOpLogger{}
	logger.Debugf("debug %s", "msg")
	logger.Infof("info %d", 1)
	logger.Warnf("warn %v", true)
	logger.Errorf("error %s", "msg")
}

// After replacing with NoOpLogger, package-level helpers should not panic either.
func TestGlobalLoggerHelpersWithNoOp(t *testing.T) {
	previous := GetGlobalLogger()
	SetGlobalLogger(&NoOpLogger{})
	defer SetGlobalLogger(previous)

	logDebugf("debug via helper %s", "x")
	logInfof("info via helper %d", 1)
	logWarnf("warn via helper %v", 2)
	logErrorf("error via helper %s", "x")
}
