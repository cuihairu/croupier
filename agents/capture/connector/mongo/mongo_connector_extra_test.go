package mongo

// Additional tests for connector.go / address.go: Open's closed/already-open/bad-URI/unreachable
// ping paths, Discover's two list-failure arms (whole-cluster scan and database-scoped), Poll's
// bad-token and unknown position kind rejections, AckCheckpoint guards, Close's idempotency/join/
// stuck timeout, mapChangeEvent decode and validation failure arms, bsonToJSONMap with empty and
// junk documents, encodeToken with an empty value, and AddressFromDSN's port appending and SRV
// lookup failure.
//
// Honest skips (require a real mongod/replica set; covered by integration tests): Open's topology
// validation arm (hello/replica set determination), Discover's success path, Poll's empty-start
// point / resume-token log arms (the same active stream path as Watch), the Watch stream and pump
// loop, the SRV lookup success arm, and Close's Disconnect branch (a zero-value Client handle would
// touch uninitialized driver internals). Honest skips (structurally unreachable): bsonToJSONMap's
// extJSON encode/decode failure branches (the extJSON round trip on valid BSON always succeeds);
// the bad fullDocument row image is covered with hand-crafted bytes -- bson.Marshal deep-validates
// nested Raw, so the shape cannot be constructed normally.

import (
	"context"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/connector"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// refusedMongoURI is a short-timeout DSN pointing at a port that always refuses connections
// (fast server selection failure, no external service dependency).
func refusedMongoURI() string {
	return "mongodb://127.0.0.1:1/?serverSelectionTimeoutMS=300&connectTimeoutMS=300"
}

// refusedClient is a lazily connected client (usable as a non-nil handle without dialing; the
// first operation fails fast).
func refusedClient(t *testing.T) *mongo.Client {
	t.Helper()
	cl, err := mongo.Connect(options.Client().ApplyURI(refusedMongoURI()))
	if err != nil {
		t.Fatalf("lazy connect: %v", err)
	}
	return cl
}

func TestOpenClosedAlreadyOpenAndConnectArms(t *testing.T) {
	const env = "CROUPIER_CAPTURE_MONGO_DSN_EXTRA_TEST"

	// Closed state rejects.
	c := NewMongoConnector(connector.SourceConfig{DSNEnv: env}, nil)
	c.closed.Store(true)
	if err := c.Open(context.Background(), connector.SourceConfig{DSNEnv: env}); err == nil ||
		!strings.Contains(err.Error(), "closed") {
		t.Fatalf("open after close = %v", err)
	}

	// Already-open rejects (a placeholder client handle suffices; the guard does not touch connection methods).
	c2 := NewMongoConnector(connector.SourceConfig{}, nil)
	c2.client = &mongo.Client{}
	if err := c2.Open(context.Background(), connector.SourceConfig{DSNEnv: env}); err == nil ||
		!strings.Contains(err.Error(), "already open") {
		t.Fatalf("double open = %v", err)
	}

	// Bad URI -> client construction fails (error mentions only the environment variable name).
	t.Setenv(env, "this-is-not-a-uri")
	c3 := NewMongoConnector(connector.SourceConfig{}, nil)
	if err := c3.Open(context.Background(), connector.SourceConfig{DSNEnv: env}); err == nil ||
		!strings.Contains(err.Error(), "connect via") {
		t.Fatalf("bad uri = %v", err)
	}

	// Unreachable -> ping failure path (fast failure with a short timeout).
	t.Setenv(env, refusedMongoURI())
	c4 := NewMongoConnector(connector.SourceConfig{}, nil)
	if err := c4.Open(context.Background(), connector.SourceConfig{DSNEnv: env}); err == nil ||
		!strings.Contains(err.Error(), "ping via") {
		t.Fatalf("unreachable ping = %v", err)
	}
}

func TestDiscoverListFailures(t *testing.T) {
	ctx := context.Background()

	// Unscoped: ListDatabaseNames failure path.
	c := NewMongoConnector(connector.SourceConfig{}, nil)
	c.client = refusedClient(t)
	if _, err := c.Discover(ctx, connector.DiscoveryRequest{}); err == nil ||
		!strings.Contains(err.Error(), "list databases") {
		t.Fatalf("list databases = %v", err)
	}

	// Database-scoped: ListCollectionNames failure path.
	c2 := NewMongoConnector(connector.SourceConfig{Options: map[string]string{"database": "game"}}, nil)
	c2.client = refusedClient(t)
	if _, err := c2.Discover(ctx, connector.DiscoveryRequest{}); err == nil ||
		!strings.Contains(err.Error(), "list collections") {
		t.Fatalf("list collections = %v", err)
	}
}

func TestPollRejectsBadTokenAndUnknownKind(t *testing.T) {
	c := NewMongoConnector(connector.SourceConfig{}, nil)
	c.client = &mongo.Client{}

	// Invalid hex token.
	_, err := c.Poll(context.Background(),
		connector.PollRequest{From: connector.Position{Kind: "token", Value: "zz-not-hex"}})
	if err == nil || !strings.Contains(err.Error(), "decode checkpoint token") {
		t.Fatalf("bad token = %v", err)
	}

	// Position kind outside the closed set.
	_, err = c.Poll(context.Background(),
		connector.PollRequest{From: connector.Position{Kind: "gtid", Value: "1"}})
	if err == nil || !strings.Contains(err.Error(), "gtid") || !strings.Contains(err.Error(), "not applicable") {
		t.Fatalf("gtid kind = %v", err)
	}
}

func TestAckCheckpointClosedAndInvalid(t *testing.T) {
	c := NewMongoConnector(connector.SourceConfig{}, nil)

	c.closed.Store(true)
	if err := c.AckCheckpoint(context.Background(),
		connector.Position{Kind: "token", Value: "aa"}); err == nil ||
		!strings.Contains(err.Error(), "closed") {
		t.Fatalf("ack after close = %v", err)
	}
	c.closed.Store(false)

	if err := c.AckCheckpoint(context.Background(),
		connector.Position{Kind: "lsn", Value: "1"}); err == nil ||
		!strings.Contains(err.Error(), "invalid token checkpoint") {
		t.Fatalf("lsn ack = %v", err)
	}

	if err := c.AckCheckpoint(context.Background(),
		connector.Position{Kind: "token", Value: "aabb"}); err != nil {
		t.Fatalf("valid ack = %v", err)
	}
	pos, err := c.Checkpoint(context.Background())
	if err != nil || pos.Value != "aabb" {
		t.Fatalf("checkpoint = %+v, %v", pos, err)
	}
}

func TestCloseGuardsJoinAndTimeout(t *testing.T) {
	// Close without an open connection is a no-op and idempotent.
	c := NewMongoConnector(connector.SourceConfig{}, nil)
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("close fresh = %v", err)
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("close idempotent = %v", err)
	}

	// Pump join: the cancel function was called and handles were reset.
	cancelled := false
	done := make(chan struct{})
	c2 := NewMongoConnector(connector.SourceConfig{}, nil)
	c2.cancel = func() { cancelled = true }
	c2.pumpDone = done
	close(done)
	if err := c2.Close(context.Background()); err != nil {
		t.Fatalf("close with pump = %v", err)
	}
	if !cancelled || c2.cancel != nil || c2.pumpDone != nil {
		t.Fatalf("close join = cancelled %v cancel %v done %v", cancelled, c2.cancel, c2.pumpDone)
	}

	// Pump stuck: Close finishes after its defensive timeout (5s) instead of hanging forever.
	c3 := NewMongoConnector(connector.SourceConfig{}, nil)
	c3.cancel = func() {} // a pump that never ends
	c3.pumpDone = make(chan struct{})
	if err := c3.Close(context.Background()); err != nil {
		t.Fatalf("close stuck pump = %v", err)
	}
	if c3.cancel != nil || c3.pumpDone != nil {
		t.Fatalf("stuck pump close handles = %v %v", c3.cancel, c3.pumpDone)
	}
}

func TestMapChangeEventErrorArms(t *testing.T) {
	// Event header decode failure (bad BSON).
	if _, err := mapChangeEvent("s", bson.Raw("\x05\x00\x00"), ""); err == nil ||
		!strings.Contains(err.Error(), "decode change event") {
		t.Fatalf("bad event doc = %v", err)
	}

	// fullDocument row image decode failure: bson.Marshal deep-validates nested Raw, so the
	// "externally consistent, internally out-of-bounds" shape cannot be constructed -- bytes are
	// hand-crafted instead: the fullDocument string element declares an out-of-bounds length ->
	// bsonToJSONMap decode fails cleanly
	nested := []byte{0x0C, 0x00, 0x00, 0x00, 0x02, 'a', 0x00, 0x7F, 0xFF, 0xFF, 0xFF, 0x00}
	var junkDoc []byte
	junkDoc = append(junkDoc, 0x00, 0x00, 0x00, 0x00) // length placeholder
	junkDoc = append(junkDoc, 0x02)                   // operationType: "insert"
	junkDoc = append(junkDoc, "operationType"...)
	junkDoc = append(junkDoc, 0x00, 0x07, 0x00, 0x00, 0x00)
	junkDoc = append(junkDoc, "insert"...)
	junkDoc = append(junkDoc, 0x00)
	junkDoc = append(junkDoc, 0x03) // fullDocument: nested document
	junkDoc = append(junkDoc, "fullDocument"...)
	junkDoc = append(junkDoc, 0x00)
	junkDoc = append(junkDoc, nested...)
	junkDoc = append(junkDoc, 0x00)
	binary.LittleEndian.PutUint32(junkDoc[0:4], uint32(len(junkDoc)))
	if _, err := mapChangeEvent("s", bson.Raw(junkDoc), ""); err == nil {
		t.Fatal("bad full document accepted")
	}

	// Contract validation failure (empty sourceID -> contract self-check rejects).
	doc, err := bson.Marshal(bson.D{
		{Key: "operationType", Value: "insert"},
		{Key: "ns", Value: bson.D{{Key: "db", Value: "game"}, {Key: "coll", Value: "players"}}},
		{Key: "fullDocument", Value: bson.D{{Key: "_id", Value: "1"}}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err = mapChangeEvent("", doc, "aa"); err == nil {
		t.Fatal("empty source id must fail contract validation")
	}
}

func TestBSONToJSONMapEmptyAndJunk(t *testing.T) {
	m, err := bsonToJSONMap(nil)
	if err != nil || m != nil {
		t.Fatalf("empty raw = %v, %v (want nil, nil)", m, err)
	}
	if _, err = bsonToJSONMap(bson.Raw("\x05\x00\x00")); err == nil ||
		!strings.Contains(err.Error(), "decode document") {
		t.Fatalf("junk raw = %v", err)
	}
}

func TestEncodeTokenEmpty(t *testing.T) {
	if got := encodeToken(nil); got != "" {
		t.Fatalf("empty token = %q", got)
	}
}

func TestAddressFromDSNPortAndSRVFailure(t *testing.T) {
	const env = "CROUPIER_CAPTURE_MONGO_ADDR_EXTRA_TEST"

	// An address without a port gets the default port appended.
	t.Setenv(env, "mongodb://10.0.0.8")
	addr, err := AddressFromDSN(env)
	if err != nil || addr != "10.0.0.8:27017" {
		t.Fatalf("port append = %q, %v", addr, err)
	}

	// Multiple hosts: take the first (url.Parse does not accept comma-separated strings with
	// ports; only a bare host string parses).
	t.Setenv(env, "mongodb://10.0.0.8,10.0.0.9/")
	addr, err = AddressFromDSN(env)
	if err != nil || addr != "10.0.0.8:27017" {
		t.Fatalf("multi host = %q, %v", addr, err)
	}

	// mongodb+srv: SRV record lookup failure path (the .invalid domain never resolves).
	t.Setenv(env, "mongodb+srv://no-such-host.invalid")
	_, err = AddressFromDSN(env)
	if err == nil || !strings.Contains(err.Error(), "srv lookup") {
		t.Fatalf("srv failure = %v", err)
	}
}
