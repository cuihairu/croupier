// Coverage sweep round 22 (wt-api): closing CLI wings for the small
// cmd/server files — RunE of the health/validate/version/completion
// commands, the four db-fanout paths, the meshForwarder !OK return wing
// and the callerFromContext nil-ctx wing, and the
// remote_agent_source ActiveAgentIDs error wing.
// This package has no t.Parallel (verified); manipulating the global
// cobra variables (cfgFile/bootstrapDataDir/dbFanoutDryRun/GitCommit/
// BuildTime) is safe and restored via t.Cleanup.
package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/platform/dispatch"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeCfgR22(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "server.yaml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func withGlobalsR22(t *testing.T, cfg string, bootstrapDir string, dryRun bool) {
	t.Helper()
	oldCfg, oldDir, oldDry := cfgFile, bootstrapDataDir, dbFanoutDryRun
	cfgFile, bootstrapDataDir, dbFanoutDryRun = cfg, bootstrapDir, dryRun
	t.Cleanup(func() {
		cfgFile, bootstrapDataDir, dbFanoutDryRun = oldCfg, oldDir, oldDry
	})
}

func TestHealthCmd_RunE_Wings(t *testing.T) {
	// NewServiceContext falls back to data/croupier.db (creating the
	// database relative to cwd) for an empty DataSource; t.Chdir isolates
	// to avoid polluting the package directory.
	t.Chdir(t.TempDir())

	// DB configured + JWT configured + bootstrapDataDir override wing
	dbPath := filepath.Join(t.TempDir(), "health.db")
	cfg := writeCfgR22(t, "server:\n  host: 127.0.0.1\n  port: 18780\n"+
		"database:\n  driver: sqlite\n  dataSource: "+dbPath+"\n"+
		"auth:\n  jwtSecret: r22-health-secret-0123456789\n")
	withGlobalsR22(t, cfg, filepath.Join(t.TempDir(), "boot"), false)

	out := captureServerStdout(t, func() {
		require.NoError(t, healthCmd.RunE(healthCmd, nil))
	})
	assert.Contains(t, out, "数据库配置: sqlite")
	assert.Contains(t, out, "JWT密钥已配置")
	assert.Contains(t, out, "服务上下文初始化成功")

	// DB unconfigured + JWT unconfigured dual-warning wing: an empty
	// DataSource falls back through driver=auto to the sqlite default
	// data/croupier.db, and the health command still prints warnings from
	// the config surface.
	cfgNoDB := writeCfgR22(t, "server:\n  host: 127.0.0.1\n  port: 18780\n")
	withGlobalsR22(t, cfgNoDB, "", false)
	out = captureServerStdout(t, func() {
		require.NoError(t, healthCmd.RunE(healthCmd, nil))
	})
	assert.Contains(t, out, "数据库未配置")
	assert.Contains(t, out, "JWT密钥未配置")

	// missing config file → loadConfigFile error propagates up
	withGlobalsR22(t, filepath.Join(t.TempDir(), "missing.yaml"), "", false)
	require.Error(t, healthCmd.RunE(healthCmd, nil))
}

func TestValidateCmd_RunE_AndMask(t *testing.T) {
	// multiGame enabled wing + last-4-digit masking of a long secret
	cfg := writeCfgR22(t, "server:\n  host: 127.0.0.1\n  port: 18780\n  mode: dev\n"+
		"database:\n  driver: sqlite\n  dataSource: "+filepath.Join(t.TempDir(), "v.db")+"\n  multiGame: true\n"+
		"auth:\n  jwtSecret: r22-validate-secret-abcdef\n")
	withGlobalsR22(t, cfg, "", false)

	out := captureServerStdout(t, func() {
		require.NoError(t, validateCmd.RunE(validateCmd, nil))
	})
	assert.Contains(t, out, "多游戏分库: 启用")
	assert.Contains(t, out, "***cdef")

	// the three maskIfSet wings
	assert.Equal(t, "未设置", maskIfSet(""))
	assert.Equal(t, "已设置", maskIfSet("short"))
	assert.Equal(t, "已设置 (***wxyz)", maskIfSet("0123456789wxyz"))

	// missing config file → loadConfigFile error propagates up
	withGlobalsR22(t, filepath.Join(t.TempDir(), "missing.yaml"), "", false)
	require.Error(t, validateCmd.RunE(validateCmd, nil))
}

func TestVersionCmd_PrintWings(t *testing.T) {
	oldCommit, oldBuild := GitCommit, BuildTime
	GitCommit, BuildTime = "r22abc", "2026-09-29T00:00:00Z"
	t.Cleanup(func() { GitCommit, BuildTime = oldCommit, oldBuild })

	out := captureServerStdout(t, func() { versionCmd.Run(versionCmd, nil) })
	assert.Contains(t, out, "Croupier Server")
	assert.Contains(t, out, "Git commit: r22abc")
	assert.Contains(t, out, "Build time: 2026-09-29T00:00:00Z")

	// default ldflags shape: unknown/empty → no commit/build lines printed
	GitCommit, BuildTime = "unknown", ""
	out = captureServerStdout(t, func() { versionCmd.Run(versionCmd, nil) })
	assert.Contains(t, out, "Croupier Server")
	assert.NotContains(t, out, "Git commit")
	assert.NotContains(t, out, "Build time")
}

func TestCompletionCmd_FourShells(t *testing.T) {
	// generated scripts go to os.Stdout; wrap in a capture to keep test
	// logs from being flooded
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		shell := shell
		_ = captureServerStdout(t, func() {
			require.NoError(t, completionCmd.RunE(completionCmd, []string{shell}),
				"shell %s 生成失败", shell)
		})
	}
	// the default branch is registered unreachable: Args=OnlyValidArgs
	// intercepts before RunE (any argument beyond the four words never
	// reaches the switch's default arm); the proving assertion locks in
	// that premise
	require.Error(t, completionCmd.Args(completionCmd, []string{"tcsh"}),
		"非法 shell 应被参数校验拦截（default 臂不可达前提）")
}

// The meshForwarder !OK return wing: the owner resolves to this instance →
// mesh defensively returns OK=false("owner is self"), and the forwarder
// must wrap it as a remote invoke failed. The NotOwner/success-payload
// wings are registered unreachable: they are only reached through a real
// peer round trip (transport dial), and the cluster-layer interconnect
// e2e already covers the same semantics (coverage_v9 asserts the
// "owner is self" text verbatim).
type selfOwnerResolverR22 struct{}

func (selfOwnerResolverR22) ResolveOwner(context.Context, string) (*cluster.PeerInfo, error) {
	self := cluster.PeerInfo{InstanceID: "self", Epoch: 1}
	return &self, nil
}

func TestMeshForwarder_RemoteInvokeFailedWing(t *testing.T) {
	mesh := cluster.NewMeshInterconnect(cluster.PeerInfo{InstanceID: "self"}, selfOwnerResolverR22{}, nil)
	f := newMeshForwarder(mesh)

	_, err := f.Forward(context.Background(), &dispatch.RemoteCall{
		AgentID: "a1", FunctionID: "demo.fn",
	})
	require.ErrorContains(t, err, "remote invoke failed: owner is self")
}

func TestCallerFromContext_NilCtxWing(t *testing.T) {
	caller := callerFromContext(nil, map[string]string{"gameId": "g", "env": "e"})
	assert.Equal(t, "g", caller.GameID)
	assert.Equal(t, "e", caller.Env)
	assert.Empty(t, caller.Username, "nil ctx 早退：不读身份键")
}

// The ListAliveOwners error wing of remote_agent_source ActiveAgentIDs.
type failingListOwnersStoreR22 struct {
	cluster.OwnerStore
}

func (failingListOwnersStoreR22) ListAliveOwners(context.Context) ([]cluster.AgentOwnerRecord, error) {
	return nil, errors.New("r22: list owners boom")
}

func TestActiveAgentIDs_ListOwnersErrorWing(t *testing.T) {
	_, err := activeAgentIDDirectory{resolver: failingListOwnersStoreR22{}}.ActiveAgentIDs(context.Background())
	require.ErrorContains(t, err, "r22: list owners boom")
}

func runDbFanoutR22(t *testing.T) (string, error) {
	t.Helper()
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	var err error
	out := captureServerStdout(t, func() {
		err = dbFanoutCmd.RunE(cmd, nil)
	})
	return out, err
}

func TestDbFanoutCmd_RunE_Paths(t *testing.T) {
	// The CI Unit step carries DB_DRIVER/DATABASE_URL=:memory: (needed by
	// most packages), but resolveDriverAndDSN lets env override the config
	// DSN — in that case this case's directory DSN is replaced by the
	// in-memory DB and the "meta DB cannot be opened" path never triggers
	// (cmd/server only entered PR CI from 2026-11-10, exposing the conflict
	// with that env). Clearing the env restores config semantics.
	t.Setenv("DB_DRIVER", "")
	t.Setenv("DATABASE_URL", "")
	// dry-run: valid sqlite meta DB → the report table is printed
	// (including the (meta) row), no error
	cfg := writeCfgR22(t, "server:\n  host: 127.0.0.1\n  port: 18780\n"+
		"database:\n  driver: sqlite\n  dataSource: "+filepath.Join(t.TempDir(), "meta.db")+"\n")
	withGlobalsR22(t, cfg, "", true)

	out, err := runDbFanoutR22(t)
	require.NoError(t, err)
	assert.Contains(t, out, "(meta)")
	assert.Contains(t, out, "total=1")

	// missing config file → loadConfigFile error wing
	withGlobalsR22(t, filepath.Join(t.TempDir(), "nope.yaml"), "", false)
	_, err = runDbFanoutR22(t)
	require.Error(t, err)

	// meta DB cannot be opened (DSN is a directory) → the fanout: open meta
	// database error propagates up (via the return err path after the
	// report is printed)
	cfgDir := writeCfgR22(t, "server:\n  host: 127.0.0.1\n  port: 18780\n"+
		"database:\n  driver: sqlite\n  dataSource: "+t.TempDir()+"\n")
	withGlobalsR22(t, cfgDir, "", false)
	out, err = runDbFanoutR22(t)
	require.ErrorContains(t, err, "fanout: open meta database")
	assert.Contains(t, out, "total=0", "打开失败时报告通道仍打印空表")

	// migration refused → report status=error → ErrFanoutFailures (the
	// error goes through the report channel, not the RunMigrationFanout
	// return value): a DSN with _pragma=query_only(1) makes every
	// connection read-only, so Open/ping succeed but the first CREATE TABLE
	// is refused.
	dir := t.TempDir()
	refusePath := filepath.Join(dir, "refuse.db")
	require.NoError(t, os.WriteFile(refusePath, nil, 0o600))
	cfgRO := writeCfgR22(t, "server:\n  host: 127.0.0.1\n  port: 18780\n"+
		"database:\n  driver: sqlite\n  dataSource: file:"+refusePath+"?_pragma=query_only(1)\n")
	withGlobalsR22(t, cfgRO, "", false)

	out, err = runDbFanoutR22(t)
	require.ErrorIs(t, err, svc.ErrFanoutFailures)
	assert.Contains(t, out, "error=1")
}
