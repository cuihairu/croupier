// Package provision implements the cloud resource provisioning engine (OPS-001): it uses hashicorp terraform-exec
// to drive tofu/terraform with embedded provider templates (aliyun/tencent/aws/hetzner). The one-click scale-out
// loop = pick vendor/region/spec -> create -> cloud-init injects the croupier agent (bootstrap
// token + hub address) -> self-register -> network approval policy (personal direct / team ticket) -> adopted.
//
// Design boundary: this package implements no cloud adapters — all cloud resources go through Terraform provider
// templates; croupier only does policy and orchestration. The execution layer is abstracted behind the Runner
// interface: production uses terraform-exec (TfexecRunner), tests use FakeRunner on the same orchestration code
// path (real provider integration needs cloud credentials + the tofu binary; registered as a post-deploy manual acceptance item, see docs/review/).
package provision

import (
	"time"
)

// Provider is a supported cloud vendor identifier.
type Provider string

const (
	// ProviderAliyun is Alibaba Cloud (alicloud provider).
	ProviderAliyun Provider = "aliyun"
	// ProviderTencent is Tencent Cloud (tencentcloud provider).
	ProviderTencent Provider = "tencent"
	// ProviderAWS is AWS (aws provider).
	ProviderAWS Provider = "aws"
	// ProviderHetzner is Hetzner (hcloud provider).
	ProviderHetzner Provider = "hetzner"
)

// AllProviders returns the supported provider list (shared source of truth for template rendering and validation).
func AllProviders() []Provider {
	return []Provider{ProviderAliyun, ProviderTencent, ProviderAWS, ProviderHetzner}
}

// PolicyMode is the network approval policy: personal direct (direct, auto-approved) or team ticket
// (ticket, continues only after approval).
type PolicyMode string

const (
	// PolicyDirect personal direct: scale-out executes as soon as the request is created.
	PolicyDirect PolicyMode = "direct"
	// PolicyTicket team ticket: create the approval record first; scale-out runs only after approval.
	PolicyTicket PolicyMode = "ticket"
)

// State is the state of a provisioning run.
type State string

const (
	// StatePending accepted, waiting to execute (waiting for approval in ticket mode).
	StatePending State = "pending"
	// StateApplying terraform apply is running.
	StateApplying State = "applying"
	// StateWaitingRegister created, waiting for agent self-registration (bootstrap dial-in).
	StateWaitingRegister State = "waiting_register"
	// StateAdopted adopted (agent registered successfully, scoped into game/env).
	StateAdopted State = "adopted"
	// StateFailed failed (apply failure / registration timeout / approval rejected).
	StateFailed State = "failed"
	// StateDestroyed destroyed (OPS-002 drain->destroy reuses the same state).
	StateDestroyed State = "destroyed"
	// StateDestroyPending destroy request accepted, waiting for approval (workflow mode).
	StateDestroyPending State = "destroy_pending"
	// StateDestroying destroy in progress (concurrent destroy gate; prevents double destroy racing an in-flight apply).
	StateDestroying State = "destroying"
	// StateDestroyFailed destroy execution failed (terraform destroy errored); the run
	// falls back from destroying to destroy_failed on disk so destroy can be retried
	// (DestroyResume re-enters from destroy_failed, and Destroy likewise from failed so neither is stuck forever).
	StateDestroyFailed State = "destroy_failed"
)

// Spec is an instance spec (normalized across providers; provider templates map it to their own instance_type).
type Spec struct {
	// InstanceType is the spec, e.g. hetzner "cx21", aws "t3.micro", aliyun "ecs.s6-c1.m1.large".
	InstanceType string `json:"instanceType"`
	// Image is the image identifier; empty uses the provider template default (each cloud's latest LTS or the provider default).
	Image string `json:"image,omitempty"`
	// DiskSizeGB is the system disk size (GB); empty uses the template default.
	DiskSizeGB int `json:"diskSizeGB,omitempty"`
}

// Request is one scale-out request (API input + orchestration input).
type Request struct {
	// Provider cloud vendor (aliyun/tencent/aws/hetzner).
	Provider Provider `json:"provider"`
	// Region region (e.g. "eu-central", "cn-hangzhou", "ap-southeast-1").
	Region string `json:"region"`
	// Count instance count (>=1).
	Count int `json:"count"`
	// Spec instance spec.
	Spec Spec `json:"spec"`
	// GameID game for the adoption scope.
	GameID string `json:"gameId"`
	// Env environment for the adoption scope (prod/staging/...).
	Env string `json:"env"`
	// Policy network approval policy (direct/ticket); empty defaults to direct.
	Policy PolicyMode `json:"policy,omitempty"`
	// Labels extra labels (injected with agent registration, for filtering/adoption).
	Labels map[string]string `json:"labels,omitempty"`
	// CloudInitExtra custom snippet appended to cloud-init (e.g. an intranet agent package URL).
	CloudInitExtra string `json:"cloudInitExtra,omitempty"`
	// RequestedBy is the requester (from the auth context).
	RequestedBy string `json:"requestedBy,omitempty"`
	// BootstrapToken is the registration token injected into the agent (sensitive, orchestration-internal only, never persisted).
	BootstrapToken string `json:"-"`
	// HubAddr is the hub address the agent dials (host:port).
	HubAddr string `json:"-"`
}

// Run is the persisted state of one provisioning run.
type Run struct {
	// ID is the run ID (requestId).
	ID string `json:"id"`
	// Request is the input snapshot.
	Request Request `json:"request"`
	// State current state.
	State State `json:"state"`
	// Outputs is the terraform apply output (instance id/ip/agent_id etc.).
	Outputs map[string]string `json:"outputs,omitempty"`
	// AgentIDs is the list of adopted agent ids (self-registration complete).
	AgentIDs []string `json:"agentIDs,omitempty"`
	// ApprovalID is the approval record id created in ticket mode.
	ApprovalID string `json:"approvalID,omitempty"`
	// DestroyApprovalID is the approval record id for the destroy request in workflow mode.
	DestroyApprovalID string `json:"destroyApprovalID,omitempty"`
	// DestroyProtected is the data-disk guardrail (OPS-002): when true, automatic destroy is refused
	// (data disks are no longer auto-reclaimed). Set via PUT /ops/provision/:runId/protection.
	DestroyProtected bool `json:"destroyProtected"`
	// Error is the failure reason (when State=Failed).
	Error string `json:"error,omitempty"`
	// CreatedAt/UpdatedAt timestamps.
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// RegisterWait is the constraint for waiting on self-registration: timeout and predicate.
type RegisterWait struct {
	// Timeout wait-for-registration timeout; 0 uses the default (5m).
	Timeout time.Duration
	// ExpectedAgentIDs expected agent ids derived from the apply output (optional).
	ExpectedAgentIDs []string
}
