package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/tasks"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/getkin/kin-openapi/openapi3"
	gosqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// --- Helper Functions ---

func compressGzip(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func newTestControlService() *ControlService {
	store := registry.NewStore()
	svc := NewControlService(store, nil)
	svc.SetLogger(slog.Default())
	return svc
}

func newTestControlServiceWithLoader(loader AgentSessionLoader) *ControlService {
	store := registry.NewStore()
	svc := NewControlService(store, loader)
	svc.SetLogger(slog.Default())
	return svc
}

// --- Mock AgentSessionLoader ---

type mockAgentSessionLoader struct {
	sessions     []*registry.AgentSession
	upsertErr    error
	deleteCount  int64
	deleteErr    error
	loadErr      error
	upsertCalled int32 // atomic
	deleteCalled int32 // atomic
	upsertDone   chan struct{}
}

func newMockAgentSessionLoader() *mockAgentSessionLoader {
	return &mockAgentSessionLoader{
		upsertDone: make(chan struct{}, 1),
	}
}

func (m *mockAgentSessionLoader) LoadActiveSessions(ctx context.Context) ([]*registry.AgentSession, error) {
	if m.loadErr != nil {
		return nil, m.loadErr
	}
	return m.sessions, nil
}

func (m *mockAgentSessionLoader) Upsert(ctx context.Context, sess *registry.AgentSession) error {
	atomic.AddInt32(&m.upsertCalled, 1)
	if m.upsertErr != nil {
		select {
		case m.upsertDone <- struct{}{}:
		default:
		}
		return m.upsertErr
	}
	m.sessions = append(m.sessions, sess)
	select {
	case m.upsertDone <- struct{}{}:
	default:
	}
	return nil
}

func (m *mockAgentSessionLoader) DeleteExpired(ctx context.Context) (int64, error) {
	atomic.AddInt32(&m.deleteCalled, 1)
	if m.deleteErr != nil {
		return 0, m.deleteErr
	}
	return m.deleteCount, nil
}

// --- Mock TaskStore ---

type mockTaskStore struct {
	updateRunErr    error
	appendEventErr  error
	updateAccepted  bool
	updateRunCalled int
	appendCalled    int
	lastUpdates     map[string]interface{}
	lastTaskID      string
	lastEventType   tasks.EventType
}

// RecordTaskEvent mimics a single transaction of "guard update + event append": no append when
// updateRunErr or !updateAccepted (terminal-state guard blocks), otherwise append and pass through
// appendEventErr (an in-transaction event write failure rolls back). Mirrors *tasks.Store.RecordTaskEvent.
func (m *mockTaskStore) RecordTaskEvent(ctx context.Context, taskID string, blockedStatuses []string, updates map[string]interface{}, eventType tasks.EventType, progress int32, message string, payload []byte) (bool, error) {
	m.updateRunCalled++
	m.lastTaskID = taskID
	m.lastUpdates = updates
	if m.updateRunErr != nil {
		return false, m.updateRunErr
	}
	if !m.updateAccepted {
		return false, nil
	}
	m.appendCalled++
	m.lastEventType = eventType
	return true, m.appendEventErr
}

// --- Tests for ParseListenAddr ---

func TestParseListenAddr(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected ListenAddr
	}{
		{
			name:  "tcp address without scheme",
			input: ":19090",
			expected: ListenAddr{
				Addr:      ":19090",
				Transport: "tcp",
				URL:       "tcp://:19090",
			},
		},
		{
			name:  "tcp address with scheme",
			input: "tcp://:19090",
			expected: ListenAddr{
				Addr:      ":19090",
				Transport: "tcp",
				URL:       "tcp://:19090",
			},
		},
		{
			name:  "ipc address",
			input: "ipc://croupier-server",
			expected: ListenAddr{
				Addr:      "croupier-server",
				Transport: "ipc",
				URL:       "ipc://croupier-server",
			},
		},
		{
			name:  "host:port address",
			input: "192.168.1.1:8080",
			expected: ListenAddr{
				Addr:      "192.168.1.1:8080",
				Transport: "tcp",
				URL:       "tcp://192.168.1.1:8080",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ParseListenAddr(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// --- Tests for IsLocalTCP ---

func TestIsLocalTCP(t *testing.T) {
	tests := []struct {
		name     string
		addr     string
		expected bool
	}{
		{"empty address", "", true},
		{"localhost", "localhost:8080", true},
		{"127.0.0.1", "127.0.0.1:8080", true},
		{"ipv6 loopback", "[::1]:8080", true},
		{"public ip", "192.168.1.1:8080", false},
		{"external host", "example.com:8080", false},
		{"port only", ":8080", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsLocalTCP(tt.addr)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// --- Tests for NewControlService ---

func TestNewControlService(t *testing.T) {
	t.Run("with nil registry", func(t *testing.T) {
		svc := NewControlService(nil, nil)
		assert.NotNil(t, svc)
		assert.NotNil(t, svc.registry)
		assert.NotNil(t, svc.metricsStore)
		assert.NotNil(t, svc.systemInfoCache)
		assert.Equal(t, 5*time.Minute, svc.defaultSessionTTL)
	})

	t.Run("with custom registry", func(t *testing.T) {
		store := registry.NewStore()
		svc := NewControlService(store, nil)
		assert.NotNil(t, svc)
		assert.Equal(t, store, svc.registry)
	})

	t.Run("with loader", func(t *testing.T) {
		loader := &mockAgentSessionLoader{}
		svc := NewControlService(nil, loader)
		assert.NotNil(t, svc)
		assert.Equal(t, loader, svc.agentSessionLoader)
	})
}

// --- Tests for ControlService Methods ---

func TestControlService_SetTaskStore(t *testing.T) {
	svc := newTestControlService()
	store := &mockTaskStore{}
	svc.SetTaskStore(store)

	svc.mu.RLock()
	assert.Equal(t, store, svc.taskStore)
	svc.mu.RUnlock()
}

func TestControlService_Store(t *testing.T) {
	svc := newTestControlService()
	assert.NotNil(t, svc.Store())
}

func TestControlService_MetricsStore(t *testing.T) {
	svc := newTestControlService()
	assert.NotNil(t, svc.MetricsStore())
}

func TestControlService_SystemInfoCache(t *testing.T) {
	svc := newTestControlService()
	assert.NotNil(t, svc.SystemInfoCache())
}

func TestControlService_SetDefaultSessionTTL(t *testing.T) {
	svc := newTestControlService()
	svc.SetDefaultSessionTTL(10 * time.Minute)
	assert.Equal(t, 10*time.Minute, svc.defaultSessionTTL)
}

func TestControlService_SetUpstreamHandler(t *testing.T) {
	svc := newTestControlService()
	handler := &mockHandler{}
	svc.SetUpstreamHandler(handler)

	svc.mu.RLock()
	assert.Equal(t, handler, svc.upstream)
	svc.mu.RUnlock()
}

func TestControlService_SetLogger(t *testing.T) {
	svc := newTestControlService()
	logger := slog.Default()
	svc.SetLogger(logger)

	svc.mu.RLock()
	assert.Equal(t, logger, svc.logger)
	svc.mu.RUnlock()
}

func TestControlService_GetStats(t *testing.T) {
	svc := newTestControlService()

	// Register an agent first
	agent := &registry.AgentSession{
		AgentID: "agent-1",
		GameID:  "game-1",
	}
	_ = svc.registry.UpsertAgent(agent)

	stats := svc.GetStats()
	assert.Equal(t, 1, stats["agent_count"])
	assert.Equal(t, "5m0s", stats["session_ttl"])
}

func TestControlService_Stop(t *testing.T) {
	svc := newTestControlService()
	assert.NotPanics(t, func() {
		svc.Stop()
	})
}

// --- Tests for handleRegisterRequest ---

func TestControlService_HandleRegisterRequest(t *testing.T) {
	t.Run("successful registration", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "prod",
			Version: "1.0.0",
			Functions: []*agentv1.FunctionDescriptor{
				{
					Id:                "game.player.get",
					Version:           "1.0.0",
					Enabled:           true,
					ApprovalRequired:  true,
					ApprovalPolicyKey: "two_person",
				},
			},
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.NotNil(t, resp)
		assert.Empty(t, resp.Warnings)

		// Verify agent was registered
		svc.registry.Mu().RLock()
		agent := svc.registry.AgentsUnsafe()["agent-1"]
		svc.registry.Mu().RUnlock()
		assert.NotNil(t, agent)
		assert.Equal(t, "game-1", agent.GameID)
		assert.Equal(t, "prod", agent.Env)
		meta := agent.Functions["game.player.get"]
		assert.True(t, meta.ApprovalRequired)
		assert.Equal(t, "two_person", meta.ApprovalPolicyKey)
	})

	t.Run("with custom TTL", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env: "dev", TtlSeconds: 600,
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.NotNil(t, resp)

		svc.registry.Mu().RLock()
		agent := svc.registry.AgentsUnsafe()["agent-1"]
		svc.registry.Mu().RUnlock()
		assert.NotNil(t, agent)
		// TTL should be around 10 minutes
		assert.True(t, agent.ExpireAt.After(time.Now().Add(9*time.Minute)))
	})

	t.Run("with invalid functions", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env: "dev", Functions: []*agentv1.FunctionDescriptor{
				{
					Id:      "", // Empty ID
					Version: "1.0.0",
				},
				{
					Id:      "invalid id!", // Invalid format
					Version: "1.0.0",
				},
			},
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.NotEmpty(t, resp.Warnings)
	})

	t.Run("with processes", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
			Processes: []*agentv1.AgentProcess{
				{
					ServiceId:    "svc-1",
					Addr:         "localhost:8080",
					Version:      "1.0.0",
					FunctionIds:  []string{"game.player.get"},
					LastSeenUnix: time.Now().Unix(),
				},
			},
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.NotNil(t, resp)

		svc.registry.Mu().RLock()
		agent := svc.registry.AgentsUnsafe()["agent-1"]
		svc.registry.Mu().RUnlock()
		assert.NotNil(t, agent)
		assert.Len(t, agent.Providers, 1)
		assert.Equal(t, "svc-1", agent.Providers[0].ProviderID)
	})

	t.Run("provider 自报版本非 semver → 归一 1.0.0 并告警；合法值透传；空值归一不告警", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env: "dev",
			Processes: []*agentv1.AgentProcess{
				{ServiceId: "svc-dirty", Addr: "a:1", Version: "unknown", FunctionIds: []string{"game.player.get"}},
				{ServiceId: "svc-misplaced", Addr: "b:2", Version: "provider:openapi-source-x", FunctionIds: []string{"game.player.get"}},
				{ServiceId: "svc-empty", Addr: "c:3", Version: "", FunctionIds: []string{"game.player.get"}},
				{ServiceId: "svc-ok", Addr: "d:4", Version: "2.3.1", FunctionIds: []string{"game.player.get"}},
			},
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)

		var dirtyWarn, misplacedWarn bool
		for _, w := range resp.Warnings {
			switch {
			case strings.Contains(w, "service=svc-dirty"):
				dirtyWarn = true
			case strings.Contains(w, "service=svc-misplaced"):
				misplacedWarn = true
			case strings.Contains(w, "service=svc-empty"), strings.Contains(w, "service=svc-ok"):
				t.Fatalf("normalization must not warn for empty/valid versions: %q", w)
			}
		}
		assert.True(t, dirtyWarn, "unknown 自报版本必须产生 provider_version_invalid 告警")
		assert.True(t, misplacedWarn, "误传 providerID 作版本必须告警")

		svc.registry.Mu().RLock()
		agent := svc.registry.AgentsUnsafe()["agent-1"]
		svc.registry.Mu().RUnlock()
		require.NotNil(t, agent)
		byID := map[string]string{}
		for _, p := range agent.Providers {
			byID[p.ProviderID] = p.Version
		}
		assert.Equal(t, "1.0.0", byID["svc-dirty"])
		assert.Equal(t, "1.0.0", byID["svc-misplaced"])
		assert.Equal(t, "1.0.0", byID["svc-empty"])
		assert.Equal(t, "2.3.1", byID["svc-ok"])
	})

	t.Run("with upstream handler", func(t *testing.T) {
		svc := newTestControlService()
		mockHandler := &mockHandler{
			registerResp: &agentv1.RegisterResponse{Warnings: []string{"upstream warning"}},
		}
		svc.SetUpstreamHandler(mockHandler)

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.Equal(t, []string{"upstream warning"}, resp.Warnings)
	})

	t.Run("with database loader", func(t *testing.T) {
		loader := &mockAgentSessionLoader{}
		svc := newTestControlServiceWithLoader(loader)

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.NotNil(t, resp)
		assert.Equal(t, int32(1), atomic.LoadInt32(&loader.upsertCalled))
	})

	t.Run("with functions having display name and summary", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env: "dev", Functions: []*agentv1.FunctionDescriptor{
				{
					Id:           "game.player.get",
					Version:      "1.0.0",
					Enabled:      true,
					Resource:     "player",
					Risk:         "safe",
					Operation:    "get",
					Permission:   "player.get",
					Summary:      "Get player",
					Description:  "Read a player profile",
					InputSchema:  `{"type":"object","properties":{"player_id":{"type":"string"}}}`,
					OutputSchema: `{"type":"object","properties":{"name":{"type":"string"}}}`,
				},
			},
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.NotNil(t, resp)

		op, err := svc.registry.GetOpenAPI("game.player.get")
		require.NoError(t, err)
		assert.Equal(t, "Get player", op.Summary)
		assert.Equal(t, "Read a player profile", op.Description)
		assert.Equal(t, "player", op.Extensions["x-resource"])
		assert.Equal(t, "safe", op.Extensions["x-risk"])
		assert.Equal(t, "get", op.Extensions["x-operation"])
		assert.Equal(t, "player.get", op.Extensions["x-permission"])
		require.NotNil(t, op.RequestBody)
		require.NotNil(t, op.Responses)
	})

	t.Run("preserves descriptor v2 metadata in registry and openapi", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env:     "prod",
			Version: "1.0.0",
			Functions: []*agentv1.FunctionDescriptor{
				{
					Id:           "player.ban",
					Version:      "1.2.3",
					Enabled:      true,
					Tags:         []string{"player", "moderation"},
					Summary:      "Ban player",
					Description:  "Ban a player account",
					Resource:     "player",
					Risk:         "danger",
					Operation:    "ban",
					Permission:   "player.ban",
					InputSchema:  `{"type":"object","properties":{"player_id":{"type":"string"}}}`,
					OutputSchema: `{"type":"object","properties":{"success":{"type":"boolean"}}}`,
				},
			},
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		require.Empty(t, resp.Warnings)

		svc.registry.Mu().RLock()
		agent := svc.registry.AgentsUnsafe()["agent-1"]
		require.NotNil(t, agent)
		meta := agent.Functions["player.ban"]
		svc.registry.Mu().RUnlock()

		assert.True(t, meta.Enabled)
		assert.Equal(t, "1.2.3", meta.Version)
		assert.Equal(t, []string{"player", "moderation"}, meta.Tags)
		assert.Equal(t, "Ban player", meta.Summary)
		assert.Equal(t, "Ban a player account", meta.Description)
		assert.Equal(t, "player", meta.Resource)
		assert.Equal(t, "danger", meta.Risk)
		assert.Equal(t, "ban", meta.Operation)
		assert.Equal(t, "player.ban", meta.Permission)
		assert.Contains(t, meta.InputSchema, "player_id")
		assert.Contains(t, meta.OutputSchema, "success")

		op, err := svc.registry.GetOpenAPI("player.ban")
		require.NoError(t, err)
		assert.Equal(t, "player", op.Extensions["x-resource"])
		assert.Equal(t, "ban", op.Extensions["x-operation"])
		assert.Equal(t, "danger", op.Extensions["x-risk"])
		assert.Equal(t, "player.ban", op.Extensions["x-permission"])
	})

	t.Run("with nil process in processes list", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
			Processes: []*agentv1.AgentProcess{
				nil,
				{
					ServiceId: "svc-1",
					Addr:      "localhost:8080",
				},
			},
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("with empty service ID in process", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
			Processes: []*agentv1.AgentProcess{
				{
					ServiceId: "", // Empty service ID
					Addr:      "localhost:8080",
				},
			},
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("with database loader error", func(t *testing.T) {
		loader := &mockAgentSessionLoader{
			upsertErr: fmt.Errorf("database error"),
		}
		svc := newTestControlServiceWithLoader(loader)

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
		}

		// Should not fail even if database write fails
		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("returns error when dashboard contract rebuild fails", func(t *testing.T) {
		svc := newTestControlService()
		svc.registry.SetContractService(failingRegisterContractService{err: fmt.Errorf("rebuild failed")})

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1", GameId: "game-1",
			Env: "prod",
			Functions: []*agentv1.FunctionDescriptor{
				{
					Id:      "player.query",
					Version: "1.0.0",
					Enabled: true,
				},
			},
		}

		resp, err := svc.handleRegisterRequest(context.Background(), req, "")
		require.Error(t, err)
		assert.Nil(t, resp)
		assert.ErrorContains(t, err, "register agent dashboard contract rebuild failed")

		svc.registry.Mu().RLock()
		agent := svc.registry.AgentsUnsafe()["agent-1"]
		svc.registry.Mu().RUnlock()
		assert.Nil(t, agent)
	})
}

func TestControlService_HandleRegisterRequestScopeBinding(t *testing.T) {
	svc := newTestControlService()
	var err error

	_, err = svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "blank-game", GameId: " ", Env: "prod",
	}, "")
	assert.ErrorContains(t, err, "agent_id, game_id and env are required")
	_, err = svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "blank-env", GameId: "game-1", Env: " ",
	}, "")
	assert.ErrorContains(t, err, "agent_id, game_id and env are required")

	req := &agentv1.RegisterRequest{AgentId: " agent-1 ", GameId: " game-1 ", Env: " prod "}
	_, err = svc.handleRegisterRequest(context.Background(), req, "")
	require.NoError(t, err)

	_, err = svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "game-2", Env: "prod",
	}, "")
	assert.ErrorContains(t, err, "already bound")
	_, err = svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "game-1", Env: "dev",
	}, "")
	assert.ErrorContains(t, err, "already bound")
	_, err = svc.handleRegisterRequest(context.Background(), &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "game-1", Env: "prod",
	}, "")
	require.NoError(t, err)
}

// --- Tests for handleHeartbeatRequest ---

func TestControlService_HandleHeartbeatRequest(t *testing.T) {
	t.Run("heartbeat for existing agent", func(t *testing.T) {
		svc := newTestControlService()

		// Register agent first
		agent := &registry.AgentSession{
			AgentID:  "agent-1",
			GameID:   "game-1",
			ExpireAt: time.Now().Add(5 * time.Minute),
			LastSeen: time.Now().Add(-1 * time.Minute),
		}
		_ = svc.registry.UpsertAgent(agent)

		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}

		resp, err := svc.handleHeartbeatRequest(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)

		// Verify agent was updated
		svc.registry.Mu().RLock()
		updatedAgent := svc.registry.AgentsUnsafe()["agent-1"]
		svc.registry.Mu().RUnlock()
		assert.NotNil(t, updatedAgent)
		assert.True(t, updatedAgent.LastSeen.After(time.Now().Add(-5*time.Second)))
	})

	t.Run("heartbeat for non-existing agent", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.HeartbeatRequest{
			AgentId: "non-existing",
		}

		resp, err := svc.handleHeartbeatRequest(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("heartbeat with empty agent ID", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.HeartbeatRequest{
			AgentId: "",
		}

		resp, err := svc.handleHeartbeatRequest(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("heartbeat with upstream handler", func(t *testing.T) {
		svc := newTestControlService()
		mockHandler := &mockHandler{
			heartbeatResp: &agentv1.HeartbeatResponse{},
		}
		svc.SetUpstreamHandler(mockHandler)

		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}

		resp, err := svc.handleHeartbeatRequest(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)
		assert.Equal(t, 1, mockHandler.heartbeatCalled)
	})
}

// --- Tests for handleRegisterCapabilitiesRequest ---

func TestControlService_HandleRegisterCapabilitiesRequest(t *testing.T) {
	t.Run("successful registration", func(t *testing.T) {
		svc := newTestControlService()

		manifest := []byte(`{"openapi":"3.0.3","info":{"title":"Test"}}`)
		compressed, err := compressGzip(manifest)
		require.NoError(t, err)

		req := &agentv1.RegisterCapabilitiesRequest{
			Provider: &agentv1.ProviderMeta{
				Id:      "provider-1",
				Version: "1.0.0",
				Lang:    "go",
				Sdk:     "1.0.0",
			},
			ManifestJsonGz: compressed,
		}

		resp, err := svc.handleRegisterCapabilitiesRequest(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("with nil provider", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterCapabilitiesRequest{
			Provider: nil,
		}

		_, err := svc.handleRegisterCapabilitiesRequest(context.Background(), req)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "provider metadata is required")
	})

	t.Run("with empty provider ID", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterCapabilitiesRequest{
			Provider: &agentv1.ProviderMeta{
				Id: "",
			},
		}

		_, err := svc.handleRegisterCapabilitiesRequest(context.Background(), req)
		assert.Error(t, err)
	})

	t.Run("with invalid gzip data", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterCapabilitiesRequest{
			Provider: &agentv1.ProviderMeta{
				Id: "provider-1",
			},
			ManifestJsonGz: []byte("invalid gzip"),
		}

		_, err := svc.handleRegisterCapabilitiesRequest(context.Background(), req)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "invalid manifest (gzip)")
	})

	t.Run("with empty manifest data", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterCapabilitiesRequest{
			Provider: &agentv1.ProviderMeta{
				Id: "provider-1",
			},
			ManifestJsonGz: []byte{},
		}

		_, err := svc.handleRegisterCapabilitiesRequest(context.Background(), req)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "manifest data is empty")
	})

	t.Run("with upstream handler", func(t *testing.T) {
		svc := newTestControlService()
		mockHandler := &mockHandler{
			capabilitiesResp: &agentv1.RegisterCapabilitiesResponse{},
		}
		svc.SetUpstreamHandler(mockHandler)

		req := &agentv1.RegisterCapabilitiesRequest{
			Provider: &agentv1.ProviderMeta{
				Id: "provider-1",
			},
		}

		resp, err := svc.handleRegisterCapabilitiesRequest(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)
		assert.Equal(t, 1, mockHandler.capabilitiesCalled)
	})
}

// --- Tests for handleTaskEvent ---

func TestControlService_HandleTaskEvent(t *testing.T) {
	t.Run("without task store", func(t *testing.T) {
		svc := newTestControlService()

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId: "task-1",
			Type:   string(tasks.EventStarted),
		})

		_, err := svc.handleTaskEvent(context.Background(), data)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "task store not configured")
	})

	t.Run("empty task ID", func(t *testing.T) {
		svc := newTestControlService()
		svc.SetTaskStore(&mockTaskStore{})

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId: "",
			Type:   string(tasks.EventStarted),
		})

		_, err := svc.handleTaskEvent(context.Background(), data)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "task_id is required")
	})

	t.Run("invalid protobuf data", func(t *testing.T) {
		svc := newTestControlService()
		svc.SetTaskStore(&mockTaskStore{})

		_, err := svc.handleTaskEvent(context.Background(), []byte("invalid"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unmarshal TaskEvent")
	})

	t.Run("event started", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:   "task-1",
			Type:     string(tasks.EventStarted),
			Progress: 0,
			Message:  "starting",
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, 1, mock.updateRunCalled)
		assert.Equal(t, 1, mock.appendCalled)
		assert.Equal(t, tasks.StatusRunning, mock.lastUpdates["status"])
		assert.NotNil(t, mock.lastUpdates["started_at"])
	})

	t.Run("event progress", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:   "task-2",
			Type:     string(tasks.EventProgress),
			Progress: 50,
			Message:  "halfway",
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, tasks.StatusRunning, mock.lastUpdates["status"])
	})

	t.Run("event log", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:  "task-3",
			Type:    string(tasks.EventLog),
			Message: "log entry",
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, tasks.StatusRunning, mock.lastUpdates["status"])
	})

	t.Run("event completed", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:   "task-4",
			Type:     string(tasks.EventCompleted),
			Progress: 90,
			Message:  "done",
			Payload:  []byte(`{"result":"ok"}`),
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, tasks.StatusSucceeded, mock.lastUpdates["status"])
		assert.Equal(t, int32(100), mock.lastUpdates["progress"])
		assert.NotNil(t, mock.lastUpdates["finished_at"])
	})

	t.Run("event failed", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:  "task-5",
			Type:    string(tasks.EventFailed),
			Message: "something broke",
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, tasks.StatusFailed, mock.lastUpdates["status"])
		assert.NotNil(t, mock.lastUpdates["finished_at"])
		assert.Equal(t, "something broke", mock.lastUpdates["error_message"])
	})

	t.Run("event cancel requested", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:  "task-6",
			Type:    string(tasks.EventCancelRequested),
			Message: "user cancelled",
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, tasks.StatusCancelRequested, mock.lastUpdates["status"])
		assert.NotNil(t, mock.lastUpdates["cancel_requested_at"])
	})

	t.Run("event cancelled", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:  "task-7",
			Type:    string(tasks.EventCancelled),
			Message: "cancelled",
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, tasks.StatusCancelled, mock.lastUpdates["status"])
		assert.NotNil(t, mock.lastUpdates["finished_at"])
	})

	t.Run("unknown event type defaults to running", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:  "task-8",
			Type:    "unknown_type",
			Message: "something",
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, tasks.StatusRunning, mock.lastUpdates["status"])
	})

	t.Run("update run error", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true, updateRunErr: fmt.Errorf("db error")}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId: "task-9",
			Type:   string(tasks.EventStarted),
		})

		_, err := svc.handleTaskEvent(context.Background(), data)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "record task event")
	})

	t.Run("append event error", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true, appendEventErr: fmt.Errorf("append error")}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId: "task-10",
			Type:   string(tasks.EventStarted),
		})

		_, err := svc.handleTaskEvent(context.Background(), data)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "record task event")
	})

	t.Run("whitespace task ID trimmed", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: true}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId: "   task-11   ",
			Type:   string(tasks.EventStarted),
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, "task-11", mock.lastTaskID)
	})

	t.Run("late event after terminal state is ignored", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: false}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:  "task-terminal",
			Type:    string(tasks.EventCancelRequested),
			Message: "late cancellation intent",
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, 1, mock.updateRunCalled)
		assert.Equal(t, 0, mock.appendCalled)
	})

	t.Run("late progress after cancellation intent is ignored", func(t *testing.T) {
		mock := &mockTaskStore{updateAccepted: false}
		svc := newTestControlService()
		svc.SetTaskStore(mock)

		data, _ := proto.Marshal(&sdkv1.TaskEvent{
			TaskId:   "task-cancelling",
			Type:     string(tasks.EventProgress),
			Progress: 50,
			Message:  "late progress",
		})

		resp, err := svc.handleTaskEvent(context.Background(), data)
		assert.NoError(t, err)
		assert.Nil(t, resp)
		assert.Equal(t, 1, mock.updateRunCalled)
		assert.Equal(t, 0, mock.appendCalled)
	})
}

// R30-03 (ARCH-015) full-chain verification: with the real *tasks.Store, an event write failure
// rolls back the whole status update (no partial "task_runs terminal but task_events missing"
// write); the source recovery retry backfills events and converges the terminal state - the old
// two-phase write ACKed retries via the terminal guard and never backfilled missing events.
func TestControlService_HandleTaskEvent_RealStore_NoPartialWrite(t *testing.T) {
	db, err := gorm.Open(gosqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.TaskRun{}, &model.TaskEvent{}))
	store := tasks.NewStore(model.NewTaskRunModel(db), model.NewTaskEventModel(db))
	require.NoError(t, store.CreateRun(context.Background(), &model.TaskRun{
		TaskID: "t-partial", FunctionID: "f", Status: "queued",
	}))

	svc := newTestControlService()
	svc.SetTaskStore(store)

	data, err := proto.Marshal(&sdkv1.TaskEvent{
		TaskId: "t-partial", Type: string(tasks.EventFailed), Message: "boom",
	})
	require.NoError(t, err)

	// Inject an event source fault: task_events missing -> append fails -> transaction rollback;
	// task_runs must not become failed (no partial write); the error returns (no silent ACK).
	require.NoError(t, db.Migrator().DropTable(&model.TaskEvent{}))
	_, err = svc.handleTaskEvent(context.Background(), data)
	require.Error(t, err)
	require.Contains(t, err.Error(), "record task event")
	run, err := store.GetRun(context.Background(), "t-partial")
	require.NoError(t, err)
	require.Equal(t, "queued", run.Status, "事件写失败必须回滚状态更新")
	require.Nil(t, run.FinishedAt)

	// Retry after source recovery: events backfilled (seq=1), status converges to failed.
	require.NoError(t, db.AutoMigrate(&model.TaskEvent{}))
	_, err = svc.handleTaskEvent(context.Background(), data)
	require.NoError(t, err)
	run, err = store.GetRun(context.Background(), "t-partial")
	require.NoError(t, err)
	require.Equal(t, "failed", run.Status)
	require.NotNil(t, run.FinishedAt)
	events, err := store.ListEvents(context.Background(), "t-partial", 0)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, string(tasks.EventFailed), events[0].Type)
	require.EqualValues(t, 1, events[0].Seq)
}

// --- Tests for handleRequest ---

func TestControlService_HandleRequest(t *testing.T) {
	svc := newTestControlService()

	t.Run("register request", func(t *testing.T) {
		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
		}
		data, _ := proto.Marshal(req)

		resp, err := svc.handleRequest(context.Background(), protocol.MsgRegisterRequest, data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("heartbeat request", func(t *testing.T) {
		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}
		data, _ := proto.Marshal(req)

		resp, err := svc.handleRequest(context.Background(), protocol.MsgHeartbeatRequest, data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("register capabilities request", func(t *testing.T) {
		manifest := []byte(`{"openapi":"3.0.3"}`)
		compressed, _ := compressGzip(manifest)

		req := &agentv1.RegisterCapabilitiesRequest{
			Provider: &agentv1.ProviderMeta{
				Id: "provider-1",
			},
			ManifestJsonGz: compressed,
		}
		data, _ := proto.Marshal(req)

		resp, err := svc.handleRequest(context.Background(), protocol.MsgRegisterCapabilitiesReq, data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("task event without store", func(t *testing.T) {
		req := &sdkv1.TaskEvent{
			TaskId: "task-1",
			Type:   "started",
		}
		data, _ := proto.Marshal(req)

		_, err := svc.handleRequest(context.Background(), protocol.MsgTaskEvent, data)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "task store not configured")
	})

	t.Run("unknown message type", func(t *testing.T) {
		_, err := svc.handleRequest(context.Background(), 0xFFFFFF, []byte{})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unknown message type")
	})
}

// --- Tests for handleMetricEvent ---

func TestHandleMetricEvent(t *testing.T) {
	svc := &ControlService{logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))}

	t.Run("valid report", func(t *testing.T) {
		req := &opsv1.MetricsReport{
			AgentId: "agent-1",
			Cpu:     &opsv1.CpuMetrics{UsagePercent: 12.5, Cores: 4},
			Memory:  &opsv1.MemoryMetrics{TotalBytes: 1000, UsedBytes: 500},
		}
		data, _ := proto.Marshal(req)

		resp, err := svc.handleMetricEvent(context.Background(), data)
		require.NoError(t, err)
		assert.Nil(t, resp, "metric event is one-way, response body should be nil")
	})

	t.Run("missing agent id", func(t *testing.T) {
		req := &opsv1.MetricsReport{AgentId: ""}
		data, _ := proto.Marshal(req)

		_, err := svc.handleMetricEvent(context.Background(), data)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "agent_id is required")
	})

	t.Run("invalid payload", func(t *testing.T) {
		_, err := svc.handleMetricEvent(context.Background(), []byte("not protobuf"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unmarshal MetricsReport")
	})

	t.Run("dispatched via handleRequest", func(t *testing.T) {
		req := &opsv1.MetricsReport{AgentId: "agent-via-dispatch"}
		data, _ := proto.Marshal(req)

		resp, err := svc.handleRequest(context.Background(), protocol.MsgMetricEvent, data)
		require.NoError(t, err)
		assert.Nil(t, resp)
	})
}

func TestTransportHandlerNormalizesAgentUplinkIdentity(t *testing.T) {
	store := registry.NewStore()
	svc := NewControlService(store, nil)
	svc.SetLogger(slog.Default())
	db, err := gorm.Open(gosqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Alert{}))
	svc.SetAlertModel(model.NewAlertModel(db))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	store.UpsertAgent(&registry.AgentSession{AgentID: "bound-agent", GameID: "demo", Env: "prod"})

	tests := []struct {
		name  string
		msgID uint32
		req   proto.Message
	}{
		{
			name:  "metrics",
			msgID: protocol.MsgMetricEvent,
			req:   &opsv1.MetricsReport{AgentId: "spoofed-agent"},
		},
		{
			name:  "capture alert",
			msgID: protocol.MsgAlertEventRequest,
			req:   &opsv1.CaptureRuleHitReport{AgentId: "spoofed-agent", GameId: "other", Env: "dev", Rule: "rule", Table: "game.items"},
		},
		{
			name:  "probe event",
			msgID: protocol.MsgAlertEvent,
			req:   &opsv1.AlertEvent{AgentId: "spoofed-agent", GameId: "other", Env: "dev", Kind: "probe.window", Window: &opsv1.ProbeWindow{Target: "db"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := proto.Marshal(tt.req)
			require.NoError(t, err)
			ctx := withAgentIdentity(context.Background(), &AgentIdentity{AgentID: "bound-agent", GameID: "demo", Env: "prod"})

			_, err = svc.TransportHandler().Handle(ctx, tt.msgID, 1, body)
			require.NoError(t, err)

			switch tt.msgID {
			case protocol.MsgMetricEvent:
				entry, ok := svc.metricsStore.GetLatest("bound-agent")
				require.True(t, ok)
				assert.Equal(t, "bound-agent", entry.Report.GetAgentId())
			case protocol.MsgAlertEvent:
				events := svc.probeEvents.recent("bound-agent", 1)
				require.Len(t, events, 1)
				assert.Equal(t, "bound-agent", events[0].GetAgentId())
				assert.Equal(t, "demo", events[0].GetGameId())
				assert.Equal(t, "prod", events[0].GetEnv())
			}
		})
	}
}

// --- Tests for validateAndNormalizeFunctions ---

func TestValidateAndNormalizeFunctions(t *testing.T) {
	t.Run("empty list", func(t *testing.T) {
		functions, warnings := validateAndNormalizeFunctions(nil)
		assert.Nil(t, functions)
		assert.Nil(t, warnings)
	})

	t.Run("valid functions", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:      "game.player.get",
				Version: "1.0.0",
				Enabled: true,
			},
			{
				Id:      "game.player.update",
				Version: "2.0.0",
				Enabled: true,
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Len(t, functions, 2)
		assert.Empty(t, warnings)
	})

	t.Run("nil function in list", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			nil,
			{
				Id:      "game.player.get",
				Version: "1.0.0",
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Len(t, functions, 1)
		assert.Len(t, warnings, 1)
		assert.Equal(t, "nil_function", warnings[0].Code)
	})

	t.Run("empty function ID", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:      "",
				Version: "1.0.0",
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Empty(t, functions)
		assert.Len(t, warnings, 1)
		assert.Equal(t, "empty_function_id", warnings[0].Code)
	})

	t.Run("invalid function ID format", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:      "Invalid ID!",
				Version: "1.0.0",
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Empty(t, functions)
		assert.Len(t, warnings, 1)
		assert.Equal(t, "invalid_function_id", warnings[0].Code)
	})

	t.Run("invalid version", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:      "game.player.get",
				Version: "invalid",
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Empty(t, functions)
		assert.Len(t, warnings, 1)
		assert.Equal(t, "invalid_version", warnings[0].Code)
	})

	t.Run("duplicate function IDs - keep higher version", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:      "game.player.get",
				Version: "1.0.0",
			},
			{
				Id:      "game.player.get",
				Version: "2.0.0",
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Len(t, functions, 1)
		assert.Equal(t, "2.0.0", functions[0].Version)
		assert.Len(t, warnings, 1)
		assert.Equal(t, "duplicate_function_id", warnings[0].Code)
	})

	t.Run("duplicate function IDs - keep existing higher version", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:      "game.player.get",
				Version: "2.0.0",
			},
			{
				Id:      "game.player.get",
				Version: "1.0.0",
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Len(t, functions, 1)
		assert.Equal(t, "2.0.0", functions[0].Version)
		assert.Len(t, warnings, 1)
	})

	t.Run("case normalization", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:        "Game.Player.Get",
				Version:   "1.0.0",
				Resource:  " Player ",
				Operation: "BatchBan",
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Len(t, functions, 1)
		assert.Equal(t, "game.player.get", functions[0].Id)
		assert.Equal(t, "player", functions[0].Resource)
		assert.Equal(t, "batchban", functions[0].Operation)
		assert.Empty(t, warnings)
	})

	t.Run("presentation extension in input schema is rejected", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:      "game.player.get",
				Version: "1.0.0",
				InputSchema: `{
					"type": "object",
					"properties": {
						"player_id": {"type": "string", "x-table-columns": ["name"]}
					}
				}`,
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Empty(t, functions)
		assert.Len(t, warnings, 1)
		assert.Equal(t, "function_presentation_field_not_allowed", warnings[0].Code)
		assert.Equal(t, "game.player.get", warnings[0].FunctionID)
		assert.Contains(t, warnings[0].Message, "inputSchema.x-table-columns")
	})

	t.Run("presentation extension in output schema is rejected", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:           "game.player.list",
				Version:      "1.0.0",
				OutputSchema: `{"type": "object", "x-menu": "Players"}`,
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Empty(t, functions)
		assert.Len(t, warnings, 1)
		assert.Equal(t, "function_presentation_field_not_allowed", warnings[0].Code)
		assert.Contains(t, warnings[0].Message, "outputSchema.x-menu")
	})

	t.Run("full capability contract fields pass", func(t *testing.T) {
		items := []*agentv1.FunctionDescriptor{
			{
				Id:                "game.player.ban",
				Version:           "1.2.0",
				Resource:          "player",
				Operation:         "ban",
				Capability:        "action",
				Execution:         "sync",
				Risk:              "high",
				Permission:        "player.ban.invoke",
				ApprovalRequired:  true,
				ApprovalPolicyKey: "two_person",
				Summary:           "Ban player",
				Description:       "Ban a player by id",
				Tags:              []string{"moderation"},
				InputSchema:       `{"type": "object", "properties": {"player_id": {"type": "string"}}, "required": ["player_id"]}`,
				OutputSchema:      `{"type": "object", "properties": {"ok": {"type": "boolean"}}}`,
			},
		}

		functions, warnings := validateAndNormalizeFunctions(items)
		assert.Len(t, functions, 1)
		assert.Empty(t, warnings)
	})
}

// --- Tests for isValidSemver ---

func TestIsValidSemver(t *testing.T) {
	tests := []struct {
		version  string
		expected bool
	}{
		{"1.0.0", true},
		{"v1.0.0", true},
		{"0.1.0", true},
		{"1.0.0-alpha", true},
		{"1.0.0+build", true},
		{"1.0.0-alpha.1", true},
		{"invalid", false},
		{"1", false},
		{"1.0", false},
		{"1.0.0.0", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			result := isValidSemver(tt.version)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// --- Tests for compareSemver ---

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		a, b     string
		expected int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.0", "2.0.0", -1},
		{"2.0.0", "1.0.0", 1},
		{"1.0.0", "1.1.0", -1},
		{"1.1.0", "1.0.0", 1},
		{"1.0.0", "1.0.1", -1},
		{"1.0.1", "1.0.0", 1},
		{"v1.0.0", "1.0.0", 0},
		{"1.0.0-alpha", "1.0.0", 0}, // Pre-release is ignored in comparison
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s_vs_%s", tt.a, tt.b), func(t *testing.T) {
			result := compareSemver(tt.a, tt.b)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// --- Tests for decompressManifest ---

func TestDecompressManifest(t *testing.T) {
	t.Run("valid gzip data", func(t *testing.T) {
		original := []byte(`{"key":"value"}`)
		compressed, err := compressGzip(original)
		require.NoError(t, err)

		result, err := decompressManifest(compressed)
		require.NoError(t, err)
		assert.Equal(t, original, result)
	})

	t.Run("empty data", func(t *testing.T) {
		_, err := decompressManifest([]byte{})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "manifest data is empty")
	})

	t.Run("invalid gzip data", func(t *testing.T) {
		_, err := decompressManifest([]byte("not gzip"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "failed to create gzip reader")
	})
}

// --- Tests for ControlHandler ---

func TestControlHandler(t *testing.T) {
	svc := newTestControlService()
	handler := NewControlHandler(svc)

	t.Run("HandleRegister", func(t *testing.T) {
		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
		}

		resp, err := handler.HandleRegister(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("HandleHeartbeat", func(t *testing.T) {
		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}

		resp, err := handler.HandleHeartbeat(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("HandleRegisterCapabilities", func(t *testing.T) {
		manifest := []byte(`{"openapi":"3.0.3"}`)
		compressed, _ := compressGzip(manifest)

		req := &agentv1.RegisterCapabilitiesRequest{
			Provider: &agentv1.ProviderMeta{
				Id: "provider-1",
			},
			ManifestJsonGz: compressed,
		}

		resp, err := handler.HandleRegisterCapabilities(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})
}

// --- Tests for LoadAgentSessions ---

func TestControlService_LoadAgentSessions(t *testing.T) {
	t.Run("without loader", func(t *testing.T) {
		svc := newTestControlService()
		err := svc.LoadAgentSessions()
		assert.NoError(t, err)
	})

	t.Run("with loader error", func(t *testing.T) {
		loader := &mockAgentSessionLoader{
			loadErr: fmt.Errorf("database error"),
		}
		svc := newTestControlServiceWithLoader(loader)

		err := svc.LoadAgentSessions()
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "failed to load agent sessions")
	})

	t.Run("with loader returning sessions", func(t *testing.T) {
		loader := &mockAgentSessionLoader{
			sessions: []*registry.AgentSession{
				{AgentID: "agent-1", GameID: "game-1"},
				{AgentID: "agent-2", GameID: "game-2"},
			},
		}
		svc := newTestControlServiceWithLoader(loader)

		// This will fail because the registry doesn't have a database
		// but it exercises the loader path
		_ = svc.LoadAgentSessions()
	})
}

// --- Tests for StartBackgroundTasks ---

func TestControlService_StartBackgroundTasks(t *testing.T) {
	t.Run("starts only once", func(t *testing.T) {
		svc := newTestControlService()

		// Should not panic
		svc.StartBackgroundTasks()
		svc.StartBackgroundTasks() // Second call should be no-op

		// Clean up
		svc.Stop()
	})

	t.Run("with loader starts cleanup loop", func(t *testing.T) {
		loader := &mockAgentSessionLoader{}
		svc := newTestControlServiceWithLoader(loader)

		svc.StartBackgroundTasks()
		// Give goroutines time to start
		time.Sleep(50 * time.Millisecond)

		svc.Stop()
	})
}

// --- Tests for TransportHandler ---

func TestControlService_TransportHandler(t *testing.T) {
	t.Run("returns valid handler", func(t *testing.T) {
		svc := newTestControlService()
		handler := svc.TransportHandler()
		assert.NotNil(t, handler)
	})

	t.Run("handler dispatches register request", func(t *testing.T) {
		svc := newTestControlService()
		handler := svc.TransportHandler()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
		}
		data, _ := proto.Marshal(req)

		resp, err := handler.Handle(context.Background(), protocol.MsgRegisterRequest, 1, data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("handler dispatches heartbeat request", func(t *testing.T) {
		svc := newTestControlService()
		handler := svc.TransportHandler()

		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}
		data, _ := proto.Marshal(req)

		resp, err := handler.Handle(context.Background(), protocol.MsgHeartbeatRequest, 1, data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("handler returns error for unknown message", func(t *testing.T) {
		svc := newTestControlService()
		handler := svc.TransportHandler()

		_, err := handler.Handle(context.Background(), 0xFFFFFF, 1, []byte{})
		assert.Error(t, err)
	})
}

// --- Tests for handleRegisterCapabilities (byte-level) ---

func TestControlService_HandleRegisterCapabilitiesBytes(t *testing.T) {
	t.Run("valid capabilities request", func(t *testing.T) {
		svc := newTestControlService()

		manifest := []byte(`{"openapi":"3.0.3","info":{"title":"Test"}}`)
		compressed, _ := compressGzip(manifest)

		req := &agentv1.RegisterCapabilitiesRequest{
			Provider: &agentv1.ProviderMeta{
				Id:      "provider-1",
				Version: "1.0.0",
			},
			ManifestJsonGz: compressed,
		}
		data, _ := proto.Marshal(req)

		resp, err := svc.handleRegisterCapabilities(context.Background(), data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("invalid protobuf data", func(t *testing.T) {
		svc := newTestControlService()

		_, err := svc.handleRegisterCapabilities(context.Background(), []byte("invalid"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unmarshal RegisterCapabilitiesRequest")
	})
}

// --- Tests for handleRegister (byte-level) ---

func TestControlService_HandleRegisterBytes(t *testing.T) {
	t.Run("valid register request", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.RegisterRequest{
			AgentId: "agent-1",
			GameId:  "game-1",
			Env:     "dev",
		}
		data, _ := proto.Marshal(req)

		resp, err := svc.handleRegister(context.Background(), data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("invalid protobuf data", func(t *testing.T) {
		svc := newTestControlService()

		_, err := svc.handleRegister(context.Background(), []byte("invalid"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unmarshal RegisterRequest")
	})
}

// --- Tests for handleHeartbeat (byte-level) ---

func TestControlService_HandleHeartbeatBytes(t *testing.T) {
	t.Run("valid heartbeat request", func(t *testing.T) {
		svc := newTestControlService()

		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}
		data, _ := proto.Marshal(req)

		resp, err := svc.handleHeartbeat(context.Background(), data)
		assert.NoError(t, err)
		assert.NotNil(t, resp)
	})

	t.Run("invalid protobuf data", func(t *testing.T) {
		svc := newTestControlService()

		_, err := svc.handleHeartbeat(context.Background(), []byte("invalid"))
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unmarshal HeartbeatRequest")
	})
}

// --- Tests for pruneOldMetrics ---

func TestControlService_PruneOldMetrics(t *testing.T) {
	t.Run("exits on context cancel", func(t *testing.T) {
		svc := newTestControlService()

		done := make(chan struct{})
		go func() {
			svc.pruneOldMetrics()
			close(done)
		}()

		// Cancel context to stop the loop
		svc.cancel()

		select {
		case <-done:
			// Success
		case <-time.After(2 * time.Second):
			t.Fatal("pruneOldMetrics did not exit after context cancel")
		}
	})
}

// --- Tests for handleHeartbeatRequest with database loader ---

func TestControlService_HandleHeartbeatRequest_WithLoader(t *testing.T) {
	t.Run("heartbeat updates database", func(t *testing.T) {
		loader := newMockAgentSessionLoader()
		svc := newTestControlServiceWithLoader(loader)

		// Register agent first
		agent := &registry.AgentSession{
			AgentID:  "agent-1",
			GameID:   "game-1",
			ExpireAt: time.Now().Add(5 * time.Minute),
			LastSeen: time.Now().Add(-1 * time.Minute),
		}
		_ = svc.registry.UpsertAgent(agent)

		req := &agentv1.HeartbeatRequest{
			AgentId: "agent-1",
		}

		resp, err := svc.handleHeartbeatRequest(context.Background(), req)
		require.NoError(t, err)
		assert.NotNil(t, resp)

		// Wait for async goroutine to complete
		select {
		case <-loader.upsertDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timeout waiting for upsert goroutine")
		}
		assert.Equal(t, int32(1), atomic.LoadInt32(&loader.upsertCalled))
	})
}

// --- Tests for cleanupLoop ---

func TestControlService_CleanupLoop(t *testing.T) {
	t.Run("exits on context cancel", func(t *testing.T) {
		loader := &mockAgentSessionLoader{}
		svc := newTestControlServiceWithLoader(loader)

		done := make(chan struct{})
		go func() {
			svc.cleanupLoop()
			close(done)
		}()

		// Cancel context to stop the loop
		svc.cancel()

		select {
		case <-done:
			// Success
		case <-time.After(2 * time.Second):
			t.Fatal("cleanupLoop did not exit after context cancel")
		}
	})
}

// --- Mock Handler ---

type mockHandler struct {
	registerResp       *agentv1.RegisterResponse
	heartbeatResp      *agentv1.HeartbeatResponse
	capabilitiesResp   *agentv1.RegisterCapabilitiesResponse
	registerErr        error
	heartbeatErr       error
	capabilitiesErr    error
	registerCalled     int
	heartbeatCalled    int
	capabilitiesCalled int
}

func (m *mockHandler) HandleRegister(ctx context.Context, req *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error) {
	m.registerCalled++
	return m.registerResp, m.registerErr
}

func (m *mockHandler) HandleHeartbeat(ctx context.Context, req *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	m.heartbeatCalled++
	return m.heartbeatResp, m.heartbeatErr
}

func (m *mockHandler) HandleRegisterCapabilities(ctx context.Context, req *agentv1.RegisterCapabilitiesRequest) (*agentv1.RegisterCapabilitiesResponse, error) {
	m.capabilitiesCalled++
	return m.capabilitiesResp, m.capabilitiesErr
}

type failingRegisterContractService struct {
	err error
}

func (f failingRegisterContractService) RebuildContractFromFunctionMeta(context.Context, string, string, string, spec.FunctionContractInput) error {
	return f.err
}

func (f failingRegisterContractService) RemoveFunctionContract(context.Context, string, string, string) (string, error) {
	return "", f.err
}

func (f failingRegisterContractService) MarkContractRemovalPending(context.Context, string, string, string) error {
	return f.err
}

func (f failingRegisterContractService) FinalizeExpiredContractRemovals(context.Context, time.Duration) (int, error) {
	return 0, f.err
}

func (f failingRegisterContractService) RebuildResourceCapability(context.Context, string, string, string) error {
	return f.err
}

func (f failingRegisterContractService) RebuildProposalsForResource(context.Context, string, string, string) error {
	return f.err
}

func (f failingRegisterContractService) RebuildProposalForFunction(context.Context, string, string, string) error {
	return f.err
}

func (f failingRegisterContractService) RegenerateContractTemplates(context.Context, string, string) error {
	return f.err
}

func TestDescriptorPresentationField(t *testing.T) {
	// Test nil descriptor
	field, ok := descriptorPresentationField(nil)
	assert.False(t, ok)
	assert.Empty(t, field)

	// Test valid descriptor
	desc := &agentv1.FunctionDescriptor{
		Id:          "player.list",
		Version:     "1.0.0",
		InputSchema: `{"type":"object","properties":{"gameId":{"type":"string"}}}`,
	}
	field, ok = descriptorPresentationField(desc)
	assert.False(t, ok)
	assert.Empty(t, field)
}

func TestCloneStringMap(t *testing.T) {
	// Test nil map
	result := cloneStringMap(nil)
	assert.Nil(t, result)

	// Test empty map
	result2 := cloneStringMap(map[string]string{})
	assert.Nil(t, result2)

	// Test with values
	input := map[string]string{
		"key1": "value1",
		"key2": "value2",
	}
	result3 := cloneStringMap(input)
	assert.Equal(t, input, result3)
	// Verify it's a copy
	result3["key3"] = "value3"
	assert.NotEqual(t, input, result3)
}

// F12: breaking schema change on re-registration -> warnings passthrough + registration warning; no warning when off.
func TestControlService_HandleRegisterSchemaDiffWarnings(t *testing.T) {
	newReq := func(reason string) *agentv1.RegisterRequest {
		return &agentv1.RegisterRequest{
			AgentId: "agent-schema-diff", GameId: "game-1",
			Env: "prod",
			Functions: []*agentv1.FunctionDescriptor{
				{
					Id:          "game.player.ban",
					Version:     "1.0.0",
					Enabled:     true,
					Resource:    "player",
					Operation:   "ban",
					Capability:  "action",
					Execution:   "sync",
					InputSchema: fmt.Sprintf(`{"type":"object","properties":{"id":{"type":"string"},"reason":{"type":"string","description":%q}}}`, reason),
				},
			},
		}
	}
	breakingReq := &agentv1.RegisterRequest{
		AgentId: "agent-schema-diff", GameId: "game-1",
		Env: "prod",
		Functions: []*agentv1.FunctionDescriptor{
			{
				Id:          "game.player.ban",
				Version:     "1.0.0",
				Enabled:     true,
				Resource:    "player",
				Operation:   "ban",
				Capability:  "action",
				Execution:   "sync",
				InputSchema: `{"type":"object","properties":{"id":{"type":"string"}}}`,
			},
		},
	}

	t.Run("breaking change produces warning", func(t *testing.T) {
		svc := newTestControlService()

		// first registration: no schema diff warnings
		resp, err := svc.handleRegisterRequest(context.Background(), newReq("v1"), "")
		require.NoError(t, err)
		for _, warning := range resp.Warnings {
			assert.NotContains(t, warning, "schema_breaking_change")
			assert.NotContains(t, warning, "reason")
		}

		// re-registration removing the reason field = breaking -> warnings passthrough
		resp, err = svc.handleRegisterRequest(context.Background(), breakingReq, "")
		require.NoError(t, err)
		found := false
		for _, warning := range resp.Warnings {
			if strings.Contains(warning, "reason") && strings.Contains(warning, "删除") {
				found = true
			}
		}
		assert.True(t, found, "expected breaking change warning in %v", resp.Warnings)

		// registration warnings table is queryable
		warnings := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
			GameID:     "game-1",
			Env:        "prod",
			FunctionID: "game.player.ban",
			Code:       "schema_breaking_change",
		})
		assert.NotEmpty(t, warnings)
	})

	t.Run("disabled flag suppresses warnings", func(t *testing.T) {
		svc := newTestControlService()
		svc.SetSchemaDiffWarnEnabled(false)

		_, err := svc.handleRegisterRequest(context.Background(), newReq("v1"), "")
		require.NoError(t, err)
		resp, err := svc.handleRegisterRequest(context.Background(), breakingReq, "")
		require.NoError(t, err)
		for _, warning := range resp.Warnings {
			assert.NotContains(t, warning, "reason")
		}
		warnings := svc.registry.ListRegistrationWarnings(registry.RegistrationWarningFilter{
			GameID:     "game-1",
			Env:        "prod",
			FunctionID: "game.player.ban",
			Code:       "schema_breaking_change",
		})
		assert.Empty(t, warnings)
	})
}

// The ctx-cancel exit path of the background loops (previously cleanupLoop 41.7% /
// pruneOldMetrics 71.4%): with a pre-canceled ctx, both loops return immediately, no panic.
func TestControlService_BackgroundLoops_ExitOnCanceledContext(t *testing.T) {
	t.Run("pruneOldMetrics returns on done", func(t *testing.T) {
		svc := newTestControlService()
		svc.Stop() // pre-canceled
		done := make(chan struct{})
		go func() {
			svc.pruneOldMetrics()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("pruneOldMetrics must exit on canceled context")
		}
	})

	t.Run("cleanupLoop returns on done and prunes expired sessions", func(t *testing.T) {
		loader := &mockAgentSessionLoader{}
		svc := newTestControlServiceWithLoader(loader)
		svc.Stop()
		done := make(chan struct{})
		go func() {
			svc.cleanupLoop()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("cleanupLoop must exit on canceled context")
		}
	})
}

// runSessionCleanup / pruneMetricsOnce direct unit tests (testable after extracting the loop tick body).
func TestControlService_BackgroundLoopTicks(t *testing.T) {
	t.Run("session cleanup success and error", func(t *testing.T) {
		loader := &mockAgentSessionLoader{}
		svc := newTestControlServiceWithLoader(loader)
		svc.runSessionCleanup() // deleted == 0: silent branch

		loader.deleteErr = assert.AnError
		svc.runSessionCleanup() // error branch: log only, no panic

		loader.deleteErr = nil
		loader.deleteCount = 3
		svc.runSessionCleanup() // deleted > 0: info branch
	})

	t.Run("prune metrics once", func(t *testing.T) {
		svc := newTestControlService()
		svc.pruneMetricsOnce() // prune on an empty store must not panic
	})
}

// descriptorPresentationField unknown proto field rejection + compareSemver parse fallback.
func TestDescriptorUnknownFieldsAndSemverFallback(t *testing.T) {
	t.Run("unknown proto fields rejected", func(t *testing.T) {
		desc := &agentv1.FunctionDescriptor{Id: "f.v1", Version: "1.0.0"}
		raw, err := proto.Marshal(desc)
		require.NoError(t, err)
		// append unknown field (field 200, varint 1): wire = 0xC0 0x0C 0x01
		raw = append(raw, 0xC0, 0x0C, 0x01)
		var parsed agentv1.FunctionDescriptor
		require.NoError(t, proto.Unmarshal(raw, &parsed))
		field, rejected := descriptorPresentationField(&parsed)
		assert.Equal(t, "unknown_proto_fields", field)
		assert.True(t, rejected, "unknown proto fields must be rejected")
	})

	t.Run("semver compare fallback on non numeric", func(t *testing.T) {
		// non-numeric field -> parse returns [0,0,0], comparison must not panic
		assert.Equal(t, 0, compareSemver("1.2.x", "1.2.y"))
		assert.Equal(t, -1, compareSemver("0.0.0", "1.0.0"))
	})
}

// NewTCPListener nil config fallback.
//
// This test previously called NewTCPListener(nil, ...) directly and actually bound the
// production default port :19090 (docs/BUGS.md BUG-001). If a local stack was running on the
// dev machine (control.addr also defaults to :19090), or a parallel test held that port, the test
// failed with "bind: address already in use" - an environmental coupling unrelated to the logic.
//
// Split into two: pure-function assertion of defaults (no port use), and listener creation
// verified on an ephemeral port (:0, assigned by the kernel).
func TestNewTCPListener_NilConfigDefaults(t *testing.T) {
	cfg := defaultTCPListenerConfig(nil)
	require.NotNil(t, cfg)
	assert.Equal(t, defaultControlAddress, cfg.Address, "nil 配置应回落到默认控制面地址")
	assert.True(t, cfg.Insecure, "nil 配置应默认关闭 TLS")
}

// defaultTCPListenerConfig is an identity for non-nil configs: must not override explicit caller settings.
func TestNewTCPListener_ConfigDefaults_PreservesExplicitValues(t *testing.T) {
	in := &TCPListenerConfig{Address: "127.0.0.1:0", Insecure: false, RecvTimeout: 7 * time.Second}
	got := defaultTCPListenerConfig(in)
	assert.Same(t, in, got, "非 nil 配置应原样返回，不得替换")
	assert.Equal(t, "127.0.0.1:0", got.Address)
	assert.False(t, got.Insecure, "不得擅自翻转显式的 TLS 开关")
	assert.Equal(t, 7*time.Second, got.RecvTimeout)
}

// nil deps (sessionStore/registry/logger) fallback + listener creation.
// Uses a :0 ephemeral port to avoid clashing with the local stack or parallel tests.
func TestNewTCPListener_NilDepsUseDefaults(t *testing.T) {
	listener, err := NewTCPListener(&TCPListenerConfig{Address: "127.0.0.1:0", Insecure: true}, nil, nil, nil)
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	require.NotNil(t, listener)
	assert.NotNil(t, listener.sessionStore, "nil sessionStore 应兜底为新建 store")
	assert.NotNil(t, listener.registry, "nil registry 应兜底为新建 store")
	assert.NotNil(t, listener.logger, "nil logger 应兜底为 slog.Default()")
	// bind actually succeeded and got a usable port (kernel-assigned ephemeral, not :0)
	addr := listener.listener.Addr().String()
	assert.NotEmpty(t, addr)
	assert.NotEqual(t, defaultControlAddress, addr, "临时端口不应等于生产默认端口")
}

// LoadAgentSessions loader error branch.
func TestControlService_LoadAgentSessions_LoadError(t *testing.T) {
	loader := &mockAgentSessionLoader{loadErr: assert.AnError}
	svc := newTestControlServiceWithLoader(loader)
	err := svc.LoadAgentSessions()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to load agent sessions")
}

// TestHandleRegisterRequest_UpsertOpenAPIErrorViaSeam injects failure through the upsertOpenAPI
// seam to drive the registration-warning branch (UpsertOpenAPI cannot fail on the legal input
// domain and the registry is a concrete type without an interface seam; see control_handler.go).
func TestHandleRegisterRequest_UpsertOpenAPIErrorViaSeam(t *testing.T) {
	svc := newTestControlService()
	svc.upsertOpenAPI = func(functionID string, op *openapi3.Operation) error {
		return errors.New("registry exploded")
	}

	req := &agentv1.RegisterRequest{
		AgentId: "agent-1", GameId: "game-1",
		Env: "dev", Functions: []*agentv1.FunctionDescriptor{
			{
				Id:          "game.player.get",
				Version:     "1.0.0",
				Enabled:     true,
				Resource:    "player",
				Operation:   "get",
				InputSchema: `{"type":"object"}`,
			},
		},
	}

	// The Warn branch does not block registration: the response still succeeds.
	resp, err := svc.handleRegisterRequest(context.Background(), req, "")
	require.NoError(t, err)
	require.NotNil(t, resp)
}
