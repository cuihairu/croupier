// Package source is the capture-agent source layer (capture C1): it turns
// game-database change logs into a unified change-event stream (the
// ChangeSource Provider, design §3). MySQL binlog is C1's only built-in
// source; PostgreSQL logical replication is the C3 extension slot. The rule
// layer's three gates only accept ChangeEvent and stay decoupled from the
// source.
//
// This package imports no source drivers: the contract/position/idempotency/
// filtering logic is pure, so unit tests are dependency-free; source drivers
// are wrapped in the individual provider files (mysql.go imports go-mysql).
package source

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Op is the change operation (a closed set, extended as sources are added).
type Op string

const (
	OpInsert Op = "insert"
	OpUpdate Op = "update"
	OpDelete Op = "delete"
)

// ChangeEvent is the unified change event (the eleven fields of design §3.1;
// the wire contract is lowerCamelCase; proto conversion happens together with
// the C2 alert reporting — until then this is an in-process contract).
type ChangeEvent struct {
	SourceType string          `json:"sourceType"` // "mysql" | "postgres" (closed set)
	Database   string          `json:"database"`
	Table      string          `json:"table"`
	Op         Op              `json:"op"`
	BeforeJSON json.RawMessage `json:"beforeJson,omitempty"` // before image (present on update/delete)
	AfterJSON  json.RawMessage `json:"afterJson,omitempty"`  // after image (present on insert/update)
	GTID       string          `json:"gtid"`                 // native source position: MySQL GTID / PG LSN
	TxID       string          `json:"txId,omitempty"`       // transaction ID (empty when the transaction-metadata capability is missing)
	TxSeq      int64           `json:"txSeq,omitempty"`      // event sequence within the transaction, starting at 1
	TxEnd      bool            `json:"txEnd,omitempty"`      // marks the last event of the transaction
	Account    string          `json:"account,omitempty"`    // connection account (core of the lineage gate; unavailable on PG, degrades to empty)
	ClientAddr string          `json:"clientAddr,omitempty"` // best effort
	TsUnixMs   int64           `json:"tsUnixMs"`
	ServerID   string          `json:"serverId,omitempty"` // source instance identity (multi-instance routing)
}

// IDempotencyKey is built from GTID + database.table + row locator + operation.
// The row locator is a SHA-256 of the row-image content (a hash over the
// before+after concatenation; with FULL row image it uniquely identifies that
// row for that change). The design's "primary key" is realized here as a
// rowHash — no schema cache is consulted for primary-key columns (the C1
// boundary).
func (e *ChangeEvent) IDempotencyKey() string {
	sum := sha256.Sum256(append(append([]byte{}, e.BeforeJSON...), e.AfterJSON...))
	return fmt.Sprintf("%s|%s.%s|%s|%s", e.GTID, e.Database, e.Table, hex.EncodeToString(sum[:8]), e.Op)
}

// MatchesTable reports whether the event hits the subscription allowlist
// (exact database.table match; only item-related tables are subscribed,
// controlling both noise and bandwidth). An empty allowlist = subscribe to
// everything (for tests; production configuration must list tables
// explicitly).
func (e *ChangeEvent) MatchesTable(tables map[string]bool) bool {
	if len(tables) == 0 {
		return true
	}
	return tables[e.Database+"."+e.Table]
}
