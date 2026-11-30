package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	dashboardservice "github.com/cuihairu/croupier/internal/service"
	"github.com/cuihairu/croupier/internal/svc"
	"gorm.io/gorm"
)

func wireDashboardRegistrationPipeline(svcCtx *svc.ServiceContext) {
	if svcCtx == nil || svcCtx.RegistryStore == nil || svcCtx.DB == nil {
		return
	}
	svcCtx.RegistryStore.SetContractService(&registrationContractPipeline{svcCtx: svcCtx})
}

type registrationContractPipeline struct {
	svcCtx *svc.ServiceContext
}

func (p *registrationContractPipeline) RebuildContractFromFunctionMeta(ctx context.Context, gameID, env, source string, meta spec.FunctionContractInput) error {
	contractSvc, err := p.contractService(ctx, gameID, env)
	if err != nil {
		return err
	}
	return contractSvc.RebuildContractFromFunctionMeta(ctx, gameID, env, source, meta)
}

func (p *registrationContractPipeline) RemoveFunctionContract(ctx context.Context, gameID, env, functionID string) (string, error) {
	contractSvc, err := p.contractService(ctx, gameID, env)
	if err != nil {
		return "", err
	}
	return contractSvc.RemoveFunctionContract(ctx, gameID, env, functionID)
}

func (p *registrationContractPipeline) MarkContractRemovalPending(ctx context.Context, gameID, env, functionID string) error {
	contractSvc, err := p.contractService(ctx, gameID, env)
	if err != nil {
		return err
	}
	return contractSvc.MarkContractRemovalPending(ctx, gameID, env, functionID)
}

// FinalizeExpiredContractRemovals sweeps pending rows across all scopes once
// the removal grace period expires. In database-per-game mode pending rows
// are scattered across per-game databases and a single-db sweep would miss
// them — split-db mode enumerates game_envs bindings and sweeps scope by
// scope; in single-db mode (Router nil) all contracts live in the meta
// database (row-level isolation by game_id), so one sweep covers every scope.
// A single-scope failure is logged and the sweep continues (other scopes are
// not dragged down; the failed scope retries next round).
func (p *registrationContractPipeline) FinalizeExpiredContractRemovals(ctx context.Context, grace time.Duration) (int, error) {
	if p == nil || p.svcCtx == nil || p.svcCtx.DB == nil {
		return 0, nil
	}
	if p.svcCtx.Router == nil {
		return dashboardservice.NewContractService(p.svcCtx.DB).FinalizeExpiredContractRemovals(ctx, grace)
	}
	if p.svcCtx.GameModel == nil {
		return 0, fmt.Errorf("finalize pending removals: game model is not initialized")
	}
	bindings, err := p.svcCtx.GameModel.ListAllEnvBindings(ctx)
	if err != nil {
		return 0, fmt.Errorf("list game env bindings for pending removal sweep: %w", err)
	}
	total := 0
	var firstErr error
	for _, binding := range bindings {
		db, err := p.svcCtx.Router.GameDB(ctx, binding.GameID, binding.Env)
		if err != nil {
			slog.Warn("resolve game db for pending removal sweep failed",
				"game_id", binding.GameID, "env", binding.Env, "error", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		finalized, err := dashboardservice.NewContractService(db).FinalizeExpiredContractRemovals(ctx, grace)
		if err != nil {
			slog.Warn("finalize pending removals failed",
				"game_id", binding.GameID, "env", binding.Env, "error", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		total += finalized
	}
	return total, firstErr
}

func (p *registrationContractPipeline) RebuildResourceCapability(ctx context.Context, gameID, env, resourceKey string) error {
	contractSvc, err := p.contractService(ctx, gameID, env)
	if err != nil {
		return err
	}
	return contractSvc.RebuildResourceCapability(ctx, gameID, env, resourceKey)
}

func (p *registrationContractPipeline) RebuildProposalsForResource(ctx context.Context, gameID, env, resourceKey string) error {
	contractSvc, err := p.contractService(ctx, gameID, env)
	if err != nil {
		return err
	}
	return contractSvc.RebuildProposalsForResource(ctx, gameID, env, resourceKey)
}

func (p *registrationContractPipeline) RebuildProposalForFunction(ctx context.Context, gameID, env, functionID string) error {
	contractSvc, err := p.contractService(ctx, gameID, env)
	if err != nil {
		return err
	}
	return contractSvc.RebuildProposalForFunction(ctx, gameID, env, functionID)
}

// RegenerateContractTemplates finalizes component templates (T2) after the
// registration transaction commits. The template table lives in the global/meta
// database and goes through the process-level injected closure (the same
// implementation the component handler regenerate uses), bypassing per-game
// contract service resolution.
func (p *registrationContractPipeline) RegenerateContractTemplates(ctx context.Context, gameID, env string) error {
	return dashboardservice.RegenerateContractTemplates(ctx, gameID, env)
}

func (p *registrationContractPipeline) contractService(ctx context.Context, gameID, env string) (*dashboardservice.ContractService, error) {
	db, err := p.scopedDB(ctx, gameID, env)
	if err != nil {
		return nil, err
	}
	return dashboardservice.NewContractService(db), nil
}

func (p *registrationContractPipeline) scopedDB(ctx context.Context, gameID, env string) (*gorm.DB, error) {
	if p == nil || p.svcCtx == nil || p.svcCtx.DB == nil {
		return nil, fmt.Errorf("dashboard registration pipeline is not initialized")
	}
	// Store materialization may already be inside a scoped game transaction.
	// Preserve that transaction instead of re-resolving the base game DB.
	if scoped := dbctx.Get(ctx); scoped != nil {
		return scoped, nil
	}
	if p.svcCtx.Router == nil {
		return p.svcCtx.DB, nil
	}
	gameID = strings.TrimSpace(gameID)
	env = strings.TrimSpace(env)
	if gameID == "" || env == "" {
		return nil, fmt.Errorf("game_id and env are required for dashboard registration in database-per-game mode")
	}
	if p.svcCtx.GameModel != nil {
		dbName, err := p.svcCtx.GameModel.LookupDatabaseName(ctx, gameID, env)
		if err != nil {
			return nil, fmt.Errorf("lookup game database binding: %w", err)
		}
		if dbName == "" {
			return nil, fmt.Errorf("game scope not found: game_id=%s env=%s", gameID, env)
		}
	}
	db, err := p.svcCtx.Router.GameDB(ctx, gameID, env)
	if err != nil {
		return nil, fmt.Errorf("resolve game database: %w", err)
	}
	return db, nil
}
