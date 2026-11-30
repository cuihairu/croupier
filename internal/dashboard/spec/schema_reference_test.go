package spec

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// SUI-008 acceptance: schema references that cannot be inlined explicitly enter
// needs-review, replacing the old silent collapse of missing/circular refs into anonymous objects (external refs kept, no signal) - diagnostics carry the raw pointer and boundary reason.
func TestSchemaReferenceUnresolvedDiagnostic(t *testing.T) {
	d := SchemaReferenceUnresolvedDiagnostic("#/components/schemas/Missing", "missing target in the document")
	assert.Equal(t, DiagSchemaReferenceUnresolved, d.Code)
	assert.Equal(t, SeverityWarning, d.Severity)
	assert.Equal(t, "#/components/schemas/Missing", d.Field)
	assert.True(t, strings.Contains(d.Message, "#/components/schemas/Missing"))
	assert.True(t, strings.Contains(d.Message, "missing target in the document"))
}
