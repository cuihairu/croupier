package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/getkin/kin-openapi/openapi3"
	"gorm.io/gorm"
)

// FunctionMeta describes a function capability on an agent.
type FunctionMeta struct {
	Enabled bool
	Version string

	Tags        []string
	Summary     string
	Description string
	OperationID string
	Deprecated  bool

	InputSchema  string
	OutputSchema string

	Resource          string
	Operation         string
	Capability        string
	Execution         string
	ApprovalRequired  bool
	ApprovalPolicyKey string
	Risk              string
	Permission        string
	// DurableIdempotency (GAME-009 D3): game-side confirmation functions;
	// all empty = undeclared.
	DurableQuery  string
	DurableCancel string
	DurableUndo   string
}

// ProviderSession represents a single provider registered to an agent (via SDK->Agent local registry).
type ProviderSession struct {
	ProviderID  string
	GameID      string
	Env         string
	Addr        string
	Version     string
	SDKLanguage string // SDK language (go, java, python, cpp, csharp, custom)
	SDKVersion  string // SDK version
	SDKName     string // SDK display name (e.g. croupier-js-sdk), user-defined
	// Metadata is provider-reported user instance metadata (serverId and
	// other key/values; reserved keys are stripped on the agent side). Used
	// only for observability display/search, never for routing.
	Metadata map[string]string
	// FirstSeenUnix is when this provider was first observed in this process
	// (#27② import time). Zero value falls back to LastSeenUnix in the
	// display layer. In-memory state: disappears with session expiry/
	// disconnect and resets on restart — only the "current process window"
	// semantics are guaranteed.
	FirstSeenUnix int64
	// VersionHWM is the highest registered version observed in this process
	// (#27② latest version; moves up, never rolls back). Empty falls back to
	// Version in the display layer. In-memory boundary same as FirstSeenUnix.
	VersionHWM   string
	LastSeenUnix int64
	FunctionIDs  []string
	OpenAPIDoc   json.RawMessage
}

// ProviderSessionSnapshot is a read-only snapshot of an online provider
// session (including the owning agent/scope), consumed by observability APIs
// such as the SDK version distribution (F: sdk-stats).
type ProviderSessionSnapshot struct {
	ProviderID  string            `json:"providerId"`
	AgentID     string            `json:"agentId"`
	GameID      string            `json:"gameId"`
	Env         string            `json:"env"`
	Addr        string            `json:"addr"`
	Version     string            `json:"version"`
	SDKLanguage string            `json:"sdkLanguage"`
	SDKVersion  string            `json:"sdkVersion"`
	SDKName     string            `json:"sdkName"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	// #27②: import time (zero value falls back to LastSeenUnix in the
	// display layer) and the version high-water mark (empty falls back to
	// Version). In-memory state; boundary documented on ProviderSession.
	FirstSeenUnix int64    `json:"firstSeenUnix"`
	VersionHWM    string   `json:"versionHwm,omitempty"`
	LastSeenUnix  int64    `json:"lastSeenUnix"`
	FunctionIDs   []string `json:"functionIds"`
}

// ProviderSessionSnapshots returns snapshots (deep copies) of all online
// provider sessions.
func (s *Store) ProviderSessionSnapshots() []ProviderSessionSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ProviderSessionSnapshot, 0)
	for _, sess := range s.agents {
		if sess == nil {
			continue
		}
		for _, p := range sess.Providers {
			snapshot := ProviderSessionSnapshot{
				ProviderID:    p.ProviderID,
				AgentID:       sess.AgentID,
				GameID:        sess.GameID,
				Env:           sess.Env,
				Addr:          p.Addr,
				Version:       p.Version,
				SDKLanguage:   p.SDKLanguage,
				SDKVersion:    p.SDKVersion,
				SDKName:       p.SDKName,
				FirstSeenUnix: p.FirstSeenUnix,
				VersionHWM:    p.VersionHWM,
				LastSeenUnix:  p.LastSeenUnix,
			}
			if len(p.Metadata) > 0 {
				snapshot.Metadata = make(map[string]string, len(p.Metadata))
				for key, value := range p.Metadata {
					snapshot.Metadata[key] = value
				}
			}
			if len(p.FunctionIDs) > 0 {
				snapshot.FunctionIDs = append([]string(nil), p.FunctionIDs...)
			}
			out = append(out, snapshot)
		}
	}
	return out
}

// AgentSession represents a registered agent instance in the registry.
// RPCAddr is retained only as a compatibility mirror while the runtime moves
// to session-first routing.
type AgentSession struct {
	AgentID   string
	GameID    string
	Env       string
	Addr      string
	Version   string
	Region    string
	Zone      string
	Labels    map[string]string
	Functions map[string]FunctionMeta
	Providers []ProviderSession
	ExpireAt  time.Time
	LastSeen  time.Time // last activity time
	// When Draining is true the dispatcher stops routing new requests to this
	// agent (agentCanInvoke blocks); set by opsNodeDrain/opsNodeUndrain via
	// SetAgentDraining. UpsertAgent keeps it as-is across session refreshes
	// (not cleared by registration/heartbeat).
	Draining bool
}

// Store keeps lightweight agent registry state in-memory.
//
// Contract-state boundary: this Store is the runtime snapshot (live agent
// sessions, OpenAPI operations, registration warnings). Version conversion
// and persisted contract lifecycle live in internal/service/contract_service.go.
type Store struct {
	mu sync.RWMutex
	// registrationMu serializes local registration projection changes. It keeps
	// snapshot classification and cross-database compensation based on one
	// coherent in-memory agent view.
	registrationMu sync.Mutex
	agents         map[string]*AgentSession // agent_id -> session
	// OpenAPI operations storage (replaces legacy manifest)
	openapiOperations    map[string]*openapi3.Operation  // function_id -> OpenAPI operation
	openapiProviders     map[string]*OpenAPIProviderCaps // provider_id -> OpenAPI caps
	registrationWarnings map[string]*FunctionRegistrationWarning
	// sdkHwmMu guards sdkHwm (in-memory SDK version high watermarks for
	// DB-less registries; DB-backed stores read/write the table directly).
	sdkHwmMu sync.Mutex
	sdkHwm   map[string]string
	// fnFloorMu guards fnFloor (in-memory function-level minimum version
	// floor; the degraded storage for the DB-less registry; DB-backed stores
	// read/write the function_version_floors table directly).
	fnFloorMu sync.Mutex
	fnFloor   map[string]string
	// metaOptionsMu guards metaOptions (in-process cache of the deduplicated
	// key/value aggregation of instance metadata; #11/#2: refreshed on every
	// registration, short TTL as a fallback; see store_metadata.go).
	metaOptionsMu sync.Mutex
	metaOptions   map[string]cachedMetaOptions
	// Optional database for dual-write persistence
	db *gorm.DB
	// scopeContext resolves the DB/scope context used by game-scoped
	// contract rebuilds triggered outside an HTTP request.
	scopeContext func(gameID, env string) context.Context
	// Contract service for FunctionContract persistence (optional)
	contractService contractMaterializer
}

// contractMaterializer is the registration-side projection boundary. It keeps
// registry snapshots independent from persistence and page-generation details.
type contractMaterializer interface {
	RebuildContractFromFunctionMeta(ctx context.Context, gameID, env, source string, meta spec.FunctionContractInput) error
	RemoveFunctionContract(ctx context.Context, gameID, env, functionID string) (resourceKey string, err error)
	// MarkContractRemovalPending routes functions that vanish from the
	// registration stream into a removal grace period (not deleted right
	// away): re-registration within the window clears the pending removal,
	// expiry is truly deleted by FinalizeExpiredContractRemovals.
	MarkContractRemovalPending(ctx context.Context, gameID, env, functionID string) error
	FinalizeExpiredContractRemovals(ctx context.Context, grace time.Duration) (int, error)
	RebuildResourceCapability(ctx context.Context, gameID, env, resourceKey string) error
	RebuildProposalsForResource(ctx context.Context, gameID, env, resourceKey string) error
	RebuildProposalForFunction(ctx context.Context, gameID, env, functionID string) error
	// RegenerateContractTemplates rebuilds the scope's built-in component
	// templates after the registration write commits (T2 closure). The
	// template table is written through the global connection; calling this
	// inside an in-flight registration transaction self-deadlocks on file-
	// backed sqlite via mutual waiting on the transaction write lock — it
	// must only be called after the transaction/write succeeds.
	RegenerateContractTemplates(ctx context.Context, gameID, env string) error
}

type FunctionRegistrationWarning struct {
	Key        string
	GameID     string
	Env        string
	AgentID    string
	FunctionID string
	Version    string
	Code       string
	Message    string
	Count      int
	FirstSeen  time.Time
	LastSeen   time.Time
	Read       bool // F: read state (delete/mark-read UI)
}

// Warning codes for failed rebuilds of derived data after a registration
// commit (same channel and lifecycle as function registration warnings —
// in-memory storage, lost on restart; a successful rebuild does not clear
// them automatically, manual deletion is the fallback).
const (
	// WarningCodeProposalRebuildFailed: page proposal rebuild failed after
	// the registration write committed. Proposals are derived data that can
	// be fully recomputed from committed contracts; failure does not roll
	// back the registration (POST /pages/proposals/rebuild is the manual
	// fallback).
	WarningCodeProposalRebuildFailed = "proposal_rebuild_failed"
	// WarningCodeTemplateRegenFailed: built-in component template rebuild
	// failed after the registration write committed. Manual POST
	// /component-templates/regenerate is the fallback.
	WarningCodeTemplateRegenFailed = "template_regen_failed"
	// WarningCodeSDKVersionBehind: the provider-reported SDK version is
	// below the (game_id, env, sdk_language) high-water mark but within the
	// tolerance window (same major and minor difference <2): registration is
	// allowed with an upgrade hint. Not cleared automatically after the
	// version catches up (multi-language providers share the agent+code
	// dimension, so per-language cleanup is impossible); manual deletion is
	// the fallback.
	WarningCodeSDKVersionBehind = "sdk_version_behind"
	// WarningCodeSDKVersionFloorRejected: the provider-reported SDK version
	// lags the high-water mark beyond the tolerance window (2 or more minor
	// versions, or 1 or more major versions behind): that provider's
	// functions are rejected from registration (not added to the session,
	// not materialized as contracts), but the connection stays.
	WarningCodeSDKVersionFloorRejected = "sdk_version_floor_rejected"
	// WarningCodeSDKVersionBelowMinimum: the provider-reported SDK version
	// is below the configured minimum (registry.sdkVersionMinimums):
	// functions exclusively declared by that provider are not registered
	// (only a warning is produced), the connection stays. The configured
	// floor is an absolute lower bound that takes precedence over the
	// sliding high-water check.
	WarningCodeSDKVersionBelowMinimum = "sdk_version_below_minimum"
	// WarningCodeFunctionVersionBelowMinimum: a function descriptor reports
	// a version below the function-level configured minimum
	// (function_version_floors table, set per function in the UI): the old
	// function declaration is not materialized by this registration (only a
	// warning) — prevents contract regression.
	WarningCodeFunctionVersionBelowMinimum = "function_version_below_minimum"
)

type RegistrationWarningFilter struct {
	GameID     string
	Env        string
	AgentID    string
	FunctionID string
	Code       string
	Status     string
	Limit      int
}

// functionSnapshotDiff is the deterministic difference between two complete
// registration snapshots. It is intentionally internal to the registry
// projection path; callers consume the resulting materialized state.
type functionSnapshotDiff struct {
	Added     []string
	Changed   []string
	Removed   []string
	Resources []string
}

// OpenAPIProviderCaps represents provider capabilities in OpenAPI format.
type OpenAPIProviderCaps struct {
	ID        string
	Version   string
	Lang      string
	SDK       string
	UpdatedAt time.Time
	// OpenAPI 3.0.3 document as JSON
	OpenAPIDoc []byte
}

func NewStore() *Store {
	return &Store{
		agents:               map[string]*AgentSession{},
		openapiOperations:    make(map[string]*openapi3.Operation),
		openapiProviders:     make(map[string]*OpenAPIProviderCaps),
		registrationWarnings: make(map[string]*FunctionRegistrationWarning),
		sdkHwm:               map[string]string{},
		fnFloor:              map[string]string{},
		metaOptions:          make(map[string]cachedMetaOptions),
		db:                   nil,
		scopeContext:         defaultScopeContext,
	}
}

// NewStoreWithDB creates a new Store with database dual-write enabled.
func NewStoreWithDB(db *gorm.DB) *Store {
	return &Store{
		agents:               map[string]*AgentSession{},
		openapiOperations:    make(map[string]*openapi3.Operation),
		openapiProviders:     make(map[string]*OpenAPIProviderCaps),
		registrationWarnings: make(map[string]*FunctionRegistrationWarning),
		sdkHwm:               map[string]string{},
		fnFloor:              map[string]string{},
		metaOptions:          make(map[string]cachedMetaOptions),
		db:                   db,
		scopeContext:         defaultScopeContext,
	}
}

// SetContractService sets the contract service for FunctionContract persistence.
func (s *Store) SetContractService(svc contractMaterializer) {
	s.contractService = svc
}

// SessionPersistenceEnabled reports whether the registry itself persists
// AgentSession records. ControlService uses this to avoid writing the same
// session twice when it also receives an AgentSessionLoader.
func (s *Store) SessionPersistenceEnabled() bool {
	return s != nil && s.db != nil
}

// SetScopeContextResolver configures how background registration rebuilds
// acquire the correct game-scoped database context.
func (s *Store) SetScopeContextResolver(resolve func(gameID, env string) context.Context) {
	if resolve == nil {
		s.scopeContext = defaultScopeContext
		return
	}
	s.scopeContext = resolve
}

// Mu exposes the lock for read/update operations when callers need batch views.
func (s *Store) Mu() *sync.RWMutex { return &s.mu }

// AgentsUnsafe returns the internal agents map without copying. Callers MUST hold Mu().RLock/Lock.
func (s *Store) AgentsUnsafe() map[string]*AgentSession { return s.agents }

// UpsertAgent inserts or updates an agent session by AgentID.
// Contract and capability materialization is part of registration and must
// succeed before the session becomes visible in the runtime registry. Page
// proposals and component templates are derived data rebuilt after the
// registration write commits; their failure is downgraded to a registration
// warning (proposal_rebuild_failed / template_regen_failed) and never rolls
// back the registration itself.
func (s *Store) UpsertAgent(a *AgentSession) error {
	if a == nil || a.AgentID == "" {
		return nil
	}
	if err := validateAgentFunctionContracts(a.Functions); err != nil {
		return err
	}
	s.registrationMu.Lock()
	defer s.registrationMu.Unlock()

	previousSession := s.previousAgentSession(a.AgentID)
	previous := functionSnapshot(previousSession)
	diff := classifyFunctionSnapshot(previous, a.Functions)
	scopeCtx := s.rebuildContext(a.GameID, a.Env)

	materialize := s.materializeAgent

	// A single-database deployment can use one database transaction. A
	// database-per-game deployment uses a durable operation record plus
	// compensation: the game projection commits first, then the meta session
	// and operation status commit together. Any meta failure restores the
	// previous game projection immediately or leaves an explicit recovery row.
	if s.db != nil && dbctx.Get(scopeCtx) == nil {
		var plan *registrationRebuildPlan
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			txCtx := dbctx.WithDB(scopeCtx, tx)
			p, err := materialize(txCtx, a, diff)
			if err != nil {
				return err
			}
			plan = p
			if err := s.writeToDB(txCtx, a); err != nil {
				return fmt.Errorf("write agent session to database: %w", err)
			}
			return nil
		}); err != nil {
			return err
		}
		s.rebuildProposalsAfterRegistration(scopeCtx, a, plan)
		s.regenTemplatesAfterRegistration(scopeCtx, a, diff)
	} else if s.db != nil && dbctx.Get(scopeCtx) != nil && s.contractService != nil && a.Functions != nil {
		operation, err := s.prepareRegistrationOperation(a, previousSession)
		if err != nil {
			return err
		}
		plan, err := s.materializeScopedTransaction(scopeCtx, a, materialize, diff)
		if err != nil {
			s.markRegistrationOperation(operation.OperationID, "aborted", err)
			return err
		}
		metaErr := s.db.Transaction(func(tx *gorm.DB) error {
			txCtx := dbctx.WithDB(context.Background(), tx)
			if err := s.writeToDB(txCtx, a); err != nil {
				return fmt.Errorf("write agent session to database: %w", err)
			}
			return s.markRegistrationOperationWithDB(tx, operation.OperationID, "committed", "")
		})
		if metaErr != nil {
			previousForRestore := previousSession
			if previousForRestore == nil {
				previousForRestore = &AgentSession{
					AgentID:   a.AgentID,
					GameID:    a.GameID,
					Env:       a.Env,
					Functions: map[string]FunctionMeta{},
				}
			}
			reverseDiff := classifyFunctionSnapshot(a.Functions, previousForRestore.Functions)
			// Compensation only needs to restore the authoritative state
			// (contracts + capabilities): proposals are outside the
			// registration transaction and post-commit rebuilds have not run
			// yet when the meta commit fails, so no compensation is needed.
			if _, compensationErr := s.materializeScopedTransaction(scopeCtx, previousForRestore, materialize, reverseDiff); compensationErr != nil {
				s.markRegistrationOperation(operation.OperationID, "compensation_required", compensationErr)
				return fmt.Errorf("write agent session to database: %w; registration compensation failed: %w", metaErr, compensationErr)
			}
			s.markRegistrationOperation(operation.OperationID, "compensated", metaErr)
			return metaErr
		}
		s.rebuildProposalsAfterRegistration(scopeCtx, a, plan)
		s.regenTemplatesAfterRegistration(scopeCtx, a, diff)
	} else {
		plan, err := materialize(scopeCtx, a, diff)
		if err != nil {
			return err
		}
		if s.db != nil {
			if err := s.writeToDB(context.Background(), a); err != nil {
				return fmt.Errorf("write agent session to database: %w", err)
			}
		}
		s.rebuildProposalsAfterRegistration(scopeCtx, a, plan)
		s.regenTemplatesAfterRegistration(scopeCtx, a, diff)
	}

	// Always write to memory (primary store)
	// #11: after a successful registration, project provider metadata into
	// the DB (best-effort; failure does not roll back the registration).
	// previousSession is the in-memory session from before this registration,
	// used to clear service rows that vanished this round. No-op without a
	// DB (the online-session aggregation degraded path still works).
	s.refreshProviderMetadata(previousSession, a)

	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.agents[a.AgentID]
	if cur == nil {
		carryProviderSessionHistory(nil, a.Providers)
		s.agents[a.AgentID] = a
		return nil
	}
	// Merge minimal fields. RPCAddr remains a compatibility mirror and should
	// not be treated as the primary runtime route.
	cur.GameID, cur.Env, cur.Addr, cur.Version = a.GameID, a.Env, a.Addr, a.Version
	cur.Region, cur.Zone = a.Region, a.Zone
	// merge labels: new labels replace old ones
	if a.Labels != nil {
		if cur.Labels == nil {
			cur.Labels = make(map[string]string)
		}
		for k, v := range a.Labels {
			cur.Labels[k] = v
		}
	}
	if a.Functions != nil {
		cur.Functions = a.Functions
	}
	if a.Providers != nil {
		carryProviderSessionHistory(cur.Providers, a.Providers)
		cur.Providers = a.Providers
	}
	cur.ExpireAt = a.ExpireAt
	cur.LastSeen = a.LastSeen
	// Session refreshes (registration/heartbeat) must not silently clear
	// draining: draining is an explicit ops-side state, only cleared via
	// SetAgentDraining. Registrants do not carry that intent, so OR-merge
	// and preserve.
	cur.Draining = cur.Draining || a.Draining
	return nil
}
