// Package cdc provides database-agnostic change event, source connector,
// checkpoint and capability contracts. It intentionally contains no product
// policy or database-driver dependency.
package cdc

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Operation is a change operation (closed set, same semantics as source.Op; a separate type keeps the connector contract
// from depending back on the source package -- the source.MySQL adapter does the mapping in the P0 batch).
type Operation string

const (
	OpInsert Operation = "insert"
	OpUpdate Operation = "update"
	OpDelete Operation = "delete"
)

// Valid reports whether the operation is in the closed set.
func (o Operation) Valid() bool {
	switch o {
	case OpInsert, OpUpdate, OpDelete:
		return true
	}
	return false
}

// Position is an opaque source offset such as a GTID set, LSN, SCN, or token.
// The contract stores the source-native value without interpreting advancement.
type Position struct {
	Kind  string `json:"kind"`  // "gtid" | "lsn" | "scn" | "token" (closed set, extended per source)
	Value string `json:"value"` // Source-native position string (GTID set / decimal LSN / custom token)
}

// Valid reports whether the position kind is in the closed set.
func (p Position) Valid() bool {
	switch p.Kind {
	case "gtid", "lsn", "scn", "token":
		return true
	}
	return false
}

// String returns the checkpoint persistence form (kind:value; empty position = empty string).
func (p Position) String() string {
	if p.Kind == "" && p.Value == "" {
		return ""
	}
	return p.Kind + ":" + p.Value
}

// ParsePosition restores a position from a checkpoint string (the inverse of String).
func ParsePosition(s string) (Position, error) {
	if s == "" {
		return Position{}, nil
	}
	kind, value, ok := strings.Cut(s, ":")
	if !ok || kind == "" {
		return Position{}, fmt.Errorf("connector: malformed position %q", s)
	}
	p := Position{Kind: kind, Value: value}
	if !p.Valid() {
		return Position{}, fmt.Errorf("connector: unknown position kind %q", kind)
	}
	return p, nil
}

// TxInfo is transaction metadata (zero value when the transactionMetadata capability is insufficient -- no fabrication).
type TxInfo struct {
	ID  string `json:"id,omitempty"`  // Source-native transaction identifier, when available.
	Seq int64  `json:"seq,omitempty"` // Position within the transaction, when available.
	End bool   `json:"end,omitempty"` // True only on the final event in a transaction.
}

// ChangeEvent is a normalized row-level change from a source connector.
//
// Capability differences must be expressed; missing information must not be fabricated (user red line):
//   - Unavailable Before/After = nil (not an empty map or a zero-value row); the capability declaration is the source of truth.
//   - When ColumnsMapped=false, row-image keys are source-provided positional indexes ("0", "1", ...).
type ChangeEvent struct {
	ID            string                     `json:"id,omitempty"`      // Stable event identity, assigned by a journal if absent.
	SourceID      string                     `json:"sourceId"`          // Data source identifier (aligned with policy scope)
	SourceType    string                     `json:"sourceType"`        // "mysql" | "postgres" | ... (closed set, extended per implementation)
	Database      string                     `json:"database"`          // Database / schema
	Table         string                     `json:"table"`             // Table name (without the database prefix; QualifiedTable() joins it)
	Operation     Operation                  `json:"operation"`         // insert/update/delete closed set
	Before        map[string]json.RawMessage `json:"before,omitempty"`  // Before image (nil when capability insufficient)
	After         map[string]json.RawMessage `json:"after,omitempty"`   // After image (nil when capability insufficient)
	ColumnsMapped bool                       `json:"columnsMapped"`     // Whether row-image keys are column names (false = positional indexes)
	Key           []string                   `json:"key,omitempty"`     // Primary or correlation key columns, when available.
	Tx            TxInfo                     `json:"tx,omitempty"`      // Transaction metadata (zero value when capability insufficient)
	Position      Position                   `json:"position"`          // This event's position
	SchemaVersion int64                      `json:"schemaVersion"`     // Source table schema version (for DDL drift detection; filled when available)
	Account       string                     `json:"account,omitempty"` // Connection account (lineage; best effort on MySQL, empty when unavailable on PG)
	TsUnixMs      int64                      `json:"tsUnixMs"`
}

// QualifiedTable returns the database-qualified table name.
func (e *ChangeEvent) QualifiedTable() string {
	return e.Database + "." + e.Table
}

// Validate performs an event self-check (the contract's minimum gate; consumers may add rule-level validation on top):
// identity / operation closed set / valid position; an update with both images empty is undetectable, so the contract layer rejects it directly --
// this is the converse of "express capability differences, do not fabricate" (claiming an update with no images at all is
// an implementation defect, not missing data). A missing single image for insert/delete is legal (nil when capability insufficient).
func (e *ChangeEvent) Validate() error {
	if e.SourceID == "" || e.SourceType == "" {
		return fmt.Errorf("connector: event missing source identity")
	}
	if e.Database == "" || e.Table == "" {
		return fmt.Errorf("connector: event missing table identity")
	}
	if !e.Operation.Valid() {
		return fmt.Errorf("connector: unknown operation %q", e.Operation)
	}
	if !e.Position.Valid() {
		return fmt.Errorf("connector: event position kind %q invalid", e.Position.Kind)
	}
	if e.TsUnixMs <= 0 {
		return fmt.Errorf("connector: event timestamp missing")
	}
	if e.Operation == OpUpdate && len(e.Before) == 0 && len(e.After) == 0 {
		return fmt.Errorf("connector: update event has neither before nor after image")
	}
	return nil
}
