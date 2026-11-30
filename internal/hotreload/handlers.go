package hotreload

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"plugin"
	"strings"

	"gopkg.in/yaml.v3"
)

// === Go-specific hot reload handlers ===

// GoPluginHandler handles Go plugin hot reloads
type GoPluginHandler struct {
	logger  *slog.Logger
	plugins map[string]*plugin.Plugin
}

// NewGoPluginHandler creates a Go plugin handler
func NewGoPluginHandler(logger *slog.Logger) *GoPluginHandler {
	return &GoPluginHandler{
		logger:  logger,
		plugins: make(map[string]*plugin.Plugin),
	}
}

// Handle processes Go plugin hot reloads
func (h *GoPluginHandler) Handle(ctx context.Context, event ReloadEvent) error {
	if event.Type != ReloadTypePlugin {
		return nil
	}

	// Check whether it is a .so file (Go plugin)
	if !strings.HasSuffix(event.Path, ".so") {
		return nil
	}

	h.logger.Info("Reloading Go plugin", "path", event.Path)

	// Close the old plugin if present
	if oldPlugin, exists := h.plugins[event.Path]; exists {
		// Go plugins cannot truly be unloaded; only the reference can be replaced
		_ = oldPlugin
	}

	// Load the new plugin
	newPlugin, err := plugin.Open(event.Path)
	if err != nil {
		return fmt.Errorf("failed to load plugin %s: %w", event.Path, err)
	}

	h.plugins[event.Path] = newPlugin
	h.logger.Info("Go plugin reloaded successfully", "path", event.Path)

	return nil
}

// GetPlugin returns a loaded plugin
func (h *GoPluginHandler) GetPlugin(path string) (*plugin.Plugin, bool) {
	plugin, exists := h.plugins[path]
	return plugin, exists
}

// === Config file hot reload handlers ===

// ConfigHandler handles config file hot reloads
type ConfigHandler struct {
	logger      *slog.Logger
	configStore map[string]interface{}
	callbacks   map[string][]ConfigChangeCallback
}

// ConfigChangeCallback is a config change callback
type ConfigChangeCallback func(oldConfig, newConfig interface{}) error

// NewConfigHandler creates a config handler
func NewConfigHandler(logger *slog.Logger) *ConfigHandler {
	return &ConfigHandler{
		logger:      logger,
		configStore: make(map[string]interface{}),
		callbacks:   make(map[string][]ConfigChangeCallback),
	}
}

// Handle processes config file hot reloads
func (h *ConfigHandler) Handle(ctx context.Context, event ReloadEvent) error {
	if event.Type != ReloadTypeConfig {
		return nil
	}

	h.logger.Info("Reloading config", "path", event.Path)

	// Save the old config
	oldConfig := h.configStore[event.Path]

	// Parse the new config
	var newConfig interface{}
	ext := filepath.Ext(event.Path)

	switch ext {
	case ".json":
		if err := json.Unmarshal(event.Content, &newConfig); err != nil {
			return fmt.Errorf("failed to parse JSON config %s: %w", event.Path, err)
		}
	case ".yaml", ".yml":
		if err := yaml.Unmarshal(event.Content, &newConfig); err != nil {
			return fmt.Errorf("failed to parse YAML config %s: %w", event.Path, err)
		}
	default:
		return fmt.Errorf("unsupported config format: %s", ext)
	}

	// Update the config store
	h.configStore[event.Path] = newConfig

	// Invoke config change callbacks
	if callbacks, exists := h.callbacks[event.Path]; exists {
		for _, callback := range callbacks {
			if err := callback(oldConfig, newConfig); err != nil {
				h.logger.Error("Config change callback failed",
					"path", event.Path, "error", err)
			}
		}
	}

	h.logger.Info("Config reloaded successfully", "path", event.Path)
	return nil
}

// GetConfig returns a config
func (h *ConfigHandler) GetConfig(path string) (interface{}, bool) {
	config, exists := h.configStore[path]
	return config, exists
}

// RegisterCallback registers a config change callback
func (h *ConfigHandler) RegisterCallback(path string, callback ConfigChangeCallback) {
	h.callbacks[path] = append(h.callbacks[path], callback)
}

// === Script hot reload handlers ===

// ScriptHandler handles script hot reloads
type ScriptHandler struct {
	logger       *slog.Logger
	scripts      map[string][]byte
	interpreters map[string]ScriptInterpreter
}

// ScriptInterpreter is the script interpreter interface
type ScriptInterpreter interface {
	Execute(script []byte, context map[string]interface{}) (interface{}, error)
	Validate(script []byte) error
}

// NewScriptHandler creates a script handler
func NewScriptHandler(logger *slog.Logger) *ScriptHandler {
	return &ScriptHandler{
		logger:       logger,
		scripts:      make(map[string][]byte),
		interpreters: make(map[string]ScriptInterpreter),
	}
}

// Handle processes script hot reloads
func (h *ScriptHandler) Handle(ctx context.Context, event ReloadEvent) error {
	if event.Type != ReloadTypeScript {
		return nil
	}

	h.logger.Info("Reloading script", "path", event.Path)

	// Get the script type
	ext := filepath.Ext(event.Path)
	interpreter, exists := h.interpreters[ext]
	if !exists {
		return fmt.Errorf("no interpreter registered for %s", ext)
	}

	// Validate script syntax
	if err := interpreter.Validate(event.Content); err != nil {
		return fmt.Errorf("script validation failed for %s: %w", event.Path, err)
	}

	// Update the script store
	h.scripts[event.Path] = event.Content

	h.logger.Info("Script reloaded successfully", "path", event.Path)
	return nil
}

// RegisterInterpreter registers a script interpreter
func (h *ScriptHandler) RegisterInterpreter(ext string, interpreter ScriptInterpreter) {
	h.interpreters[ext] = interpreter
}

// ExecuteScript executes a script
func (h *ScriptHandler) ExecuteScript(path string, context map[string]interface{}) (interface{}, error) {
	script, exists := h.scripts[path]
	if !exists {
		return nil, fmt.Errorf("script not found: %s", path)
	}

	ext := filepath.Ext(path)
	interpreter, exists := h.interpreters[ext]
	if !exists {
		return nil, fmt.Errorf("no interpreter for %s", ext)
	}

	return interpreter.Execute(script, context)
}

// === Asset file hot reload handlers ===

// AssetHandler handles asset file hot reloads
type AssetHandler struct {
	logger     *slog.Logger
	assets     map[string][]byte
	assetHooks map[string][]AssetReloadHook
}

// AssetReloadHook is an asset reload hook
type AssetReloadHook func(path string, content []byte) error

// NewAssetHandler creates an asset handler
func NewAssetHandler(logger *slog.Logger) *AssetHandler {
	return &AssetHandler{
		logger:     logger,
		assets:     make(map[string][]byte),
		assetHooks: make(map[string][]AssetReloadHook),
	}
}

// Handle processes asset file hot reloads
func (h *AssetHandler) Handle(ctx context.Context, event ReloadEvent) error {
	if event.Type != ReloadTypeAsset {
		return nil
	}

	h.logger.Info("Reloading asset", "path", event.Path)

	// Update the asset store
	h.assets[event.Path] = event.Content

	// Invoke asset reload hooks
	if hooks, exists := h.assetHooks[event.Path]; exists {
		for _, hook := range hooks {
			if err := hook(event.Path, event.Content); err != nil {
				h.logger.Error("Asset reload hook failed",
					"path", event.Path, "error", err)
			}
		}
	}

	h.logger.Info("Asset reloaded successfully", "path", event.Path)
	return nil
}

// GetAsset returns an asset
func (h *AssetHandler) GetAsset(path string) ([]byte, bool) {
	asset, exists := h.assets[path]
	return asset, exists
}

// RegisterHook registers an asset reload hook
func (h *AssetHandler) RegisterHook(path string, hook AssetReloadHook) {
	h.assetHooks[path] = append(h.assetHooks[path], hook)
}

// === Composite handler manager ===

// HandlerManager manages handlers
type HandlerManager struct {
	logger        *slog.Logger
	pluginHandler *GoPluginHandler
	configHandler *ConfigHandler
	scriptHandler *ScriptHandler
	assetHandler  *AssetHandler
}

// NewHandlerManager creates a handler manager
func NewHandlerManager(logger *slog.Logger) *HandlerManager {
	return &HandlerManager{
		logger:        logger,
		pluginHandler: NewGoPluginHandler(logger),
		configHandler: NewConfigHandler(logger),
		scriptHandler: NewScriptHandler(logger),
		assetHandler:  NewAssetHandler(logger),
	}
}

// Handle processes all reload types
func (m *HandlerManager) Handle(ctx context.Context, event ReloadEvent) error {
	m.logger.Info("Processing reload event",
		"type", event.Type,
		"path", event.Path,
		"version", event.Version)

	var errors []error

	// Dispatch by type to the appropriate handler
	switch event.Type {
	case ReloadTypePlugin:
		if err := m.pluginHandler.Handle(ctx, event); err != nil {
			errors = append(errors, err)
		}
	case ReloadTypeConfig:
		if err := m.configHandler.Handle(ctx, event); err != nil {
			errors = append(errors, err)
		}
	case ReloadTypeScript:
		if err := m.scriptHandler.Handle(ctx, event); err != nil {
			errors = append(errors, err)
		}
	case ReloadTypeAsset:
		// AssetHandler.Handle returns nil for all inputs (hook failures are only
		// logged, not propagated), so this case has no aggregatable error.
		_ = m.assetHandler.Handle(ctx, event)
	default:
		m.logger.Warn("Unknown reload type", "type", event.Type)
	}

	// Aggregate errors
	if len(errors) > 0 {
		return fmt.Errorf("reload handler errors: %v", errors)
	}

	return nil
}

// GetPluginHandler returns the plugin handler
func (m *HandlerManager) GetPluginHandler() *GoPluginHandler {
	return m.pluginHandler
}

// GetConfigHandler returns the config handler
func (m *HandlerManager) GetConfigHandler() *ConfigHandler {
	return m.configHandler
}

// GetScriptHandler returns the script handler
func (m *HandlerManager) GetScriptHandler() *ScriptHandler {
	return m.scriptHandler
}

// GetAssetHandler returns the asset handler
func (m *HandlerManager) GetAssetHandler() *AssetHandler {
	return m.assetHandler
}

// === Game-specific helpers ===

// GameConfig is the game config structure
type GameConfig struct {
	Balance GameBalance `json:"balance" yaml:"balance"`
	Rules   GameRules   `json:"rules" yaml:"rules"`
}

type GameBalance struct {
	PlayerHP     int     `json:"playerHp" yaml:"player_hp"`
	EnemyDamage  int     `json:"enemyDamage" yaml:"enemy_damage"`
	CoinDropRate float64 `json:"coinDropRate" yaml:"coin_drop_rate"`
}

type GameRules struct {
	MaxPlayers   int  `json:"maxPlayers" yaml:"max_players"`
	EnablePVP    bool `json:"enablePvp" yaml:"enable_pvp"`
	MatchTimeout int  `json:"matchTimeout" yaml:"match_timeout"`
}

// RegisterGameConfigHandler registers the game config handler
func RegisterGameConfigHandler(hr HotReloader, configPath string, onChange func(*GameConfig) error) error {
	return hr.RegisterHandler(configPath, func(ctx context.Context, event ReloadEvent) error {
		if event.Type != ReloadTypeConfig {
			return nil
		}

		var config GameConfig
		ext := filepath.Ext(event.Path)

		switch ext {
		case ".json":
			if err := json.Unmarshal(event.Content, &config); err != nil {
				return err
			}
		case ".yaml", ".yml":
			if err := yaml.Unmarshal(event.Content, &config); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported config format: %s", ext)
		}

		return onChange(&config)
	})
}

// WatchGameAssets watches the game assets directory
func WatchGameAssets(hr HotReloader, assetsDir string, onAssetChange func(string, []byte) error) error {
	pattern := filepath.Join(assetsDir, "*")

	return hr.RegisterHandler(pattern, func(ctx context.Context, event ReloadEvent) error {
		if event.Type != ReloadTypeAsset {
			return nil
		}

		return onAssetChange(event.Path, event.Content)
	})
}
