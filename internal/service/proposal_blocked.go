package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/model"
)

// HasBlockingDiagnostics reports whether proposal diagnostics contain error-level items (release quality gate).
// Reused by cross-package callers such as release tiering (T10) to share the same judgment.
func HasBlockingDiagnostics(proposal *model.PageProposal) bool {
	if proposal == nil {
		return false
	}
	return hasBlockingDiagnostics(proposal.Diagnostics)
}

// hasBlockingDiagnostics checks if diagnostics contain error-level items.
func hasBlockingDiagnostics(diagnosticsJSON []byte) bool {
	if len(diagnosticsJSON) == 0 {
		return false
	}

	var diagnostics []struct {
		Severity string `json:"severity"`
	}
	if err := json.Unmarshal(diagnosticsJSON, &diagnostics); err != nil {
		return false
	}

	for _, d := range diagnostics {
		if d.Severity == "error" {
			return true
		}
	}
	return false
}

func (s *ProposalService) listBlockedIssueDTOs(ctx context.Context, gameID, env, resourceKey string) ([]BlockedProposalIssueDTO, error) {
	var issues []*model.BlockedProposalIssue
	var err error
	resourceKey = strings.TrimSpace(resourceKey)
	if resourceKey == "" {
		issues, err = s.blockedModel.ListByScope(ctx, gameID, env)
	} else {
		issues, err = s.blockedModel.ListByScopeAndResourceKey(ctx, gameID, env, resourceKey)
	}
	if err != nil {
		if isMissingTableErr(err) {
			return []BlockedProposalIssueDTO{}, nil
		}
		return nil, err
	}
	out := make([]BlockedProposalIssueDTO, 0, len(issues))
	// Both List* calls are plain gorm Find: each row is built by gorm as a non-nil pointer and appended,
	// so nil elements cannot occur; the old issue==nil defensive branch was dead code and has been removed.
	for _, issue := range issues {
		out = append(out, blockedIssueDTOFromModel(issue))
	}
	return out, nil
}

func blockedIssueDTOFromModel(issue *model.BlockedProposalIssue) BlockedProposalIssueDTO {
	return BlockedProposalIssueDTO{
		ID:            issue.ID,
		GameID:        issue.GameID,
		Env:           issue.Env,
		ResourceKey:   strings.TrimSpace(issue.ResourceKey),
		FunctionID:    strings.TrimSpace(issue.FunctionID),
		SourceDigests: stringSliceFromJSON(issue.SourceDigests),
		Diagnostics:   diagnosticsFromJSON(issue.Diagnostics),
		RepairHint:    normalizeJSONMap(issue.RepairHint),
		Status:        issue.Status,
		UpdatedAt:     issue.UpdatedAt.Format(time.RFC3339),
		UpdatedBy:     issue.UpdatedBy,
	}
}
