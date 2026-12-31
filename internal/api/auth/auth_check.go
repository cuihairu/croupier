package auth

import (
	"context"
	"errors"
	"log/slog"
	"strings"
)

// Logout revokes all sessions for the authenticated account. Other instances
// may continue serving cached token versions until their 30s TTL expires.
func (s *Service) Logout(ctx context.Context, req *LogoutRequest) (*LogoutResponse, error) {
	if req == nil || req.AdminID == 0 {
		return nil, errors.New("missing authenticated admin")
	}
	if err := s.adminModel.BumpTokenVersion(ctx, req.AdminID); err != nil {
		slog.WarnContext(ctx, "logout token revocation failed", "adminID", req.AdminID, "error", err)
		return nil, err
	}
	return &LogoutResponse{}, nil
}

func (s *Service) Check(ctx context.Context, username string, req *CheckRequest) (*CheckResponse, error) {
	admin, err := s.adminModel.FindByUsername(ctx, username)
	if err != nil {
		return nil, errors.New("用户不存在")
	}

	allowed, err := s.permSvc.CheckPermission(ctx, admin.ID, strings.TrimSpace(req.Resource), strings.TrimSpace(req.Action))
	if err != nil {
		return &CheckResponse{Allowed: false, Reason: err.Error()}, nil
	}
	if !allowed {
		return &CheckResponse{Allowed: false, Reason: "permission denied"}, nil
	}
	return &CheckResponse{Allowed: true}, nil
}

func (s *Service) BatchCheck(ctx context.Context, username string, req *BatchCheckRequest) (*BatchCheckResponse, error) {
	results := make([]CheckResponse, 0, len(req.Checks))
	for _, check := range req.Checks {
		resp, err := s.Check(ctx, username, &check)
		if err != nil {
			return nil, err
		}
		results = append(results, *resp)
	}
	return &BatchCheckResponse{Results: results}, nil
}
