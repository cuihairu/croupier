package svc

import (
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
)

// The duplicate-registration panic branch of registerSvcMigrations: init already registers all
// migrations at package load; clearing the global registry and re-registering restores the scene (normal path), and registering again makes the first version number
// collide → SetGlobalMigrations stops at the error and leaves global state unchanged → the panic branch runs.
// At test end the global registry equals the post-init state and does not break later cases (this case runs sequentially,
// while parallel cases are parked in t.Parallel(); the two never interleave).
func TestRegisterSvcMigrations_PanicsOnDuplicateRegistration(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations() // restore global registrations (normal path covers it again)
	assert.PanicsWithValue(t,
		"svc: register goose go migrations: go migration with version 2 already registered",
		registerSvcMigrations,
	)
}
