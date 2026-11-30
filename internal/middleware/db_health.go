package middleware

import (
	"context"
	"database/sql"
	"log/slog"
	"time"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/svc"
)

// DBHealth database health check
type DBHealth struct {
	svcCtx *svc.ServiceContext
}

// NewDBHealth creates a database health check instance
func NewDBHealth(svcCtx *svc.ServiceContext) *DBHealth {
	return &DBHealth{
		svcCtx: svcCtx,
	}
}

// Check checks the database connection
func (h *DBHealth) Check(ctx context.Context) error {
	if h.svcCtx == nil || h.svcCtx.AdminModel == nil {
		return errorx.NewInternalError("数据库模型未初始化")
	}

	// run a simple query to check the database connection
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	// try to query an admin (result doesn't matter)
	_, err := h.svcCtx.AdminModel.FindOne(queryCtx, 1)
	if err != nil && err != sql.ErrNoRows {
		slog.ErrorContext(queryCtx, "Database health check failed", "error", err)
		return errorx.NewInternalError("数据库连接检查失败")
	}

	return nil
}

// Ping a simple ping check
func (h *DBHealth) Ping() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return h.Check(ctx)
}
