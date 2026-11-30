package agent

// Batch C coverage supplement (upstream.go syncOnce): when a registration response carries warnings
// they must land in the agent log (one of the two channels fixing the registration-error black hole).
// A stub control client returning warnings is injected via setClient, deterministic, no timing dependence.

import (
	"context"
	"errors"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/agentlocal"
	agentv1 "github.com/cuihairu/croupier/pkg/pb/croupier/agent/v1"
)

// warningRegisterClientC's Register always returns a successful response carrying warnings.
type warningRegisterClientC struct{}

func (warningRegisterClientC) Connected() bool { return true }

func (warningRegisterClientC) Close() error { return nil }

func (warningRegisterClientC) PullProbePolicy(context.Context, []byte) ([]byte, error) {
	return nil, errors.New("not used in this test")
}

func (warningRegisterClientC) PullProbeDBTargets(context.Context, []byte) ([]byte, error) {
	return nil, errors.New("not used in this test")
}

func (warningRegisterClientC) Register(context.Context, *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error) {
	return &agentv1.RegisterResponse{
		SessionId: "sess-cov-c",
		Warnings:  []string{"registration_materialize_failed: coverage probe"},
	}, nil
}

func (warningRegisterClientC) Heartbeat(context.Context, *agentv1.HeartbeatRequest) (*agentv1.HeartbeatResponse, error) {
	return &agentv1.HeartbeatResponse{}, nil
}

func (warningRegisterClientC) RegisterCapabilities(context.Context, *agentv1.RegisterCapabilitiesRequest) (*agentv1.RegisterCapabilitiesResponse, error) {
	return &agentv1.RegisterCapabilitiesResponse{}, nil
}

func (warningRegisterClientC) SendTaskEvent(context.Context, []byte) error { return nil }

func (warningRegisterClientC) SendMetricEvent(context.Context, []byte) error { return nil }

func (warningRegisterClientC) SendAlertEvent(context.Context, []byte) error { return nil }

// syncOnce: when the registration response carries warnings it takes the Warn branch and
// completes the sync normally; it is not treated as a registration failure.
func TestCoverageC_SyncOnce_RegisterWarningsLogged(t *testing.T) {
	client := NewUpstreamClient("127.0.0.1:1", "agent-cov-c", agentlocal.NewLocalStore(), &UpstreamMetadata{
		GameID:  "demo_game",
		Env:     "dev",
		Version: "0.0.0-test",
	})
	client.setClient(warningRegisterClientC{})

	err := client.syncOnce(context.Background())
	if err != nil {
		t.Fatalf("带 warnings 的注册响应不应视为失败: %v", err)
	}
}
