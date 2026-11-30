package pg

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/agents/capture/connector"
	"github.com/cuihairu/croupier/pkg/cdc/schema"
)

// game.items table fixture: id (identity key, int4), name (text), gold (numeric), blob (text).
const itemsOID = uint32(16384)

func itemsRelation(identity byte) []byte {
	return wireMessage('R', relPayload(itemsOID, "game", "items", identity,
		relCol(FlagReplicaIdentity, "id", 23),
		relCol(0, "name", 25),
		relCol(0, "gold", 1700),
		relCol(0, "blob", 25),
	))
}

// itemsRelationChanged is the structure-changed variant (adds a level column): a Relation
// re-sent outside a transaction with an unchanged structure returns early in cacheRelation via
// relationEqual and never reaches the stale Begin-position Record fallback path at all; only the
// structure-changed variant genuinely covers that defect path.
func itemsRelationChanged(identity byte) []byte {
	return wireMessage('R', relPayload(itemsOID, "game", "items", identity,
		relCol(FlagReplicaIdentity, "id", 23),
		relCol(0, "name", 25),
		relCol(0, "gold", 1700),
		relCol(0, "blob", 25),
		relCol(0, "level", 23),
	))
}

func beginMsg(xid uint32) []byte { return wireMessage('B', beginPayload(xid)) }
func commitMsg(lsn uint64) []byte {
	// PG epoch microseconds corresponding to 2025-06-01T00:00:00Z (readability first; formula is the assertion).
	const unixMs = int64(1748736000000)
	micros := uint64((unixMs - pgEpochUnixMs) * 1000)
	return wireMessage('C', commitPayload(lsn, micros))
}

func insertMsg(tup ...[]byte) []byte {
	payload := append(u32v(itemsOID), 'N')
	return wireMessage('I', append(payload, tupleData(tup...)...))
}

func updateKMsg(old, new []byte) []byte {
	payload := append(append(u32v(itemsOID), 'K'), old...)
	payload = append(payload, append([]byte{'N'}, new...)...)
	return wireMessage('U', payload)
}

func updateNoOldMsg(new []byte) []byte {
	payload := append(append(u32v(itemsOID), 'N'), new...)
	return wireMessage('U', payload)
}

func deleteMsg(old []byte) []byte {
	payload := append(append(u32v(itemsOID), 'K'), old...)
	return wireMessage('D', payload)
}

func mustFeed(t *testing.T, d *Decoder, payload []byte) []connector.ChangeEvent {
	t.Helper()
	return mustFeedAt(t, d, "100", payload)
}

func mustFeedAt(t *testing.T, d *Decoder, lsn string, payload []byte) []connector.ChangeEvent {
	t.Helper()
	events, err := d.Feed(payload, lsn)
	if err != nil {
		t.Fatalf("Feed(%q): %v", string(payload[:1]), err)
	}
	return events
}

// Full transaction: B -> I -> U(K) -> U (no old image) -> D -> T -> C; four row events are emitted
// at once at the commit point, with complete metadata (column mapping / identity key / transaction
// sequence / position / time / structure revision).
func TestDecoderTransactionAssembly(t *testing.T) {
	d := NewDecoder("cap-pg-1")
	mustFeed(t, d, itemsRelation('d'))

	mustFeed(t, d, beginMsg(77))
	mustFeed(t, d, insertMsg(textDatum("1"), textDatum("sword"), textDatum("100"), nullDatum()))
	mustFeed(t, d, updateKMsg(
		tupleData(textDatum("1"), unchangedDatum(), unchangedDatum(), unchangedDatum()),
		tupleData(textDatum("1"), textDatum("sword2"), textDatum("150"), nullDatum()),
	))
	mustFeed(t, d, updateNoOldMsg(tupleData(textDatum("2"), textDatum("shield"), textDatum("30"), nullDatum())))
	mustFeed(t, d, deleteMsg(tupleData(textDatum("1"), unchangedDatum(), unchangedDatum(), unchangedDatum())))
	mustFeed(t, d, wireMessage('T', append(append(u32v(1), 0), u32v(itemsOID)...)))

	if d.TruncatedRelations != 1 {
		t.Fatalf("TruncatedRelations = %d, want 1", d.TruncatedRelations)
	}
	events := mustFeed(t, d, commitMsg(0x10<<32|0xABC))
	if len(events) != 4 {
		t.Fatalf("event count = %d, want 4 (truncate skipped)", len(events))
	}

	wantOps := []connector.Operation{connector.OpInsert, connector.OpUpdate, connector.OpUpdate, connector.OpDelete}
	for i, ev := range events {
		if ev.Operation != wantOps[i] {
			t.Fatalf("event %d op = %s, want %s", i, ev.Operation, wantOps[i])
		}
		if err := (&events[i]).Validate(); err != nil {
			t.Fatalf("event %d invalid: %v", i, err)
		}
		if ev.SourceID != "cap-pg-1" || ev.SourceType != "postgres" ||
			ev.Database != "game" || ev.Table != "items" {
			t.Fatalf("event %d identity mismatch: %+v", i, ev)
		}
		// Column mapping (the key PG difference) + identity key.
		if !ev.ColumnsMapped {
			t.Fatalf("event %d ColumnsMapped = false, want true", i)
		}
		if len(ev.Key) != 1 || ev.Key[0] != "id" {
			t.Fatalf("event %d key = %v, want [id]", i, ev.Key)
		}
		// Transaction metadata + structure revision + position + commit time.
		if ev.Tx.ID != "77" || ev.Tx.Seq != int64(i+1) {
			t.Fatalf("event %d tx = %+v", i, ev.Tx)
		}
		if ev.Tx.End != (i == len(events)-1) {
			t.Fatalf("event %d transaction end = %v", i, ev.Tx.End)
		}
		if ev.SchemaVersion != 1 {
			t.Fatalf("event %d schemaVersion = %d, want 1", i, ev.SchemaVersion)
		}
		if ev.Position.Kind != "lsn" || ev.Position.Value != (LSN(0x10)<<32|0xABC).Decimal() {
			t.Fatalf("event %d position = %+v", i, ev.Position)
		}
		if want := int64(1748736000000); ev.TsUnixMs != want {
			t.Fatalf("event %d ts = %d, want %d", i, ev.TsUnixMs, want)
		}
	}

	// Spot-check row images: insert has a full after-image; update(K) has a key-only before-image
	// and a full after-image; delete has a before-image.
	ins := events[0]
	if v, _ := ins.After["name"], ins.After["gold"]; string(v) != `"sword"` {
		t.Fatalf("insert after.name = %s", v)
	}
	if got := string(ins.After["gold"]); got != "100" {
		t.Fatalf("insert after.gold = %s, want numeric passthrough 100", got)
	}
	if got, ok := ins.After["blob"]; !ok || string(got) != "null" {
		t.Fatalf("insert after.blob = %v,%v want explicit null", got, ok)
	}
	if ins.Before != nil {
		t.Fatalf("insert before = %v, want nil", ins.Before)
	}

	upd := events[1]
	if len(upd.Before) != 1 || string(upd.Before["id"]) != "1" {
		t.Fatalf("update(K) before = %v, want key-only {id:1}", upd.Before)
	}
	if string(upd.After["name"]) != `"sword2"` || string(upd.After["gold"]) != "150" {
		t.Fatalf("update after mismatch: %v", upd.After)
	}

	updNoOld := events[2]
	if updNoOld.Before != nil {
		t.Fatalf("update no-old before = %v, want nil", updNoOld.Before)
	}

	del := events[3]
	if len(del.Before) != 1 || del.After != nil {
		t.Fatalf("delete images mismatch: before=%v after=%v", del.Before, del.After)
	}

	if got := d.Checkpoint(); got.Kind != "lsn" || got.Value != (LSN(0x10)<<32|0xABC).Decimal() {
		t.Fatalf("checkpoint = %+v", got)
	}
}

// Value typing: numeric pass-through as JSON numbers, bool translated to true/false, NaN
// and other non-JSON literals fall back to strings (numbers never fabricated), and text
// is always a JSON string.
func TestDecoderValueTyping(t *testing.T) {
	d := NewDecoder("s")
	mustFeed(t, d, wireMessage('R', relPayload(1, "g", "t", 'd',
		relCol(FlagReplicaIdentity, "id", 23),
		relCol(0, "f8", 701),
		relCol(0, "flag", 16),
		relCol(0, "note", 25),
	)))
	mustFeed(t, d, beginMsg(1))
	mustFeed(t, d, wireMessage('I', append(append(u32v(1), 'N'),
		tupleData(textDatum("1"), textDatum("NaN"), textDatum("t"), textDatum("hi 你好"))...)))
	events := mustFeed(t, d, commitMsg(100))
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	img := events[0].After
	if got := string(img["id"]); got != "1" {
		t.Fatalf("id = %s, want raw number", got)
	}
	if got := string(img["f8"]); got != `"NaN"` {
		t.Fatalf("f8 = %s, want quoted string fallback", got)
	}
	if got := string(img["flag"]); got != "true" {
		t.Fatalf("flag = %s, want true", got)
	}
	if got := string(img["note"]); got != `"hi 你好"` {
		t.Fatalf("note = %s, want quoted string", got)
	}
}

// Bool datum invalid value is rejected (defensive: PG only sends t/f).
func TestDecoderInvalidBoolDatum(t *testing.T) {
	d := NewDecoder("s")
	mustFeed(t, d, wireMessage('R', relPayload(1, "g", "t", 'd',
		relCol(FlagReplicaIdentity, "id", 23), relCol(0, "flag", 16))))
	mustFeed(t, d, beginMsg(1))
	_, err := d.Feed(wireMessage('I', append(append(u32v(1), 'N'),
		tupleData(textDatum("1"), textDatum("yes"))...)), "100")
	if err == nil || !strings.Contains(err.Error(), "bool") {
		t.Fatalf("invalid bool datum err = %v", err)
	}
}

// Binary datum: this decoding layer only requests text mode, so encountering 'b' is an error
// rather than a guess.
func TestDecoderBinaryDatumRejected(t *testing.T) {
	d := NewDecoder("s")
	mustFeed(t, d, wireMessage('R', relPayload(1, "g", "t", 'd',
		relCol(FlagReplicaIdentity, "id", 23))))
	mustFeed(t, d, beginMsg(1))
	_, err := d.Feed(wireMessage('I', append(append(u32v(1), 'N'),
		tupleData(binaryDatum("\x01\x02"))...)), "100")
	if err == nil || !strings.Contains(err.Error(), "binary") {
		t.Fatalf("binary datum err = %v", err)
	}
}

// Replica identity 'n': the delete old tuple is all 'u' -> Before is unavailable and set to nil
// (the event is still valid; the contract allows a delete with only one image).
func TestDecoderDeleteWithoutIdentity(t *testing.T) {
	d := NewDecoder("s")
	mustFeed(t, d, itemsRelation('n'))
	mustFeed(t, d, beginMsg(5))
	mustFeed(t, d, deleteMsg(tupleData(unchangedDatum(), unchangedDatum(), unchangedDatum(), unchangedDatum())))
	events := mustFeed(t, d, commitMsg(50))
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	if events[0].Operation != connector.OpDelete || events[0].Before != nil {
		t.Fatalf("delete without identity mismatch: %+v", events[0])
	}
	if err := (&events[0]).Validate(); err != nil {
		t.Fatalf("delete event invalid: %v", err)
	}
}

// An update with both images empty (new tuple all 'u' and no old image) = contract violation:
// the decoder's self-check intercepts it and does not emit a bad event.
func TestDecoderUpdateWithoutImagesRejected(t *testing.T) {
	d := NewDecoder("s")
	mustFeed(t, d, itemsRelation('n'))
	mustFeed(t, d, beginMsg(5))
	_, err := d.Feed(updateNoOldMsg(tupleData(unchangedDatum(), unchangedDatum(), unchangedDatum(), unchangedDatum())), "100")
	if err == nil || !strings.Contains(err.Error(), "neither before nor after") {
		t.Fatalf("update without images err = %v", err)
	}
}

// TOAST-unmodified column: an unmodified column ('u') in the UPDATE new tuple is a missing key in
// the row image (not null), while the other columns are unaffected -- real scenario: an UPDATE
// that only changes gold, leaving name/blob untouched.
func TestDecoderToastUnchangedOmitted(t *testing.T) {
	d := NewDecoder("s")
	mustFeed(t, d, itemsRelation('d'))
	mustFeed(t, d, beginMsg(9))
	mustFeed(t, d, updateNoOldMsg(tupleData(
		textDatum("1"), unchangedDatum(), textDatum("150"), unchangedDatum(),
	)))
	events := mustFeed(t, d, commitMsg(90))
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	img := events[0].After
	if _, ok := img["name"]; ok {
		t.Fatalf("after.name present, want omitted (toast unchanged)")
	}
	if _, ok := img["blob"]; ok {
		t.Fatalf("after.blob present, want omitted (toast unchanged)")
	}
	if got := string(img["gold"]); got != "150" {
		t.Fatalf("after.gold = %s, want 150", got)
	}
	if got := string(img["id"]); got != "1" {
		t.Fatalf("after.id = %s, want 1", got)
	}
}

// Structure revision: first sight -> revision 1; an identical-structure re-send does not bump;
// a column-set change bumps -> SchemaVersion drift signal.
func TestDecoderRelationRevisionBump(t *testing.T) {
	d := NewDecoder("s")

	// n = column count (after a DDL add-column, insert tuples widen accordingly).
	feedInsert := func(n int) int64 {
		tup := [][]byte{textDatum("1"), textDatum("n"), textDatum("0"), nullDatum()}
		for i := 4; i < n; i++ {
			tup = append(tup, textDatum("x"))
		}
		mustFeed(t, d, beginMsg(1))
		mustFeed(t, d, insertMsg(tup...))
		events := mustFeed(t, d, commitMsg(10))
		if len(events) != 1 {
			t.Fatalf("events = %d", len(events))
		}
		return events[0].SchemaVersion
	}

	mustFeed(t, d, itemsRelation('d'))
	if v := feedInsert(4); v != 1 {
		t.Fatalf("first revision = %d, want 1", v)
	}
	mustFeed(t, d, itemsRelation('d')) // identical structure re-sent (PG re-sends periodically)
	if v := feedInsert(4); v != 1 {
		t.Fatalf("stable revision = %d, want 1", v)
	}
	changed := wireMessage('R', relPayload(itemsOID, "game", "items", 'd',
		relCol(FlagReplicaIdentity, "id", 23),
		relCol(0, "name", 25),
		relCol(0, "gold", 1700),
		relCol(0, "blob", 25),
		relCol(0, "extra", 25), // DDL: new column
	))
	mustFeedAt(t, d, "200", changed) // DDL takes effect at the new position (structure message positions monotonically increase in real WAL)
	if v := feedInsert(5); v != 2 {
		t.Fatalf("bumped revision = %d, want 2", v)
	}
}

// Protocol violations and drift are each reported as errors.
func TestDecoderProtocolErrors(t *testing.T) {
	t.Run("行消息在事务外", func(t *testing.T) {
		d := NewDecoder("s")
		if _, err := d.Feed(insertMsg(textDatum("1")), "100"); err == nil || !strings.Contains(err.Error(), "outside transaction") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("行消息先于 Relation", func(t *testing.T) {
		d := NewDecoder("s")
		mustFeed(t, d, beginMsg(1))
		_, err := d.Feed(insertMsg(textDatum("1")), "100")
		if err == nil || !strings.Contains(err.Error(), "before its relation message") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("事务内二次 Begin", func(t *testing.T) {
		d := NewDecoder("s")
		mustFeed(t, d, beginMsg(1))
		_, err := d.Feed(beginMsg(2), "100")
		if err == nil || !strings.Contains(err.Error(), "inside transaction") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("无 Begin 的 Commit", func(t *testing.T) {
		d := NewDecoder("s")
		_, err := d.Feed(commitMsg(1), "100")
		if err == nil || !strings.Contains(err.Error(), "without begin") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("未知消息类型", func(t *testing.T) {
		d := NewDecoder("s")
		_, err := d.Feed([]byte{'Z', 0, 1}, "100")
		if err == nil || !strings.Contains(err.Error(), "unknown pgoutput message type") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("空负载", func(t *testing.T) {
		d := NewDecoder("s")
		if _, err := d.Feed(nil, "100"); err == nil {
			t.Fatal("empty payload accepted")
		}
	})
	t.Run("元组列数与 Relation 不符", func(t *testing.T) {
		d := NewDecoder("s")
		mustFeed(t, d, itemsRelation('d'))
		mustFeed(t, d, beginMsg(1))
		_, err := d.Feed(insertMsg(textDatum("1")), "100") // 3 columns short
		if err == nil || !strings.Contains(err.Error(), "columns") {
			t.Fatalf("err = %v", err)
		}
	})
}

// Commit timestamp conversion: PG epoch microseconds -> Unix milliseconds (aligned with PG
// server time).
func TestDecoderCommitTimestamp(t *testing.T) {
	d := NewDecoder("s")
	mustFeed(t, d, itemsRelation('d'))
	mustFeed(t, d, beginMsg(1))
	mustFeed(t, d, insertMsg(textDatum("1"), textDatum("n"), textDatum("0"), nullDatum()))
	events := mustFeed(t, d, commitMsg(42))
	want := time.UnixMilli(1748736000000).UTC()
	got := time.UnixMilli(events[0].TsUnixMs).UTC()
	if !got.Equal(want) {
		t.Fatalf("commit ts = %v, want %v", got, want)
	}
	// Row image values are JSON-deserializable (RawMessage integrity on the contract surface).
	var row map[string]json.RawMessage
	if err := json.Unmarshal(mustJSON(t, events[0].After), &row); err != nil {
		t.Fatalf("after image not valid JSON object: %v", err)
	}
}

func mustJSON(t *testing.T, m map[string]json.RawMessage) []byte {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal image: %v", err)
	}
	return data
}

// Schema evolution history: DDL (structure change messages) -> versioned column-type mappings,
// recorded at message positions; At() returns the column set in effect at a transaction point in
// time -- recovery validation uses it to reject old events that reference columns from outside
// that point. Stream order equals real WAL order: v1 structure @100 -> v1 transaction (commit
// position 200) -> DDL -> v2 structure @500 -> v2 transaction (commit position 600).
func TestDecoderSchemaHistoryVersions(t *testing.T) {
	d := NewDecoder("s")
	// v1: three columns (id/name/gold), in effect at position 100.
	mustFeedAt(t, d, "100", wireMessage('R', relPayload(itemsOID, "game", "items", 'd',
		relCol(FlagReplicaIdentity, "id", 23), relCol(0, "name", 25), relCol(0, "gold", 1700))))
	mustFeedAt(t, d, "150", beginMsg(1))
	mustFeedAt(t, d, "180", insertMsg(textDatum("1"), textDatum("n"), textDatum("0")))
	ev1 := mustFeedAt(t, d, "200", commitMsg(200))
	if len(ev1) != 1 || ev1[0].SchemaVersion != 1 {
		t.Fatalf("v1 event revision = %+v, want 1", ev1)
	}
	// DDL adds column extra: v2 has four columns, in effect at position 500.
	mustFeedAt(t, d, "500", wireMessage('R', relPayload(itemsOID, "game", "items", 'd',
		relCol(FlagReplicaIdentity, "id", 23), relCol(0, "name", 25), relCol(0, "gold", 1700),
		relCol(0, "extra", 25))))
	mustFeedAt(t, d, "520", beginMsg(2))
	mustFeedAt(t, d, "550", insertMsg(textDatum("2"), textDatum("n"), textDatum("0"), textDatum("e")))
	ev2 := mustFeedAt(t, d, "600", commitMsg(600))
	if len(ev2) != 1 || ev2[0].SchemaVersion != 2 {
		t.Fatalf("v2 event revision = %+v, want 2", ev2)
	}

	h := d.SchemaHistory()
	if err := h.Validate(); err != nil {
		t.Fatalf("history validate: %v", err)
	}
	if got := len(h.Versions("game.items")); got != 2 {
		t.Fatalf("versions = %d, want 2", got)
	}
	// Query by transaction point in time: v1 event committed at 200 -> v1 column set (no extra);
	// v2 event committed at 600 -> v2 column set (with extra).
	v1, rev, found := h.At("game.items", ev1[0].Position.Value)
	if !found || rev != 1 || v1.HasColumn("extra") {
		t.Fatalf("At(v1 commit) = rev %d found %v cols %v", rev, found, v1.ColumnNames())
	}
	v2, rev, _ := h.At("game.items", ev2[0].Position.Value)
	if rev != 2 || !v2.HasColumn("extra") {
		t.Fatalf("At(v2 commit) = rev %d cols %v", rev, v2.ColumnNames())
	}
	// Versioned column-type mapping: the same column name can be type-compared across versions
	// (decimal wire OIDs).
	if v1.Columns[2].Type != "1700" || v2.Columns[3].Name != "extra" {
		t.Fatalf("column type mapping drift: %+v vs %+v", v1.Columns[2], v2.Columns[3])
	}
	// No version before the first one (no guessing): recovery validation is fail-closed.
	if _, _, found := h.At("game.items", "50"); found {
		t.Fatal("position before first version must not resolve")
	}

	// An old event's column set validates under the old version; an event referencing v2's new
	// column is rejected at the v1 point in time.
	if err := schema.ValidateColumns(v1, imageColumnNames(ev1[0].After)); err != nil {
		t.Fatalf("v1 event under v1 schema: %v", err)
	}
	if err := schema.ValidateColumns(v2, imageColumnNames(ev2[0].After)); err != nil {
		t.Fatalf("v2 event under v2 schema: %v", err)
	}
	if err := schema.ValidateColumns(v1, imageColumnNames(ev2[0].After)); err == nil {
		t.Fatal("v2 event validated under v1 schema must be rejected")
	}
}

// imageColumnNames extracts the row image key set (column names; the ColumnsMapped=true surface).
func imageColumnNames(image map[string]json.RawMessage) []string {
	names := make([]string, 0, len(image))
	for name := range image {
		names = append(names, name)
	}
	return names
}

// Transaction Begin position lifecycle: it must be cleared after Commit so a Relation outside a
// transaction with an unknown position cannot fall back to the stale Begin position of the
// "previous transaction".
//
// Scenario: inside transaction T1 (Begin LSN=100), a Relation (WALStart=0) is seen first -> recorded
// at T1's position; after Commit, another Relation arrives outside a transaction (WALStart=0/empty)
// -- it does not represent DDL from any started transaction, so cacheRelation should "skip (no
// guessing)" rather than reusing T1's 100.
func TestDecoderBeginLSNResetAfterCommit(t *testing.T) {
	d := NewDecoder("s")

	// T1: Begin(100) + Relation(position missing) + Insert + Commit.
	// A Relation inside a transaction is recorded at the Begin position 100.
	mustFeedAt(t, d, "100", beginMsg(1))
	mustFeedAt(t, d, "", itemsRelation('d')) // no position -> falls back to transaction Begin
	mustFeedAt(t, d, "", insertMsg(textDatum("1"), textDatum("n"), textDatum("0"), nullDatum()))
	mustFeedAt(t, d, "100", commitMsg(10))
	if _, _, found := d.SchemaHistory().At("game.items", "100"); !found {
		t.Fatal("relation in txn must be recorded at begin LSN")
	}
	// Relation outside a transaction (no Begin, structure changed): position unknown -> no
	// guessing, skip the record. An identical-structure re-send returns early via relationEqual
	// and never touches the stale Begin-position Record fallback path; only the structure-changed
	// variant genuinely covers the "Commit did not clear curBeginLSN" regression (the parent
	// commit reproduced a revision 2 "not after" stream break here).
	mustFeedAt(t, d, "", itemsRelationChanged('d'))
	// No new version: At still resolves only the single version at 100.
	vers := d.SchemaHistory().Versions("game.items")
	if len(vers) != 1 {
		t.Fatalf("versions = %d, want 1 (txn-outside relation must be skipped)", len(vers))
	}
}

// A Relation outside a transaction that carries a real WAL position (not 0/empty) should still be
// recorded normally (no reliance on the transaction Begin fallback), and the Commit clear must not
// hurt it.
func TestDecoderRelationWithOwnLSNOutsideTxn(t *testing.T) {
	d := NewDecoder("s")
	// No Begin; a Relation carrying position 200 directly: recorded normally at 200.
	mustFeedAt(t, d, "200", itemsRelation('d'))
	if _, _, found := d.SchemaHistory().At("game.items", "200"); !found {
		t.Fatal("relation with own LSN must be recorded")
	}
	if vers := d.SchemaHistory().Versions("game.items"); len(vers) != 1 {
		t.Fatalf("versions = %d, want 1", len(vers))
	}
}

// When a structure-changed Relation outside a transaction with an unknown position is skipped, it
// must not advance the global revision / relation cache: otherwise later DML produces
// SchemaVersion=2 while the history only covers revision 1, and recovery validation cannot resolve
// that version at its transaction point in time (breaking the fail-closed contract).
//
// Scenario: inside T1 (Begin=100), a Relation (4 columns) is seen -> recorded as revision 1@100;
// a structure-changed Relation is re-sent outside a transaction (5 columns, position missing) ->
// skipped (no guessing); DML inside T2 (4 columns, same structure as T1) -> must still produce
// a resolvable SchemaVersion=1.
func TestDecoderSkippedRelationDoesNotAdvanceRevision(t *testing.T) {
	d := NewDecoder("s")

	// T1: Begin(100) + Relation (4 columns) + Commit(100) -> revision 1 @100.
	mustFeedAt(t, d, "100", beginMsg(1))
	mustFeedAt(t, d, "", itemsRelation('d'))
	mustFeedAt(t, d, "100", commitMsg(10))
	if _, _, found := d.SchemaHistory().At("game.items", "100"); !found {
		t.Fatal("relation in txn must be recorded at begin LSN")
	}

	// Structure-changed Relation outside a transaction (no Begin, no position): skip, do not
	// advance state.
	mustFeedAt(t, d, "", itemsRelationChanged('d'))

	// A skipped structure change must not advance the revision / relation cache (fail-closed:
	// no guessing).
	if d.revision != 1 {
		t.Fatalf("revision = %d, want 1 (skipped relation must not advance)", d.revision)
	}
	if ent := d.relations[itemsOID]; ent == nil || ent.revision != 1 {
		t.Fatalf("cache revision = %+v, want 1 (skipped relation must not update cache)", ent)
	}

	// T2: the structure is still interpreted as T1's 4 columns, so DML must produce a resolvable
	// SchemaVersion=1.
	mustFeedAt(t, d, "200", beginMsg(2))
	mustFeedAt(t, d, "", insertMsg(textDatum("1"), textDatum("n"), textDatum("0"), nullDatum()))
	ev := mustFeedAt(t, d, "300", commitMsg(300))
	if len(ev) != 1 || ev[0].SchemaVersion != 1 {
		t.Fatalf("event = %+v, want 1 event with SchemaVersion 1", ev)
	}
	if len(d.SchemaHistory().Versions("game.items")) != 1 {
		t.Fatalf("versions = %d, want 1", len(d.SchemaHistory().Versions("game.items")))
	}
}
