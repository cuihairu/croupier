package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/cuihairu/croupier/internal/function/schemadiff"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/gorm"
)

// B2: function contract version history write path. Keyed primarily by
// (game_id, env, function_id), a snapshot is appended on every content change;
// the "changed" criterion is exactly the same as model.UpsertContract's
// skip-on-write check (model.ContractSemanticallyEqual), guaranteeing there is
// no drift of "history written but contract missing" or "contract changed but
// no history".

const (
	ContractVersionChangeCreated = "created"
	ContractVersionChangeUpdated = "updated"
	ContractVersionChangeRemoved = "removed"
)

// contractFieldChange is a diff_json entry: scalar fields record from/to;
// schema-type fields do not store the full value (the snapshot already contains
// everything), only change and schemadiff findings are recorded.
type contractFieldChange struct {
	Field    string               `json:"field"`
	From     string               `json:"from,omitempty"`
	To       string               `json:"to,omitempty"`
	Change   string               `json:"change,omitempty"`
	Findings []schemadiff.Finding `json:"findings,omitempty"`
}

// contractContentChanged replicates UpsertContract's write criterion (service
// side view: existing is loaded via FindByScopeAndFunctionID, soft-deleted rows
// come back as nil via NotFound, i.e. "revival" is naturally created here,
// consistent with the model side where Unscoped hitting a soft-deleted row
// always writes).
func contractContentChanged(existing, contract *model.FunctionContract) bool {
	if existing == nil {
		return true
	}
	if !existing.DeletedAt.Time.IsZero() {
		return true
	}
	return !model.ContractSemanticallyEqual(existing, contract)
}

func contractScalarDiff(existing, contract *model.FunctionContract) []contractFieldChange {
	if existing == nil {
		return nil
	}
	entries := make([]contractFieldChange, 0, 8)
	add := func(field, from, to string) {
		if from != to {
			entries = append(entries, contractFieldChange{Field: field, From: from, To: to})
		}
	}
	addBool := func(field string, from, to bool) {
		add(field, jsonBool(from), jsonBool(to))
	}
	add("version", existing.Version, contract.Version)
	addBool("enabled", existing.Enabled, contract.Enabled)
	addBool("deprecated", existing.Deprecated, contract.Deprecated)
	add("resourceKey", existing.ResourceKey, contract.ResourceKey)
	add("operationKey", existing.OperationKey, contract.OperationKey)
	add("capability", existing.Capability.String(), contract.Capability.String())
	add("execution", existing.Execution, contract.Execution)
	add("executionState", existing.ExecutionState, contract.ExecutionState)
	add("timeoutMs", jsonInt(int(existing.TimeoutMs)), jsonInt(int(contract.TimeoutMs)))
	add("risk", existing.Risk.String(), contract.Risk.String())
	add("permission", existing.Permission, contract.Permission)
	add("approval", jsonCompact(existing.Approval), jsonCompact(contract.Approval))
	add("summary", jsonCompact(existing.Summary), jsonCompact(contract.Summary))
	add("description", jsonCompact(existing.Description), jsonCompact(contract.Description))
	add("tags", string(existing.Tags), string(contract.Tags))
	return entries
}

func schemaDiffEntries(
	findings []schemadiff.Finding,
	inputChanged, outputChanged bool,
) []contractFieldChange {
	entries := make([]contractFieldChange, 0, 2)
	for _, item := range []struct {
		field   string
		changed bool
	}{{"inputSchema", inputChanged}, {"outputSchema", outputChanged}} {
		if !item.changed {
			continue
		}
		entry := contractFieldChange{Field: item.field, Change: "schema_replaced"}
		for _, finding := range findings {
			if finding.Source == item.field {
				entry.Findings = append(entry.Findings, finding)
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

// appendContractVersion records created/updated history. Errors are downgraded
// to warnings by the caller (history is derived audit data, in the same tier as
// the proposals/templates rebuild; table existence is guaranteed by migration
// 0029 + startup MinimumRequiredVersion=29).
func (s *ContractService) appendContractVersion(
	ctx context.Context,
	existing, contract *model.FunctionContract,
	findings []schemadiff.Finding,
) error {
	if s.contractVersions == nil || contract == nil {
		return nil
	}
	changeType := ContractVersionChangeUpdated
	if existing == nil {
		changeType = ContractVersionChangeCreated
	}
	diff := contractScalarDiff(existing, contract)
	if existing != nil {
		diff = append(diff, schemaDiffEntries(
			findings,
			!canonicalEqualJSON(existing.InputSchema, contract.InputSchema),
			!canonicalEqualJSON(existing.OutputSchema, contract.OutputSchema),
		)...)
	}
	snapshot, err := json.Marshal(FunctionSpecFromContract(contract))
	if err != nil {
		return err
	}
	return s.contractVersions.AppendVersion(ctx, &model.FunctionContractVersion{
		GameID:       contract.GameID,
		Env:          contract.Env,
		FunctionID:   contract.FunctionID,
		Version:      contract.Version,
		Source:       contract.Source,
		SourceDigest: contract.SourceDigest,
		ChangeType:   changeType,
		Breaking:     schemadiff.HasBreaking(findings),
		Actor:        actorFromContext(ctx),
		Snapshot:     model.JSON(snapshot),
		Diff:         toJSON(diff),
	})
}

// appendRemovedContractVersion records removed history: the snapshot keeps the
// last version before deletion, so "function disappeared" itself becomes a
// queryable event.
func (s *ContractService) appendRemovedContractVersion(ctx context.Context, contract *model.FunctionContract) error {
	if s.contractVersions == nil || contract == nil {
		return nil
	}
	snapshot, err := json.Marshal(FunctionSpecFromContract(contract))
	if err != nil {
		return err
	}
	return s.contractVersions.AppendVersion(ctx, &model.FunctionContractVersion{
		GameID:       contract.GameID,
		Env:          contract.Env,
		FunctionID:   contract.FunctionID,
		Version:      contract.Version,
		Source:       contract.Source,
		SourceDigest: contract.SourceDigest,
		ChangeType:   ContractVersionChangeRemoved,
		Actor:        actorFromContext(ctx),
		Snapshot:     model.JSON(snapshot),
	})
}

func jsonBool(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func jsonInt(v int) string {
	return strings.TrimSpace(jsonCompact(v))
}

func jsonCompact(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func canonicalEqualJSON(a, b model.JSON) bool {
	return jsonCompact(canonicalUnmarshal(a)) == jsonCompact(canonicalUnmarshal(b))
}

func canonicalUnmarshal(raw model.JSON) interface{} {
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	return v
}

// BackfillInitialContractVersion backfills a created initial snapshot for
// existing functions that have a contract but no version history at all. B2
// version history (migration 0029) was introduced after the function
// registration surface - contracts registered before that have no created
// record, and the change history page shows empty. Idempotent: functions with
// any existing history are skipped; a missing contract (including soft-deleted)
// is skipped too. Returns whether a backfill was written.
func (s *ContractService) BackfillInitialContractVersion(ctx context.Context, gameID, env, functionID string) (bool, error) {
	if s == nil || s.contractVersions == nil || s.contractModel == nil {
		return false, nil
	}
	_, total, err := s.contractVersions.ListByFunctionPaged(ctx, gameID, env, functionID, 1, 0)
	if err != nil {
		return false, fmt.Errorf("list contract versions %s: %w", functionID, err)
	}
	if total > 0 {
		return false, nil
	}
	contract, err := s.contractModel.FindByScopeAndFunctionID(ctx, gameID, env, functionID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find function contract %s: %w", functionID, err)
	}
	snapshot, err := json.Marshal(FunctionSpecFromContract(contract))
	if err != nil {
		return false, fmt.Errorf("marshal contract snapshot %s: %w", functionID, err)
	}
	if err := s.contractVersions.AppendVersion(ctx, &model.FunctionContractVersion{
		GameID:       contract.GameID,
		Env:          contract.Env,
		FunctionID:   contract.FunctionID,
		Version:      contract.Version,
		Source:       contract.Source,
		SourceDigest: contract.SourceDigest,
		ChangeType:   ContractVersionChangeCreated,
		Breaking:     false,
		Actor:        "backfill",
		Snapshot:     model.JSON(snapshot),
	}); err != nil {
		return false, fmt.Errorf("append initial contract version %s: %w", functionID, err)
	}
	return true, nil
}
