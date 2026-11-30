package assignment

// R52 coverage gap filled as part of the ARCH-019 migration from internal/api/assignment: both gate sides
//(the workaround was lifted after the BUG-035 domain closed on 2026-09-27)
//   - EnsureFunctionAssigned's svcCtx==nil guard -- nil means open by default,
//     and the guard must run before LoadAllAssignments (otherwise reading the
//     source of truth after assignmentsPath(nil) is meaningless).
//   - Source-of-truth read failures propagate -- malformed JSON triggers loadAssignments' Unmarshal error,
//     a direct assertion of the gate contract "no silent fail-open" (the gate.go file header comment promises:
//     file read failures propagate as errors, consistent with the List truth table).

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureFunctionAssigned_NilSvcCtxOpenByDefault(t *testing.T) {
	assert.NoError(t, EnsureFunctionAssigned(context.Background(), nil, "demo.echo", "demo", "prod"),
		"svcCtx 为 nil 应默认开放（守卫在读取真值之前）")
}

func TestEnsureFunctionAssigned_CorruptFilePropagatesError(t *testing.T) {
	svcCtx := newGateSvcCtx(t, t.TempDir())
	writeAssignments(t, svcCtx, "{not-json")

	err := EnsureFunctionAssigned(context.Background(), svcCtx, "demo.echo", "demo", "prod")
	require.Error(t, err, "assignments.json 损坏必须透传错误，不得静默 fail-open")
	assert.Contains(t, err.Error(), "invalid character",
		"应为 JSON 解析错误而非其他读取故障")
}
