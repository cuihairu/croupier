package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	functionv1 "github.com/cuihairu/croupier/pkg/pb/croupier/function/v1"
	"github.com/stretchr/testify/assert"
)

// UpdateFunction: a concurrent delete between service.Get and service.Update's
// Exists check makes Update return ErrNotFound; response.Error(c, err) then
// falls back to 500 for non-errorx errors. That branch is only reachable via the
// Get/Exists TOCTOU window, so high-frequency concurrent deletes trigger it.
func TestHandler_UpdateFunction_DeletedBetweenGetAndUpdate(t *testing.T) {
	router, service := setupTestRouter()

	if err := service.Register(testCtx(), &functionv1.FunctionMetadata{Id: "race.update", Name: "Race"}); err != nil {
		t.Fatalf("register: %v", err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = service.Delete(testCtx(), "race.update")
				_ = service.Register(testCtx(), &functionv1.FunctionMetadata{Id: "race.update"})
			}
		}()
	}

	hitInternalError := false
	for i := 0; i < 10000 && !hitInternalError; i++ {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/metadata/functions/race.update", strings.NewReader(`{"name":"Updated"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		switch w.Code {
		case http.StatusInternalServerError:
			// Get succeeded but the function was deleted before Update -> service.Update returns ErrNotFound -> 500
			hitInternalError = true
		case http.StatusOK, http.StatusNotFound:
			// 200 = fully successful; 404 = gone at Get; both are race states, retry
		default:
			t.Fatalf("unexpected status %d: %s", w.Code, w.Body.String())
		}
	}
	close(stop)
	wg.Wait()

	assert.True(t, hitInternalError, "expected TOCTOU window to trigger service.Update error path (500)")
}
