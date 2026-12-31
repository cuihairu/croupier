package svc

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/approvals"
)

// Demo approval seed (dev mode): show approved / rejected / pending records on the
// approvals page right after a fresh deployment, with a two-person review flow for live
// demos.
//
// Record shapes match the real write paths:
//   - pending records align with createFunctionApproval (func_<id>_<suffix>, Route=lb,
//     Payload is the invocation argument JSON);
//   - reviewed records align with Approve/Reject (Approver + ReviewedAt + Reason).
//
// Pending requesters deliberately differ from the demo account (admin) so that admin can
// review directly after login (the self_approval rule blocks self-review). Stable fixture
// IDs prevent duplicate records after restarting a development server with SQLStore.

const demoApprovalSeedGameID = "default"

// demoApprovalScopesMaxEnvs is the maximum number of envs seeded per game, bounding the
// total record count.
const demoApprovalScopesMaxEnvs = 6

type demoApprovalFixture struct {
	functionID  string
	state       string // pending|approved|rejected
	actor       string
	approver    string            // reviewer of a reviewed record
	reviewAfter time.Duration     // review duration of a reviewed record
	age         time.Duration     // creation time relative to now
	mode        string            // sync|async
	reason      string            // rejection reason of a rejected record
	payload     string            // invocation argument JSON
	metadata    map[string]string // extra metadata (e.g. delegation source delegatedFrom)
}

// demoApprovalFixtures are demo records for a single scope. Sorted by UpdatedAt, the two
// pending records go to the top, so all three states are interleaved on the first page.
// Approvers span three distinct accounts — admin / reviewer01 / reviewer02 — covering
// cross-role combinations such as ops request + security review and support request +
// admin review. One record carries delegatedFrom metadata to demo delegation.
var demoApprovalFixtures = []demoApprovalFixture{
	{
		functionID: "player.unban",
		state:      "pending",
		actor:      "operator",
		age:        35 * time.Minute,
		mode:       "sync",
		payload:    `{"durationHours":0,"operator":"operator","playerId":"100877","reason":"申诉核实通过，解除封禁"}`,
	},
	{
		functionID: "config.update",
		state:      "pending",
		actor:      "gm01",
		age:        2*time.Hour + 10*time.Minute,
		mode:       "sync",
		payload:    `{"key":"shop.discount.rate","newValue":0.8,"oldValue":1.0,"scope":"global"}`,
	},
	{
		functionID:  "config.update",
		state:       "rejected",
		actor:       "operator",
		approver:    "admin",
		reviewAfter: 12 * time.Minute,
		age:         8 * time.Hour,
		mode:        "sync",
		reason:      "影响面过大，请先在 stage 环境验证后再提交",
		payload:     `{"key":"pvp.season.length","newValue":14,"oldValue":21,"scope":"global"}`,
	},
	{
		functionID:  "player.ban",
		state:       "approved",
		actor:       "operator",
		approver:    "admin",
		reviewAfter: 25 * time.Minute,
		age:         26 * time.Hour,
		mode:        "sync",
		payload:     `{"durationHours":720,"operator":"operator","playerId":"100423","reason":"外挂脚本行为封禁"}`,
	},
	{
		functionID:  "mail.send",
		state:       "approved",
		actor:       "gm01",
		approver:    "admin",
		reviewAfter: 40 * time.Minute,
		age:         49 * time.Hour,
		mode:        "async",
		payload:     `{"attachments":[],"content":"恭喜完成 S3 赛季，奖励已随信发放。","receiverRange":"all","title":"S3 赛季结算奖励"}`,
	},
	{
		functionID:  "config.update",
		state:       "approved",
		actor:       "gm01",
		approver:    "reviewer01",
		reviewAfter: 9 * time.Minute,
		age:         5 * time.Hour,
		mode:        "sync",
		payload:     `{"key":"match.mmr.k","newValue":32,"oldValue":40,"scope":"global"}`,
		metadata:    map[string]string{"delegatedFrom": "reviewer02"},
	},
	{
		functionID:  "player.unban",
		state:       "rejected",
		actor:       "gm01",
		approver:    "reviewer01",
		reviewAfter: 18 * time.Minute,
		age:         30 * time.Hour,
		mode:        "sync",
		reason:      "封禁依据不足，请补充证据链后再提交",
		payload:     `{"durationHours":0,"operator":"gm01","playerId":"100511","reason":"误封申诉"}`,
	},
	{
		functionID:  "mail.send",
		state:       "approved",
		actor:       "operator",
		approver:    "reviewer02",
		reviewAfter: 33 * time.Minute,
		age:         52 * time.Hour,
		mode:        "async",
		payload:     `{"attachments":[],"content":"服务器将于周日 02:00-04:00 停机维护。","receiverRange":"all","title":"停机维护公告"}`,
	},
}

// seedDemoApprovals writes demo records into the configured approval store in dev mode
// (4 approved + 2 rejected + 2 pending per scope, with approvers admin/reviewer01/reviewer02).
// Call after seedBootstrapGames so real usable scopes can be read from game_envs bindings.
func seedDemoApprovals(ctx *ServiceContext) {
	if ctx == nil || !isDevelopmentConfig(ctx.Config) || ctx.ApprovalsStore == nil || ctx.GameModel == nil {
		return
	}
	bindings, err := ctx.GameModel.ListAllEnvBindings(context.Background())
	if err != nil {
		slog.Default().Warn("demo approval seed skipped: list env bindings failed", "error", err)
		return
	}
	scopes := demoApprovalScopes(bindings)
	created := seedDemoApprovalsInto(ctx.ApprovalsStore, scopes, time.Now())
	if created > 0 {
		slog.Default().Info("seed demo approvals", "records", created, "scopes", len(scopes))
	}
}

// demoApprovalScopes returns the scopes to seed: prefer envs of the demo game (default)
// in the game_envs bindings; with no bindings or no such game, fall back to the first game
// by (game_id, env) order — matching resolveFirstAuthorizedGame's "first authorized scope"
// so the seed is visible in the default scope after admin login; with no bindings at all,
// fall back to default × fallbackDefaultEnvs.
func demoApprovalScopes(bindings []model.GameEnvBinding) []GameScope {
	scoped := make([]model.GameEnvBinding, 0, len(bindings))
	for _, b := range bindings {
		if strings.TrimSpace(b.GameID) == demoApprovalSeedGameID {
			scoped = append(scoped, b)
		}
	}
	if len(scoped) == 0 && len(bindings) > 0 {
		sorted := append([]model.GameEnvBinding(nil), bindings...)
		sort.Slice(sorted, func(i, j int) bool {
			if sorted[i].GameID != sorted[j].GameID {
				return sorted[i].GameID < sorted[j].GameID
			}
			return sorted[i].Env < sorted[j].Env
		})
		first := sorted[0].GameID
		for _, b := range sorted {
			if b.GameID == first {
				scoped = append(scoped, b)
			}
		}
	}

	scopes := make([]GameScope, 0, len(scoped))
	seen := make(map[string]struct{}, len(scoped))
	for _, b := range scoped {
		gameID := strings.TrimSpace(b.GameID)
		env := strings.TrimSpace(b.Env)
		if gameID == "" || env == "" {
			continue
		}
		if _, ok := seen[env]; ok {
			continue
		}
		seen[env] = struct{}{}
		scopes = append(scopes, GameScope{GameID: gameID, Env: env})
		if len(scopes) >= demoApprovalScopesMaxEnvs {
			break
		}
	}
	if len(scopes) > 0 {
		return scopes
	}
	for _, env := range fallbackDefaultEnvs {
		scopes = append(scopes, GameScope{GameID: demoApprovalSeedGameID, Env: env.Env})
	}
	return scopes
}

// seedDemoApprovalsInto writes demo records for the given scopes and returns the number
// successfully created. The identity is stable per scope and fixture, independent of
// wall-clock resolution and the order of scopes in the input.
func seedDemoApprovalsInto(store approvals.Store, scopes []GameScope, now time.Time) int {
	if store == nil || len(scopes) == 0 {
		return 0
	}
	created := 0
	for _, scope := range scopes {
		for _, f := range demoApprovalFixtures {
			createdAt := now.Add(-f.age)
			key := fmt.Sprintf("%q", []string{scope.GameID, scope.Env, f.functionID, f.state, f.approver})
			id := fmt.Sprintf("func_%s_seed_%x", f.functionID, sha256.Sum256([]byte(key)))
			if existing, err := store.Get(id); err == nil && existing != nil {
				continue
			}
			metadata := map[string]string{"source": "console"}
			for k, v := range f.metadata {
				metadata[k] = v
			}
			record := &approvals.Approval{
				ID:             id,
				State:          f.state,
				FunctionID:     f.functionID,
				GameID:         scope.GameID,
				Env:            scope.Env,
				Actor:          f.actor,
				Mode:           f.mode,
				Route:          "lb",
				IdempotencyKey: fmt.Sprintf("seed-%s-%s-%s-%s", scope.Env, f.functionID, f.state, f.approver),
				Payload:        []byte(f.payload),
				Metadata:       metadata,
				Reason:         f.reason,
				CreatedAt:      createdAt,
				UpdatedAt:      createdAt,
			}
			if f.state == "approved" || f.state == "rejected" {
				reviewedAt := createdAt.Add(f.reviewAfter)
				record.Approver = f.approver
				record.ReviewedAt = &reviewedAt
				record.UpdatedAt = reviewedAt
			}
			if _, err := store.Create(record); err != nil {
				slog.Default().Warn("skip demo approval seed record",
					"id", record.ID, "error", err)
				continue
			}
			created++
		}
	}
	return created
}
