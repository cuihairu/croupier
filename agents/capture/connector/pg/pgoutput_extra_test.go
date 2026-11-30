package pg

import (
	"strings"
	"testing"
)

// Defensive-arm coverage for the pgoutput parser: length guards for each message, unterminated cstrings,
// column-count overflow, truncation at each tuple stage, error wrapping on the K/O/N marker paths,
// and tupleSize's fallback to zero on malformed payloads.
//
// Honest skips: none - every arm in this file is a reachable error path (malformed payloads are built directly).

func TestParseRelationMalformedArms(t *testing.T) {
	// unterminated schema cstring (64-65 -> wrapping at 79-80)
	p := append(u32v(1), []byte("abcdefgh")...) // 12 bytes, no NUL
	if _, err := ParseRelation(p); err == nil {
		t.Fatal("unterminated schema accepted")
	} else if !contains(err, "relation schema") {
		t.Fatalf("schema err = %v", err)
	}

	// unterminated name cstring (82-83)
	p = append(append(u32v(1), cstr("s")...), []byte("abcde")...)
	if _, err := ParseRelation(p); err == nil || !contains(err, "relation name") {
		t.Fatalf("name err = %v", err)
	}

	// column-count overflow guard (89-90)
	p = append(u32v(1), cstr("s")...)
	p = append(p, cstr("t")...)
	p = append(p, 'd')
	p = append(p, u16v(0xFFFF)...)
	if _, err := ParseRelation(p); err == nil || !contains(err, "column count 65535 exceeds payload") {
		t.Fatalf("colcount err = %v", err)
	}

	// truncated column metadata (95-96)
	p = append(u32v(1), cstr("s")...)
	p = append(p, cstr("t")...)
	p = append(p, 'd')
	p = append(p, u16v(1)...)
	if _, err := ParseRelation(p); err == nil || !contains(err, "column 0 truncated") {
		t.Fatalf("col trunc err = %v", err)
	}

	// unterminated column-name cstring (100-101): needs >=6 bytes (past the off+6 truncation guard) and no NUL
	p = append(u32v(1), cstr("s")...)
	p = append(p, cstr("t")...)
	p = append(p, 'd')
	p = append(p, u16v(1)...)
	p = append(p, 0, 'a', 'b', 'c', 'd', 'e') // flags + 5 bytes of unterminated name
	if _, err := ParseRelation(p); err == nil || !contains(err, "column 0 name") {
		t.Fatalf("col name err = %v", err)
	}
}

func TestParseTupleMalformedArms(t *testing.T) {
	// payload shorter than 2 bytes (128-129)
	for _, p := range [][]byte{nil, {0}} {
		if _, err := ParseTuple(p); err == nil || !contains(err, "tuple payload too short") {
			t.Fatalf("short tuple err = %v (payload %v)", err, p)
		}
	}

	// truncated text-value length header (144-145)
	if _, err := ParseTuple(append(u16v(1), 't')); err == nil || !contains(err, "column 0 length truncated") {
		t.Fatalf("len trunc err = %v", err)
	}

	// truncated text-value data (149-150)
	p := append(u16v(1), 't')
	p = append(p, u32v(10)...)
	p = append(p, 'a', 'b')
	if _, err := ParseTuple(p); err == nil || !contains(err, "column 0 data truncated") {
		t.Fatalf("data trunc err = %v", err)
	}
}

func TestParseInsertArms(t *testing.T) {
	// payload shorter than 5 bytes (207-208)
	if _, err := ParseInsert([]byte("abc")); err == nil || !contains(err, "insert payload too short") {
		t.Fatalf("short insert err = %v", err)
	}

	// error wrapping for new-tuple parse failure (215-216)
	if _, err := ParseInsert(append(append(u32v(1), 'N'), 0)); err == nil || !contains(err, "insert tuple") {
		t.Fatalf("tuple err = %v", err)
	}
}

func TestParseUpdateArms(t *testing.T) {
	// payload shorter than 5 bytes (234-235)
	if _, err := ParseUpdate([]byte("abc")); err == nil || !contains(err, "update payload too short") {
		t.Fatalf("short update err = %v", err)
	}

	// 'K' key tuple parse failure (244-245): 1-byte payload is shorter than the 2-byte header
	if _, err := ParseUpdate(append(u32v(1), 'K', 0)); err == nil || !contains(err, "update key tuple") {
		t.Fatalf("key tuple err = %v", err)
	}

	// 'O' old tuple parse failure (256-257)
	if _, err := ParseUpdate(append(u32v(1), 'O', 0)); err == nil || !contains(err, "update old tuple") {
		t.Fatalf("old tuple err = %v", err)
	}

	// missing new-tuple 'N' marker after 'O' (261-262)
	noN := append(u32v(1), 'O')
	noN = append(noN, u16v(0)...)
	if _, err := ParseUpdate(noN); err == nil || !contains(err, "missing new-tuple") {
		t.Fatalf("missing N err = %v", err)
	}

	// new tuple parse failure (271-272)
	if _, err := ParseUpdate(append(append(u32v(1), 'N'), 0)); err == nil || !contains(err, "update new tuple") {
		t.Fatalf("new tuple err = %v", err)
	}
}

func TestParseDeleteArms(t *testing.T) {
	// payload shorter than 6 bytes (305-306)
	if _, err := ParseDelete([]byte("abcde")); err == nil || !contains(err, "delete payload too short") {
		t.Fatalf("short delete err = %v", err)
	}

	// old tuple parse failure (317-318)
	if _, err := ParseDelete(append(u32v(1), 'K', 0)); err == nil || !contains(err, "delete old tuple") {
		t.Fatalf("old tuple err = %v", err)
	}
}

func TestParseTruncateShort(t *testing.T) {
	if _, err := ParseTruncate([]byte("abcd")); err == nil || !contains(err, "truncate payload too short") {
		t.Fatalf("short truncate err = %v", err)
	}
}

func TestTupleSizeMalformedReturnsZero(t *testing.T) {
	// malformed payload -> ParseTuple error -> zero fallback (282-283)
	if got := tupleSize([]byte{0, 1}); got != 0 {
		t.Fatalf("tupleSize(bad) = %d, want 0", got)
	}
	// valid single text column -> 2-byte header + 1 kind + 4 len + n
	if got := tupleSize(tupleData(textDatum("hi"))); got != 2+1+4+2 {
		t.Fatalf("tupleSize = %d, want %d", got, 2+1+4+2)
	}
}

// contains asserts that an error string contains a substring (small helper shared by tests).
func contains(err error, sub string) bool {
	return err != nil && strings.Contains(err.Error(), sub)
}
