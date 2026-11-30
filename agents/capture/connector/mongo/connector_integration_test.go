//go:build integration

package mongo

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"

	"go.mongodb.org/mongo-driver/v2/bson"
	mdriver "go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Live-stack smoke test (4310 M3, run the same way in the CI capture-matrix
// and with local docker): a mongo:7 single-node replica set
// (--replSet rs0 + rs.initiate()) walks the full chain —
// create collection → Poll from an empty position (starting at the current
// time) → receive all INSERT/UPDATE/DELETE events (ext-JSON after image, _id
// primary key, no before image) → Checkpoint=token can resume → writes made
// during a disconnection are not lost (resumeAfter continues from the token)
// → collections outside the allowlist do not enter the stream, and non-row
// events (drop) do not enter the stream.
//
// Environment variable: TEST_MONGO_CAPTURE_DSN (skip if absent). Requires a
// replica set or mongos topology (standalone is rejected by Open — that is
// itself an assertion surface).

func waitMongoEvent(t *testing.T, events <-chan connector.ChangeEvent, match func(connector.ChangeEvent) bool) connector.ChangeEvent {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("event stream closed before match")
			}
			if match(ev) {
				return ev
			}
			t.Logf("non-matching event: %+v", ev)
		case <-deadline:
			t.Fatalf("timed out waiting for matching event")
		}
	}
}

// assertNoMongoEvent is a negative window: out-of-allowlist/non-row events
// must not arrive within 3s.
func assertNoMongoEvent(t *testing.T, events <-chan connector.ChangeEvent) {
	t.Helper()
	select {
	case ev, ok := <-events:
		if ok {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
	}
}

func TestMongoConnectorChangeStreams(t *testing.T) {
	dsn := os.Getenv("TEST_MONGO_CAPTURE_DSN")
	if dsn == "" {
		t.Skip("TEST_MONGO_CAPTURE_DSN not configured")
	}
	const dbName = "capture_itest"

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// Admin client (create/drop collections and perform DML, bypassing the
	// connector).
	admin, err := mdriver.Connect(options.Client().ApplyURI(dsn))
	if err != nil {
		t.Fatalf("admin connect: %v", err)
	}
	defer func() { _ = admin.Disconnect(context.Background()) }()
	if err := admin.Ping(ctx, nil); err != nil {
		t.Fatalf("admin ping: %v", err)
	}
	players := admin.Database(dbName).Collection("players")
	audit := admin.Database(dbName).Collection("audit")
	_ = players.Drop(ctx)
	_ = audit.Drop(ctx)
	// Create the collection eagerly (it must exist before Discover scans;
	// audit can be created lazily by the first insert).
	if err := admin.Database(dbName).CreateCollection(ctx, "players"); err != nil {
		t.Fatalf("create players: %v", err)
	}
	t.Cleanup(func() { _ = admin.Database(dbName).Drop(context.Background()) })

	cfg := connector.SourceConfig{
		SourceID:   "mongo-itest",
		SourceType: "mongodb",
		DSNEnv:     "TEST_MONGO_CAPTURE_DSN",
		Options:    map[string]string{"database": dbName},
	}
	c := NewMongoConnector(cfg, nil)
	if err := c.Open(ctx, cfg); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = c.Close(ctx) }()

	// Discover: database-scoped scan, _id primary-key semantics, capabilities
	// from the same source.
	disc, err := c.Discover(ctx, connector.DiscoveryRequest{})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	found := false
	for _, tm := range disc.Tables {
		if tm.Name == dbName+".players" {
			found = true
			if len(tm.PrimaryKey) != 1 || tm.PrimaryKey[0] != "_id" {
				t.Fatalf("players pk = %v, want [_id]", tm.PrimaryKey)
			}
		}
	}
	if !found {
		t.Fatalf("discover tables = %+v, want %s.players", disc.Tables, dbName)
	}
	if !disc.Capabilities.AfterImage || disc.Capabilities.BeforeImage || !disc.Capabilities.ResumableCheckpoint {
		t.Fatalf("capabilities = %+v", disc.Capabilities)
	}

	// Poll from an empty position: start at the current time (creating the
	// collection triggers no event — history is not replayed).
	events, err := c.Poll(ctx, connector.PollRequest{Tables: []string{dbName + ".players"}})
	if err != nil {
		t.Fatalf("poll: %v", err)
	}

	// INSERT → event (ext-JSON after image / _id primary key / token position).
	if _, err := players.InsertOne(ctx, bson.D{{Key: "_id", Value: 1}, {Key: "name", Value: "marker-ins"}}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	ev := waitMongoEvent(t, events, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpInsert && string(e.After["name"]) == `"marker-ins"`
	})
	if ev.Database != dbName || ev.Table != "players" {
		t.Fatalf("insert identity: %+v", ev)
	}
	if !ev.ColumnsMapped || string(ev.After["_id"]) != "1" {
		t.Fatalf("insert image: columnsMapped=%v after=%v", ev.ColumnsMapped, ev.After)
	}
	if len(ev.Key) != 1 || ev.Key[0] != "_id" {
		t.Fatalf("insert key = %v, want [_id]", ev.Key)
	}
	if ev.Position.Kind != "token" || !ev.Position.Valid() || ev.TsUnixMs <= 0 {
		t.Fatalf("insert position/ts: %+v", ev)
	}

	// UPDATE → after image via updateLookup (Before is always nil, consistent
	// with beforeImage=false).
	if _, err := players.UpdateOne(ctx, bson.D{{Key: "_id", Value: 1}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "name", Value: "marker-upd"}}}}); err != nil {
		t.Fatalf("update: %v", err)
	}
	ev = waitMongoEvent(t, events, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpUpdate && string(e.After["name"]) == `"marker-upd"`
	})
	if ev.Before != nil {
		t.Fatalf("update before image should be nil, got %v", ev.Before)
	}

	// Checkpoint: acknowledge the position first, then read the snapshot
	// (since b0e035d, Checkpoint only returns acknowledged positions); the
	// token position is hex-decodable.
	if err := c.AckCheckpoint(ctx, ev.Position); err != nil {
		t.Fatalf("ack checkpoint: %v", err)
	}
	cp, err := c.Checkpoint(ctx)
	if err != nil || cp.Kind != "token" || cp.Value == "" {
		t.Fatalf("checkpoint = %+v err=%v", cp, err)
	}
	if _, err := decodeToken(cp.Value); err != nil {
		t.Fatalf("checkpoint token %q undecodable: %v", cp.Value, err)
	}

	// Writes to an out-of-allowlist collection (audit) and non-row events
	// (drop audit) during the stream must not enter the stream.
	if _, err := audit.InsertOne(ctx, bson.D{{Key: "_id", Value: 1}, {Key: "e", Value: "noise"}}); err != nil {
		t.Fatalf("audit insert: %v", err)
	}
	if err := audit.Drop(ctx); err != nil {
		t.Fatalf("audit drop: %v", err)
	}
	assertNoMongoEvent(t, events)

	// Disconnect → write to players while disconnected → reopen from the
	// checkpoint → the gap event is not lost.
	if err := c.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := c.Poll(ctx, connector.PollRequest{}); err == nil {
		t.Fatal("poll after close accepted")
	}
	if _, err := players.InsertOne(ctx, bson.D{{Key: "_id", Value: 2}, {Key: "name", Value: "marker-gap"}}); err != nil {
		t.Fatalf("gap insert: %v", err)
	}

	c2 := NewMongoConnector(cfg, nil)
	if err := c2.Open(ctx, cfg); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = c2.Close(ctx) }()
	events2, err := c2.Poll(ctx, connector.PollRequest{From: cp, Tables: []string{dbName + ".players"}})
	if err != nil {
		t.Fatalf("repoll: %v", err)
	}
	// The token position resumes strictly (resumeAfter does not replay already
	// delivered events), so the write made during the gap must arrive.
	ev = waitMongoEvent(t, events2, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpInsert && string(e.After["name"]) == `"marker-gap"`
	})
	if string(ev.After["_id"]) != "2" {
		t.Fatalf("gap insert _id = %v", ev.After["_id"])
	}

	// DELETE → image-less event (a missing single image is legitimate).
	if _, err := players.DeleteOne(ctx, bson.D{{Key: "_id", Value: 1}}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	ev = waitMongoEvent(t, events2, func(e connector.ChangeEvent) bool {
		return e.Operation == connector.OpDelete
	})
	if ev.Before != nil || len(ev.After) != 0 || ev.Table != "players" {
		t.Fatalf("delete event: %+v", ev)
	}
	if err := c2.Close(ctx); err != nil {
		t.Fatalf("close2: %v", err)
	}
}
