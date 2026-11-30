package svc

// Version info (injected by the build script via ldflags, or falls back to defaults)
var (
	// ServerVersion is the server version
	ServerVersion = "dev"
	// GitCommit is the Git commit hash
	ServerGitCommit = "unknown"
	// BuildTime is the build time
	ServerBuildTime = ""
)
