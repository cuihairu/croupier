package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/cuihairu/croupier/sdks/go/cmd/demo-game/fault"
)

// FaultRules serves the /fault/rules drill endpoint on the demo admin
// listener:
//
//	GET    /fault/rules  → {"rules":[...]} rule set with live counters
//	PUT    /fault/rules  → body {"rules":[...]} replaces the rule set
//	DELETE /fault/rules  → clears all rules
//
// Errors use the platform error shape ({"error","message"}); validation
// failures are 400. The listener is a demo-side admin surface (localhost by
// default) — no auth by design.
func FaultRules(c *fault.Controller) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeRules(w, c.Statuses())
		case http.MethodPut:
			var doc struct {
				Rules []fault.Rule `json:"rules"`
			}
			if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
				writeFaultError(w, http.StatusBadRequest, "validation_failed", "decode rules body: "+err.Error())
				return
			}
			if err := c.SetRules(doc.Rules); err != nil {
				writeFaultError(w, http.StatusBadRequest, "validation_failed", err.Error())
				return
			}
			writeRules(w, c.Statuses())
		case http.MethodDelete:
			c.Clear()
			writeRules(w, c.Statuses())
		default:
			writeFaultError(w, http.StatusMethodNotAllowed, "method_not_allowed", "use GET, PUT or DELETE on /fault/rules")
		}
	}
}

func writeRules(w http.ResponseWriter, rules []fault.RuleStatus) {
	if rules == nil {
		rules = []fault.RuleStatus{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"rules": rules})
}

func writeFaultError(w http.ResponseWriter, code int, errName, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": errName, "message": message})
}
