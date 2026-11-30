package pg

import (
	"strings"
	"testing"
)

// Defensive-arm coverage for decoder.go: parse error wrapping per message
// type, Type/Origin message skipping, commit point-event self-check failure,
// out-of-order schema history position error, the identity/column-difference
// branches of relationEqual, the null first column and unknown column shapes
// of tupleImage, and the bool 'f' branch of datumJSON.
//
// Honest skip: the json.Marshal(string) failure arm of datumJSON (317-318) —
// string serialization always succeeds, structurally unreachable.

func TestDecoderFeedParseErrorArms(t *testing.T) {
	cases := []struct {
		name, want string
		payload    []byte
	}{
		{"begin 截断", "pg: begin:", wireMessage('B', []byte("short"))},
		{"commit 截断", "pg: commit:", wireMessage('C', []byte("short"))},
		{"relation 截断", "pg: relation:", wireMessage('R', []byte("bad"))},
		{"insert 截断", "pg: insert:", wireMessage('I', []byte("abc"))},
		{"update 截断", "pg: update:", wireMessage('U', []byte("abc"))},
		{"delete 截断", "pg: delete:", wireMessage('D', []byte("abcde"))},
		{"truncate 截断", "pg: truncate:", wireMessage('T', []byte("abcd"))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := NewDecoder("s")
			if _, err := d.Feed(tc.payload, "100"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want prefix %q", err, tc.want)
			}
		})
	}
}

// Type/Origin/logical messages are unrelated to row changes and are skipped
// silently (181).
func TestDecoderSkipsTypeOriginMessages(t *testing.T) {
	d := NewDecoder("s")
	for _, typ := range []byte{'Y', 'O', 'M'} {
		events, err := d.Feed([]byte{typ}, "100")
		if err != nil || events != nil {
			t.Fatalf("Feed(%q) = %v, %v (want nil, nil)", typ, events, err)
		}
	}
}

// Commit point-event self-check failure: the first event produced by a
// decoder with an empty SourceID fails contract validation and surfaces as a
// defect of this package (138-139).
func TestDecoderCommitValidateRejectsMissingSourceID(t *testing.T) {
	d := NewDecoder("")
	mustFeed(t, d, wireMessage('R', relPayload(itemsOID, "game", "items", 'd',
		relCol(FlagReplicaIdentity, "id", 23))))
	mustFeed(t, d, beginMsg(1))
	mustFeed(t, d, insertMsg(textDatum("1")))
	_, err := d.Feed(commitMsg(10), "100")
	if err == nil || !strings.Contains(err.Error(), "decoded event 0") {
		t.Fatalf("commit validate err = %v", err)
	}
}

// Out-of-order schema history position: recording a new version of the same
// table at an earlier position is a fatal protocol error (345-346, wrapped
// by Feed at 148-149).
func TestDecoderHistoryRecordRejectsOutOfOrderLSN(t *testing.T) {
	d := NewDecoder("s")
	mustFeedAt(t, d, "200", itemsRelation('d'))
	_, err := d.Feed(itemsRelationChanged('d'), "100")
	if err == nil || !strings.Contains(err.Error(), "pg: relation game.items") {
		t.Fatalf("out-of-order record err = %v", err)
	}
}

// relationEqual identity difference (366-367): same OID and same column set
// but a changed ReplicaIdentity counts as a schema change and bumps the
// revision.
func TestDecoderRelationIdentityChangeBumpsRevision(t *testing.T) {
	d := NewDecoder("s")
	mustFeedAt(t, d, "100", itemsRelation('d'))
	mustFeedAt(t, d, "200", itemsRelation('f'))
	if d.revision != 2 {
		t.Fatalf("revision = %d, want 2 (identity change)", d.revision)
	}
	if vers := d.SchemaHistory().Versions("game.items"); len(vers) != 2 {
		t.Fatalf("versions = %d, want 2", len(vers))
	}
}

// relationEqual column difference (374-375): same column count but a changed
// column type OID counts as a schema change.
func TestDecoderColumnTypeChangeBumpsRevision(t *testing.T) {
	d := NewDecoder("s")
	mustFeedAt(t, d, "100", itemsRelation('d'))
	changed := wireMessage('R', relPayload(itemsOID, "game", "items", 'd',
		relCol(FlagReplicaIdentity, "id", 23),
		relCol(0, "name", 25),
		relCol(0, "gold", 23), // numeric → integer
		relCol(0, "blob", 25),
	))
	mustFeedAt(t, d, "200", changed)
	if d.revision != 2 {
		t.Fatalf("revision = %d, want 2 (column type change)", d.revision)
	}
}

// tupleImage defensive arms: null first column initializes the row image
// (254-255); unknown column shape is rejected (272-273).
func TestDecoderTupleImageDefensiveArms(t *testing.T) {
	d := NewDecoder("s")
	rel := &Relation{OID: 1, Schema: "g", Name: "t",
		Columns: []RelationColumn{{Name: "id", TypeOID: 23}}}

	img, err := d.tupleImage(rel, &Tuple{Columns: []TupleColumn{{Kind: tupleNull}}})
	if err != nil || string(img["id"]) != "null" {
		t.Fatalf("null-first image = %v, %v", img, err)
	}

	if _, err = d.tupleImage(rel, &Tuple{Columns: []TupleColumn{{Kind: 'x'}}}); err == nil ||
		!strings.Contains(err.Error(), "unknown tuple kind") {
		t.Fatalf("unknown kind err = %v", err)
	}
}

// The bool 'f' branch of datumJSON (307).
func TestDecoderDatumJSONFalseBool(t *testing.T) {
	v, err := datumJSON(boolTypeOID, []byte("f"))
	if err != nil || string(v) != "false" {
		t.Fatalf("bool f = %s, %v", v, err)
	}
}

// appendRow's old-image decode failure wrapping (223-224, wrapped by Feed's
// update path): the update key tuple column count does not match the
// Relation.
func TestDecoderUpdateOldTupleShapeMismatch(t *testing.T) {
	d := NewDecoder("s")
	mustFeed(t, d, itemsRelation('d'))
	mustFeed(t, d, beginMsg(1))
	_, err := d.Feed(updateKMsg(tupleData(textDatum("1")),
		tupleData(textDatum("1"), textDatum("n"), textDatum("0"), nullDatum())), "100")
	if err == nil || !strings.Contains(err.Error(), "pg: update") ||
		!strings.Contains(err.Error(), "tuple has 1 columns") {
		t.Fatalf("old tuple shape err = %v", err)
	}
}

// When a truncate message carries multiple OIDs, count them as the number of
// relations (covering the TruncatedRelations surface).
func TestDecoderTruncateCountsAllRelations(t *testing.T) {
	d := NewDecoder("s")
	payload := append(u32v(2), 0)
	payload = append(payload, u32v(itemsOID)...)
	payload = append(payload, u32v(2)...)
	mustFeed(t, d, wireMessage('T', payload))
	if d.TruncatedRelations != 2 {
		t.Fatalf("TruncatedRelations = %d, want 2", d.TruncatedRelations)
	}
}
