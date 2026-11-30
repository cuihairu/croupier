package openapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/platform/provider"
	"github.com/stretchr/testify/require"
)

// Capability matrix #14 (Batch A) regression: retry wait changed from linear
// (i+1)s to a constant 1s; the succeed-after-retry path must not break (real wait <= RetryCount x 1s).
func TestProviderCallRetryConstantBackOffSucceedsAfter5xx(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&hits, 1) <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	p := NewProvider()
	require.NoError(t, p.Init(context.Background(), provider.ProviderConfig{
		Enabled: true,
		Config: map[string]interface{}{
			"baseUrl":    srv.URL,
			"retryCount": 2,
			"methods": []interface{}{
				map[string]interface{}{"name": "get_x", "path": "/x", "method": "GET"},
			},
		},
	}))
	p.httpClient = srv.Client()

	start := time.Now()
	data, err := p.Call(context.Background(), "get_x", nil)
	require.NoError(t, err)
	require.NotNil(t, data)
	require.EqualValues(t, 3, atomic.LoadInt32(&hits))
	// Constant 1s: two retry waits >= 2s (old linear impl was 1s+2s=3s; no upper
	// bound asserted - only the lower bound proves the wait happened, avoiding slow-machine jitter false reds).
	require.GreaterOrEqual(t, time.Since(start), 2*time.Second)
}
