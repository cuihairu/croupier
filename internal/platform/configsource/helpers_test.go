package configsource

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Covers the testable helpers (constructor validation / tableAllowed).

func TestNewDBSourceValidation(t *testing.T) {
	// missing driver → error
	_, err := newDBSource(map[string]interface{}{})
	assert.Error(t, err)

	// unsupported driver → error
	_, err = newDBSource(map[string]interface{}{"driver": "oracle"})
	assert.Error(t, err)

	// missing dsn → error
	_, err = newDBSource(map[string]interface{}{"driver": "mysql"})
	assert.Error(t, err)
}

func TestTableAllowed(t *testing.T) {
	s := &dbSource{}
	// empty → false
	assert.False(t, s.tableAllowed(""))
	// tables nil → allow everything
	assert.True(t, s.tableAllowed("any_table"))

	// tables populated → whitelist
	s2 := &dbSource{tables: map[string]struct{}{"config": {}, "settings": {}}}
	assert.True(t, s2.tableAllowed("config"))
	assert.False(t, s2.tableAllowed("other"))
}
