package batchops

// Policy carries the draft dispatch constants the GAME-011 review recommends
// (D1: 5,000-object cap, §4.3 threshold table). Every value is parameterized:
// D1–D6 are unsigned, so nothing here is a shipped default — the approved
// half decides the numbers and their config surface.
type Policy struct {
	// MaxObjects is the per-batch object cap (review D1 draft: 5,000; larger
	// lists decompose into independently approved batches).
	MaxObjects int
	// ConsecutiveFailuresPause: consecutive failure-class terminals
	// (failed + blocked, §4.3 numerator semantics) before pausing. Draft: 10.
	ConsecutiveFailuresPause int
	// TotalFailureRatePause: failure-class terminals / evaluated terminals
	// above which the batch pauses. Draft: 0.20 (20%).
	TotalFailureRatePause float64
	// RateMinDenominator is the minimum evaluated-terminal count before the
	// rate threshold engages. Draft interpretation for sign-off: without a
	// floor, the first failure of a small batch is 100% and the rate rule
	// fires before the consecutive rule can mean anything. Draft: 10.
	RateMinDenominator int
	// ImmediatePauseErrorCodes: error codes that pause the whole batch
	// immediately (§4.3 row 1: parameter/permission/contract conflict).
	ImmediatePauseErrorCodes []string
}

// DefaultPolicy returns the review's draft recommendations. Not a shipped
// configuration — see the package doc boundary.
func DefaultPolicy() Policy {
	return Policy{
		MaxObjects:               5000,
		ConsecutiveFailuresPause: 10,
		TotalFailureRatePause:    0.20,
		RateMinDenominator:       10,
		ImmediatePauseErrorCodes: []string{
			"param_conflict",
			"permission_denied",
			"contract_conflict",
		},
	}
}

// immediatePause reports whether an outcome's error code is in the
// immediate-pause class.
func (p Policy) immediatePause(errorCode string) bool {
	for _, code := range p.ImmediatePauseErrorCodes {
		if code == errorCode {
			return true
		}
	}
	return false
}
