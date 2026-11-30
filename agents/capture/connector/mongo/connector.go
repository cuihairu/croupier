// Package mongo implements the MongoDB CDC source connector (design:
// docs/design/cdc-mongodb-connector.md).
//
// Data plane: change streams (MongoDB 6.0+, go driver v2 line). Row-level
// events insert/update/replace/delete become contract ChangeEvents;
// drop/rename/invalidate are not row-level and are excluded by stream-level
// $match (they never reach the client and are not counted by the runner —
// the profile's original "runner counts Skipped" is corrected to
// stream-level exclusion; see the design doc decision record).
package mongo

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// MongoConnector change-streams source connector (six contract methods).
// Structure follows the pg precedent: pollMu serializes lifecycle methods;
// the pump goroutine holds the stream, and teardown uses a close-join
// pattern (set closed → cancel pump ctx → wait for pump exit → disconnect).
type MongoConnector struct {
	cfg  connector.SourceConfig
	log  *slog.Logger
	poll sync.Mutex

	client   *mongo.Client
	cancel   context.CancelFunc
	pumpDone chan struct{}

	cpMu sync.Mutex
	cp   connector.Position

	closed atomic.Bool
}

// NewMongoConnector constructs the connector (no immediate connection;
// established in Open).
func NewMongoConnector(cfg connector.SourceConfig, log *slog.Logger) *MongoConnector {
	if log == nil {
		log = slog.Default()
	}
	return &MongoConnector{cfg: cfg, log: log}
}

// errNoImage an update whose fullDocument cannot be retrieved (row
// deleted / not visible by permissions): an update with both images empty
// would be rejected by contract Validate, so it is skipped rather than
// fabricated.
var errNoImage = errors.New("mongo: update event has no retrievable full document")

// changeDoc decode header for a change stream event (only the fields
// needed for contract mapping).
type changeDoc struct {
	OperationType string `bson:"operationType"`
	Namespace     struct {
		Db   string `bson:"db"`
		Coll string `bson:"coll"`
	} `bson:"ns"`
	FullDocument bson.Raw `bson:"fullDocument,omitempty"`
	TxnNumber    *int64   `bson:"txnNumber,omitempty"`
	Lsid         *struct {
		UUID bson.Binary `bson:"uuid"`
	} `bson:"lsid,omitempty"`
	ClusterTime bson.Timestamp `bson:"clusterTime"`
	WallTime    bson.DateTime  `bson:"wallTime,omitempty"`
}

// Open establishes the client connection and validates the topology. The
// DSN is only resolved from the environment variable DSNEnv points at
// (credential red line: never in config files, never in logs); a
// standalone mongod has no change streams, so fail fast with an actionable
// message (no silent degradation).
func (c *MongoConnector) Open(ctx context.Context, cfg connector.SourceConfig) error {
	c.poll.Lock()
	defer c.poll.Unlock()
	if c.closed.Load() {
		return errors.New("mongo: connector closed")
	}
	if c.client != nil {
		return errors.New("mongo: connector already open")
	}
	if cfg.DSNEnv == "" {
		return errors.New("mongo: dsnEnv missing (source config must reference a DSN environment variable)")
	}
	dsn := os.Getenv(cfg.DSNEnv)
	if dsn == "" {
		return fmt.Errorf("mongo: environment variable %s not set (mongodb DSN)", cfg.DSNEnv)
	}
	cl, err := mongo.Connect(options.Client().ApplyURI(dsn))
	if err != nil {
		return fmt.Errorf("mongo: connect via %s: %w", cfg.DSNEnv, err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := cl.Ping(pingCtx, nil); err != nil {
		_ = cl.Disconnect(context.Background())
		return fmt.Errorf("mongo: ping via %s: %w", cfg.DSNEnv, err)
	}
	// Hard topology prerequisites: non-null setName = replica-set member;
	// msg=isdbgrid = mongos; a loadBalanced=true URI is the LB face (hello
	// has no setName) — anything outside these three is treated as
	// standalone, where change streams are unavailable.
	if !strings.Contains(dsn, "loadBalanced=true") {
		topoCtx, tcancel := context.WithTimeout(ctx, 5*time.Second)
		defer tcancel()
		var hello struct {
			SetName *string `bson:"setName"`
			Msg     string  `bson:"msg"`
		}
		if err := cl.Database("admin").RunCommand(topoCtx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err != nil {
			_ = cl.Disconnect(context.Background())
			return fmt.Errorf("mongo: hello via %s: %w", cfg.DSNEnv, err)
		}
		if (hello.SetName == nil || *hello.SetName == "") && hello.Msg != "isdbgrid" {
			_ = cl.Disconnect(context.Background())
			return errors.New("mongo: change streams require a replica set (or mongos): start mongod with --replSet rs0 and run rs.initiate()")
		}
	}
	c.cfg = cfg
	c.client = cl
	return nil
}

// Discover ingests the db.collection list via listCollections
// (schema-less, no column metadata; PrimaryKey is always ["_id"]).
// Options["database"] restricts the scan to a single database; by default
// all non-system databases are scanned (admin/local/config skipped).
func (c *MongoConnector) Discover(ctx context.Context, req connector.DiscoveryRequest) (*connector.DiscoveryResult, error) {
	c.poll.Lock()
	defer c.poll.Unlock()
	if c.closed.Load() || c.client == nil {
		return nil, errors.New("mongo: connector not open")
	}
	var dbs []string
	if db := strings.TrimSpace(c.cfg.Options["database"]); db != "" {
		dbs = []string{db}
	} else {
		names, err := c.client.ListDatabaseNames(ctx, bson.D{})
		if err != nil {
			return nil, fmt.Errorf("mongo: list databases: %w", err)
		}
		for _, n := range names {
			if n != "admin" && n != "local" && n != "config" {
				dbs = append(dbs, n)
			}
		}
	}
	want := make(map[string]bool, len(req.Tables))
	for _, t := range req.Tables {
		want[t] = true
	}
	var tables []connector.TableMeta
	for _, db := range dbs {
		colls, err := c.client.Database(db).ListCollectionNames(ctx, bson.D{})
		if err != nil {
			return nil, fmt.Errorf("mongo: list collections %s: %w", db, err)
		}
		for _, coll := range colls {
			name := db + "." + coll
			if len(want) > 0 && !want[name] {
				continue
			}
			tables = append(tables, connector.TableMeta{Name: name, PrimaryKey: []string{"_id"}})
		}
	}
	return &connector.DiscoveryResult{Tables: tables, Capabilities: MongoCapabilities()}, nil
}

// Snapshot not done in v1 (capability declares snapshot=false; never
// silently returns an empty stream).
func (c *MongoConnector) Snapshot(_ context.Context, _ connector.SnapshotRequest) (<-chan connector.ChangeEvent, error) {
	return nil, connector.ErrUnsupportedSnapshot
}

// Poll opens a change stream for permanent consumption (empty From =
// start from the current point in time, with the start point logged
// explicitly; From=token resumes positionally). The row-level $in filter
// and the allowlisted-namespace $match are both pushed down at stream
// level; non-row-level events (drop/rename/invalidate) never reach the
// client.
func (c *MongoConnector) Poll(ctx context.Context, req connector.PollRequest) (<-chan connector.ChangeEvent, error) {
	c.poll.Lock()
	defer c.poll.Unlock()
	if c.closed.Load() || c.client == nil {
		return nil, errors.New("mongo: connector not open")
	}
	cso := options.ChangeStream().SetFullDocument(options.UpdateLookup)
	switch req.From.Kind {
	case "":
		c.log.Info("mongo poll: starting change stream at current time",
			"sourceId", c.cfg.SourceID, "tables", strings.Join(req.Tables, ","))
	case "token":
		tok, err := decodeToken(req.From.Value)
		if err != nil {
			return nil, fmt.Errorf("mongo: decode checkpoint token: %w", err)
		}
		cso = cso.SetResumeAfter(tok)
		c.log.Info("mongo poll: resuming change stream from token",
			"sourceId", c.cfg.SourceID, "token", req.From.Value)
	default:
		return nil, fmt.Errorf("mongo: position kind %q not applicable to mongodb source", req.From.Kind)
	}
	streamCtx, cancel := context.WithCancel(ctx)
	cs, err := c.client.Watch(streamCtx, buildPipeline(req.Tables), cso)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("mongo: open change stream: %w", err)
	}
	events := make(chan connector.ChangeEvent)
	done := make(chan struct{})
	c.cancel = cancel
	c.pumpDone = done
	go func() {
		defer close(done)
		defer close(events)
		defer func() { _ = cs.Close(context.Background()) }()
		for cs.Next(streamCtx) {
			ev, err := mapChangeEvent(c.cfg.SourceID, cs.Current, encodeToken(cs.ResumeToken()))
			if err != nil {
				if errors.Is(err, errNoImage) {
					c.log.Warn("mongo: skip update without retrievable full document",
						"sourceId", c.cfg.SourceID)
					continue
				}
				c.log.Error("mongo: map change event failed", "error", err)
				continue
			}
			select {
			case events <- ev:
			case <-streamCtx.Done():
				return
			}
		}
		if err := cs.Err(); err != nil && !errors.Is(err, context.Canceled) {
			c.log.Error("mongo: change stream ended", "sourceId", c.cfg.SourceID, "error", err)
		}
	}()
	return events, nil
}

// Checkpoint the most recently consumed resume token (kind=token, value =
// hex serialization of the token). The pump writes concurrently, so it is
// read under the lock; with no position it returns a zero Position (the
// consumer treats it as invalid and skips persisting it).
func (c *MongoConnector) Checkpoint(_ context.Context) (connector.Position, error) {
	c.cpMu.Lock()
	defer c.cpMu.Unlock()
	return c.cp, nil
}

// AckCheckpoint marks a consumer-delivered resume token as resumable.
func (c *MongoConnector) AckCheckpoint(_ context.Context, position connector.Position) error {
	if c.closed.Load() {
		return errors.New("mongo: connector closed")
	}
	if position.Kind != "token" || !position.Valid() {
		return errors.New("mongo: invalid token checkpoint")
	}
	c.setCheckpoint(position)
	return nil
}

// Close disconnects (idempotent). close-join: set closed → cancel the
// stream ctx (unblocking Next; the stream is closed when the pump exits) →
// wait for the pump to exit → Disconnect.
func (c *MongoConnector) Close(_ context.Context) error {
	c.poll.Lock()
	defer c.poll.Unlock()
	if c.closed.Load() {
		return nil
	}
	c.closed.Store(true)
	if c.cancel != nil {
		c.cancel()
		select {
		case <-c.pumpDone:
		case <-time.After(5 * time.Second):
			c.log.Error("mongo: close timed out waiting for pump exit")
		}
		c.cancel = nil
		c.pumpDone = nil
	}
	if c.client != nil {
		dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer dcancel()
		if err := c.client.Disconnect(dctx); err != nil {
			c.log.Warn("mongo: disconnect", "error", err)
		}
		c.client = nil
	}
	return nil
}

func (c *MongoConnector) setCheckpoint(p connector.Position) {
	c.cpMu.Lock()
	c.cp = p
	c.cpMu.Unlock()
}

// buildPipeline stream-level filtering: a closed set of row-level
// operations via $in + allowlisted namespaces via $or (an empty allowlist
// = all databases, per the PollRequest.Tables contract semantics). Table
// names have two segments "db.collection", with the first being the
// database — dotted collection names only match as the whole coll segment
// (dotted collection names are incompatible with the two-segment
// allowlist form; a known boundary).
func buildPipeline(tables []string) []bson.D {
	pipeline := []bson.D{{
		{Key: "$match", Value: bson.D{{Key: "operationType",
			Value: bson.D{{Key: "$in", Value: bson.A{"insert", "update", "replace", "delete"}}}}}},
	}}
	var or bson.A
	for _, t := range tables {
		db, coll, ok := strings.Cut(t, ".")
		if !ok || db == "" || coll == "" || strings.Contains(coll, ".") {
			continue
		}
		or = append(or, bson.D{
			{Key: "ns.db", Value: db},
			{Key: "ns.coll", Value: coll},
		})
	}
	if len(or) > 0 {
		pipeline = append(pipeline, bson.D{{Key: "$match", Value: bson.D{{Key: "$or", Value: or}}}})
	}
	return pipeline
}

// mapChangeEvent event mapping (pure function, covered by unit tests):
// insert→insert, update/replace→update (After=fullDocument, the
// updateLookup after-image; Before is always nil — the capability declares
// beforeImage=false, so nothing is fabricated), delete→delete (no image;
// a missing single image is legal).
func mapChangeEvent(sourceID string, raw bson.Raw, tokenHex string) (connector.ChangeEvent, error) {
	var cd changeDoc
	if err := bson.Unmarshal(raw, &cd); err != nil {
		return connector.ChangeEvent{}, fmt.Errorf("mongo: decode change event: %w", err)
	}
	var op connector.Operation
	switch cd.OperationType {
	case "insert":
		op = connector.OpInsert
	case "update", "replace":
		op = connector.OpUpdate
	case "delete":
		op = connector.OpDelete
	default:
		return connector.ChangeEvent{}, fmt.Errorf("mongo: non-row operation %q", cd.OperationType)
	}
	ts := int64(cd.WallTime)
	if ts == 0 {
		ts = int64(cd.ClusterTime.T) * 1000
	}
	ev := connector.ChangeEvent{
		SourceID:      sourceID,
		SourceType:    "mongodb",
		Database:      cd.Namespace.Db,
		Table:         cd.Namespace.Coll,
		Operation:     op,
		ColumnsMapped: true, // image keys are bson field names (not positional indices)
		Key:           []string{"_id"},
		Position:      connector.Position{Kind: "token", Value: tokenHex},
		TsUnixMs:      ts,
	}
	after, err := bsonToJSONMap(cd.FullDocument)
	if err != nil {
		return connector.ChangeEvent{}, err
	}
	ev.After = after
	if op == connector.OpUpdate && len(after) == 0 {
		return connector.ChangeEvent{}, errNoImage
	}
	if cd.TxnNumber != nil {
		ev.Tx = connector.TxInfo{Seq: *cd.TxnNumber}
		if cd.Lsid != nil {
			ev.Tx.ID = hex.EncodeToString(cd.Lsid.UUID.Data)
		}
	}
	if err := ev.Validate(); err != nil {
		return connector.ChangeEvent{}, err
	}
	return ev, nil
}

// bsonToJSONMap converts a row image to JSON key-values. ext-JSON relaxed
// form: numbers stay numbers, ObjectId→{"$oid"}, dates→{"$date"} (a
// schema-less source offers no scalar guarantees, so consumers must read
// the ext-JSON form — a known boundary; see the design doc).
func bsonToJSONMap(raw bson.Raw) (map[string]json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var d bson.D
	if err := bson.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("mongo: decode document: %w", err)
	}
	jb, err := bson.MarshalExtJSON(d, false, false)
	if err != nil {
		return nil, fmt.Errorf("mongo: encode document to ext json: %w", err)
	}
	m := make(map[string]json.RawMessage, len(d))
	if err := json.Unmarshal(jb, &m); err != nil {
		return nil, fmt.Errorf("mongo: parse ext json: %w", err)
	}
	return m, nil
}

// Checkpoint token serialization: a resume token is a BSON document and
// its hex string is the stable persistable form (Position.Kind="token" is
// an existing value in the contract closed set; no enum extension).
func encodeToken(raw bson.Raw) string {
	if len(raw) == 0 {
		return ""
	}
	return hex.EncodeToString(raw)
}

func decodeToken(s string) (bson.Raw, error) {
	if s == "" {
		return nil, errors.New("empty resume token")
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("resume token not hex: %w", err)
	}
	return bson.Raw(b), nil
}
