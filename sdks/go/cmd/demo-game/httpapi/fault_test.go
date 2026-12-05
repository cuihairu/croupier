package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/fault"
)

func TestFaultRulesEndpointRoundTrip(t *testing.T) {
	c := fault.NewController()
	h := FaultRules(c)

	// GET on empty controller.
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/fault/rules", nil))
	if rec.Code != 200 {
		t.Fatalf("GET empty: %d %s", rec.Code, rec.Body.String())
	}
	var doc struct {
		Rules []fault.RuleStatus `json:"rules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Rules) != 0 {
		t.Fatalf("empty controller must list no rules: %s", rec.Body.String())
	}

	// PUT a valid rule set.
	body := `{"rules":[{"id":"r1","functionId":"player.recharge","mode":"error","errorCode":"drill","everyN":2},{"id":"r2","functionId":"*","mode":"partial_success","itemPrefix":"9"}]}`
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPut, "/fault/rules", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Rules) != 2 || doc.Rules[0].ID != "r1" || doc.Rules[0].ErrorCode != "drill" {
		t.Fatalf("PUT echo wrong: %s", rec.Body.String())
	}

	// The rule set is live: Wrap through the same controller faults every
	// 2nd call.
	wrapped := c.Wrap("player.recharge", func(context.Context, []byte) ([]byte, error) { return nil, nil })
	if _, err := wrapped(context.Background(), []byte(`{}`)); err != nil {
		t.Fatalf("call 1 must pass: %v", err)
	}
	if _, err := wrapped(context.Background(), []byte(`{}`)); err == nil {
		t.Fatal("call 2 must fault")
	}

	// GET reflects counters.
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/fault/rules", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Rules[0].Matched != 2 || doc.Rules[0].Faulted != 1 {
		t.Fatalf("counters wrong: %+v", doc.Rules[0])
	}

	// DELETE clears.
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodDelete, "/fault/rules", nil))
	if rec.Code != 200 {
		t.Fatalf("DELETE: %d", rec.Code)
	}
	if got := len(c.Statuses()); got != 0 {
		t.Fatalf("DELETE must clear: %d", got)
	}
}

func TestFaultRulesEndpointValidationAndMethods(t *testing.T) {
	c := fault.NewController()
	h := FaultRules(c)

	// PUT an invalid rule → 400, previous set kept.
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPut, "/fault/rules", strings.NewReader(`{"rules":[{"functionId":"","mode":"error"}]}`)))
	if rec.Code != 400 {
		t.Fatalf("invalid PUT must 400: %d", rec.Code)
	}
	var errDoc struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errDoc); err != nil {
		t.Fatal(err)
	}
	if errDoc.Error != "validation_failed" || errDoc.Message == "" {
		t.Fatalf("error shape wrong: %s", rec.Body.String())
	}

	// Malformed JSON → 400.
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPut, "/fault/rules", strings.NewReader(`not-json`)))
	if rec.Code != 400 {
		t.Fatalf("malformed PUT must 400: %d", rec.Code)
	}

	// Unsupported method → 405.
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/fault/rules", strings.NewReader(`{}`)))
	if rec.Code != 405 {
		t.Fatalf("POST must 405: %d", rec.Code)
	}
}
