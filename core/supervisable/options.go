package supervisable

import "time"

type config struct {
	gracefulTimeout   time.Duration
	heartbeatPath     string
	heartbeatInterval time.Duration
}

// Optional Main parameters.
type Option func(*config)

// WithGracefulTimeout overrides the graceful-shutdown wait (default 10s): a timeout forces exit with an abnormal exit code.
func WithGracefulTimeout(d time.Duration) Option {
	return func(c *config) {
		if d > 0 {
			c.gracefulTimeout = d
		}
	}
}

// WithHeartbeat enables periodic heartbeat pings: path is the local ping file (the supervisor samples mtime for
// last_heartbeat_unix); interval<=0 uses the default 10s.
func WithHeartbeat(path string, interval time.Duration) Option {
	return func(c *config) {
		if path != "" {
			c.heartbeatPath = path
		}
		if interval > 0 {
			c.heartbeatInterval = interval
		}
	}
}
