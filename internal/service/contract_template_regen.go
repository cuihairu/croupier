package service

import (
	"context"
	"sync/atomic"
)

// ContractTemplateRegenerator rebuilds the built-in component templates for a given scope (D1/T2:
// automatic rebuild after contract persistence/change; manual regenerate degrades to a fallback).
// The component template module injects it at assembly time via SetContractTemplateRegenerator;
// when not injected (unit tests/trimmed deployments) the contract registration main flow proceeds as usual, only templates stop auto-updating.
type ContractTemplateRegenerator func(ctx context.Context, gameID, env string) error

// contractTemplateRegen uses a package-level injection point instead of a ContractService field:
// ContractService is constructed on demand inside several api services (NewContractService(db) is
// scattered across openapi/page and other handlers), so per-site setter injection is easy to miss —
// the package-level singleton joins fetchCert / registerSvcMigrations as the repo's established injection point pattern.
var contractTemplateRegen atomic.Pointer[ContractTemplateRegenerator]

// SetContractTemplateRegenerator injects the template rebuilder at assembly time (process-wide singleton).
func SetContractTemplateRegenerator(r ContractTemplateRegenerator) {
	if r == nil {
		contractTemplateRegen.Store(nil)
		return
	}
	contractTemplateRegen.Store(&r)
}

// RegenerateContractTemplates explicitly triggers the built-in component template rebuild for the
// given scope (same assembly-time injected closure; no-op returning nil when not injected). This is
// the single funnel for the T2 template linkage and must be called after the contract transaction
// commits — the rebuild closure writes template tables via the global connection; under file-backed
// sqlite, calling it inside a transaction self-deadlocks on the transaction write lock until
// busy_timeout (an agent registration big transaction once stalled probe register for the full
// 60s this way). Funnel points: agent registration -> after registry
// Store.UpsertAgent commits; OpenAPI upload/update source -> finishUploadPipeline;
// explicit bind/unbind -> after the openapi service commits. Failures only warn/report and never roll back
// already-committed contract changes (manual regenerate remains the fallback).
func RegenerateContractTemplates(ctx context.Context, gameID, env string) error {
	r := contractTemplateRegen.Load()
	if r == nil {
		return nil
	}
	return (*r)(ctx, gameID, env)
}

// RegenerateContractTemplates (the method form) is the interface bridge to the package-level function:
// the registry Store calls it through the contractMaterializer interface after the registration
// transaction commits, avoiding a direct platform/registry dependency on this package.
func (s *ContractService) RegenerateContractTemplates(ctx context.Context, gameID, env string) error {
	return RegenerateContractTemplates(ctx, gameID, env)
}
