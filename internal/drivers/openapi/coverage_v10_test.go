// Coverage target (group J): provider.go discoverMethodsFromSpec HTTP response body read
// failure branches (403.3,404.17 and 404.17,406.4).
//
// Setup: the httptest server declares a Content-Length larger than the bytes written and returns,
// so the client io.ReadAll deterministically gets unexpected EOF (no real network failure needed).
package openapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/provider"
	"github.com/stretchr/testify/require"
)

func TestDiscoverMethodsReadAllTruncatedBodyV10(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1024")
		// Declare 1024 bytes but write only a small chunk: after the connection closes the client reads unexpected EOF.
		_, _ = w.Write([]byte(`{"openapi":"3.0.3","info":{"title":"t","version":"1"`))
	}))
	defer srv.Close()

	p := NewProvider()
	require.NoError(t, p.Init(context.Background(), provider.ProviderConfig{
		Enabled: true,
		Config:  map[string]interface{}{"baseUrl": "http://example.com"},
	}))

	err := p.discoverMethodsFromSpec(context.Background(), srv.URL+"/spec.json")
	require.Error(t, err)
	require.Contains(t, err.Error(), "unexpected EOF")
}
