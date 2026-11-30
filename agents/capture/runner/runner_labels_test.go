package runner

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/agents/capture/source"
)

// Capture scope and connector capability self-report labels (publish validation moved server-side:
// dependency/capability-aware lint data source; captureGatesRevision shares the channel with zero proto).
func TestBuildPayloadCarriesTablesAndCapabilities(t *testing.T) {
	r := New(testConfig(t, true), nil)
	req, err := r.buildPayload(context.Background())
	if err != nil {
		t.Fatalf("buildPayload: %v", err)
	}
	if got := req.Labels["captureTables"]; got != "game.items" {
		t.Fatalf("captureTables = %q, want game.items", got)
	}
	// MySQL has after-image, transaction metadata and resumable checkpoints; transaction boundaries are filled in by the pump at commit time.
	if got := req.Labels["captureConnectorCapabilities"]; got != "afterImage,transactionMetadata,resumableCheckpoint" {
		t.Fatalf("captureConnectorCapabilities = %q", got)
	}
}

func TestBuildPayloadMultiTableSorted(t *testing.T) {
	cfg := testConfig(t, true)
	cfg.Capture.MySQL.Tables = map[string]bool{"game.ledger": true, "game.items": true, "game.wallet": true}
	r := New(cfg, nil)
	req, err := r.buildPayload(context.Background())
	if err != nil {
		t.Fatalf("buildPayload: %v", err)
	}
	if got := req.Labels["captureTables"]; got != "game.items,game.ledger,game.wallet" {
		t.Fatalf("captureTables = %q, want sorted join", got)
	}
}

func TestBuildPayloadOmitsScopeLabelsWhenCaptureDisabled(t *testing.T) {
	r := New(testConfig(t, false), nil)
	req, err := r.buildPayload(context.Background())
	if err != nil {
		t.Fatalf("buildPayload: %v", err)
	}
	if _, ok := req.Labels["captureTables"]; ok {
		t.Fatalf("disabled capture must omit captureTables: %v", req.Labels)
	}
	if _, ok := req.Labels["captureConnectorCapabilities"]; ok {
		t.Fatalf("disabled capture must omit capabilities label: %v", req.Labels)
	}
}

// Composition self-check fallback for capability declarations: declaring snapshot
// requires resumableCheckpoint — MySQL self-reports no snapshot, so this locks in
// that MySQLCapabilities does not violate the composition constraint.
func TestMySQLCapabilitiesSelfConsistent(t *testing.T) {
	caps := source.MySQLCapabilities()
	if err := caps.Validate(); err != nil {
		t.Fatalf("MySQLCapabilities invalid: %v", err)
	}
	if !caps.AfterImage || !caps.TransactionMetadata || !caps.ResumableCheckpoint {
		t.Fatalf("MySQLCapabilities lost baseline facts: %+v", caps)
	}
	if caps.Snapshot || caps.Pushdown || caps.BeforeImage {
		t.Fatalf("MySQLCapabilities overstates: %+v", caps)
	}
}
