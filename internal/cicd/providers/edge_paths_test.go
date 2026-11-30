package providers_test

// provider edge-wing coverage test: Kind contracts of the four providers,
// constructor defaults (missing client/now, token shape), transport failures,
// URL parse failures, non-2xx, malformed JSON, status matrix, empty IDs/time parsing.
//
// Uniform approach: (1) epFailClient always fails transport to hit client.Do
// errors; (2) epBadURL passes the http(s)-prefix check but fails to parse in
// http.NewRequestWithContext; (3) fake servers return fixed statuses/payloads
// for non-2xx/decode failures; (4) status mapping via HTTP, not unexported helpers.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/cicd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- Common fixtures ----

// epBadURLEndpoint passes each provider's "must have http(s) prefix" check, but
// its hostname contains a space, so url.Parse fails in http.NewRequestWithContext.
const epBadURLEndpoint = "http://exa mple.com"

// epFailTransport always fails transport, simulating an unreachable or refused target.
type epFailTransport struct{}

func (epFailTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial tcp: connection refused")
}

// epFailClient returns a client using the always-failing Transport.
func epFailClient() *http.Client { return &http.Client{Transport: epFailTransport{}} }

// epFixedServer returns a fixed status code and payload for any path.
func epFixedServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// ---- Kind contracts and constructor defaults ----

// TestProviders_KindContract: each provider's Kind must match its registration name.
func TestProviders_KindContract(t *testing.T) {
	srv := epFixedServer(t, http.StatusOK, `{}`)
	cases := []struct {
		kind string
		cfg  cicd.Config
	}{
		{"jenkins", cicd.Config{Endpoint: srv.URL}},
		{"gitlab-ci", cicd.Config{Endpoint: srv.URL, Extra: map[string]string{"project": "1"}}},
		{"github-actions", cicd.Config{Endpoint: srv.URL, Extra: map[string]string{"repo": "o/r"}}},
		{"generic", cicd.Config{Extra: map[string]string{"statusUrl": srv.URL + "/s/{id}"}}},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			p, err := cicd.New(tc.kind, tc.cfg)
			require.NoError(t, err)
			assert.Equal(t, tc.kind, p.Kind())
		})
	}
	assert.Contains(t, cicd.Kinds(), "generic")
}

// TestProviders_NilClientDefaults: missing Config.HTTP/Now falls back to http.DefaultClient
// and time.Now, with outbound calls still working (production fallback semantics).
func TestProviders_NilClientDefaults(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/s/{id}", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"b-1","status":"ok"}`))
	})
	mux.HandleFunc("/t", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"b-2"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// generic: only URLs injected, no client/now -> default client calls the local fake server
	p, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{"statusUrl": srv.URL + "/s/{id}", "triggerUrl": srv.URL + "/t"},
	})
	require.NoError(t, err)
	ref, err := p.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "x"})
	require.NoError(t, err)
	assert.Equal(t, "b-2", ref.ExternalID)

	for _, cfg := range []cicd.Config{
		{Endpoint: srv.URL, Extra: map[string]string{"job": "j"}},
		{Endpoint: srv.URL, Token: "raw-token"},
	} {
		_, err = cicd.New("jenkins", cfg)
		require.NoError(t, err)
	}
	_, err = cicd.New("gitlab-ci", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"project": "9"},
	})
	require.NoError(t, err)
	_, err = cicd.New("github-actions", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"repo": "o/r"},
	})
	require.NoError(t, err)
}

// ---- generic ----

// TestGenericProvider_ConfigValidationWings: remaining constructor URL-shape wings and
// request construction failures for URLs with spaces.
func TestGenericProvider_ConfigValidationWings(t *testing.T) {
	_, err := cicd.New("generic", cicd.Config{Extra: map[string]string{"statusUrl": "ftp://x"}})
	require.ErrorContains(t, err, "statusUrl")

	_, err = cicd.New("generic", cicd.Config{Extra: map[string]string{"pipeline": "p"}})
	require.ErrorContains(t, err, "至少配置一个")

	// Passes prefix check but url.Parse fails -> no construction error; NewRequest fails on send
	p, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{
			"triggerUrl": epBadURLEndpoint + "/t", "statusUrl": epBadURLEndpoint + "/s/{id}",
		},
	})
	require.NoError(t, err)
	_, err = p.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "x"})
	require.Error(t, err)
	_, err = p.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.Error(t, err)
	_, err = p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.Error(t, err)
}

// TestGenericProvider_TriggerWings: pipeline fallback chain, outbound failures, non-2xx and
// fallback to the Location header when id is absent.
func TestGenericProvider_TriggerWings(t *testing.T) {
	state := &struct{ body, loc, ct string }{}
	mux := http.NewServeMux()
	mux.HandleFunc("/t-ok", func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 512)
		n, _ := r.Body.Read(buf)
		state.body = string(buf[:n])
		state.ct = r.Header.Get("Content-Type")
		w.Header().Set("Location", "http://ci/queue/9")
		_, _ = w.Write([]byte(`{"webUrl":"http://ci/9"}`)) // no id -> fall back to Location
	})
	mux.HandleFunc("/t-500", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("  boom  "))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	p, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{
			"triggerUrl": srv.URL + "/t-ok", "statusUrl": srv.URL + "/s/{id}",
			"pipeline": "default-pipeline",
		},
		HTTP: srv.Client(),
	})
	require.NoError(t, err)

	// Pipeline not set -> fall back to Extra["pipeline"]
	ref, err := p.TriggerBuild(context.Background(), cicd.TriggerRequest{})
	require.NoError(t, err)
	assert.Equal(t, "default-pipeline", ref.Pipeline)
	assert.Equal(t, "http://ci/queue/9", ref.ExternalID, "id 缺省应回退 Location 头")
	assert.Equal(t, "http://ci/9", ref.WebURL)
	assert.Equal(t, "application/json", state.ct)
	assert.Contains(t, state.body, `"pipeline":"default-pipeline"`)

	// pipeline and default both blank -> error
	_, err = p.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "   "})
	require.ErrorContains(t, err, "pipeline")

	// always-failing client -> outbound error propagated
	fail, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{"triggerUrl": srv.URL + "/t-ok"},
		HTTP:  epFailClient(),
	})
	require.NoError(t, err)
	_, err = fail.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "x"})
	require.ErrorContains(t, err, "connection refused")

	// non-2xx -> error includes status code and truncated response body
	bad, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{"triggerUrl": srv.URL + "/t-500"},
		HTTP:  srv.Client(),
	})
	require.NoError(t, err)
	_, err = bad.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "x"})
	require.ErrorContains(t, err, "trigger http 500")
	require.ErrorContains(t, err, "boom")
}

// TestGenericProvider_GetBuildWings: empty statusUrl / empty id / non-200 /
// malformed JSON / transport failure on status fetch.
func TestGenericProvider_GetBuildWings(t *testing.T) {
	// statusUrl not configured
	trig, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{"triggerUrl": epBadURLEndpoint},
	})
	require.NoError(t, err)
	_, err = trig.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.ErrorContains(t, err, "statusUrl")
	_, err = trig.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.ErrorContains(t, err, "statusUrl")

	// missing build id
	ok, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{"statusUrl": epBadURLEndpoint + "/s/{id}"},
	})
	require.NoError(t, err)
	_, err = ok.GetBuild(context.Background(), cicd.BuildRef{})
	require.ErrorContains(t, err, "构建 id")

	// non-200
	srv404 := epFixedServer(t, http.StatusNotFound, `nope`)
	p404, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{"statusUrl": srv404.URL + "/s/{id}"}, HTTP: srv404.Client(),
	})
	require.NoError(t, err)
	_, err = p404.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.ErrorContains(t, err, "status http 404")

	// malformed JSON -> decode error
	srvBad := epFixedServer(t, http.StatusOK, `{"status":`)
	pBad, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{"statusUrl": srvBad.URL + "/s/{id}"}, HTTP: srvBad.Client(),
	})
	require.NoError(t, err)
	_, err = pBad.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.Error(t, err)

	// transport failure
	pFail, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{"statusUrl": "http://ci.invalid/s/{id}"}, HTTP: epFailClient(),
	})
	require.NoError(t, err)
	_, err = pFail.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.ErrorContains(t, err, "connection refused")
}

// TestGenericProvider_ListArtifacts: synthesize one entry when artifactUrl is set;
// otherwise a non-nil empty slice; propagate status errors.
func TestGenericProvider_ListArtifacts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/s/with", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","artifactUrl":"http://ci/a.zip","checksum":"c1"}`))
	})
	mux.HandleFunc("/s/without", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"running"}`))
	})
	mux.HandleFunc("/s/boom", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	p, err := cicd.New("generic", cicd.Config{
		Extra: map[string]string{"statusUrl": srv.URL + "/s/{id}"}, HTTP: srv.Client(),
	})
	require.NoError(t, err)

	arts, err := p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "with"})
	require.NoError(t, err)
	require.Len(t, arts, 1)
	assert.Equal(t, "artifact", arts[0].Name)
	assert.Equal(t, "artifact", arts[0].Path)
	assert.Equal(t, "http://ci/a.zip", arts[0].URL)

	empty, err := p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "without"})
	require.NoError(t, err)
	assert.NotNil(t, empty)
	assert.Empty(t, empty)

	_, err = p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "boom"})
	require.ErrorContains(t, err, "status http 502")
}

// TestGenericProvider_StatusMatrix: full status-word normalization matrix
// (case/whitespace insensitive, unknown fallback), plus startedAt/finishedAt parsing and dropping.
func TestGenericProvider_StatusMatrix(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"queued", cicd.StatusQueued}, {"PENDING", cicd.StatusQueued},
		{"created", cicd.StatusQueued}, {" waiting ", cicd.StatusQueued},
		{"preparing", cicd.StatusQueued},
		{"running", cicd.StatusRunning}, {"in_progress", cicd.StatusRunning},
		{"Building", cicd.StatusRunning},
		{"success", cicd.StatusSuccess}, {"succeeded", cicd.StatusSuccess},
		{"ok", cicd.StatusSuccess}, {"passed", cicd.StatusSuccess},
		{"done", cicd.StatusSuccess}, {"complete", cicd.StatusSuccess},
		{"completed", cicd.StatusSuccess},
		{"failed", cicd.StatusFailed}, {"failure", cicd.StatusFailed},
		{"error", cicd.StatusFailed}, {"errored", cicd.StatusFailed},
		{"unstable", cicd.StatusFailed},
		{"cancelled", cicd.StatusCancelled}, {"canceled", cicd.StatusCancelled},
		{"aborted", cicd.StatusCancelled}, {"skipped", cicd.StatusCancelled},
		{"weird", cicd.StatusUnknown}, {"", cicd.StatusUnknown},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%q", tc.raw), func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/s/{id}", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w,
					`{"status":%q,"startedAt":"2026-09-29T00:00:00Z","finishedAt":"not-a-time"}`,
					tc.raw)
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			p, err := cicd.New("generic", cicd.Config{
				Extra: map[string]string{"statusUrl": srv.URL + "/s/{id}"}, HTTP: srv.Client(),
			})
			require.NoError(t, err)
			st, err := p.GetBuild(context.Background(), cicd.BuildRef{Pipeline: "pl", ExternalID: "b1"})
			require.NoError(t, err)
			assert.Equal(t, tc.want, st.Status)
			assert.Equal(t, "pl", st.Pipeline)
			assert.Equal(t, "b1", st.ExternalID)
			require.NotNil(t, st.StartedAt, "合法 RFC3339 应解析")
			assert.Nil(t, st.FinishedAt, "非法时间应回落 nil")
		})
	}
}

// ---- github-actions ----

// TestGitHubActionsProvider_ConfigWings: endpoint shape validation and default ref=main.
func TestGitHubActionsProvider_ConfigWings(t *testing.T) {
	_, err := cicd.New("github-actions", cicd.Config{
		Endpoint: "ftp://x", Extra: map[string]string{"repo": "o/r"},
	})
	require.ErrorContains(t, err, "endpoint")

	srv := epFixedServer(t, http.StatusNoContent, ``)
	p, err := cicd.New("github-actions", cicd.Config{
		Endpoint: srv.URL + "/", // trailing slash should be trimmed by TrimRight
		Extra:    map[string]string{"repo": "o/r", "workflow": "w.yml"},
	})
	require.NoError(t, err)
	// ref not set -> defaults to main
	ref, err := p.TriggerBuild(context.Background(), cicd.TriggerRequest{})
	require.NoError(t, err)
	assert.Equal(t, "w.yml", ref.Pipeline)
	assert.Equal(t, "https://github.com/o/r/actions/workflows/w.yml", ref.WebURL)
}

// TestGitHubActionsProvider_TriggerWings: no token means no Authorization header, ref
// param override, ref/branch excluded from inputs, transport failure, non-204.
func TestGitHubActionsProvider_TriggerWings(t *testing.T) {
	state := &struct{ auth, accept, body string }{}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/actions/workflows/w.yml/dispatches",
		func(w http.ResponseWriter, r *http.Request) {
			state.auth = r.Header.Get("Authorization")
			state.accept = r.Header.Get("Accept")
			buf := make([]byte, 512)
			n, _ := r.Body.Read(buf)
			state.body = string(buf[:n])
			w.WriteHeader(http.StatusNoContent)
		})
	mux.HandleFunc("/repos/o/r/actions/workflows/bad.yml/dispatches",
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("no access"))
		})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// no token -> no Authorization header
	p, err := cicd.New("github-actions", cicd.Config{
		Endpoint: srv.URL, HTTP: srv.Client(),
		Extra: map[string]string{"repo": "o/r", "workflow": "w.yml", "ref": "main"},
	})
	require.NoError(t, err)
	_, err = p.TriggerBuild(context.Background(), cicd.TriggerRequest{
		Params: map[string]string{"branch": "release", "env": "prod", "ref": "ignored"},
	})
	require.NoError(t, err)
	assert.Empty(t, state.auth, "无 token 不应带 Authorization")
	assert.Equal(t, "application/vnd.github+json", state.accept)
	assert.Contains(t, state.body, `"ref":"release"`, "branch 参数应覆盖默认 ref")
	assert.Contains(t, state.body, `"inputs":{"env":"prod"}`, "ref/branch 不应进 inputs")

	// workflow missing (neither request nor config) -> error
	noWf, err := cicd.New("github-actions", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"repo": "o/r"}, HTTP: srv.Client(),
	})
	require.NoError(t, err)
	_, err = noWf.TriggerBuild(context.Background(), cicd.TriggerRequest{})
	require.ErrorContains(t, err, "workflow")

	// transport failure
	fail, err := cicd.New("github-actions", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"repo": "o/r", "workflow": "w.yml"},
		HTTP: epFailClient(),
	})
	require.NoError(t, err)
	_, err = fail.TriggerBuild(context.Background(), cicd.TriggerRequest{})
	require.ErrorContains(t, err, "connection refused")

	// non-204
	bad, err := cicd.New("github-actions", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"repo": "o/r", "workflow": "bad.yml"},
		HTTP: srv.Client(),
	})
	require.NoError(t, err)
	_, err = bad.TriggerBuild(context.Background(), cicd.TriggerRequest{})
	require.ErrorContains(t, err, "dispatch http 403")
	require.ErrorContains(t, err, "no access")
}

// TestGitHubActionsProvider_GetBuildWings: error wings of run lookup and latest-run lookup.
func TestGitHubActionsProvider_GetBuildWings(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/actions/runs/7", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/repos/o/r/actions/runs/8", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":`))
	})
	mux.HandleFunc("/repos/o/r/actions/runs/8/artifacts", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{`))
	})
	mux.HandleFunc("/repos/o/r/actions/workflows/empty.yml/runs",
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"workflow_runs":[]}`))
		})
	mux.HandleFunc("/repos/o/r/actions/workflows/broken.yml/runs",
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
	mux.HandleFunc("/repos/o/r/actions/workflows/garbage.yml/runs",
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`nope`))
		})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	base := cicd.Config{Endpoint: srv.URL, Extra: map[string]string{"repo": "o/r"}, HTTP: srv.Client()}

	p, err := cicd.New("github-actions", base)
	require.NoError(t, err)
	// ref.Pipeline missing -> fall back to Extra["workflow"]; both empty here -> error
	_, err = p.GetBuild(context.Background(), cicd.BuildRef{})
	require.ErrorContains(t, err, "workflow")

	cfgWF := base
	cfgWF.Extra = map[string]string{"repo": "o/r", "workflow": "empty.yml"}
	pWF, err := cicd.New("github-actions", cfgWF)
	require.NoError(t, err)
	_, err = pWF.GetBuild(context.Background(), cicd.BuildRef{})
	require.ErrorContains(t, err, "暂无运行记录")

	// error wings with a run id
	_, err = p.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "7"})
	require.ErrorContains(t, err, "run http 404")
	_, err = p.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "8"})
	require.Error(t, err)
	_, err = p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "7"})
	require.ErrorContains(t, err, "artifacts http 404")
	_, err = p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "8"})
	require.Error(t, err)
	_, err = p.ListArtifacts(context.Background(), cicd.BuildRef{})
	require.ErrorContains(t, err, "run id")

	// error wings of the latest-run lookup
	for _, wf := range []string{"broken.yml", "garbage.yml"} {
		c := base
		c.Extra = map[string]string{"repo": "o/r", "workflow": wf}
		pp, err := cicd.New("github-actions", c)
		require.NoError(t, err)
		_, err = pp.GetBuild(context.Background(), cicd.BuildRef{})
		require.Error(t, err, wf)
	}

	// transport failure
	pf, err := cicd.New("github-actions", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"repo": "o/r", "workflow": "w.yml"},
		HTTP: epFailClient(),
	})
	require.NoError(t, err)
	_, err = pf.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "9"})
	require.ErrorContains(t, err, "connection refused")
	_, err = pf.GetBuild(context.Background(), cicd.BuildRef{})
	require.ErrorContains(t, err, "connection refused")
	_, err = pf.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "9"})
	require.ErrorContains(t, err, "connection refused")

	// URL with spaces -> request construction fails
	pBad, err := cicd.New("github-actions", cicd.Config{
		Endpoint: epBadURLEndpoint, Extra: map[string]string{"repo": "o/r", "workflow": "w.yml"},
	})
	require.NoError(t, err)
	_, err = pBad.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "9"})
	require.Error(t, err)
}

// TestGitHubActionsProvider_StatusMatrix: full run status x conclusion mapping matrix.
func TestGitHubActionsProvider_StatusMatrix(t *testing.T) {
	cases := []struct{ name, body, want string }{
		{"queued", `{"id":1,"status":"queued"}`, cicd.StatusQueued},
		{"requested", `{"id":1,"status":"requested"}`, cicd.StatusQueued},
		{"waiting", `{"id":1,"status":"waiting"}`, cicd.StatusQueued},
		{"pending", `{"id":1,"status":"pending"}`, cicd.StatusQueued},
		{"in_progress", `{"id":1,"status":"in_progress"}`, cicd.StatusRunning},
		{"completed_no_conclusion", `{"id":1,"status":"completed"}`, cicd.StatusUnknown},
		{"success", `{"id":1,"status":"completed","conclusion":"success"}`, cicd.StatusSuccess},
		{"failure", `{"id":1,"status":"completed","conclusion":"failure"}`, cicd.StatusFailed},
		{"timed_out", `{"id":1,"status":"completed","conclusion":"timed_out"}`, cicd.StatusFailed},
		{"startup_failure", `{"id":1,"status":"completed","conclusion":"startup_failure"}`, cicd.StatusFailed},
		{"cancelled", `{"id":1,"status":"completed","conclusion":"cancelled"}`, cicd.StatusCancelled},
		{"neutral", `{"id":1,"status":"completed","conclusion":"neutral"}`, cicd.StatusUnknown},
		{"weird_status", `{"id":1,"status":"weird"}`, cicd.StatusUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/repos/o/r/actions/runs/5", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			p, err := cicd.New("github-actions", cicd.Config{
				Endpoint: srv.URL, Extra: map[string]string{"repo": "o/r"}, HTTP: srv.Client(),
			})
			require.NoError(t, err)
			st, err := p.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "5"})
			require.NoError(t, err)
			assert.Equal(t, tc.want, st.Status)
			assert.Equal(t, "1", st.ExternalID, "ExternalID 回填为 run id")
		})
	}
}

// TestGitHubActionsProvider_ArtifactsEmptyList: empty artifact array returns a non-nil empty
// slice (consumers rely on slice semantics).
func TestGitHubActionsProvider_ArtifactsEmptyList(t *testing.T) {
	srv := epFixedServer(t, http.StatusOK, `{"total_count":0,"artifacts":[]}`)
	p, err := cicd.New("github-actions", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"repo": "o/r"}, HTTP: srv.Client(),
	})
	require.NoError(t, err)
	arts, err := p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.NoError(t, err)
	assert.NotNil(t, arts)
	assert.Empty(t, arts)
}

// ---- gitlab-ci ----

// TestGitlabCIProvider_TriggerWings: ref fallback, variables assembly, project path
// escaping, PRIVATE-TOKEN header, non-2xx, malformed JSON, transport failure.
func TestGitlabCIProvider_TriggerWings(t *testing.T) {
	state := &struct{ path, token string }{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state.path = r.URL.String()
		state.token = r.Header.Get("PRIVATE-TOKEN")
		switch r.URL.EscapedPath() {
		case "/api/v4/projects/7/pipeline":
			switch r.URL.Query().Get("ref") {
			case "boom":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"message":"kaboom"}`))
			case "garbage":
				_, _ = w.Write([]byte(`{`))
			default:
				_, _ = w.Write([]byte(`{"id":32,"web_url":"http://gl/32"}`))
			}
		case "/api/v4/projects/group%2Frepo/pipeline":
			_, _ = w.Write([]byte(`{"id":31,"web_url":"http://gl/31","ref":"dev"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	// numeric project is not escaped; no token means no PRIVATE-TOKEN; ref falls back to Extra
	p, err := cicd.New("gitlab-ci", cicd.Config{
		Endpoint: srv.URL, HTTP: srv.Client(),
		Extra: map[string]string{"project": "7", "ref": "main"},
	})
	require.NoError(t, err)
	ref, err := p.TriggerBuild(context.Background(), cicd.TriggerRequest{
		Params: map[string]string{"BRANCH": "main"},
	})
	require.NoError(t, err)
	assert.Equal(t, "main", ref.Pipeline)
	assert.Equal(t, "32", ref.ExternalID)
	assert.Contains(t, state.path, "ref=main")
	assert.Contains(t, state.path, "variables%5BBRANCH%5D=main")
	assert.Empty(t, state.token)

	// group/repo form uses PathEscape and carries the token header
	pr, err := cicd.New("gitlab-ci", cicd.Config{
		Endpoint: srv.URL, HTTP: srv.Client(), Token: "glpat-1",
		Extra: map[string]string{"project": "group/repo"},
	})
	require.NoError(t, err)
	ref2, err := pr.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "dev"})
	require.NoError(t, err)
	assert.Equal(t, "31", ref2.ExternalID)
	assert.Equal(t, "http://gl/31", ref2.WebURL)
	assert.Equal(t, "glpat-1", state.token)
	assert.Contains(t, state.path, "/api/v4/projects/group%2Frepo/pipeline")

	// both ref and default ref empty -> error
	noRef, err := cicd.New("gitlab-ci", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"project": "7"}, HTTP: srv.Client(),
	})
	require.NoError(t, err)
	_, err = noRef.TriggerBuild(context.Background(), cicd.TriggerRequest{})
	require.ErrorContains(t, err, "ref")

	// non-2xx
	_, err = p.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "boom"})
	require.ErrorContains(t, err, "trigger http 500")
	require.ErrorContains(t, err, "kaboom")
	// 2xx but malformed response body
	_, err = p.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "garbage"})
	require.Error(t, err)

	// transport failure
	pf, err := cicd.New("gitlab-ci", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"project": "7"}, HTTP: epFailClient(),
	})
	require.NoError(t, err)
	_, err = pf.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "main"})
	require.ErrorContains(t, err, "connection refused")

	// URL with spaces -> request construction fails
	pb, err := cicd.New("gitlab-ci", cicd.Config{
		Endpoint: epBadURLEndpoint, Extra: map[string]string{"project": "7"},
	})
	require.NoError(t, err)
	_, err = pb.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "main"})
	require.Error(t, err)
}

// TestGitlabCIProvider_StatusMatrix: full pipeline status-word matrix + four timestamp shapes.
func TestGitlabCIProvider_StatusMatrix(t *testing.T) {
	cases := []struct {
		raw, want         string
		started, finished string
		wantStarted       bool
		wantFinished      bool
	}{
		{"created", cicd.StatusQueued,
			`"2026-09-29T01:02:03Z"`, `"2026-09-29T01:03:03Z"`, true, true},
		{"waiting_for_resource", cicd.StatusQueued, "null", "null", false, false},
		{"pending", cicd.StatusQueued, `"2026-09-29T01:02:03Z"`, `""`, true, false},
		{"preparing", cicd.StatusQueued, `"bad"`, `"also-bad"`, false, false},
		{"running", cicd.StatusRunning, "null", "null", false, false},
		{"success", cicd.StatusSuccess, "null", "null", false, false},
		{"failed", cicd.StatusFailed, "null", "null", false, false},
		{"canceled", cicd.StatusCancelled, "null", "null", false, false},
		{"skipped", cicd.StatusCancelled, "null", "null", false, false},
		{"weird", cicd.StatusUnknown, "null", "null", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/api/v4/projects/7/pipelines/1", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w,
					`{"id":1,"status":%q,"web_url":"http://gl/1","started_at":%s,"finished_at":%s}`,
					tc.raw, tc.started, tc.finished)
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			p, err := cicd.New("gitlab-ci", cicd.Config{
				Endpoint: srv.URL, Extra: map[string]string{"project": "7"}, HTTP: srv.Client(),
			})
			require.NoError(t, err)
			st, err := p.GetBuild(context.Background(), cicd.BuildRef{Pipeline: "main", ExternalID: "1"})
			require.NoError(t, err)
			assert.Equal(t, tc.want, st.Status)
			assert.Equal(t, "http://gl/1", st.WebURL)
			if tc.wantStarted {
				assert.NotNil(t, st.StartedAt)
			} else {
				assert.Nil(t, st.StartedAt)
			}
			if tc.wantFinished {
				assert.NotNil(t, st.FinishedAt)
			} else {
				assert.Nil(t, st.FinishedAt)
			}
		})
	}
}

// TestGitlabCIProvider_GetBuildWings: empty pipeline id, non-200, malformed JSON, transport
// failures; the same four wings for ListArtifacts + non-success job filtering.
func TestGitlabCIProvider_GetBuildWings(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/7/pipelines/1", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":1,"status":"running"}`))
	})
	mux.HandleFunc("/api/v4/projects/7/pipelines/2", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	mux.HandleFunc("/api/v4/projects/7/pipelines/3", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[`))
	})
	mux.HandleFunc("/api/v4/projects/7/pipelines/1/jobs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"id":5,"name":"build","status":"success","stage":"build"},` +
			`{"id":6,"name":"test","status":"failed","stage":"test"}]`))
	})
	mux.HandleFunc("/api/v4/projects/7/pipelines/2/jobs", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/api/v4/projects/7/pipelines/3/jobs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	cfg := cicd.Config{Endpoint: srv.URL, Extra: map[string]string{"project": "7"}, HTTP: srv.Client()}
	p, err := cicd.New("gitlab-ci", cfg)
	require.NoError(t, err)

	_, err = p.GetBuild(context.Background(), cicd.BuildRef{})
	require.ErrorContains(t, err, "pipeline id")
	_, err = p.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "  "})
	require.ErrorContains(t, err, "pipeline id")
	_, err = p.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "2"})
	require.ErrorContains(t, err, "build http 403")
	_, err = p.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "3"})
	require.Error(t, err)

	_, err = p.ListArtifacts(context.Background(), cicd.BuildRef{})
	require.ErrorContains(t, err, "pipeline id")
	_, err = p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "2"})
	require.ErrorContains(t, err, "jobs http 404")
	_, err = p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "3"})
	require.Error(t, err)

	arts, err := p.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.NoError(t, err)
	require.Len(t, arts, 1, "非 success job 应被过滤")
	assert.Equal(t, "build/build", arts[0].Path)
	assert.Equal(t, srv.URL+"/api/v4/projects/7/jobs/5/artifacts", arts[0].URL)

	pf, err := cicd.New("gitlab-ci", cicd.Config{
		Endpoint: srv.URL, Extra: map[string]string{"project": "7"}, HTTP: epFailClient(),
	})
	require.NoError(t, err)
	_, err = pf.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.ErrorContains(t, err, "connection refused")
	_, err = pf.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.ErrorContains(t, err, "connection refused")

	pb, err := cicd.New("gitlab-ci", cicd.Config{
		Endpoint: epBadURLEndpoint, Extra: map[string]string{"project": "7"},
	})
	require.NoError(t, err)
	_, err = pb.GetBuild(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.Error(t, err)
	_, err = pb.ListArtifacts(context.Background(), cicd.BuildRef{ExternalID: "1"})
	require.Error(t, err)
}

// ---- jenkins ----

// TestJenkinsProvider_TriggerWings: job fallback, buildWithParameters, Location rewrite
// and parse failure, no Location, crumb disabled, non-2xx, missing job, transport failure.
func TestJenkinsProvider_TriggerWings(t *testing.T) {
	state := &struct {
		path, crumb, user, pass string
	}{}
	mux := http.NewServeMux()
	mux.HandleFunc("/crumbIssuer/api/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"crumb":"cr","crumbRequestField":"J-Crumb"}`))
	})
	build := func(w http.ResponseWriter, r *http.Request) {
		state.path = r.URL.RequestURI()
		state.crumb = r.Header.Get("J-Crumb")
		state.user, state.pass, _ = r.BasicAuth()
		w.WriteHeader(http.StatusCreated)
	}
	mux.HandleFunc("/job/nc/build", build)
	mux.HandleFunc("/job/nc/buildWithParameters", func(w http.ResponseWriter, r *http.Request) {
		state.path = r.URL.RequestURI()
		w.Header().Set("Location", "http://svc/queue/item/3/")
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/job/locrel/build", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://svc") // no path
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/job/locbad/build", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://[::1") // url.Parse fails
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/job/err500/build", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("broken"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	p, err := cicd.New("jenkins", cicd.Config{
		Endpoint: srv.URL, HTTP: srv.Client(), Token: "u1:tok-1",
		Extra: map[string]string{"job": "nc", "crumbDisabled": "TRUE"},
	})
	require.NoError(t, err)

	ref, err := p.TriggerBuild(context.Background(), cicd.TriggerRequest{})
	require.NoError(t, err)
	assert.Equal(t, "nc", ref.Pipeline)
	assert.Empty(t, ref.ExternalID, "无 Location 头时 ExternalID 为空")
	assert.Equal(t, "/job/nc/build", state.path)
	assert.Empty(t, state.crumb, "crumbDisabled 应跳过 crumb")
	assert.Equal(t, "u1", state.user)
	assert.Equal(t, "tok-1", state.pass)

	// with params -> buildWithParameters + query assembly + Location rewritten to real host
	ref2, err := p.TriggerBuild(context.Background(), cicd.TriggerRequest{
		Pipeline: "nc", Params: map[string]string{"A": "1", "B": "2"},
	})
	require.NoError(t, err)
	assert.Equal(t, srv.URL+"/queue/item/3/", ref2.ExternalID)
	assert.Equal(t, "/job/nc/buildWithParameters?A=1&B=2", state.path)

	// Location without path -> left as-is
	ref3, err := p.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "locrel"})
	require.NoError(t, err)
	assert.Equal(t, "http://svc", ref3.ExternalID)

	// unparseable Location -> left as-is
	ref4, err := p.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "locbad"})
	require.NoError(t, err)
	assert.Equal(t, "http://[::1", ref4.ExternalID)

	// non-2xx
	_, err = p.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "err500"})
	require.ErrorContains(t, err, "trigger http 500")
	require.ErrorContains(t, err, "broken")

	// missing job
	noJob, err := cicd.New("jenkins", cicd.Config{Endpoint: srv.URL, HTTP: srv.Client()})
	require.NoError(t, err)
	_, err = noJob.TriggerBuild(context.Background(), cicd.TriggerRequest{Pipeline: "  "})
	require.ErrorContains(t, err, "job")

	// transport failure
	pf, err := cicd.New("jenkins", cicd.Config{
		Endpoint: srv.URL, HTTP: epFailClient(),
		Extra: map[string]string{"job": "j", "crumbDisabled": "true"},
	})
	require.NoError(t, err)
	_, err = pf.TriggerBuild(context.Background(), cicd.TriggerRequest{})
	require.ErrorContains(t, err, "connection refused")

	// URL with spaces -> request construction fails (crumb failure is non-blocking; main request fails afterwards)
	pb, err := cicd.New("jenkins", cicd.Config{
		Endpoint: epBadURLEndpoint, Extra: map[string]string{"job": "j"},
	})
	require.NoError(t, err)
	_, err = pb.TriggerBuild(context.Background(), cicd.TriggerRequest{})
	require.Error(t, err)
}

// epModeTransport injects a chosen fault on crumbIssuer requests (selected via the
// X-Mode header) and passes other requests through.
type epModeTransport struct {
	base http.RoundTripper
	mode string
}

func (t *epModeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.mode == "dial" && strings.HasSuffix(r.URL.Path, "/crumbIssuer/api/json") {
		return nil, errors.New("dial tcp: crumb issuer unreachable")
	}
	r2 := r.Clone(r.Context())
	r2.Header.Set("X-Mode", t.mode)
	if t.base != nil {
		return t.base.RoundTrip(r2)
	}
	return http.DefaultTransport.RoundTrip(r2)
}

// TestJenkinsProvider_CrumbErrorWings: crumb fetch failures (non-200 / malformed JSON /
// transport failure) must not block triggering - CSRF-disabled instances have no crumbIssuer.
func TestJenkinsProvider_CrumbErrorWings(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/crumbIssuer/api/json", func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("X-Mode") {
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
		case "garbage":
			_, _ = w.Write([]byte(`{`))
		default:
			_, _ = w.Write([]byte(`{"crumb":"cr","crumbRequestField":"J-Crumb"}`))
		}
	})
	mux.HandleFunc("/job/j/build", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("J-Crumb") == "cr" {
			t.Log("crumb 已附带")
		}
		w.Header().Set("Location", "http://svc/queue/item/1/")
		w.WriteHeader(http.StatusCreated)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	for _, mode := range []string{"ok", "500", "garbage", "dial"} {
		t.Run(mode, func(t *testing.T) {
			p, err := cicd.New("jenkins", cicd.Config{
				Endpoint: srv.URL,
				HTTP:     &http.Client{Transport: &epModeTransport{base: srv.Client().Transport, mode: mode}},
				Extra:    map[string]string{"job": "j"},
			})
			require.NoError(t, err)
			ref, err := p.TriggerBuild(context.Background(), cicd.TriggerRequest{})
			require.NoError(t, err, "crumb 获取失败不得阻断触发")
			assert.Equal(t, srv.URL+"/queue/item/1/", ref.ExternalID)
		})
	}
}

// TestJenkinsProvider_ResolveBuildWings: four queue-item outcomes, job#n and plain-n
// ExternalID shapes, build-detail and lastBuild error wings, missing job, transport failure.
func TestJenkinsProvider_ResolveBuildWings(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/queue/item/1/api/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"executable":null}`)) // still queued
	})
	mux.HandleFunc("/queue/item/2/api/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"executable":{"number":0}}`)) // build number 0
	})
	mux.HandleFunc("/queue/item/3/api/json", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/queue/item/4/api/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[1,`))
	})
	mux.HandleFunc("/job/j/77/api/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"number":77,"building":false,"result":"ABORTED",` +
			`"url":"http://svc/job/j/77/","timestamp":1727500000000,"duration":1000,` +
			`"artifacts":[{"relativePath":"a/b.zip","fileName":"b.zip"}]}`))
	})
	mux.HandleFunc("/job/j/78/api/json", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/job/j/79/api/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{`))
	})
	mux.HandleFunc("/job/j/lastBuild/api/json", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	mux.HandleFunc("/job/jb/lastBuild/api/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	p, err := cicd.New("jenkins", cicd.Config{
		Endpoint: srv.URL, HTTP: srv.Client(), Extra: map[string]string{"job": "j"},
	})
	require.NoError(t, err)
	ctx := context.Background()

	// queue item still queued -> queued; WebURL backfilled from the queue URL
	st, err := p.GetBuild(ctx, cicd.BuildRef{Pipeline: "j", ExternalID: srv.URL + "/queue/item/1/"})
	require.NoError(t, err)
	assert.Equal(t, cicd.StatusQueued, st.Status)
	assert.Equal(t, srv.URL+"/queue/item/1/", st.WebURL)

	// executable.number == 0 -> still queued
	st, err = p.GetBuild(ctx, cicd.BuildRef{Pipeline: "j", ExternalID: srv.URL + "/queue/item/2/"})
	require.NoError(t, err)
	assert.Equal(t, cicd.StatusQueued, st.Status)

	// queue item error wings
	_, err = p.GetBuild(ctx, cicd.BuildRef{Pipeline: "j", ExternalID: srv.URL + "/queue/item/3/"})
	require.ErrorContains(t, err, "queue http 404")
	_, err = p.GetBuild(ctx, cicd.BuildRef{Pipeline: "j", ExternalID: srv.URL + "/queue/item/4/"})
	require.Error(t, err)

	// "job#n" shape -> parse the build number and normalize ExternalID
	st, err = p.GetBuild(ctx, cicd.BuildRef{Pipeline: "j", ExternalID: "j#77"})
	require.NoError(t, err)
	assert.Equal(t, cicd.StatusCancelled, st.Status)
	assert.Equal(t, "j#77", st.ExternalID)
	require.NotNil(t, st.StartedAt)
	require.NotNil(t, st.FinishedAt)

	// plain numeric shape (missing ref.Pipeline -> fall back to Extra["job"])
	st, err = p.GetBuild(ctx, cicd.BuildRef{ExternalID: "77"})
	require.NoError(t, err)
	assert.Equal(t, "j#77", st.ExternalID)

	// build-detail error wings
	_, err = p.GetBuild(ctx, cicd.BuildRef{Pipeline: "j", ExternalID: "78"})
	require.ErrorContains(t, err, "build http 404")
	_, err = p.GetBuild(ctx, cicd.BuildRef{Pipeline: "j", ExternalID: "79"})
	require.Error(t, err)

	// non-numeric ExternalID -> lastBuild (here 503 and malformed payload)
	_, err = p.GetBuild(ctx, cicd.BuildRef{Pipeline: "j", ExternalID: "not-a-number"})
	require.ErrorContains(t, err, "lastBuild http 503")

	pb2, err := cicd.New("jenkins", cicd.Config{
		Endpoint: srv.URL, HTTP: srv.Client(), Extra: map[string]string{"job": "jb"},
	})
	require.NoError(t, err)
	_, err = pb2.GetBuild(ctx, cicd.BuildRef{Pipeline: "jb", ExternalID: "not-a-number"})
	require.Error(t, err)
	_, err = pb2.ListArtifacts(ctx, cicd.BuildRef{Pipeline: "jb", ExternalID: "not-a-number"})
	require.Error(t, err)

	// missing job
	noJob, err := cicd.New("jenkins", cicd.Config{Endpoint: srv.URL, HTTP: srv.Client()})
	require.NoError(t, err)
	_, err = noJob.GetBuild(ctx, cicd.BuildRef{ExternalID: "1"})
	require.ErrorContains(t, err, "缺少 job")
	_, err = noJob.ListArtifacts(ctx, cicd.BuildRef{ExternalID: "1"})
	require.ErrorContains(t, err, "缺少 job")

	// transport failure (queue / build / lastBuild shapes)
	pf, err := cicd.New("jenkins", cicd.Config{
		Endpoint: srv.URL, HTTP: epFailClient(), Extra: map[string]string{"job": "j"},
	})
	require.NoError(t, err)
	for _, ref := range []cicd.BuildRef{
		{Pipeline: "j", ExternalID: "77"},
		{Pipeline: "j", ExternalID: srv.URL + "/queue/item/1/"},
		{Pipeline: "j", ExternalID: "zzz"},
	} {
		_, err = pf.GetBuild(ctx, ref)
		require.ErrorContains(t, err, "connection refused")
		_, err = pf.ListArtifacts(ctx, ref)
		require.ErrorContains(t, err, "connection refused")
	}

	// URL with spaces
	pb, err := cicd.New("jenkins", cicd.Config{
		Endpoint: epBadURLEndpoint, Extra: map[string]string{"job": "j"},
	})
	require.NoError(t, err)
	_, err = pb.GetBuild(ctx, cicd.BuildRef{Pipeline: "j", ExternalID: "77"})
	require.Error(t, err)
}

// TestJenkinsProvider_ArtifactsBaseFallback: use p.base as the artifact download base
// when build details have no url; empty artifact list returns a non-nil empty slice.
func TestJenkinsProvider_ArtifactsBaseFallback(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/job/nourl/5/api/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"number":5,"building":true,"result":null,` +
			`"artifacts":[{"relativePath":"out/app.tgz","fileName":"app.tgz"}]}`))
	})
	mux.HandleFunc("/job/noart/6/api/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"number":6,"building":true,"result":null,"artifacts":[]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	p, err := cicd.New("jenkins", cicd.Config{
		Endpoint: srv.URL, HTTP: srv.Client(), Extra: map[string]string{"job": "nourl"},
	})
	require.NoError(t, err)
	ctx := context.Background()

	arts, err := p.ListArtifacts(ctx, cicd.BuildRef{Pipeline: "nourl", ExternalID: "5"})
	require.NoError(t, err)
	require.Len(t, arts, 1)
	assert.Equal(t, srv.URL+"/job/nourl/5/artifact/out/app.tgz", arts[0].URL)

	// building with nil result -> running; ExternalID normalized to job#n
	st, err := p.GetBuild(ctx, cicd.BuildRef{Pipeline: "nourl", ExternalID: "5"})
	require.NoError(t, err)
	assert.Equal(t, cicd.StatusRunning, st.Status)
	assert.Equal(t, "nourl#5", st.ExternalID)

	empty, err := p.ListArtifacts(ctx, cicd.BuildRef{Pipeline: "noart", ExternalID: "6"})
	require.NoError(t, err)
	assert.NotNil(t, empty)
	assert.Empty(t, empty)
}
