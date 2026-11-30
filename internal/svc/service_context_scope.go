package svc

import (
	"context"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/executionlog"
	"gorm.io/gorm"
)

// listGameEnvScopes enumerates all (gameID, env) bindings in game_envs so trace
// retention cleanup can run per game database.
func listGameEnvScopes(db *gorm.DB) func(ctx context.Context) ([]executionlog.GameScopeRef, error) {
	return func(ctx context.Context) ([]executionlog.GameScopeRef, error) {
		var bindings []model.GameEnvBinding
		if err := db.WithContext(ctx).Find(&bindings).Error; err != nil {
			return nil, err
		}
		scopes := make([]executionlog.GameScopeRef, 0, len(bindings))
		for _, b := range bindings {
			scopes = append(scopes, executionlog.GameScopeRef{GameID: b.GameID, Env: b.Env})
		}
		return scopes, nil
	}
}
