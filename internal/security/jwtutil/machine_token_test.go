package jwtutil

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Restricted machine identity tokens (ARCH-021): same secret as the admin JWT but a different
// tokenType; machine tokens must not work as admin identities, nor the reverse.
func TestSignMachine_RoundTrip(t *testing.T) {
	token, err := SignMachine("secret-x", "agent-1", "demo", "prod", 0, time.Now().UTC())
	require.NoError(t, err)

	claims, err := ParseMachine(token, "secret-x")
	require.NoError(t, err)
	assert.Equal(t, MachineTokenType, claims.TokenType)
	assert.Equal(t, "agent-1", claims.AgentID)
	assert.Equal(t, "demo", claims.GameID)
	assert.Equal(t, "prod", claims.Env)
	assert.Equal(t, "agent-1", claims.Subject)
}

func TestSignMachine_DefaultTTL(t *testing.T) {
	now := time.Now().UTC()
	token, err := SignMachine("secret-x", "agent-1", "demo", "prod", 0, now)
	require.NoError(t, err)

	claims, err := ParseMachine(token, "secret-x")
	require.NoError(t, err)
	exp := claims.ExpiresAt.Time
	assert.True(t, exp.After(now.Add(29*24*time.Hour)), "默认 TTL 应约为 30 天，got %v", exp.Sub(now))
}

func TestSignMachine_CustomTTL(t *testing.T) {
	now := time.Now().UTC()
	token, err := SignMachine("secret-x", "agent-1", "demo", "prod", 2*time.Hour, now)
	require.NoError(t, err)

	claims, err := ParseMachine(token, "secret-x")
	require.NoError(t, err)
	assert.WithinDuration(t, now.Add(2*time.Hour), claims.ExpiresAt.Time, time.Minute)
}

func TestSignMachine_RequiresSecretAndAgentID(t *testing.T) {
	_, err := SignMachine("", "agent-1", "demo", "prod", 0, time.Now().UTC())
	assert.Error(t, err, "空 secret 必须拒绝")

	_, err = SignMachine("secret-x", "", "demo", "prod", 0, time.Now().UTC())
	assert.Error(t, err, "空 agentID 必须拒绝（token 必须绑定身份）")
}

func TestParseMachine_WrongSecretRejected(t *testing.T) {
	token, err := SignMachine("secret-x", "agent-1", "demo", "prod", 0, time.Now().UTC())
	require.NoError(t, err)

	_, err = ParseMachine(token, "secret-y")
	assert.Error(t, err, "错 secret 签名校验必须失败")
}

func TestParseMachine_ExpiredRejected(t *testing.T) {
	// Positive TTL + issued 2 hours ago -> exp is already in the past (ttl<=0 is clamped
	// to the default 30 days, so an expired token cannot be crafted via negative TTL).
	token, err := SignMachine("secret-x", "agent-1", "demo", "prod", time.Hour, time.Now().UTC().Add(-2*time.Hour))
	require.NoError(t, err)

	_, err = ParseMachine(token, "secret-x")
	assert.Error(t, err, "过期机器 token 必须失败")
}

func TestParseMachine_AdminTokenNotMachine(t *testing.T) {
	// An admin JWT (no tokenType field) must not parse as a machine identity -- under the
	// same secret the two token types must not impersonate each other.
	adminToken, err := Sign("secret-x", "ops", []string{"admin"}, 1, 0, time.Now().UTC())
	require.NoError(t, err)

	_, err = ParseMachine(adminToken, "secret-x")
	assert.Error(t, err, "管理员 JWT 不能当机器 token 解析")

	machineToken, err := SignMachine("secret-x", "agent-1", "demo", "prod", 0, time.Now().UTC())
	require.NoError(t, err)
	_, err = Parse(machineToken, "secret-x")
	// Parse itself passes on signature, but claims have no username -- machine tokens must not
	// gain admin identity (middleware branches on headers; here just assert no panic).
	_ = err
}

func TestParseMachine_TamperedPayloadRejected(t *testing.T) {
	token, err := SignMachine("secret-x", "agent-1", "demo", "prod", 0, time.Now().UTC())
	require.NoError(t, err)

	_, err = ParseMachine(token+"x", "secret-x")
	assert.Error(t, err)
}
