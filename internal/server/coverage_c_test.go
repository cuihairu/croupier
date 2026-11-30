package server

// Batch C coverage fill-in (control_handler.go):
//   - SetSDKVersionMinimums: empty-map early return and blank key/value filter branches;
//   - runContractRemovalSweep: sweep returning an error (Error log branch) and
//     finalized>0 (Info log branch) -- driven by injecting a stub contract service
//     via registry.SetContractService (in production it is the db registration surface), deterministic with no timing.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/stretchr/testify/require"
)

// SetSDKVersionMinimums edges: an empty map returns directly (does not overwrite the existing config); entries
// with blank keys/values are filtered; valid keys are normalized to lowercase and values trimmed.
func TestCoverageC_SetSDKVersionMinimums_Edges(t *testing.T) {
	svc := newTestControlService()

	// empty input: early return, field stays nil
	svc.SetSDKVersionMinimums(nil)
	require.Nil(t, svc.sdkVersionMinimums)
	svc.SetSDKVersionMinimums(map[string]string{})
	require.Nil(t, svc.sdkVersionMinimums)

	// all-blank entries are filtered by continue; valid entries are normalized and kept
	svc.SetSDKVersionMinimums(map[string]string{
		"  ": "",        // both key and value blank: filtered
		"GO": " 0.4.0 ", // key lowercased, value trimmed
		"js": "   ",     // blank value: filtered
	})
	require.Equal(t, map[string]string{"go": "0.4.0"}, svc.sdkVersionMinimums)
}

// stubContractMaterializerC implements only the behavior branches of FinalizeExpiredContractRemovals;
// the other methods are signature placeholders (never reached on the sweep path).
type stubContractMaterializerC struct {
	finalized int
	err       error
}

func (s *stubContractMaterializerC) RebuildContractFromFunctionMeta(context.Context, string, string, string, spec.FunctionContractInput) error {
	return nil
}

func (s *stubContractMaterializerC) RemoveFunctionContract(context.Context, string, string, string) (string, error) {
	return "", nil
}

func (s *stubContractMaterializerC) MarkContractRemovalPending(context.Context, string, string, string) error {
	return nil
}

func (s *stubContractMaterializerC) FinalizeExpiredContractRemovals(context.Context, time.Duration) (int, error) {
	return s.finalized, s.err
}

func (s *stubContractMaterializerC) RebuildResourceCapability(context.Context, string, string, string) error {
	return nil
}

func (s *stubContractMaterializerC) RebuildProposalsForResource(context.Context, string, string, string) error {
	return nil
}

func (s *stubContractMaterializerC) RebuildProposalForFunction(context.Context, string, string, string) error {
	return nil
}

func (s *stubContractMaterializerC) RegenerateContractTemplates(context.Context, string, string) error {
	return nil
}

// sweep returns an error: the Error log branch (must not panic -- failures are only logged and the loop continues).
func TestCoverageC_RunContractRemovalSweep_SweepError(t *testing.T) {
	svc := newTestControlService()
	svc.registry.SetContractService(&stubContractMaterializerC{err: errors.New("coverage: sweep refused")})

	require.NotPanics(t, func() { svc.runContractRemovalSweep() })
}

// the sweep finalized contracts whose removal grace period expired: the finalized>0 Info log branch.
func TestCoverageC_RunContractRemovalSweep_FinalizedPositive(t *testing.T) {
	svc := newTestControlService()
	svc.registry.SetContractService(&stubContractMaterializerC{finalized: 3})

	require.NotPanics(t, func() { svc.runContractRemovalSweep() })
}
