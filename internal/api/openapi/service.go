package openapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"sort"
	"strings"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	funcopenapi "github.com/cuihairu/croupier/internal/function/openapi"
	logicfunction "github.com/cuihairu/croupier/internal/logic/function"
	"github.com/cuihairu/croupier/internal/model"
	dashboardservice "github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"gorm.io/gorm"
)

const maxOpenAPISourceBytes = 2 << 20

type Service struct {
	svcCtx *svc.ServiceContext
}

func NewService(svcCtx *svc.ServiceContext) *Service {
	return &Service{svcCtx: svcCtx}
}

// GetSpec returns the OpenAPI spec for a function
func (s *Service) GetSpec(ctx context.Context, req *GetSpecRequest) (*GetSpecResponse, error) {
	spec, err := s.svcCtx.RegistryStore.GetOpenAPI(req.ID)
	if err != nil {
		if hasRegisteredFunction(ctx, s.svcCtx, req.ID) {
			spec = logicfunction.BuildFallbackOpenAPIOperation(req.ID)
		} else {
			return nil, err
		}
	}
	return &GetSpecResponse{Spec: mustMarshalRaw(spec)}, nil
}

func (s *Service) CreateSource(ctx context.Context, req *OpenAPISourceCreateRequest) (*OpenAPISourceGetResponse, error) {
	if err := s.requireSourceWrite(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	ctx, finishSpan := s.startSourceSpan(ctx, "openapi.source.create", gameID, env,
		attribute.String("openapi_source.name", strings.TrimSpace(req.Name)),
	)
	var spanErr error
	defer func() { finishSpan(spanErr) }()
	name := strings.TrimSpace(req.Name)
	parsed, format, err := s.parseValidSource(req.Spec)
	if err != nil {
		spanErr = err
		return nil, err
	}
	if name == "" {
		name = firstNonEmpty(parsed.InfoTitle, "OpenAPI Source")
	}
	modelSource := &model.OpenAPISource{
		GameID:         gameID,
		Env:            env,
		SourceID:       uuid.NewString(),
		Name:           name,
		Revision:       1,
		Format:         format,
		OpenAPIVersion: parsed.OpenAPIVersion,
		InfoTitle:      parsed.InfoTitle,
		InfoVersion:    parsed.InfoVersion,
		ContentHash:    sha256Hex(parsed.Spec),
	}
	modelSource.SetSpec(parsed.Spec)
	// Design-debt cleanup: both parsed.Operations ([]OpenAPISourceOperation)
	// and parsed.Diagnostics ([]spec.Diagnostic) are JSON-serializable structs
	// of pure string/bool fields, so the json.Marshal inside
	// SetOperations/SetDiagnostics always succeeds; the original err branch was
	// unreachable and has been removed (same for UpdateSource).
	_ = modelSource.SetOperations(parsed.Operations)
	_ = modelSource.SetDiagnostics(parsed.Diagnostics)
	// T4/D4: source persistence and unbound contract generation share one
	// transaction — the contract-side entry point of "upload becomes a page";
	// operations without runtime functions directly become material (no longer
	// requiring prior registration/binding).
	// T5: start the summary baseline snapshot before the transaction; after
	// commit, finish the template/proposal chaining and produce the summary.
	tracker, err := s.startUploadPipelineTracker(ctx, gameID, env, parsed)
	if err != nil {
		spanErr = err
		return nil, err
	}
	var created []dashboardservice.FunctionMetaInput
	if err := s.scopedTransaction(ctx, func(txCtx context.Context) error {
		if err := s.svcCtx.OpenAPISourceModel.Create(txCtx, modelSource); err != nil {
			return err
		}
		var err error
		created, err = s.createUnboundContractsForSource(txCtx, gameID, env, modelSource, parsed.Operations, nil)
		return err
	}); err != nil {
		spanErr = err
		return nil, err
	}
	summary, err := s.finishUploadPipeline(ctx, gameID, env, modelSource.SourceID, tracker, created)
	if err != nil {
		spanErr = err
		return nil, err
	}
	finishSpan(nil,
		attribute.String("openapi_source.id", modelSource.SourceID),
		attribute.Int("openapi_source.revision", modelSource.Revision),
		attribute.String("openapi_source.format", modelSource.Format),
		attribute.Int("openapi_source.operation_count", len(parsed.Operations)),
		attribute.Int("openapi_source.diagnostic_count", len(parsed.Diagnostics)),
		attribute.Int("openapi_source.contracts_created", summary.ContractsCreated),
		attribute.Int("openapi_source.templates_updated", summary.TemplatesUpdated),
		attribute.Int("openapi_source.proposals_created", summary.ProposalsCreated),
	)
	finishSpan = func(error, ...attribute.KeyValue) {}
	s.auditSourceEvent(ctx, audit.EventOpenAPISourceCreate, gameID, env, modelSource.SourceID, modelSource.Name, map[string]interface{}{
		"revision":          modelSource.Revision,
		"format":            modelSource.Format,
		"openapi_version":   modelSource.OpenAPIVersion,
		"operation_count":   len(parsed.Operations),
		"diagnostic_count":  len(parsed.Diagnostics),
		"content_hash":      modelSource.ContentHash,
		"contracts_created": summary.ContractsCreated,
		"templates_updated": summary.TemplatesUpdated,
		"proposals_created": summary.ProposalsCreated,
	})
	return &OpenAPISourceGetResponse{Source: sourceDetailFromModel(modelSource, nil), Summary: summary}, nil
}

func (s *Service) UpdateSource(ctx context.Context, req *OpenAPISourceUpdateRequest) (*OpenAPISourceGetResponse, error) {
	if err := s.requireSourceWrite(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	source, err := s.svcCtx.OpenAPISourceModel.FindByScopeAndSourceID(ctx, gameID, env, strings.TrimSpace(req.SourceID))
	if err != nil {
		return nil, errorx.NewNotFound("OpenAPI source not found")
	}
	ctx, finishSpan := s.startSourceSpan(ctx, "openapi.source.update", gameID, env,
		attribute.String("openapi_source.id", source.SourceID),
		attribute.Int("openapi_source.previous_revision", source.Revision),
	)
	var spanErr error
	defer func() { finishSpan(spanErr) }()
	parsed, format, err := s.parseValidSource(req.Spec)
	if err != nil {
		spanErr = err
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = firstNonEmpty(parsed.InfoTitle, source.Name, "OpenAPI Source")
	}
	previousRevision := source.Revision
	source.Name = name
	source.Revision++
	source.Format = format
	source.OpenAPIVersion = parsed.OpenAPIVersion
	source.InfoTitle = parsed.InfoTitle
	source.InfoVersion = parsed.InfoVersion
	source.ContentHash = sha256Hex(parsed.Spec)
	source.SetSpec(parsed.Spec)
	// Design-debt cleanup: see the matching note in CreateSource; Marshal
	// always succeeds.
	_ = source.SetOperations(parsed.Operations)
	_ = source.SetDiagnostics(parsed.Diagnostics)
	bindings, err := s.svcCtx.OpenAPISourceBindingModel.ListBySource(ctx, gameID, env, source.SourceID)
	if err != nil {
		spanErr = err
		return nil, err
	}
	// T4/D4: source update and unbound contract generation share one
	// transaction (the rebuild path for existing provider bindings keeps its
	// original ordering and runs after the transaction commits). T5: start the
	// summary baseline snapshot before the transaction; after commit, finish
	// the template/proposal chaining and produce the summary (the snapshot
	// covers all output of both the unbound and bound paths).
	tracker, err := s.startUploadPipelineTracker(ctx, gameID, env, parsed)
	if err != nil {
		spanErr = err
		return nil, err
	}
	var created []dashboardservice.FunctionMetaInput
	if err := s.scopedTransaction(ctx, func(txCtx context.Context) error {
		if err := s.svcCtx.OpenAPISourceModel.Update(txCtx, source); err != nil {
			return err
		}
		var err error
		created, err = s.createUnboundContractsForSource(txCtx, gameID, env, source, parsed.Operations, bindings)
		return err
	}); err != nil {
		spanErr = err
		return nil, err
	}
	if err := s.rebuildContractsForSourceBindings(ctx, gameID, env, source, parsed.Operations, bindings); err != nil {
		spanErr = err
		return nil, err
	}
	summary, err := s.finishUploadPipeline(ctx, gameID, env, source.SourceID, tracker, created)
	if err != nil {
		spanErr = err
		return nil, err
	}
	finishSpan(nil,
		attribute.Int("openapi_source.revision", source.Revision),
		attribute.String("openapi_source.format", source.Format),
		attribute.Int("openapi_source.operation_count", len(parsed.Operations)),
		attribute.Int("openapi_source.diagnostic_count", len(parsed.Diagnostics)),
		attribute.Int("openapi_source.contracts_created", summary.ContractsCreated),
		attribute.Int("openapi_source.templates_updated", summary.TemplatesUpdated),
		attribute.Int("openapi_source.proposals_created", summary.ProposalsCreated),
	)
	finishSpan = func(error, ...attribute.KeyValue) {}
	s.auditSourceEvent(ctx, audit.EventOpenAPISourceUpdate, gameID, env, source.SourceID, source.Name, map[string]interface{}{
		"previous_revision": previousRevision,
		"revision":          source.Revision,
		"format":            source.Format,
		"openapi_version":   source.OpenAPIVersion,
		"operation_count":   len(parsed.Operations),
		"diagnostic_count":  len(parsed.Diagnostics),
		"content_hash":      source.ContentHash,
		"contracts_created": summary.ContractsCreated,
		"templates_updated": summary.TemplatesUpdated,
		"proposals_created": summary.ProposalsCreated,
	})
	return &OpenAPISourceGetResponse{Source: sourceDetailFromModel(source, bindings), Summary: summary}, nil
}

func (s *Service) CreateSourceFromMultipart(ctx context.Context, name string, file multipart.File) (*OpenAPISourceGetResponse, error) {
	if file == nil {
		return nil, errorx.NewBadRequest("file is required")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxOpenAPISourceBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxOpenAPISourceBytes {
		return nil, errorx.NewBadRequest("OpenAPI source exceeds 2 MiB limit")
	}
	return s.CreateSource(ctx, &OpenAPISourceCreateRequest{
		Name: name,
		Spec: json.RawMessage(data),
	})
}

func (s *Service) ListSources(ctx context.Context, req *OpenAPISourceListRequest) (*OpenAPISourceListResponse, error) {
	if err := s.requireSourceRead(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.svcCtx.OpenAPISourceModel.ListByScope(ctx, gameID, env)
	if err != nil {
		return nil, err
	}
	resp := make([]OpenAPISourceSummary, 0, len(items))
	for i := range items {
		resp = append(resp, sourceSummaryFromModel(&items[i]))
	}
	return &OpenAPISourceListResponse{Items: resp}, nil
}

// RuntimeSources lists the runtime imports under the current scope: one entry
// per agent-side openapi provider session, tagged with the originating agent,
// function list, and last heartbeat. The "runtime imports" section of the
// frontend OpenAPI Sources page and the runtime function candidates in the
// binding dialog both treat this as authoritative (the agentID marks the
// origin, avoiding confusion with console-uploaded Sources).
func (s *Service) RuntimeSources(ctx context.Context, _ *RuntimeSourcesListRequest) (*RuntimeSourcesListResponse, error) {
	if err := s.requireSourceRead(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]RuntimeProviderItem, 0, 4)
	if s.svcCtx != nil && s.svcCtx.RegistryStore != nil {
		for _, snapshot := range s.svcCtx.RegistryStore.ProviderSessionSnapshots() {
			if strings.TrimSpace(snapshot.GameID) != gameID || strings.TrimSpace(snapshot.Env) != env {
				continue
			}
			name := strings.TrimPrefix(snapshot.ProviderID, "provider:")
			if name == snapshot.ProviderID {
				// Only show openapi provider sessions; plain agents are not
				// listed here
				continue
			}
			functions := append([]string(nil), snapshot.FunctionIDs...)
			sort.Strings(functions)
			// #27(2): normalize import time/latest version server-side so the
			// frontend no longer needs to check zero values/empty strings
			// (history fields of the in-memory snapshot naturally disappear
			// after session expiry/restart).
			firstSeen := snapshot.FirstSeenUnix
			if firstSeen <= 0 {
				firstSeen = snapshot.LastSeenUnix
			}
			latest := snapshot.VersionHWM
			if latest == "" {
				latest = snapshot.Version
			}
			items = append(items, RuntimeProviderItem{
				ProviderID:    snapshot.ProviderID,
				Name:          name,
				AgentID:       snapshot.AgentID,
				GameID:        snapshot.GameID,
				Env:           snapshot.Env,
				Version:       snapshot.Version,
				Metadata:      snapshot.Metadata,
				ServiceAddr:   snapshot.Addr,
				FirstSeenUnix: firstSeen,
				LatestVersion: latest,
				FunctionCount: len(functions),
				Functions:     functions,
				LastSeenUnix:  snapshot.LastSeenUnix,
			})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].ProviderID < items[j].ProviderID })
	return &RuntimeSourcesListResponse{Items: items, Total: len(items)}, nil
}

func (s *Service) GetSource(ctx context.Context, req *OpenAPISourceGetRequest) (*OpenAPISourceGetResponse, error) {
	if err := s.requireSourceRead(ctx); err != nil {
		return nil, err
	}
	source, bindings, err := s.loadSourceWithBindings(ctx, req.SourceID)
	if err != nil {
		return nil, err
	}
	return &OpenAPISourceGetResponse{Source: sourceDetailFromModel(source, bindings)}, nil
}

func (s *Service) SourceDiagnostics(ctx context.Context, req *OpenAPISourceGetRequest) (*OpenAPISourceDiagnosticsResponse, error) {
	if err := s.requireSourceRead(ctx); err != nil {
		return nil, err
	}
	source, _, err := s.loadSourceWithBindings(ctx, req.SourceID)
	if err != nil {
		return nil, err
	}
	var diags []spec.Diagnostic
	if err := source.GetDiagnostics(&diags); err != nil {
		return nil, err
	}
	var operations []OpenAPISourceOperation
	if err := source.GetOperations(&operations); err != nil {
		return nil, err
	}
	diags = hydrateLegacyRequests(source, operations, diags)
	return &OpenAPISourceDiagnosticsResponse{
		SourceID:    source.SourceID,
		Diagnostics: diags,
	}, nil
}

func (s *Service) CreateBinding(ctx context.Context, req *OpenAPISourceBindingCreateRequest) (*OpenAPISourceBindingResponse, error) {
	if err := s.requireSourceWrite(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	ctx, finishSpan := s.startSourceSpan(ctx, "openapi.source.binding.create", gameID, env,
		attribute.String("openapi_source.id", strings.TrimSpace(req.SourceID)),
		attribute.String("openapi_source.operation_id", strings.TrimSpace(req.OperationID)),
		attribute.String("openapi_source.binding_id", strings.TrimSpace(req.BindingID)),
		attribute.String("function.id", strings.TrimSpace(req.FunctionID)),
		attribute.String("provider.id", strings.TrimSpace(req.ProviderID)),
	)
	var spanErr error
	defer func() { finishSpan(spanErr) }()
	source, err := s.svcCtx.OpenAPISourceModel.FindByScopeAndSourceID(ctx, gameID, env, strings.TrimSpace(req.SourceID))
	if err != nil {
		spanErr = err
		return nil, errorx.NewNotFound("OpenAPI source not found")
	}
	var operations []OpenAPISourceOperation
	if err := source.GetOperations(&operations); err != nil {
		spanErr = err
		return nil, err
	}
	operation, ok := findSourceOperation(operations, req.OperationID)
	if !ok {
		err := errorx.NewBadRequest("operationId is not part of this OpenAPI source")
		spanErr = err
		return nil, err
	}
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		err := errorx.NewBadRequest("kind is required")
		spanErr = err
		return nil, err
	}
	if kind != "provider" {
		err := errorx.NewBadRequest("only provider execution binding is enabled; httpConnector requires allowlist and SecretRef policy")
		spanErr = err
		return nil, err
	}
	functionID := strings.TrimSpace(req.FunctionID)
	if functionID == "" {
		err := errorx.NewBadRequest("functionId is required for provider binding")
		spanErr = err
		return nil, err
	}
	runtimeMeta, ok := registeredFunctionMetaInScope(ctx, s.svcCtx, gameID, env, functionID)
	if !ok {
		err := errorx.NewBadRequest("functionId is not registered in current game/env runtime")
		spanErr = err
		return nil, err
	}
	bindingID := strings.TrimSpace(req.BindingID)
	if bindingID == "" {
		bindingID = sanitizeBindingID(req.OperationID)
	}
	binding := &model.OpenAPISourceBinding{
		GameID:      gameID,
		Env:         env,
		SourceID:    source.SourceID,
		BindingID:   bindingID,
		OperationID: strings.TrimSpace(req.OperationID),
		Kind:        kind,
		FunctionID:  functionID,
		ProviderID:  strings.TrimSpace(req.ProviderID),
	}
	if err := s.scopedTransaction(ctx, func(txCtx context.Context) error {
		if err := s.svcCtx.OpenAPISourceBindingModel.Upsert(txCtx, binding); err != nil {
			return err
		}
		// A differently-named binding supersedes the unbound material under the
		// operationId: clean it up at binding time (symmetric with the upload
		// replay's removeSupersededUnboundContract), otherwise the resource
		// semantic slot ends up with two same-origin candidates → unresolved
		// conflict → the proposal is downgraded to needs_review. A same-named
		// binding takes the T6 in-place flip and keeps the original row.
		supersededID := unboundFunctionID(funcopenapi.DeriveFunctionID(
			openAPIOperationFromSource(source, req.OperationID), operation.Path))
		if supersededID != "" && supersededID != functionID {
			if err := s.removeSupersededUnboundContract(
				txCtx, dashboardservice.NewContractService(s.svcCtx.DB), gameID, env, supersededID); err != nil {
				return err
			}
		}
		return s.rebuildContractForSourceBinding(txCtx, gameID, env, source, operation, binding, runtimeMeta)
	}); err != nil {
		spanErr = err
		return nil, err
	}
	// T2 closing: the binding's contract rebuild completes inside the
	// transaction, and the template chaining runs once after commit (writing
	// the template table via the global connection inside the transaction
	// self-deadlocks on the transaction's write lock under file-backed sqlite,
	// see the service.RegenerateContractTemplates note). Failures only warn.
	if err := dashboardservice.RegenerateContractTemplates(ctx, gameID, env); err != nil {
		slog.WarnContext(ctx, "auto regenerate component templates after binding create failed",
			"game_id", gameID, "env", env, "function_id", functionID, "error", err)
	}
	finishSpan(nil,
		attribute.String("openapi_source.id", source.SourceID),
		attribute.Int("openapi_source.revision", source.Revision),
		attribute.String("openapi_source.binding_id", binding.BindingID),
	)
	finishSpan = func(error, ...attribute.KeyValue) {}
	s.auditSourceEvent(ctx, audit.EventOpenAPISourceBindingCreate, gameID, env, source.SourceID, source.Name, map[string]interface{}{
		"binding_id":   binding.BindingID,
		"operation_id": binding.OperationID,
		"kind":         binding.Kind,
		"function_id":  binding.FunctionID,
		"provider_id":  binding.ProviderID,
		"revision":     source.Revision,
	})
	return &OpenAPISourceBindingResponse{
		Binding:  bindingDTOFromModel(*binding),
		Proposal: s.generatedProposalForBinding(ctx, gameID, env, functionID),
	}, nil
}

func (s *Service) DeleteBinding(ctx context.Context, req *OpenAPISourceBindingDeleteRequest) (*OpenAPISourceBindingResponse, error) {
	if err := s.requireSourceWrite(ctx); err != nil {
		return nil, err
	}
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, err
	}
	ctx, finishSpan := s.startSourceSpan(ctx, "openapi.source.binding.delete", gameID, env,
		attribute.String("openapi_source.id", strings.TrimSpace(req.SourceID)),
		attribute.String("openapi_source.binding_id", strings.TrimSpace(req.BindingID)),
	)
	var spanErr error
	defer func() { finishSpan(spanErr) }()
	source, err := s.svcCtx.OpenAPISourceModel.FindByScopeAndSourceID(ctx, gameID, env, strings.TrimSpace(req.SourceID))
	if err != nil {
		spanErr = err
		return nil, errorx.NewNotFound("OpenAPI source not found")
	}
	var binding *model.OpenAPISourceBinding
	if err := s.scopedTransaction(ctx, func(txCtx context.Context) error {
		var err error
		binding, err = s.svcCtx.OpenAPISourceBindingModel.FindByScopeSourceAndBindingID(txCtx, gameID, env, source.SourceID, strings.TrimSpace(req.BindingID))
		if err != nil {
			return err
		}
		if err := s.svcCtx.OpenAPISourceBindingModel.Delete(txCtx, gameID, env, source.SourceID, binding.BindingID); err != nil {
			return err
		}
		return s.reconcileContractAfterBindingDelete(txCtx, gameID, env, binding)
	}); err != nil {
		spanErr = err
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errorx.NewNotFound("OpenAPI source binding not found")
		}
		return nil, err
	}
	// T2 closing: the unbinding's contract rebuild/delete completes inside the
	// transaction, and the template chaining runs once after commit (same note
	// as CreateBinding: writing the template table inside the transaction
	// self-deadlocks on the transaction's write lock).
	if err := dashboardservice.RegenerateContractTemplates(ctx, gameID, env); err != nil {
		slog.WarnContext(ctx, "auto regenerate component templates after binding delete failed",
			"game_id", gameID, "env", env, "function_id", binding.FunctionID, "error", err)
	}
	finishSpan(nil, attribute.Int("openapi_source.revision", source.Revision))
	finishSpan = func(error, ...attribute.KeyValue) {}
	s.auditSourceEvent(ctx, audit.EventOpenAPISourceBindingDelete, gameID, env, source.SourceID, source.Name, map[string]interface{}{
		"binding_id": binding.BindingID,
		"revision":   source.Revision,
	})
	return &OpenAPISourceBindingResponse{Binding: OpenAPISourceBindingDTO{
		BindingID: binding.BindingID,
	}}, nil
}

func (s *Service) scopedTransaction(ctx context.Context, work func(context.Context) error) error {
	if s == nil || s.svcCtx == nil || s.svcCtx.DB == nil {
		return errorx.NewInternalError("OpenAPI source database is not initialized")
	}
	db := dbctx.Resolve(ctx, s.svcCtx.DB)
	return db.Transaction(func(tx *gorm.DB) error {
		return work(dbctx.WithDB(ctx, tx))
	})
}

func (s *Service) loadSourceWithBindings(ctx context.Context, sourceID string) (*model.OpenAPISource, []model.OpenAPISourceBinding, error) {
	gameID, env, err := requireScope(ctx)
	if err != nil {
		return nil, nil, err
	}
	source, err := s.svcCtx.OpenAPISourceModel.FindByScopeAndSourceID(ctx, gameID, env, strings.TrimSpace(sourceID))
	if err != nil {
		return nil, nil, errorx.NewNotFound("OpenAPI source not found")
	}
	bindings, err := s.svcCtx.OpenAPISourceBindingModel.ListBySource(ctx, gameID, env, source.SourceID)
	if err != nil {
		return nil, nil, err
	}
	return source, bindings, nil
}

// GetDocument returns aggregated OpenAPI document
// Design-debt cleanup: RegistryStore is the concrete *reg.Store whose
// BuildOpenAPISpec is pure assembly (its only exit has no error path), so
// GetDocument has no way to produce an error and the error return value was
// removed as part of tightening the signature (the handler-side err branch was
// simplified accordingly).
func (s *Service) GetDocument(ctx context.Context, req *GetDocumentRequest) *GetDocumentResponse {
	// BuildOpenAPISpec (registry.Store) is pure assembly whose only exit is
	// return doc, nil — it never errors; its signature keeps the error for now
	// outside this package, so it is explicitly discarded here.
	spec, _ := s.svcCtx.RegistryStore.BuildOpenAPISpec()
	return &GetDocumentResponse{
		Spec: mustMarshalRaw(spec),
	}
}

// BatchGetSpec fetches function OpenAPI specs in batch.
// Design-debt cleanup: failures are carried as "nil if unregistered / fallback
// operation if registered", leaving no way to produce an error; the error
// return value was removed as part of tightening the signature.
func (s *Service) BatchGetSpec(ctx context.Context, req *BatchGetSpecRequest) BatchGetSpecResponse {
	resp := make(BatchGetSpecResponse, len(req.FunctionIDs))
	for _, id := range req.FunctionIDs {
		functionID := strings.TrimSpace(id)
		if functionID == "" {
			continue
		}
		spec, err := s.svcCtx.RegistryStore.GetOpenAPI(functionID)
		if err != nil {
			if hasRegisteredFunction(ctx, s.svcCtx, functionID) {
				resp[functionID] = mustMarshalRaw(logicfunction.BuildFallbackOpenAPIOperation(functionID))
				continue
			}
			resp[functionID] = nil
			continue
		}
		resp[functionID] = mustMarshalRaw(spec)
	}
	return resp
}
