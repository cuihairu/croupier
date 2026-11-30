package function

import (
	"context"
	"time"

	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/svc"
)

type FunctionAnalyticsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewFunctionAnalyticsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FunctionAnalyticsLogic {
	return &FunctionAnalyticsLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// FunctionAnalytics returns the function's real call statistics, sourced from execution_logs
// execution traces (REST invoke / page-bound executions). With zero calls, TotalCalls/SuccessRate
// are 0 -- the previous implementation counted function_form config versions and hardcoded a 100%
// success rate, which was placeholder fake data, recorded and deprecated in function-pipeline-blockers.md.
// Scope boundary: async tasks and direct agent-to-game-side calls do not go through execution_logs
// and are not counted (execution chain blockers E3/E10).
func (l *FunctionAnalyticsLogic) FunctionAnalytics(req *FunctionAnalyticsRequest) (*FunctionAnalyticsResponse, error) {
	functionID, err := utils.ValidateFunctionID(req.ID)
	if err != nil {
		return nil, err
	}
	if _, err := getOrCreateFunctionRecord(l.ctx, l.svcCtx, functionID); err != nil {
		return nil, err
	}

	resp := &FunctionAnalyticsResponse{}
	if l.svcCtx == nil || l.svcCtx.ExecutionLogModel == nil {
		return resp, nil
	}

	now := time.Now().UTC()
	stats, err := l.svcCtx.ExecutionLogModel.CallStatsByFunction(
		l.ctx, functionID,
		now.Add(-24*time.Hour), now.Add(-7*24*time.Hour), now.Add(-30*24*time.Hour),
	)
	if err != nil {
		return nil, err
	}
	resp.TotalCalls = stats.Total
	resp.FailedCalls = stats.Total - stats.Ok
	resp.CallsToday = stats.Today
	resp.CallsThisWeek = stats.Week
	resp.CallsThisMonth = stats.Month
	if stats.Total > 0 {
		resp.SuccessRate = float64(stats.Ok) * 100 / float64(stats.Total)
		resp.AvgLatency = stats.AvgMs
	}
	return resp, nil
}
