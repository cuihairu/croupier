package svc

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
	dispatch "github.com/cuihairu/croupier/internal/platform/dispatch"
	"github.com/cuihairu/croupier/internal/powerops"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/getkin/kin-openapi/openapi3"
	"google.golang.org/protobuf/proto"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// poweropsApprovalGate adapts approvals.Store to powerops.ApprovalGate (structurally the same as provisionApprovalGate):
// approval records have FunctionID=ops.power.<action>, Mode=powerops, and Metadata carrying
// request id/action/target count/risk word (the approved-scope snapshot lives in the request row; metadata is only for display and traceability).
type poweropsApprovalGate struct{ store approvals.Store }

func newPoweropsApprovalGate(store approvals.Store) *poweropsApprovalGate {
	return &poweropsApprovalGate{store: store}
}

func (g *poweropsApprovalGate) CreateApproval(ctx context.Context, action powerops.Action, requestID, requestedBy, reason string, targetCount int) (string, error) {
	a, err := g.store.Create(&approvals.Approval{
		FunctionID: action.FunctionID(),
		Actor:      requestedBy,
		Mode:       "powerops",
		Route:      "/ops/power",
		Metadata: map[string]string{
			"powerRequestId": requestID,
			"action":         string(action),
			"targets":        strconv.Itoa(targetCount),
			"risk":           action.RiskWord(),
			"reason":         reason,
		},
	})
	if err != nil {
		return "", err
	}
	return a.ID, nil
}

func (g *poweropsApprovalGate) Approved(ctx context.Context, approvalID string) (bool, error) {
	a, err := g.store.Get(approvalID)
	if err != nil {
		return false, err
	}
	return a.State == "approved", nil
}

// RejectedApproval reports whether an approval record was rejected (for lazy pending→rejected sync at the API layer).
func (g *poweropsApprovalGate) RejectedApproval(approvalID string) (bool, error) {
	a, err := g.store.Get(approvalID)
	if err != nil {
		return false, err
	}
	return a.State == "rejected", nil
}

// agentOpsCommander adapts powerops.AgentCommander to the agent-ops TCP channel
// (same wire protocol as logic/ops.AgentOpsClient.ExecuteCommand; uses the AgentSessionResolver
// held by svc directly, avoiding a svc→logic/ops→svc import cycle).
type agentOpsCommander struct {
	resolver dispatch.AgentSessionResolver
}

func (c agentOpsCommander) Execute(ctx context.Context, agentID, command string, timeoutSeconds int) (string, error) {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 60
	}
	if c.resolver == nil {
		return "", fmt.Errorf("agent session resolver not configured")
	}
	caller, ok := c.resolver.ResolveAgentConn(agentID)
	if !ok {
		return "", fmt.Errorf("agent session not found: %s", agentID)
	}
	payload, err := proto.Marshal(&opsv1.ExecuteCommandRequest{
		Command:        command,
		TimeoutSeconds: int32(timeoutSeconds),
	})
	if err != nil {
		return "", fmt.Errorf("marshal execute request failed")
	}
	_, respData, err := caller.Call(ctx, protocol.MsgExecuteCommandRequest, payload)
	if err != nil {
		return "", err
	}
	resp := &opsv1.ExecuteCommandResponse{}
	if err := proto.Unmarshal(respData, resp); err != nil {
		return "", fmt.Errorf("unmarshal execute response failed")
	}
	if resp.Error != "" {
		return strings.TrimSpace(resp.StdOut), fmt.Errorf("%s", resp.Error)
	}
	return strings.TrimSpace(resp.StdOut), nil
}

// NodePowerResolver reads machine power configuration from nodes.meta.power (the machine inventory lives on the existing
// Node model, design §2). svc wiring and the api/ops submission path share this single parsing source.
type NodePowerResolver struct{ DB *gorm.DB }

func (r NodePowerResolver) Resolve(nodeID string) (powerops.Machine, bool) {
	if r.DB == nil {
		return powerops.Machine{}, false
	}
	var row model.Node
	if err := r.DB.Where("node_id = ?", strings.TrimSpace(nodeID)).First(&row).Error; err != nil {
		return powerops.Machine{}, false
	}
	m, ok := MachineFromMeta(row.Meta)
	if !ok {
		return powerops.Machine{}, false
	}
	m.NodeID = row.NodeID
	return m, true
}

// MachineFromMeta parses the nodes.meta.power sub-object; a missing provider means the machine is unregistered.
func MachineFromMeta(meta datatypes.JSONMap) (powerops.Machine, bool) {
	raw, ok := meta["power"].(map[string]interface{})
	if !ok {
		return powerops.Machine{}, false
	}
	str := func(key string) string {
		v, _ := raw[key].(string)
		return strings.TrimSpace(v)
	}
	num := func(key string) int {
		switch v := raw[key].(type) {
		case float64:
			return int(v)
		case int:
			return v
		default:
			return 0
		}
	}
	m := powerops.Machine{
		Provider: str("provider"),
		BmcAddr:  str("bmcAddr"),
		BmcPort:  num("bmcPort"),
		MAC:      str("mac"),
		CloudRef: str("cloudRef"),
		AgentID:  str("agentId"),
	}
	if m.Provider == "" {
		return powerops.Machine{}, false
	}
	return m, true
}

// MachineToMeta is the write side of MachineFromMeta (JSONMap key names come from the same source).
func MachineToMeta(m powerops.Machine) map[string]interface{} {
	out := map[string]interface{}{"provider": m.Provider}
	if m.BmcAddr != "" {
		out["bmcAddr"] = m.BmcAddr
	}
	if m.BmcPort > 0 {
		out["bmcPort"] = m.BmcPort
	}
	if m.MAC != "" {
		out["mac"] = m.MAC
	}
	if m.CloudRef != "" {
		out["cloudRef"] = m.CloudRef
	}
	if m.AgentID != "" {
		out["agentId"] = m.AgentID
	}
	return out
}

// powerRiskWord maps a risk word to the OpenAPI x-risk vocabulary
// (PolicyRiskFromContract mapping: safe→low, warning→medium, high→high).
func powerRiskWord(lowMediumHigh string) string {
	switch lowMediumHigh {
	case "low":
		return "safe"
	case "medium":
		return "warning"
	default:
		return "high"
	}
}

// registerPowerRiskDeclarations injects the ops.power.* x-risk declarations
// into the registry store — the sanctioned seam resolvePolicyRisk reads at
// approve time (OTP step-up). Without these, every ops.power approval would
// resolve medium and force_off would lose its OTP gate.
func registerPowerRiskDeclarations(store interface {
	UpsertOpenAPI(functionID string, operation *openapi3.Operation) error
}) {
	for _, a := range []powerops.Action{
		powerops.ActionPowerOn, powerops.ActionPowerOff, powerops.ActionForceOff,
		powerops.ActionReboot, powerops.ActionStatus,
	} {
		op := &openapi3.Operation{OperationID: a.FunctionID()}
		op.Extensions = map[string]interface{}{"x-risk": powerRiskWord(a.RiskWord())}
		if err := store.UpsertOpenAPI(a.FunctionID(), op); err != nil {
			slog.Default().Warn("powerops: register risk declaration failed", "functionId", a.FunctionID(), "error", err)
		}
	}
}

// newPoweropsOrchestrator wires the power orchestrator (same pattern as provision: no wiring when enabled=false;
// a provider build failure (e.g. missing ipmitool) is logged and that kind is skipped; the request side fails honestly on
// a missing provider and never waits until after approval to report a missing binary).
func newPoweropsOrchestrator(ctx *ServiceContext) *powerops.Orchestrator {
	cfg := ctx.Config.Powerops
	providers := map[string]powerops.Provider{}

	if p, err := powerops.NewIPMIProvider(powerops.IPMIProvider{
		Binary:      cfg.IPMI.BinaryPath,
		User:        cfg.IPMI.User,
		PasswordEnv: cfg.IPMI.PasswordEnv,
		ExtraArgs:   cfg.IPMI.ExtraArgs,
	}); err == nil {
		providers[powerops.ProviderIPMI] = p
	} else {
		slog.Default().Warn("powerops: ipmi provider unavailable", "error", err)
	}
	providers[powerops.ProviderWOL] = powerops.NewWOLProvider()
	if cfg.Cloud.PowerOnCmd != "" || cfg.Cloud.StatusCmd != "" {
		providers[powerops.ProviderCloud] = &powerops.CloudProvider{
			Templates: map[powerops.Action]string{
				powerops.ActionPowerOn:  cfg.Cloud.PowerOnCmd,
				powerops.ActionPowerOff: cfg.Cloud.PowerOffCmd,
				powerops.ActionForceOff: cfg.Cloud.ForceOffCmd,
				powerops.ActionReboot:   cfg.Cloud.RebootCmd,
				powerops.ActionStatus:   cfg.Cloud.StatusCmd,
			},
			Runner: powerops.ExecCommandRunner{},
		}
	}
	providers[powerops.ProviderAgent] = &powerops.AgentProvider{Commander: agentOpsCommander{resolver: ctx.AgentSessionResolver}}

	if ctx.RegistryStore != nil {
		registerPowerRiskDeclarations(ctx.RegistryStore)
	}

	orch := &powerops.Orchestrator{
		Store:          powerops.NewGormStore(ctx.DB),
		Approval:       newPoweropsApprovalGate(ctx.ApprovalsStore),
		Providers:      providers,
		VerifyTimeout:  time.Duration(cfg.EffectiveVerifyTimeout()) * time.Millisecond,
		VerifyInterval: time.Duration(cfg.EffectiveVerifyInterval()) * time.Millisecond,
		ActionTimeout:  time.Duration(cfg.EffectiveActionTimeout()) * time.Millisecond,
		RequestTimeout: time.Duration(cfg.EffectiveRequestTimeout()) * time.Millisecond,
	}
	return orch
}
