package provision

// Additional TfexecRunner tests for runner.go: error paths that do not need a real terraform binary -
// newTF early exit when workDir is missing (Init/Apply/Destroy states) and Apply's variable
// assembly branches (bad numeric variable fails before execution, string variable uses HCL quoting).

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTfexecRunnerNewTFErrorsBeforeExec(t *testing.T) {
	r := NewTfexecRunner("/does/not/exist/tf")
	require.Equal(t, "/does/not/exist/tf", r.ExecPath)

	missing := "no-such-workdir"
	ctx := context.Background()

	require.ErrorContains(t, r.Init(ctx, missing), "new terraform in "+missing)
	_, err := r.Apply(ctx, missing, nil)
	require.ErrorContains(t, err, "new terraform in "+missing)
	require.ErrorContains(t, r.Destroy(ctx, missing), "new terraform in "+missing)
}

func TestTfexecRunnerApplyVarAssignmentBeforeExec(t *testing.T) {
	// Valid workDir (tfexec construction does not validate the binary) -> variable assembly first, then failure at execution.
	r := NewTfexecRunner("/does/not/exist/tf")
	ctx := context.Background()
	dir := t.TempDir()

	// Bad numeric variable: fails before the binary is invoked.
	_, err := r.Apply(ctx, dir, map[string]string{"count": "not-a-number"})
	require.ErrorContains(t, err, "var count")
	require.ErrorContains(t, err, "must be a number")

	// Valid variables (bare numeric value + HCL-quoted string) -> execution fails (binary missing).
	_, err = r.Apply(ctx, dir, map[string]string{"count": "3", "region": "us-east-1"})
	require.ErrorContains(t, err, "apply in "+dir)
}

func TestTFVarAssignmentShapes(t *testing.T) {
	// Numeric variables stay as bare HCL numbers.
	got, err := tfVarAssignment("disk_size", "40")
	require.NoError(t, err)
	require.Equal(t, "disk_size=40", got)

	// Bad numeric variable.
	_, err = tfVarAssignment("count", "2x")
	require.Error(t, err)

	// String variables always use strconv.Quote (safe for multi-line / # comments).
	got, err = tfVarAssignment("user_data", "line1\n# comment")
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(got, `user_data="`))
	require.NotContains(t, got, "\n")
}
