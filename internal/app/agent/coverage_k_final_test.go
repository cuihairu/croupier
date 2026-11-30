package agent

// coverage_k_final_test.go group K acceptance supplement: two behavioral
// regression cases + reachability arguments for all remaining branches (line
// numbers cross-referenced to cover blocks; see the delivery report for
// details).
//
// Dead branches (unreachable under the current calling contract):
//   - app.go:472-475 ApplyPayload failure: ExtensionRuntime.ApplyPayload always
//     returns a nil error when runtime and payload are non-nil (failures are
//     only counted in result.Failed and marked degraded)
//   - app.go:521-523 SyncExtensionProviders failure: this function swallows
//     all init errors (log+continue) and always returns nil
//   - app.go:550-551 fn nil/empty-ID guard: discoverExtensionFunctions'
//     pushWithResource only appends non-nil descriptors with non-empty IDs
//   - app.go:697-698 empty provider name after sanitizeNodeKey: a successful
//     ParseProviderBinding means the provider is a SanitizeKey output (non-empty
//     after Trim of "._-" and necessarily containing [a-z0-9]);
//     sanitizeNodeKey always preserves such a character set
//   - extension_external_bridge.go:46-48 empty provider/method: when
//     ParseFunctionID returns ok both are guaranteed non-empty, and payload
//     overrides only accept non-empty values
//   - extension_sync_puller.go:92-94 ApplyPayload failure: runtime is the
//     concrete type *ExtensionRuntime, same "ApplyPayload always nil" argument
//   - ops_server.go:477-479/578-580 listCronJobs errors:
//     listCronJobsPlatform swallows all IO errors and always returns nil
//   - systemd_parse.go:223-225 Index<0: when the previous line's
//     Contains("path=") is true, Index is always >=0; redundant guard
//   - upstream.go:362-365 debounce-timer drain branch: in Go 1.23+ the timer
//     channel is synchronous (unbuffered); a fired value is either delivered
//     on the spot to the select's timer.C case (with timer then set to nil) or
//     discarded by the Reset at the end of the branch body. There is no window
//     of "fired but undelivered when updateCh is selected", and Stop always
//     returns true
//   - app.go:180-182 Serve error logging: normal shutdown first closes
//     (closing) so Serve returns nil; non-Canceled errors only occur on
//     system-level Accept failures (e.g. EMFILE)
//
// Platform/environment branches (unreachable in the Linux test environment):
//   - sysinfo.go:60-62 windows service manager branch
//   - sysinfo.go:76 return "unknown": requires /run/systemd to be absent;
//     the absolute-path probe has no injection point (this host is a systemd
//     environment, experiments confirm the systemd branch is always taken)
//   - systemd_parse.go:13-15 default systemdRunner closure: on Linux it is
//     unconditionally replaced by sysinfo_linux.go's init(), so the default
//     closure object is lost
//
// Product bug blocking (not testable):
//   - ops_server.go:403-408 Stop loop body: p.mu.Lock() is followed by an
//     erroneous p.mu.RUnlock() (write lock paired with read unlock), so Stop
//     always goes fatal when processes is non-empty:
//     "sync: RUnlock of unlocked RWMutex". In the production path, after
//     Start() registers an AutoRestart process, Close()→Stop() crashes the
//     whole agent process. Once fixed (RUnlock→Unlock), this loop body can be
//     covered by tests.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- app.go:467 ApplyExtensionSyncPayloadJSON reports and records invalid JSON ---

func TestApplyExtensionSyncPayloadJSONInvalidJSON_K(t *testing.T) {
	app := &App{extensionRuntime: NewExtensionRuntime()}

	resp, err := app.ApplyExtensionSyncPayloadJSON([]byte(`{"installations":`))
	require.Error(t, err, "malformed JSON payload must be rejected")
	assert.Nil(t, resp)

	snap := app.extensionRuntime.Snapshot()
	assert.Equal(t, "error", snap.LastApplyStatus, "unmarshal failure must be recorded via RecordError")
	assert.NotEmpty(t, snap.LastError)
}

// --- app.go:684 buildExtensionProviderEntries skips non-external-platform installations ---

func TestBuildExtensionProviderEntriesSkipsNonExternalInstallations_K(t *testing.T) {
	externalBinding := RuntimeBinding{
		BindingType: "provider",
		Spec: map[string]any{
			"provider":   "alpha",
			"operations": []any{"op1"},
		},
	}
	snap := ExtensionRuntimeSnapshot{
		Installations: []RuntimeInstallation{
			{
				// Regular (non external-platform) extension: even with a
				// provider binding it must be skipped by continue and must not
				// yield a provider entry.
				ExtensionID:    "croupier.regular-extension",
				ReleaseVersion: "1.0.0",
				Bindings:       []RuntimeBinding{externalBinding},
			},
			{
				ExtensionID:    "croupier.external-platform",
				ReleaseVersion: "1.0.0",
				Bindings:       []RuntimeBinding{externalBinding},
			},
		},
	}

	entries := buildExtensionProviderEntries(snap)
	assert.Len(t, entries, 1, "only the external-platform installation yields an entry")
	entry, ok := entries["alpha"]
	require.True(t, ok, "external platform provider entry keyed by provider name")
	assert.True(t, entry.Enabled)
}
