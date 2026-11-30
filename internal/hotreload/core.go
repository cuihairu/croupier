package hotreload

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"plugin"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// HotReloader is the core Croupier hot reload interface
type HotReloader interface {
	// Register a hot reload handler
	RegisterHandler(pattern string, handler ReloadHandler) error

	// Start watching files
	StartWatching(ctx context.Context) error

	// Trigger a reload manually
	Reload(path string) error

	// Get current version information
	GetVersion() *VersionInfo

	// Stop hot reloading
	Stop() error
}

// ReloadHandler is a hot reload callback
type ReloadHandler func(ctx context.Context, event ReloadEvent) error

// ReloadEvent describes a hot reload event
type ReloadEvent struct {
	Type      ReloadType             `json:"type"`
	Path      string                 `json:"path"`
	Content   []byte                 `json:"content,omitempty"`
	Version   string                 `json:"version"`
	Timestamp time.Time              `json:"timestamp"`
	Metadata  map[string]interface{} `json:"metadata,omitempty"`
}

// ReloadType is a hot reload type
type ReloadType string

const (
	ReloadTypeConfig   ReloadType = "config"
	ReloadTypeScript   ReloadType = "script"
	ReloadTypePlugin   ReloadType = "plugin"
	ReloadTypeAsset    ReloadType = "asset"
	ReloadTypeFunction ReloadType = "function"
)

// VersionInfo holds version information
type VersionInfo struct {
	Version   string            `json:"version"`
	BuildTime time.Time         `json:"buildTime"`
	Files     map[string]string `json:"files"` // path -> hash
}

// Config is the hot reload configuration
type Config struct {
	// Basic settings
	ServerURL   string `json:"serverUrl"`   // Croupier server address
	GameID      string `json:"gameId"`      // Game ID
	Environment string `json:"environment"` // Environment: dev/test/prod

	// Watch settings
	WatchDirs      []string `json:"watchDirs"`      // Directories to watch
	WatchExts      []string `json:"watchExts"`      // File extensions to watch
	IgnorePatterns []string `json:"ignorePatterns"` // Ignore patterns

	// Behavior settings
	PollInterval  time.Duration `json:"pollInterval"`  // Polling interval
	DebounceTime  time.Duration `json:"debounceTime"`  // Debounce time
	MaxRetries    int           `json:"maxRetries"`    // Maximum retry count
	EnableRemote  bool          `json:"enableRemote"`  // Enable remote updates
	AutoReload    bool          `json:"autoReload"`    // Automatic reload
	BackupEnabled bool          `json:"backupEnabled"` // Enable backups
}

// DefaultConfig returns the default configuration
func DefaultConfig() *Config {
	return &Config{
		Environment:    "development",
		WatchDirs:      []string{"./configs", "./scripts", "./plugins"},
		WatchExts:      []string{".json", ".yaml", ".yml", ".lua", ".js", ".so", ".dll"},
		IgnorePatterns: []string{"*.tmp", "*.log", ".git/*"},
		PollInterval:   time.Second,
		DebounceTime:   500 * time.Millisecond,
		MaxRetries:     3,
		EnableRemote:   true,
		AutoReload:     true,
		BackupEnabled:  true,
	}
}

// croupierHotReloader is the Croupier hot reload implementation
type croupierHotReloader struct {
	config   *Config
	logger   *slog.Logger
	watcher  *fsnotify.Watcher
	handlers map[string]ReloadHandler
	plugins  map[string]*plugin.Plugin
	version  *VersionInfo

	// Runtime state
	running    bool
	stopChan   chan struct{}
	debouncers map[string]*time.Timer
	mutex      sync.RWMutex

	// Remote sync
	httpClient *http.Client
}

// newWatcher is the watcher factory used by NewHotReloader; it exists as a
// seam so tests can inject creation failures deterministically (fd-limit
// based fault injection is environment-sensitive and flaky on CI runners).
var newWatcher = fsnotify.NewWatcher

// NewHotReloader creates a hot reload instance
func NewHotReloader(config *Config, logger *slog.Logger) (HotReloader, error) {
	if config == nil {
		config = DefaultConfig()
	}

	watcher, err := newWatcher()
	if err != nil {
		return nil, fmt.Errorf("failed to create watcher: %w", err)
	}

	hr := &croupierHotReloader{
		config:     config,
		logger:     logger,
		watcher:    watcher,
		handlers:   make(map[string]ReloadHandler),
		plugins:    make(map[string]*plugin.Plugin),
		debouncers: make(map[string]*time.Timer),
		stopChan:   make(chan struct{}),
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}

	// Initialize version information
	hr.version = &VersionInfo{
		Version:   "1.0.0",
		BuildTime: time.Now(),
		Files:     make(map[string]string),
	}

	return hr, nil
}

// RegisterHandler registers a handler
func (hr *croupierHotReloader) RegisterHandler(pattern string, handler ReloadHandler) error {
	hr.mutex.Lock()
	defer hr.mutex.Unlock()

	hr.handlers[pattern] = handler
	hr.logger.Info("Registered hot reload handler", "pattern", pattern)
	return nil
}

// StartWatching starts watching files
func (hr *croupierHotReloader) StartWatching(ctx context.Context) error {
	hr.mutex.Lock()
	if hr.running {
		hr.mutex.Unlock()
		return fmt.Errorf("hot reloader is already running")
	}
	hr.running = true
	hr.mutex.Unlock()

	// Add watched directories
	for _, dir := range hr.config.WatchDirs {
		if err := hr.addWatchDir(dir); err != nil {
			hr.logger.Error("Failed to add watch dir", "dir", dir, "error", err)
		}
	}

	// Start the watching goroutine
	go hr.watchLoop(ctx)

	// Start remote sync (if enabled)
	if hr.config.EnableRemote {
		go hr.remoteSyncLoop(ctx)
	}

	hr.logger.Info("Hot reloader started",
		"watch_dirs", hr.config.WatchDirs,
		"remote_enabled", hr.config.EnableRemote)

	return nil
}

// addWatchDir adds a watched directory
func (hr *croupierHotReloader) addWatchDir(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			return hr.watcher.Add(path)
		}
		return nil
	})
}

// watchLoop runs the watch loop
func (hr *croupierHotReloader) watchLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-hr.stopChan:
			return
		case event, ok := <-hr.watcher.Events:
			if !ok {
				return
			}
			hr.handleFileEvent(ctx, event)
		case err, ok := <-hr.watcher.Errors:
			if !ok {
				return
			}
			hr.logger.Error("File watcher error", "error", err)
		}
	}
}

// handleFileEvent handles a file event
func (hr *croupierHotReloader) handleFileEvent(ctx context.Context, event fsnotify.Event) {
	// Filter out unneeded events
	if !hr.shouldHandleFile(event.Name) {
		return
	}

	hr.logger.Debug("File event", "event", event.Op.String(), "file", event.Name)

	// Debounce handling
	hr.debounceReload(ctx, event.Name, func() {
		if err := hr.reloadFile(ctx, event.Name); err != nil {
			hr.logger.Error("Failed to reload file", "file", event.Name, "error", err)
		}
	})
}

// debounceReload debounces a reload
func (hr *croupierHotReloader) debounceReload(ctx context.Context, path string, reloadFunc func()) {
	hr.mutex.Lock()
	defer hr.mutex.Unlock()

	// Cancel the previous timer
	if timer, exists := hr.debouncers[path]; exists {
		timer.Stop()
	}

	// Create a new timer
	hr.debouncers[path] = time.AfterFunc(hr.config.DebounceTime, reloadFunc)
}

// shouldHandleFile reports whether a file needs handling
func (hr *croupierHotReloader) shouldHandleFile(path string) bool {
	// Check the extension
	ext := filepath.Ext(path)
	for _, allowedExt := range hr.config.WatchExts {
		if ext == allowedExt {
			// Check whether it matches an ignore pattern
			for _, pattern := range hr.config.IgnorePatterns {
				if matched, _ := filepath.Match(pattern, filepath.Base(path)); matched {
					return false
				}
			}
			return true
		}
	}
	return false
}

// reloadFile reloads a file
func (hr *croupierHotReloader) reloadFile(ctx context.Context, path string) error {
	// Read the file content
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read file: %w", err)
	}

	// Create a reload event
	reloadEvent := ReloadEvent{
		Type:      hr.detectReloadType(path),
		Path:      path,
		Content:   content,
		Version:   hr.generateVersion(path, content),
		Timestamp: time.Now(),
		Metadata: map[string]interface{}{
			"size": len(content),
			"ext":  filepath.Ext(path),
		},
	}

	// Back up the original file (if enabled)
	if hr.config.BackupEnabled {
		if err := hr.backupFile(path); err != nil {
			hr.logger.Warn("Failed to backup file", "file", path, "error", err)
		}
	}

	// Call matching handlers
	return hr.callHandlers(ctx, reloadEvent)
}

// detectReloadType detects the reload type
func (hr *croupierHotReloader) detectReloadType(path string) ReloadType {
	ext := filepath.Ext(path)
	base := filepath.Base(path)

	switch {
	case ext == ".json" || ext == ".yaml" || ext == ".yml":
		return ReloadTypeConfig
	case ext == ".lua" || ext == ".js" || ext == ".py":
		return ReloadTypeScript
	case ext == ".so" || ext == ".dll":
		return ReloadTypePlugin
	case base == "assets" || filepath.Dir(path) == "assets":
		return ReloadTypeAsset
	default:
		return ReloadTypeFunction
	}
}

// generateVersion generates a version string
func (hr *croupierHotReloader) generateVersion(path string, content []byte) string {
	// Simple version based on timestamp and content hash
	hash := fmt.Sprintf("%x", len(content)) // Simplified hash
	timestamp := time.Now().Format("20060102150405")
	return fmt.Sprintf("%s_%s", timestamp, hash)
}

// backupFile backs up a file
func (hr *croupierHotReloader) backupFile(path string) error {
	backupDir := "./backups/hotreload"
	if err := os.MkdirAll(backupDir, 0755); err != nil {
		return err
	}

	timestamp := time.Now().Format("20060102_150405")
	backupPath := filepath.Join(backupDir, fmt.Sprintf("%s_%s",
		filepath.Base(path), timestamp))

	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	return os.WriteFile(backupPath, content, 0644)
}

// callHandlers calls matching handlers
func (hr *croupierHotReloader) callHandlers(ctx context.Context, event ReloadEvent) error {
	hr.mutex.RLock()
	defer hr.mutex.RUnlock()

	var lastError error
	handlerCalled := false

	// Find matching handlers
	for pattern, handler := range hr.handlers {
		matched, err := filepath.Match(pattern, event.Path)
		if err != nil {
			hr.logger.Error("Pattern match error", "pattern", pattern, "error", err)
			continue
		}

		if matched {
			handlerCalled = true
			hr.logger.Info("Calling reload handler", "pattern", pattern, "file", event.Path)

			if err := handler(ctx, event); err != nil {
				hr.logger.Error("Handler failed", "pattern", pattern, "file", event.Path, "error", err)
				lastError = err
			} else {
				hr.logger.Info("Handler succeeded", "pattern", pattern, "file", event.Path)
			}
		}
	}

	if !handlerCalled {
		hr.logger.Warn("No handler found for file", "file", event.Path)
	}

	return lastError
}

// Reload triggers a reload manually
func (hr *croupierHotReloader) Reload(path string) error {
	ctx := context.Background()
	return hr.reloadFile(ctx, path)
}

// GetVersion returns version information
func (hr *croupierHotReloader) GetVersion() *VersionInfo {
	hr.mutex.RLock()
	defer hr.mutex.RUnlock()

	// Deep copy to avoid concurrency issues
	version := &VersionInfo{
		Version:   hr.version.Version,
		BuildTime: hr.version.BuildTime,
		Files:     make(map[string]string),
	}

	for k, v := range hr.version.Files {
		version.Files[k] = v
	}

	return version
}

// remoteSyncLoop runs the remote sync loop
func (hr *croupierHotReloader) remoteSyncLoop(ctx context.Context) {
	ticker := time.NewTicker(hr.config.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-hr.stopChan:
			return
		case <-ticker.C:
			if err := hr.checkRemoteUpdates(ctx); err != nil {
				hr.logger.Error("Remote sync failed", "error", err)
			}
		}
	}
}

// checkRemoteUpdates checks for remote updates
func (hr *croupierHotReloader) checkRemoteUpdates(ctx context.Context) error {
	if hr.config.ServerURL == "" || hr.config.GameID == "" {
		return nil // No remote server configured
	}

	url := fmt.Sprintf("%s/api/hotreload/version?game_id=%s&env=%s",
		hr.config.ServerURL, hr.config.GameID, hr.config.Environment)

	resp, err := hr.httpClient.Get(url)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server returned status %d", resp.StatusCode)
	}

	var remoteVersion VersionInfo
	if err := json.NewDecoder(resp.Body).Decode(&remoteVersion); err != nil {
		return err
	}

	// Compare versions and handle updates
	return hr.handleRemoteUpdate(ctx, &remoteVersion)
}

// handleRemoteUpdate handles a remote update
func (hr *croupierHotReloader) handleRemoteUpdate(ctx context.Context, remoteVersion *VersionInfo) error {
	// Simplified implementation: compare version strings
	if remoteVersion.Version != hr.version.Version {
		hr.logger.Info("Remote version differs",
			"local", hr.version.Version,
			"remote", remoteVersion.Version)

		// Concrete update logic can be implemented here
		// For example: download new files, trigger reloads, etc.
		return hr.downloadAndApplyUpdates(ctx, remoteVersion)
	}

	return nil
}

// downloadAndApplyUpdates downloads and applies updates
func (hr *croupierHotReloader) downloadAndApplyUpdates(ctx context.Context, version *VersionInfo) error {
	// Implement the concrete download and apply logic
	hr.logger.Info("Applying remote updates", "version", version.Version)

	// Update local version information
	hr.mutex.Lock()
	hr.version = version
	hr.mutex.Unlock()

	return nil
}

// Stop stops hot reloading
func (hr *croupierHotReloader) Stop() error {
	hr.mutex.Lock()
	defer hr.mutex.Unlock()

	// Review finding: even a reloader that was never started must release its fsnotify
	// watcher. Previously !running returned early, leaking one inotify instance per
	// NewHotReloader -> defer Stop test path until max_user_instances caused too many open files.
	if !hr.running {
		if hr.watcher != nil {
			_ = hr.watcher.Close()
		}
		return nil
	}

	hr.running = false
	close(hr.stopChan)

	// Cancel all debounce timers
	for _, timer := range hr.debouncers {
		timer.Stop()
	}

	// Close the file watcher
	if hr.watcher != nil {
		_ = hr.watcher.Close()
	}

	hr.logger.Info("Hot reloader stopped")
	return nil
}

// === Convenient global instance ===

var globalHotReloader HotReloader

// InitGlobal initializes the global hot reload instance
func InitGlobal(config *Config, logger *slog.Logger) error {
	hr, err := NewHotReloader(config, logger)
	if err != nil {
		return err
	}
	globalHotReloader = hr
	return nil
}

// RegisterGlobalHandler registers a global handler
func RegisterGlobalHandler(pattern string, handler ReloadHandler) error {
	if globalHotReloader == nil {
		return fmt.Errorf("global hot reloader not initialized")
	}
	return globalHotReloader.RegisterHandler(pattern, handler)
}

// StartGlobalWatching starts global watching
func StartGlobalWatching(ctx context.Context) error {
	if globalHotReloader == nil {
		return fmt.Errorf("global hot reloader not initialized")
	}
	return globalHotReloader.StartWatching(ctx)
}

// StopGlobal stops global hot reloading
func StopGlobal() error {
	if globalHotReloader != nil {
		return globalHotReloader.Stop()
	}
	return nil
}
