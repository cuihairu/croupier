package mongo

// Additional applier/auditor tests (unit-test scope without a real DB): Open's four arms -- empty uriEnv/unset env var/
// bad URI/unreachable ping --, nil client guards of NewApplier and EnsureSchema,
// Close's nil arms, Capabilities, all ValidateTransaction guards for mapping/images/target/key/
// document ID (all closed before reaching collectionExists, which needs a real DB),
// ApplyTransaction's entry guards and validation passthrough arm, pure-function arms of eventKey/keyFilter/decodeDocument/
// canonicalDocument/documentID, Auditor's nil and identity-field guard arms,
// Append's At fallback arm and InsertOne error passthrough arm (lazy client points at an unreachable address,
// server selection times out).
//
// Honestly skipped (mongo-driver v2 exposes concrete types *mongo.Client/*mongo.Collection,
// no interface to mock; all covered by TestMongoApplierRealTarget under the integration tag against a real DB,
// not counted in unit coverage): EnsureSchema/NewAuditor's successful index-creation arm,
// ApplyTransaction's StartSession and WithTransaction closure body (ledger read/reservation/
// idempotent hit/content conflict; TransientTransactionError retries until the transaction times out, unit test
// duration would be unpredictable), ValidateTransaction and applyEvent's collection-existence/read-write success arms
// (returns after all guards pass depend on real-DB enumeration),
// Auditor Append's InsertOne success arm, hashEvents' json.Marshal error arm
// (all ChangeEvent fields are serializable), decodeDocument's WriteDocument/Unmarshal
// error arms (valid BSON is written to the self-built buffer, both guards unreachable), encode/copy's
// value-level error arms (ExtJSON parsing rejects bad JSON at reader construction, so decode cannot fail).

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/cuihairu/croupier/pkg/cdc"
	"github.com/cuihairu/croupier/pkg/cdc/recovery"
)

func TestOpenGuards(t *testing.T) {
	// Empty uriEnv
	_, err := Open(context.Background(), "  ")
	require.ErrorContains(t, err, "uriEnv is required")

	// Env var not set
	_, err = Open(context.Background(), "CROUPIER_MONGO_RECOVERY_DSN_UNSET_XYZ")
	require.ErrorContains(t, err, "not set")

	// Bad URI -> connect fails
	t.Setenv("CROUPIER_MONGO_RECOVERY_DSN_BAD_XYZ", "://not-a-uri")
	_, err = Open(context.Background(), "CROUPIER_MONGO_RECOVERY_DSN_BAD_XYZ")
	require.ErrorContains(t, err, "mongo recovery:")

	// Unreachable -> ping fails (the lazy connection only surfaces at Ping's server selection)
	t.Setenv("CROUPIER_MONGO_RECOVERY_DSN_UNREACH_XYZ",
		"mongodb://127.0.0.1:1/?serverSelectionTimeoutMS=300&connectTimeoutMS=200")
	_, err = Open(context.Background(), "CROUPIER_MONGO_RECOVERY_DSN_UNREACH_XYZ")
	require.ErrorContains(t, err, "ping")
}

func TestNewApplierAndEnsureSchemaGuards(t *testing.T) {
	_, err := NewApplier(context.Background(), nil)
	require.ErrorContains(t, err, "client is required")
	require.ErrorContains(t, EnsureSchema(context.Background(), nil), "client is required")

	// Index creation failure arm: the lazy client deterministically fails at server selection
	_, err = NewApplier(context.Background(), lazyUnreachableClient(t))
	require.ErrorContains(t, err, "ensure ledger")
	err = EnsureSchema(context.Background(), lazyUnreachableClient(t))
	require.ErrorContains(t, err, "ensure ledger")
}

func TestCloseNilArms(t *testing.T) {
	require.NoError(t, (*Applier)(nil).Close(context.Background()))
	require.NoError(t, (&Applier{}).Close(context.Background()))
	require.NoError(t, (&Applier{client: lazyUnreachableClient(t)}).Close(context.Background()))
}

func TestCapabilitiesReportsSupportedOps(t *testing.T) {
	caps, err := (&Applier{}).Capabilities(context.Background())
	require.NoError(t, err)
	require.True(t, caps.AtomicTransactions)
	require.True(t, caps.IdempotentTransactions)
	require.Equal(t,
		[]cdc.Operation{cdc.OpInsert, cdc.OpUpdate, cdc.OpDelete}, caps.SupportedOperations)
}

// lazyUnreachableClient builds a lazy client (pointing at an unreachable address, server selection
// times out) to drive the "connection/query failure" arms without a real DB.
func lazyUnreachableClient(t *testing.T) *mongo.Client {
	t.Helper()
	client, err := mongo.Connect(options.Client().ApplyURI(
		"mongodb://127.0.0.1:1/?serverSelectionTimeoutMS=300&connectTimeoutMS=200"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(context.Background()) })
	return client
}

// All ValidateTransaction guard arms close before collectionExists (which needs a real DB).
func TestValidateTransactionGuards(t *testing.T) {
	ctx := context.Background()
	a := &Applier{}
	base := cdc.ChangeEvent{
		ID: "e1", Database: "app", Table: "coll", Operation: cdc.OpInsert,
		ColumnsMapped: true, Key: []string{"_id"},
		After: map[string]json.RawMessage{"_id": json.RawMessage(`"x"`), "v": json.RawMessage(`1`)},
	}

	require.ErrorContains(t, a.ValidateTransaction(ctx, recovery.Plan{}, nil), "empty transaction")

	unmapped := base
	unmapped.ColumnsMapped = false
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{unmapped}), "columns are not mapped")

	noAfter := base
	noAfter.After = nil
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{noAfter}), "has no after image")

	updNoAfter := base
	updNoAfter.Operation = cdc.OpUpdate
	updNoAfter.After = nil
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{updNoAfter}), "has no after image")

	delNoBefore := base
	delNoBefore.Operation = cdc.OpDelete
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{delNoBefore}), "has no before image")

	badOp := base
	badOp.Operation = "rename"
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{badOp}), "unsupported operation")

	noNs := base
	noNs.Database = ""
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{noNs}), "no target database and collection")

	noKey := base
	noKey.Key = nil
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{noKey}), "exactly one _id key")

	wrongKey := base
	wrongKey.Key = []string{"rowid"}
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{wrongKey}), "want _id")

	// Key column missing from the image
	missingKey := base
	missingKey.After = map[string]json.RawMessage{"v": json.RawMessage(`1`)}
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{missingKey}), `key "_id" is missing`)

	// After all guards pass, reach collectionExists: the lazy client's enumeration failure is propagated
	a.client = lazyUnreachableClient(t)
	require.ErrorContains(t,
		a.ValidateTransaction(ctx, recovery.Plan{}, []cdc.ChangeEvent{base}), "inspect app.coll")
}

func TestApplyTransactionEntryGuards(t *testing.T) {
	a := &Applier{}
	require.ErrorContains(t,
		a.ApplyTransaction(context.Background(), "", "tx", nil), "are required")
	require.ErrorContains(t,
		a.ApplyTransaction(context.Background(), "req", "tx", []cdc.ChangeEvent{}), "are required")

	bad := cdc.ChangeEvent{ID: "e"}
	require.ErrorContains(t,
		a.ApplyTransaction(context.Background(), "req", "tx", []cdc.ChangeEvent{bad}),
		"columns are not mapped")
}

func TestEventKeyGuards(t *testing.T) {
	_, err := eventKey(cdc.ChangeEvent{ID: "e"})
	require.ErrorContains(t, err, "exactly one _id key")

	_, err = eventKey(cdc.ChangeEvent{ID: "e", Key: []string{"rowid"}})
	require.ErrorContains(t, err, `key is "rowid", want _id`)

	key, err := eventKey(cdc.ChangeEvent{Key: []string{"_id"}})
	require.NoError(t, err)
	require.Equal(t, []string{"_id"}, key)
}

func TestKeyFilterCopiesKeyColumns(t *testing.T) {
	image := map[string]json.RawMessage{"_id": json.RawMessage(`1`), "v": json.RawMessage(`2`)}
	require.Equal(t,
		map[string]json.RawMessage{"_id": json.RawMessage(`1`)},
		keyFilter(image, []string{"_id"}))
}

func TestDecodeDocumentAndCanonical(t *testing.T) {
	_, err := decodeDocument(nil)
	require.ErrorContains(t, err, "empty document image")

	doc, err := decodeDocument(map[string]json.RawMessage{
		"_id": json.RawMessage(`"a"`), "v": json.RawMessage(`3`),
	})
	require.NoError(t, err)
	require.Equal(t, bson.D{{Key: "_id", Value: "a"}, {Key: "v", Value: int32(3)}}, doc)

	// Value is not valid ExtJSON -> error propagated
	_, err = decodeDocument(map[string]json.RawMessage{"_id": json.RawMessage(`{oops`)})
	require.Error(t, err)

	// canonicalDocument sorts by field name
	canonical := canonicalDocument(bson.M{"b": 2, "a": 1})
	require.Equal(t, bson.D{{Key: "a", Value: 1}, {Key: "b", Value: 2}}, canonical)
}

func TestDocumentIDArms(t *testing.T) {
	_, err := documentID(map[string]json.RawMessage{"v": json.RawMessage(`1`)}, "_id", "e1")
	require.ErrorContains(t, err, `key "_id" is missing`)

	v, err := documentID(map[string]json.RawMessage{"_id": json.RawMessage(`"abc"`)}, "_id", "e1")
	require.NoError(t, err)
	require.Equal(t, "abc", v)

	_, err = documentID(map[string]json.RawMessage{"_id": json.RawMessage(`{bad`)}, "_id", "e1")
	require.ErrorContains(t, err, "decode key")
}

func TestHashEventsDeterministic(t *testing.T) {
	events := []cdc.ChangeEvent{{
		ID: "e1", SourceID: "s", SourceType: "mysql", Database: "app", Table: "coll",
		Operation: cdc.OpInsert, ColumnsMapped: true, Key: []string{"_id"},
		After: map[string]json.RawMessage{"_id": json.RawMessage(`"x"`)},
	}}
	h1, err := hashEvents(events)
	require.NoError(t, err)
	h2, err := hashEvents(events)
	require.NoError(t, err)
	require.Equal(t, h1, h2)
	require.Len(t, h1, 32)
}

// applyEvent's pure decode arms: building the collection handle makes no network call, and decode failures close before the first network call.
func TestApplyEventDecodeArms(t *testing.T) {
	ctx := context.Background()
	client := lazyUnreachableClient(t)

	// Key must be exactly a single _id
	badKey := cdc.ChangeEvent{ID: "e", Operation: cdc.OpInsert, Key: nil,
		After: map[string]json.RawMessage{"v": json.RawMessage(`1`)}}
	require.ErrorContains(t, applyEvent(ctx, client, badKey), "exactly one _id key")

	// Insert with a bad after-image value
	insBadVal := cdc.ChangeEvent{ID: "e", Operation: cdc.OpInsert, Key: []string{"_id"},
		After: map[string]json.RawMessage{"v": json.RawMessage(`{oops`)}}
	require.Error(t, applyEvent(ctx, client, insBadVal))

	// Insert with a bad key value (key filter decode fails)
	insBadKey := cdc.ChangeEvent{ID: "e", Operation: cdc.OpInsert, Key: []string{"_id"},
		After: map[string]json.RawMessage{"_id": json.RawMessage(`{oops`), "v": json.RawMessage(`1`)}}
	require.Error(t, applyEvent(ctx, client, insBadKey))

	// Update with a bad after-image value / bad key value
	updBadVal := cdc.ChangeEvent{ID: "e", Operation: cdc.OpUpdate, Key: []string{"_id"},
		After: map[string]json.RawMessage{"v": json.RawMessage(`{oops`)}}
	require.Error(t, applyEvent(ctx, client, updBadVal))
	updBadKey := cdc.ChangeEvent{ID: "e", Operation: cdc.OpUpdate, Key: []string{"_id"},
		After: map[string]json.RawMessage{"_id": json.RawMessage(`{oops`), "v": json.RawMessage(`1`)}}
	require.Error(t, applyEvent(ctx, client, updBadKey))

	// Delete with a bad before-image key value
	delBadKey := cdc.ChangeEvent{ID: "e", Operation: cdc.OpDelete, Key: []string{"_id"},
		Before: map[string]json.RawMessage{"_id": json.RawMessage(`{oops`)}}
	require.Error(t, applyEvent(ctx, client, delBadKey))

	// Operation outside the closed set
	badOp := cdc.ChangeEvent{ID: "e", Operation: "rename", Key: []string{"_id"}}
	require.ErrorContains(t, applyEvent(ctx, client, badOp), "unsupported operation")
}

// collectionExists' enumeration failure arm: the lazy client fails at server selection.
func TestCollectionExistsInspectError(t *testing.T) {
	err := collectionExists(context.Background(), lazyUnreachableClient(t), "app", "coll")
	require.ErrorContains(t, err, "inspect app.coll")
}

func TestAuditorGuards(t *testing.T) {
	_, err := NewAuditor(context.Background(), nil)
	require.ErrorContains(t, err, "client is required")

	require.ErrorContains(t,
		(*Auditor)(nil).Append(context.Background(), recovery.AuditRecord{}), "not open")
	require.ErrorContains(t,
		(&Auditor{}).Append(context.Background(), recovery.AuditRecord{}), "not open")

	// Missing identity fields (collection non-nil, handle built via lazy client) and index creation failure arm
	client := lazyUnreachableClient(t)
	a := &Auditor{collection: client.Database(ledgerDatabase).Collection("audit_records")}
	require.ErrorContains(t,
		a.Append(context.Background(), recovery.AuditRecord{RequestID: "r"}), "identity fields")

	_, err = NewAuditor(context.Background(), client)
	require.ErrorContains(t, err, "ensure schema")
}

// Append's At fallback arm and InsertOne error passthrough arm: the lazy client points at an unreachable address,
// so InsertOne deterministically fails after server selection times out.
func TestAuditorAppendFillsZeroAtAndSurfacesInsertError(t *testing.T) {
	client := lazyUnreachableClient(t)

	a := &Auditor{collection: client.Database(ledgerDatabase).Collection("audit_records")}
	record := recovery.AuditRecord{
		RequestID: "req-1", Principal: "op", SourceID: "src", TargetID: "tgt",
		Stage: "transaction_applied", Mode: recovery.ModeApply,
		At: time.Unix(1730000000, 0),
	}
	require.ErrorContains(t, a.Append(context.Background(), record), "append")

	record.At = time.Time{}
	require.ErrorContains(t, a.Append(context.Background(), record), "append")
}
