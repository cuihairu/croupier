package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Cover scattered 0% helper functions (ValidateBugLinks/MaskedDSN/ValidateDBSource/
// NormalizeChannel/RandomSeedHex/BucketHit/WritableConfigSourceType, etc.).

func TestValidateDBSource(t *testing.T) {
	// valid
	require.NoError(t, ValidateDBSource(&DBSource{Name: "x", Driver: "postgres", Kind: "self", DSN: "postgres://user@host/db", GameID: "demo", Env: "prod"}))
	// missing fields
	assert.Error(t, ValidateDBSource(&DBSource{}))
	assert.Error(t, ValidateDBSource(&DBSource{Name: "x", Driver: "bogus", Kind: "self", DSN: "user@host", GameID: "g", Env: "e"}))
	assert.Error(t, ValidateDBSource(&DBSource{Name: "x", Driver: "postgres", Kind: "bogus", DSN: "user@host", GameID: "g", Env: "e"}))
}

func TestMaskedDSN(t *testing.T) {
	dsn := &DBSource{DSN: "postgres://user:secret@host:5432/db"}
	masked := dsn.MaskedDSN()
	assert.NotContains(t, masked, "secret", "密码必须被掩码")

	// DSN without @ -> fully masked
	dsn2 := &DBSource{DSN: "host=/var/run/postgresql db=app"}
	assert.NotEmpty(t, dsn2.MaskedDSN())
}

func TestNormalizeChannel(t *testing.T) {
	assert.Equal(t, "official", NormalizeChannel("Official"))
	assert.Equal(t, "official", NormalizeChannel(" OFFICIAL "))
	assert.Equal(t, "official", NormalizeChannel(" Official "))
}

// Design-debt regression: RandomSeedHex's crypto/rand.Read fallback branch is
// unreachable in Go>=1.24 and was removed - the result must always be 16 hex chars (8 bytes), and two calls must differ.
func TestRandomSeedHex(t *testing.T) {
	s1 := RandomSeedHex()
	s2 := RandomSeedHex()
	assert.NotEmpty(t, s1)
	assert.Len(t, s1, 16, "8 字节种子编码后为 16 位 hex")
	assert.Regexp(t, `^[0-9a-f]{16}$`, s1, "必须是纯小写 hex")
	assert.NotEqual(t, s1, s2, "每次随机")
}

func TestBucketHit(t *testing.T) {
	rel := &GameRelease{GraySeed: "seed", GrayPercent: 100}
	rel0 := &GameRelease{GraySeed: "seed", GrayPercent: 0}
	// 100% always hits
	assert.True(t, rel.BucketHit("any-device"))
	// 0% never hits
	assert.False(t, rel0.BucketHit("any-device"))
	// deterministic for the same seed+device
	rel50 := &GameRelease{GraySeed: "seed", GrayPercent: 50}
	r1 := rel50.BucketHit("dev-1")
	r2 := rel50.BucketHit("dev-1")
	assert.Equal(t, r1, r2, "同 seed+device 确定性")
}

func TestWritableConfigSourceType(t *testing.T) {
	assert.True(t, WritableConfigSourceType(ConfigSourceTypeRedis))
	assert.True(t, WritableConfigSourceType(ConfigSourceTypeNacos))
	assert.False(t, WritableConfigSourceType(ConfigSourceTypeGit))
	assert.False(t, WritableConfigSourceType(ConfigSourceTypeDB))
}

func TestValidateBugLinks(t *testing.T) {
	require.NoError(t, ValidateBugLinks([]BugLink{{URL: "https://x", Kind: "github_issue"}}))
	assert.Error(t, ValidateBugLinks([]BugLink{{URL: "", Kind: "github_issue"}}))
	assert.Error(t, ValidateBugLinks([]BugLink{{URL: "https://x", Kind: "bogus"}}))
	require.NoError(t, ValidateBugLinks(nil))
}

func TestNormalizeConfigNamespace(t *testing.T) {
	ns, ok := NormalizeConfigNamespace("")
	assert.True(t, ok)
	assert.Equal(t, "runtime", ns) // default = runtime
	ns, ok = NormalizeConfigNamespace("gameplay")
	assert.True(t, ok)
	assert.Equal(t, "gameplay", ns)
	ns, ok = NormalizeConfigNamespace("bogus")
	assert.False(t, ok)
	_ = ns
}
