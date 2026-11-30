package recovery

// recovery.go supplemental tests: all arms of TargetConfig validation (required fields / DSNEnv naming / sensitive-key
// closed-set by category), envName per-character classification, Plan.Validate's required fields / sequence range /
// position consistency / mode closed set / table name shape and dedup / snapshot coverage and schema version arms,
// Execute pre-guards (plan validation passthrough, missing dependencies, target config, ID mismatch, sequence
// out-of-range audit), request / start / completion audit write failure arms, preflight capability rejections (before
// image, snapshot verification, target capability read, atomic idempotency guarantee), recoverySink transaction scope
// four arms (source out-of-range / table out-of-range / unsupported operation / no stable ID) and target validation failure audit,
// apply mode txID fallback (no transaction metadata -> event ID) and applied-audit failure, plus
// validateSchemaTimePoint direct tests and NormalizeTables sorting.
//
// Honest skips: recoverySink's empty-transaction and no-stable-ID arms are unreachable via journal.Replay
// (Append generates a content-hash ID for ID-less events; flush-group events are always non-empty and always have an ID), so they are
// covered by same-package direct tests; validateSchemaTimePoint's "no schema source" arm is rejected first by the Execute preflight
// fail-closed check and is reachable only via direct test; Plan.Validate's "invalid snapshot position"
// clause (recovery.go:134's !Snapshot.Position.Valid()) is unreachable - the line-113
// position consistency check forces Snapshot.Position.Kind == FromPosition.Kind, and that
// kind has already passed the Valid() (closed-set) check, so line 134 is always true; the audit record EventIDs
// serialization error arm is unreachable ([]string is always encodable).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/pkg/cdc"
	"github.com/cuihairu/croupier/pkg/cdc/journal"
	"github.com/cuihairu/croupier/pkg/cdc/schema"
)

func TestTargetConfigValidateArms(t *testing.T) {
	// Required fields
	require.ErrorContains(t, TargetConfig{Adapter: "postgres", DSNEnv: "APP_DSN"}.Validate(),
		"id and adapter are required")
	require.ErrorContains(t, TargetConfig{ID: "t", DSNEnv: "APP_DSN"}.Validate(),
		"id and adapter are required")

	// DSNEnv naming: empty / digit-leading / illegal chars / spaces
	for _, name := range []string{"", "9APP", "APP-DATA", "APP DSN"} {
		require.ErrorContains(t,
			TargetConfig{ID: "t", Adapter: "postgres", DSNEnv: name}.Validate(),
			"dsnEnv must be an environment variable name", "name %q", name)
	}
	// Legal naming (underscore / leading underscore / digits after the first character)
	for _, name := range []string{"APP_DSN", "_LEAD", "A1_B2"} {
		require.NoError(t, TargetConfig{ID: "t", Adapter: "postgres", DSNEnv: name,
			Options: map[string]string{"sslmode": "verify-full"}}.Validate())
	}

	// Sensitive-key closed set (match after normalization strips _ and -); category-by-category coverage of
	// password / passwd / secret / token / credential / dsn / connectionstring
	for _, key := range []string{"password", "my-passwd", "SECRET", "api_token",
		"db-credential", "dsn", "CONNECTIONSTRING"} {
		err := TargetConfig{ID: "t", Adapter: "postgres", DSNEnv: "APP_DSN",
			Options: map[string]string{key: "x"}}.Validate()
		require.ErrorContains(t, err, "looks sensitive", "key %q", key)
		require.ErrorContains(t, err, key, "key %q", key)
	}
}

func TestPlanValidateRejectsIncompleteScope(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Plan)
		want   string
	}{
		{"missing requestId", func(p *Plan) { p.RequestID = " " }, "requestId is required"},
		{"missing principal", func(p *Plan) { p.Principal = "" }, "principal is required"},
		{"missing sourceId", func(p *Plan) { p.SourceID = "" }, "sourceId is required"},
		{"missing targetId", func(p *Plan) { p.TargetID = "" }, "targetId is required"},
		{"zero from sequence", func(p *Plan) { p.FromSequence = 0 }, "invalid journal sequence range"},
		{"to before from", func(p *Plan) { p.FromSequence, p.ToSequence = 5, 4 }, "invalid journal sequence range"},
		{"from position invalid kind", func(p *Plan) { p.FromPosition.Kind = "weird" }, "one supported source position kind"},
		{"from position empty value", func(p *Plan) { p.FromPosition.Value = "" }, "one supported source position kind"},
		{"to position invalid kind", func(p *Plan) { p.ToPosition.Kind = "weird" }, "one supported source position kind"},
		{"position kind mismatch", func(p *Plan) { p.ToPosition.Kind = "offset" }, "one supported source position kind"},
		{"snapshot position kind mismatch", func(p *Plan) { p.Snapshot.Position.Kind = "offset" }, "one supported source position kind"},
		{"snapshot position empty value", func(p *Plan) { p.Snapshot.Position.Value = "" }, "one supported source position kind"},
		{"unsupported mode", func(p *Plan) { p.Mode = Mode("bogus") }, "unsupported mode"},
		{"no tables", func(p *Plan) { p.Tables = nil }, "at least one exact table"},
		{"unqualified table", func(p *Plan) { p.Tables = []string{"items"} }, "must be an exact database.table name"},
		{"empty database part", func(p *Plan) { p.Tables = []string{"db."} }, "must be an exact database.table name"},
		{"empty table part", func(p *Plan) { p.Tables = []string{".items"} }, "must be an exact database.table name"},
		{"three parts", func(p *Plan) { p.Tables = []string{"a.b.c"} }, "must be an exact database.table name"},
		{"duplicate tables", func(p *Plan) { p.Tables = []string{"db.items", "db.items"} }, "duplicate table"},
		{"snapshot without id", func(p *Plan) { p.Snapshot.ID = "" }, "consistent source snapshot is required"},
		{"snapshot source mismatch", func(p *Plan) { p.Snapshot.SourceID = "other" }, "consistent source snapshot is required"},
		{"snapshot does not cover plan table", func(p *Plan) {
			p.Tables = []string{"db.items", "db.other"}
		}, `does not cover table "db.other"`},
		{"schema version missing for one table", func(p *Plan) {
			p.Tables = []string{"db.items", "db.other"}
			p.Snapshot.Tables = []string{"db.items", "db.other"}
			p.RequireSchemaHistory = true
			p.Snapshot.SchemaVersions = map[string]int64{"db.items": 3}
		}, `no schema version for table "db.other"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := validPlan(ModeDryRun)
			tc.mutate(&p)
			require.ErrorContains(t, p.Validate(), tc.want)
		})
	}

	// Valid plan passes (including complete schema history)
	ok := validPlan(ModeApply)
	ok.RequireSchemaHistory = true
	ok.Snapshot.SchemaVersions = map[string]int64{"db.items": 3}
	require.NoError(t, ok.Validate())
}

func TestExecuteGuards(t *testing.T) {
	ctx := context.Background()

	// Plan validation failure passthrough (before dependency checks and audit)
	x, _, _ := setupExecutor(t, nil)
	bad := validPlan(ModeDryRun)
	bad.RequestID = ""
	_, err := x.Execute(ctx, bad)
	require.ErrorContains(t, err, "requestId is required")

	// Missing dependencies
	for name, drop := range map[string]func(*Executor){
		"journal":    func(x *Executor) { x.Journal = nil },
		"authorizer": func(x *Executor) { x.Authorizer = nil },
		"snapshots":  func(x *Executor) { x.Snapshots = nil },
		"target":     func(x *Executor) { x.Target = nil },
		"audit":      func(x *Executor) { x.Audit = nil },
	} {
		x, _, _ := setupExecutor(t, nil)
		drop(x)
		_, err := x.Execute(ctx, validPlan(ModeDryRun))
		require.ErrorContains(t, err, "are required", "dep %s", name)
	}

	// Target config validation failure / ID mismatch
	x, _, _ = setupExecutor(t, nil)
	x.TargetConfig = TargetConfig{}
	_, err = x.Execute(ctx, validPlan(ModeDryRun))
	require.ErrorContains(t, err, "id and adapter are required")

	x, _, _ = setupExecutor(t, nil)
	x.TargetConfig.ID = "other-target"
	_, err = x.Execute(ctx, validPlan(ModeDryRun))
	require.ErrorContains(t, err, "does not match plan target ID")

	// Sequence out of range: requested end exceeds journal end -> preflight_failed audit (with ErrorClass)
	x, _, _ = setupExecutor(t, nil)
	rec := &capturingAudit{}
	x.Audit = rec
	plan := validPlan(ModeDryRun)
	plan.ToSequence = 3
	_, err = x.Execute(ctx, plan)
	require.ErrorContains(t, err, "exceeds journal end")
	require.Equal(t, []string{"preflight_failed"}, rec.stageNames())
	require.Equal(t, "*errors.errorString", rec.records[0].ErrorClass)

	// Request audit write failure
	x, _, _ = setupExecutor(t, nil)
	auditDown := errors.New("audit down")
	x.Audit = &capturingAudit{failOn: "requested", err: auditDown}
	_, err = x.Execute(ctx, validPlan(ModeDryRun))
	require.ErrorIs(t, err, auditDown)
	require.ErrorContains(t, err, "write request audit")
}

func TestExecutePreflightFailureArms(t *testing.T) {
	ctx := context.Background()

	// Before-image capability missing
	x, _, _ := setupExecutor(t, nil)
	rec := &capturingAudit{}
	x.Audit = rec
	x.Source.BeforeImage = false
	plan := validPlan(ModeDryRun)
	plan.RequireBeforeImage = true
	_, err := x.Execute(ctx, plan)
	require.ErrorContains(t, err, "does not provide required before images")
	require.Equal(t, []string{"requested", "preflight_failed"}, rec.stageNames())

	// Snapshot verification failure
	x, _, _ = setupExecutor(t, nil)
	rec = &capturingAudit{}
	x.Audit = rec
	x.Snapshots = snapshotFunc(func(context.Context, Snapshot, Plan) error {
		return errors.New("stale snapshot")
	})
	_, err = x.Execute(ctx, validPlan(ModeDryRun))
	require.ErrorContains(t, err, "verify snapshot")
	require.ErrorContains(t, err, "stale snapshot")
	require.Equal(t, []string{"requested", "preflight_failed"}, rec.stageNames())

	// Target capability read failure
	x, _, _ = setupExecutor(t, nil)
	rec = &capturingAudit{}
	x.Audit = rec
	capsDown := errors.New("target down")
	x.Target = &capsOverrideApplier{fakeApplier: &fakeApplier{}, capsErr: capsDown}
	_, err = x.Execute(ctx, validPlan(ModeDryRun))
	require.ErrorIs(t, err, capsDown)
	require.ErrorContains(t, err, "read target capabilities")
	require.Equal(t, []string{"requested", "preflight_failed"}, rec.stageNames())

	// Target lacks atomic/idempotency guarantees
	x, _, _ = setupExecutor(t, nil)
	rec = &capturingAudit{}
	x.Audit = rec
	x.Target = &capsOverrideApplier{fakeApplier: &fakeApplier{}, caps: TargetCapabilities{
		AtomicTransactions: true, SupportedOperations: []cdc.Operation{cdc.OpInsert}}}
	_, err = x.Execute(ctx, validPlan(ModeDryRun))
	require.ErrorContains(t, err, "must provide atomic and idempotent transactions")
	require.Equal(t, []string{"requested", "preflight_failed"}, rec.stageNames())

	// Start audit write failure
	x, _, _ = setupExecutor(t, nil)
	startDown := errors.New("start audit down")
	x.Audit = &capturingAudit{failOn: "started", err: startDown}
	_, err = x.Execute(ctx, validPlan(ModeDryRun))
	require.ErrorIs(t, err, startDown)
	require.ErrorContains(t, err, "write start audit")
}

func TestExecuteCompletedAuditFailure(t *testing.T) {
	x, _, _ := setupExecutor(t, nil)
	endDown := errors.New("end audit down")
	x.Audit = &capturingAudit{failOn: "completed", err: endDown}
	result, err := x.Execute(context.Background(), validPlan(ModeDryRun))
	require.ErrorIs(t, err, endDown)
	require.ErrorContains(t, err, "replay completed but completion audit failed")
	require.Equal(t, uint64(1), result.LastSequence, "completed audit failure must not lose replayed progress")
	require.Equal(t, 1, result.Transactions)
}

func TestExecuteSinkScopeAndValidationArms(t *testing.T) {
	ctx := context.Background()
	plan := validPlan(ModeDryRun)
	plan.FromSequence, plan.ToSequence = 2, 2

	// Event source outside plan scope
	x, _, _ := setupExecutor(t, nil)
	outside := scopeEvent("e-outside-source")
	outside.SourceID = "other"
	appendStandalone(t, x.Journal, outside)
	_, err := x.Execute(ctx, plan)
	require.ErrorContains(t, err, `event source "other" is outside plan scope`)

	// Event table outside plan scope
	x, _, _ = setupExecutor(t, nil)
	outside = scopeEvent("e-outside-table")
	outside.Table = "other"
	appendStandalone(t, x.Journal, outside)
	_, err = x.Execute(ctx, plan)
	require.ErrorContains(t, err, `event table "db.other" is outside plan scope`)

	// Operation unsupported by target (capabilities declare only update, event is insert)
	x, _, _ = setupExecutor(t, nil)
	x.Target = &capsOverrideApplier{fakeApplier: &fakeApplier{}, caps: TargetCapabilities{
		AtomicTransactions: true, IdempotentTransactions: true,
		SupportedOperations: []cdc.Operation{cdc.OpUpdate}}}
	appendStandalone(t, x.Journal, scopeEvent("e-unsupported"))
	_, err = x.Execute(ctx, plan)
	require.ErrorContains(t, err, `does not support operation "insert"`)

	// Target validation failure -> transaction_validation_failed audit + passthrough (EventIDs are sha256)
	x, _, _ = setupExecutor(t, nil)
	rec := &capturingAudit{}
	x.Audit = rec
	validateDown := errors.New("schema drift")
	x.Target = &validateErrApplier{fakeApplier: &fakeApplier{}, err: validateDown}
	appendStandalone(t, x.Journal, scopeEvent("e-validate"))
	_, err = x.Execute(ctx, plan)
	require.ErrorIs(t, err, validateDown)
	require.Equal(t, []string{"requested", "started", "transaction_validation_failed", "failed"}, rec.stageNames())
	require.Len(t, rec.records[2].EventIDs, 1)
	require.Len(t, rec.records[2].EventIDs[0], 64)

	// transaction_validated audit write failure -> no transaction recorded, last does not advance
	x, _, _ = setupExecutor(t, nil)
	validDown := errors.New("validated audit down")
	x.Audit = &capturingAudit{failOn: "transaction_validated", err: validDown}
	result, err := x.Execute(ctx, validPlan(ModeDryRun))
	require.ErrorIs(t, err, validDown)
	require.Zero(t, result.Transactions)
	require.Zero(t, result.LastSequence)
}

func TestExecuteApplyModeTxIDAndAuditArms(t *testing.T) {
	ctx := context.Background()
	plan := validPlan(ModeApply)
	plan.FromSequence, plan.ToSequence = 2, 2

	// Event lacks transaction metadata -> txID falls back to the event ID
	x, _, _ := setupExecutor(t, nil)
	txRecorder := &txRecordingApplier{fakeApplier: &fakeApplier{}}
	x.Target = txRecorder
	bare := scopeEvent("e-bare")
	bare.Tx = cdc.TxInfo{End: true} // no ID/Seq: standalone group with no metadata
	appendStandalone(t, x.Journal, bare)
	result, err := x.Execute(ctx, plan)
	require.NoError(t, err)
	require.Equal(t, "e-bare", txRecorder.lastTxID)
	require.Equal(t, 1, result.Transactions)
	require.Equal(t, uint64(2), result.LastSequence)

	// transaction_applied audit write failure -> target recorded but error is surfaced
	x, _, _ = setupExecutor(t, nil)
	appliedDown := errors.New("applied audit down")
	aud := &capturingAudit{failOn: "transaction_applied", err: appliedDown}
	x.Audit = aud
	appendStandalone(t, x.Journal, scopeEvent("e-apply"))
	result, err = x.Execute(ctx, plan)
	require.ErrorIs(t, err, appliedDown)
	require.ErrorContains(t, err, "target transaction applied but audit failed")
	require.Zero(t, result.Transactions)
	require.Zero(t, result.LastSequence)
	require.Equal(t, []string{"requested", "started", "transaction_validated", "transaction_applied", "failed"}, aud.stageNames())
	sum := sha256.Sum256([]byte("e-apply"))
	for i, r := range aud.records {
		require.Equal(t, []string{"db.items"}, r.TableNames, "record %d", i)
	}
	require.Equal(t, hex.EncodeToString(sum[:]), aud.records[3].EventIDs[0])
}

// recoverySink's empty-transaction and no-stable-ID arms are unreachable via journal.Replay (Append generates a
// content-hash ID for ID-less events; flush-group events are always non-empty), covered by same-package direct tests.
func TestRecoverySinkDirectArms(t *testing.T) {
	x, _, _ := setupExecutor(t, nil)
	sink := &recoverySink{executor: x, plan: validPlan(ModeDryRun),
		supported: map[cdc.Operation]struct{}{cdc.OpInsert: {}}}

	require.ErrorContains(t, sink.Apply(context.Background(), nil), "empty source transaction")

	noID := cdc.ChangeEvent{SourceID: "source-1", Database: "db", Table: "items",
		Operation: cdc.OpInsert, ColumnsMapped: true,
		After: map[string]json.RawMessage{"id": json.RawMessage(`1`)}}
	require.ErrorContains(t, sink.Apply(context.Background(), []cdc.ChangeEvent{noID}),
		"no stable ID")
}

// validateSchemaTimePoint direct tests: no schema source (rejected first by Execute preflight
// fail-closed, reachable only via direct test), empty image with no columns to validate, time-point query failure passthrough, and pass-through when not required.
func TestValidateSchemaTimePointDirectArms(t *testing.T) {
	ctx := context.Background()
	events := []cdc.ChangeEvent{scopeEvent("e-hist")}

	// RequireSchemaHistory but executor has no schema source
	x, _, _ := setupExecutor(t, nil)
	plan := validPlan(ModeDryRun)
	plan.RequireSchemaHistory = true
	require.ErrorContains(t, x.validateSchemaTimePoint(ctx, plan, events),
		"without a schema history source")

	// Event image is empty -> no columns to validate
	x, _, _ = setupExecutor(t, nil)
	x.Source.SchemaHistory = true
	x.SchemaHistory = func(context.Context, string, cdc.Position) (schema.TableSchema, error) {
		return schema.TableSchema{}, nil
	}
	empty := scopeEvent("e-nocols")
	empty.After = nil
	empty.Before = nil
	require.ErrorContains(t, x.validateSchemaTimePoint(ctx, plan, []cdc.ChangeEvent{empty}),
		"no columns to validate")

	// Time-point query failure -> fail-closed passthrough
	x, _, _ = setupExecutor(t, nil)
	x.Source.SchemaHistory = true
	lookupDown := errors.New("history store down")
	x.SchemaHistory = func(context.Context, string, cdc.Position) (schema.TableSchema, error) {
		return schema.TableSchema{}, lookupDown
	}
	err := x.validateSchemaTimePoint(ctx, plan, events)
	require.ErrorIs(t, err, lookupDown)
	require.ErrorContains(t, err, "schema history lookup")

	// Schema history not required -> pass-through
	require.NoError(t, (&Executor{}).validateSchemaTimePoint(ctx, validPlan(ModeDryRun), events))
}

func TestNormalizeTables(t *testing.T) {
	in := []string{"db.z", "db.a", "db.m"}
	out := NormalizeTables(in)
	require.Equal(t, []string{"db.a", "db.m", "db.z"}, out)
	require.Equal(t, []string{"db.z", "db.a", "db.m"}, in, "input must not be mutated")
	require.Empty(t, NormalizeTables(nil))
}

// captureFailAudit records all audit records and can return an error at a specified stage (write-failure arms).
type capturingAudit struct {
	records []AuditRecord
	failOn  string
	err     error
}

func (a *capturingAudit) Append(_ context.Context, record AuditRecord) error {
	a.records = append(a.records, record)
	if a.failOn == record.Stage {
		return a.err
	}
	return nil
}

func (a *capturingAudit) stageNames() []string {
	names := make([]string, 0, len(a.records))
	for _, r := range a.records {
		names = append(names, r.Stage)
	}
	return names
}

// capsOverrideApplier overrides the default fakeApplier with configurable capabilities/error.
type capsOverrideApplier struct {
	*fakeApplier
	caps    TargetCapabilities
	capsErr error
}

func (a *capsOverrideApplier) Capabilities(context.Context) (TargetCapabilities, error) {
	return a.caps, a.capsErr
}

// validateErrApplier makes ValidateTransaction always fail (validation audit arm).
type validateErrApplier struct {
	*fakeApplier
	err error
}

func (a *validateErrApplier) ValidateTransaction(context.Context, Plan, []cdc.ChangeEvent) error {
	return a.err
}

// txRecordingApplier records the txID of the last ApplyTransaction (fallback arm).
type txRecordingApplier struct {
	*fakeApplier
	lastTxID string
}

func (a *txRecordingApplier) ApplyTransaction(_ context.Context, _ string, txID string, _ []cdc.ChangeEvent) error {
	a.lastTxID = txID
	return nil
}

// scopeEvent constructs an event with an independent complete transaction (acts within the plan scope by default).
func scopeEvent(id string) cdc.ChangeEvent {
	return cdc.ChangeEvent{
		ID: id, SourceID: "source-1", SourceType: "postgres", Database: "db", Table: "items",
		Operation: cdc.OpInsert, ColumnsMapped: true,
		After:    map[string]json.RawMessage{"id": json.RawMessage(`1`)},
		Tx:       cdc.TxInfo{ID: "tx-x", Seq: 1, End: true},
		Position: cdc.Position{Kind: "lsn", Value: "11"}, TsUnixMs: 2,
	}
}

// appendStandalone appends an event (default TsUnixMs=2 keeps its content different from setupExecutor's first
// event, avoiding content-hash idempotent dedup in Append).
func appendStandalone(t *testing.T, j *journal.Journal, e cdc.ChangeEvent) {
	t.Helper()
	if e.TsUnixMs == 0 {
		e.TsUnixMs = 2
	}
	if _, _, err := j.Append(e); err != nil {
		t.Fatal(err)
	}
}
