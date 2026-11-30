package hotreload

import (
	"context"
	"log/slog"
	"os"
	"testing"
)

// mockScriptInterpreter is a mock script interpreter
type mockScriptInterpreter struct{}

func (m *mockScriptInterpreter) Execute(script []byte, context map[string]interface{}) (interface{}, error) {
	return nil, nil
}

func (m *mockScriptInterpreter) Validate(script []byte) error {
	return nil
}

// TestNewGoPluginHandler tests creation of a Go plugin handler
func TestNewGoPluginHandler(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewGoPluginHandler(logger)

	if handler == nil {
		t.Fatal("NewGoPluginHandler returned nil")
	}

	if handler.plugins == nil {
		t.Error("plugins map should be initialized")
	}

	if handler.logger != logger {
		t.Error("logger not set correctly")
	}
}

// TestGoPluginHandler_GetPlugin_NonExistent tests fetching a non-existent plugin
func TestGoPluginHandler_GetPlugin_NonExistent(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewGoPluginHandler(logger)

	plugin, exists := handler.GetPlugin("/nonexistent/plugin.so")
	if exists {
		t.Error("Expected false for non-existent plugin")
	}

	if plugin != nil {
		t.Error("Expected nil plugin for non-existent path")
	}
}

// TestGoPluginHandler_Handle_IgnoreNonPlugin tests ignoring non-plugin files
func TestGoPluginHandler_Handle_IgnoreNonPlugin(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewGoPluginHandler(logger)

	ctx := context.Background()
	event := ReloadEvent{
		Type: ReloadTypeConfig, // not a plugin type
		Path: "/test/config.yaml",
	}

	err := handler.Handle(ctx, event)
	if err != nil {
		t.Errorf("Expected nil error for non-plugin event, got %v", err)
	}
}

// TestNewConfigHandler tests creation of a config handler
func TestNewConfigHandler(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewConfigHandler(logger)

	if handler == nil {
		t.Fatal("NewConfigHandler returned nil")
	}

	if handler.configStore == nil {
		t.Error("configStore should be initialized")
	}

	if handler.callbacks == nil {
		t.Error("callbacks should be initialized")
	}
}

// TestConfigHandler_GetConfig_NonExistent tests fetching a non-existent config
func TestConfigHandler_GetConfig(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewConfigHandler(logger)

	config, exists := handler.GetConfig("/nonexistent/config.yaml")
	if exists {
		t.Error("Expected false for non-existent config")
	}

	if config != nil {
		t.Error("Expected nil config for non-existent path")
	}
}

// TestNewScriptHandler tests creation of a script handler
func TestNewScriptHandler(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewScriptHandler(logger)

	if handler == nil {
		t.Fatal("NewScriptHandler returned nil")
	}

	if handler.scripts == nil {
		t.Error("scripts should be initialized")
	}

	if handler.interpreters == nil {
		t.Error("interpreters should be initialized")
	}
}

// TestScriptHandler_ExecuteScript_NonExistent tests executing a non-existent script
func TestScriptHandler_ExecuteScript_NonExistent(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewScriptHandler(logger)

	_, err := handler.ExecuteScript("/nonexistent/script.lua", nil)
	if err == nil {
		t.Error("Expected error for non-existent script")
	}
}

// TestScriptHandler_RegisterInterpreter tests interpreter registration
func TestScriptHandler_RegisterInterpreter(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewScriptHandler(logger)

	// Register a mock interpreter
	mockInterpreter := &mockScriptInterpreter{}
	handler.RegisterInterpreter(".lua", mockInterpreter)

	// Verify the interpreter is registered
	if len(handler.interpreters) != 1 {
		t.Errorf("Expected 1 interpreter, got %d", len(handler.interpreters))
	}
}

// TestNewAssetHandler tests creation of an asset handler
func TestNewAssetHandler(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewAssetHandler(logger)

	if handler == nil {
		t.Fatal("NewAssetHandler returned nil")
	}

	if handler.assets == nil {
		t.Error("assets should be initialized")
	}

	if handler.assetHooks == nil {
		t.Error("assetHooks should be initialized")
	}
}

// TestAssetHandler_GetAsset_NonExistent tests fetching a non-existent asset
func TestAssetHandler_GetAsset(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewAssetHandler(logger)

	asset, exists := handler.GetAsset("/nonexistent/asset.png")
	if exists {
		t.Error("Expected false for non-existent asset")
	}

	if asset != nil {
		t.Error("Expected nil asset for non-existent path")
	}
}

// TestAssetHandler_assetHooksField tests assetHooks field initialization
func TestAssetHandler_assetHooksField(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewAssetHandler(logger)

	if handler.assetHooks == nil {
		t.Error("assetHooks should be initialized")
	}

	if len(handler.assetHooks) != 0 {
		t.Errorf("Expected empty assetHooks map, got %d entries", len(handler.assetHooks))
	}
}

// TestNewHandlerManager tests creation of a handler manager
func TestNewHandlerManager(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	manager := NewHandlerManager(logger)

	if manager == nil {
		t.Fatal("NewHandlerManager returned nil")
	}

	if manager.pluginHandler == nil {
		t.Error("pluginHandler should be initialized")
	}

	if manager.configHandler == nil {
		t.Error("configHandler should be initialized")
	}

	if manager.scriptHandler == nil {
		t.Error("scriptHandler should be initialized")
	}

	if manager.assetHandler == nil {
		t.Error("assetHandler should be initialized")
	}
}

// TestHandlerManager_GetHandlers tests fetching each handler
func TestHandlerManager_GetHandlers(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	manager := NewHandlerManager(logger)

	pluginHandler := manager.GetPluginHandler()
	if pluginHandler == nil {
		t.Error("GetPluginHandler should not return nil")
	}

	configHandler := manager.GetConfigHandler()
	if configHandler == nil {
		t.Error("GetConfigHandler should not return nil")
	}

	scriptHandler := manager.GetScriptHandler()
	if scriptHandler == nil {
		t.Error("GetScriptHandler should not return nil")
	}

	assetHandler := manager.GetAssetHandler()
	if assetHandler == nil {
		t.Error("GetAssetHandler should not return nil")
	}
}

// TestGoPluginHandler_Handle_NonSoFile tests handling a non-.so file
func TestGoPluginHandler_Handle_NonSoFile(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	handler := NewGoPluginHandler(logger)

	ctx := context.Background()
	event := ReloadEvent{
		Type: ReloadTypePlugin,
		Path: "/test/plugin.txt", // not a .so file
	}

	err := handler.Handle(ctx, event)
	if err != nil {
		t.Errorf("Expected nil error for non-.so file, got %v", err)
	}

	// Verify the plugin is not loaded
	_, exists := handler.GetPlugin("/test/plugin.txt")
	if exists {
		t.Error("Plugin should not be loaded for non-.so file")
	}
}
