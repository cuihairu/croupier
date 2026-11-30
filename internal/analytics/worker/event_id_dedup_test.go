package worker

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DATA-017: stable event IDs. When the producer does not carry an event_id, the worker derives a
// deterministic UUIDv5 from the payload fingerprint (previously a random UUID -- redelivery/resubmission could not converge on the ClickHouse natural key).

// rowEventID extracts the event_id column of the just-appended row (insertEventsSQL column 11, index 10).
func rowEventID(t *testing.T, w *Worker, rowIdx int) string {
	t.Helper()
	batch, ok := w.eventBatch.(*mockBatch)
	require.True(t, ok, "eventBatch type %T, want *mockBatch", w.eventBatch)
	require.Greater(t, len(batch.rows), rowIdx)
	row, ok := batch.rows[rowIdx].([]any)
	require.True(t, ok, "row type %T, want []any", batch.rows[rowIdx])
	id, ok := row[10].(string)
	require.True(t, ok, "event_id column type %T, want string", row[10])
	return id
}

func sampleEventPayload() map[string]any {
	return map[string]any{
		"game_id": "g", "env": "prod", "ts": "2026-11-26T03:02:55Z",
		"event": "login", "user_id": "u1", "session_id": "s1",
		"props": map[string]any{"b": 2, "a": "x"},
	}
}

// TestDeriveEventID_DeterministicAcrossRestarts: the same payload (reparsed/resubmitted/
// replayed after a process restart) must yield the same id -- pure function, no in-memory state.
func TestDeriveEventID_DeterministicAcrossRestarts(t *testing.T) {
	first := deriveEventID(sampleEventPayload())
	assert.True(t, isUUID(first))
	for i := 0; i < 3; i++ {
		again := deriveEventID(sampleEventPayload())
		assert.Equal(t, first, again, "identical payload must derive identical id")
	}

	// any differing content field -> a different id (distinct events are not merged by mistake).
	other := sampleEventPayload()
	other["user_id"] = "u2"
	assert.NotEqual(t, first, deriveEventID(other))

	other = sampleEventPayload()
	other["props"] = map[string]any{"b": 2, "a": "y"}
	assert.NotEqual(t, first, deriveEventID(other))

	// different props key order but same content -> the same id (canonical JSON sorts keys).
	reordered := sampleEventPayload()
	reordered["props"] = map[string]any{"a": "x", "b": 2}
	assert.Equal(t, first, deriveEventID(reordered))
}

// TestDeriveEventID_FoldsClientID: a non-UUID client event_id is folded into the fingerprint and remains stable
// (the old implementation generated a random id for this shape, breaking dedup).
func TestDeriveEventID_FoldsClientID(t *testing.T) {
	m := sampleEventPayload()
	m["event_id"] = "producer-abc-1"
	a := deriveEventID(m)
	assert.True(t, isUUID(a))
	assert.Equal(t, a, deriveEventID(m))

	m["event_id"] = "producer-abc-2"
	assert.NotEqual(t, a, deriveEventID(m))
}

// TestInsertEvent_KeepsClientUUID: when the client provides a valid UUID, it is stored as-is.
func TestInsertEvent_KeepsClientUUID(t *testing.T) {
	w, _ := testWorker(t)
	clientID := "11111111-2222-3333-4444-555555555555"
	m := sampleEventPayload()
	m["event_id"] = clientID
	require.NoError(t, w.insertEvent(t.Context(), m, "1-1"))
	assert.Equal(t, clientID, rowEventID(t, w, 0))
}

// TestInsertEvent_MissingIDDeterministicAcrossRedelivery: a payload without event_id inserted once each via two
// independent worker instances (simulating a restart) yields identical row event_ids --
// the convergence basis for the crash-after-Send/before-ACK redelivery scenario.
func TestInsertEvent_MissingIDDeterministicAcrossRedelivery(t *testing.T) {
	payload := sampleEventPayload()

	w1, _ := testWorker(t)
	require.NoError(t, w1.insertEvent(t.Context(), payload, "1-1"))
	id1 := rowEventID(t, w1, 0)

	w2, _ := testWorker(t)
	require.NoError(t, w2.insertEvent(t.Context(), payload, "1-1"))
	id2 := rowEventID(t, w2, 0)

	assert.Equal(t, id1, id2, "redelivered identical payload must map to one natural key")
	assert.True(t, isUUID(id1))
}

// isUUID checks for a valid UUID (the worker's column constraint).
func isUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}

// DATA-018: exact amount parsing -- json.Number is parsed digit-for-digit with ParseUint (no float64 round-trip),
// fractional/negative/zero/out-of-range values are rejected to the dead letter; legacy float64 must be a positive integer in range.
func TestAmountCentsUint64_Exact(t *testing.T) {
	cases := []struct {
		name    string
		in      map[string]any
		want    uint64
		wantErr bool
	}{
		{name: "json number exact", in: map[string]any{"amount_cents": json.Number("123")}, want: 123},
		{name: "big integer beyond float64", in: map[string]any{"amount_cents": json.Number("9007199254740993")}, want: 9007199254740993},
		{name: "fractional json number", in: map[string]any{"amount_cents": json.Number("10.5")}, wantErr: true},
		{name: "negative json number", in: map[string]any{"amount_cents": json.Number("-5")}, wantErr: true},
		{name: "zero json number", in: map[string]any{"amount_cents": json.Number("0")}, wantErr: true},
		{name: "overflow json number", in: map[string]any{"amount_cents": json.Number("99999999999999999999")}, wantErr: true},
		{name: "legacy integral float", in: map[string]any{"amount_cents": float64(7)}, want: 7},
		{name: "legacy fractional float", in: map[string]any{"amount_cents": float64(10.5)}, wantErr: true},
		{name: "legacy negative float", in: map[string]any{"amount_cents": float64(-5)}, wantErr: true},
		{name: "float beyond uint64", in: map[string]any{"amount_cents": float64(2e63)}, wantErr: true},
		{name: "int", in: map[string]any{"amount_cents": 3}, want: 3},
		{name: "string rejected", in: map[string]any{"amount_cents": "100"}, wantErr: true},
		{name: "missing rejected", in: map[string]any{}, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := amountCentsUint64(c.in)
			if c.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}

// TestInsertPayment_ExactAmountRoundTrip: a 2^53+1 amount is decoded via UseNumber and stored digit-for-digit
// after exact parsing (the old implementation via float64 had distorted it to 9007199254740992).
func TestInsertPayment_ExactAmountRoundTrip(t *testing.T) {
	w, _ := testWorker(t)
	payload := map[string]any{
		"ts": "2026-11-26T03:02:55Z", "game_id": "g", "env": "prod",
		"user_id": "u1", "order_id": "o1", "currency": "USD", "status": "success",
		"amount_cents": json.Number("9007199254740993"),
	}
	require.NoError(t, w.insertPayment(t.Context(), payload, "1-1"))
	batch, ok := w.paymentBatch.(*mockBatch)
	require.True(t, ok, "paymentBatch type %T", w.paymentBatch)
	require.Len(t, batch.rows, 1)
	row, ok := batch.rows[0].([]any)
	require.True(t, ok, "row type %T", batch.rows[0])
	// insertPaymentsSQL column 6 (index 5) is amount_cents.
	assert.Equal(t, uint64(9007199254740993), row[5], "amount must round-trip digit-for-digit")
}
