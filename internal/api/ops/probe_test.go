package ops

// Third-party service health probe endpoint tests (OPEN-ISSUES #57):
// channel whitelist (unknown → 404), unconfigured target → configured=false,
// URL channel probing an httptest target successfully, SMTP unconfigured
// degradation, and the update channel reading L3 via systemUpdateCheckURLFn.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/settings"
	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/gin-gonic/gin"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// seedStore, tests-only: the underlying store handle of settings.Current() (for writing L3 + Reload).
var seedStore *model.PlatformSettingModel

func setupProbeRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	settings.ResetForTest()
	db, err := gorm.Open(gsqlite.Open(t.TempDir()+"/probe.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, model.AutoMigrate(db))
	seedStore = model.NewPlatformSettingModel(db)
	settings.InitLayered(context.Background(), &settings.ConfigInput{}, seedStore)
	t.Cleanup(settings.ResetForTest)

	r := gin.New()
	h := NewHandler(NewService(nil))
	r.POST("/probes/:channel", h.ThirdPartyProbe)
	return r
}

func seedProbeSetting(t *testing.T, key, val string) {
	t.Helper()
	require.NoError(t, seedStore.Set(context.Background(), key, json.RawMessage(`"`+val+`"`), "tester"))
	settings.Current().Reload(context.Background(), seedStore)
}

func postProbe(r *gin.Engine, channel string) (int, string) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/probes/"+channel, nil)
	r.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestThirdPartyProbe(t *testing.T) {
	r := setupProbeRouter(t)

	// Unknown channel → 404
	code, body := postProbe(r, "ldap")
	require.Equal(t, http.StatusNotFound, code)
	assert.Contains(t, body, "未知探针渠道")

	// Unconfigured: configured=false (200)
	code, body = postProbe(r, "dingtalk")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `"configured":false`)

	// SMTP unconfigured, same shape
	_, body = postProbe(r, "smtp")
	assert.Contains(t, body, `"configured":false`)

	// webhook channel: L3 configured with an httptest target → probe succeeds
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	seedProbeSetting(t, settings.KeyNotifyWebhookURL, srv.URL)
	code, body = postProbe(r, "webhook")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `"configured":true`)
	assert.Contains(t, body, `"ok":true`)
	assert.Contains(t, body, `"status":200`)

	// update channel: reads L3 via systemUpdateCheckURLFn
	seedProbeSetting(t, settings.KeySystemUpdateCheckURL, srv.URL)
	_, body = postProbe(r, "update")
	assert.Contains(t, body, `"ok":true`)

	// 5xx target = reachable but unhealthy
	srv503 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv503.Close()
	seedProbeSetting(t, settings.KeyNotifyWebhookURL, srv503.URL)
	_, body = postProbe(r, "webhook")
	assert.Contains(t, body, `"ok":false`)
	assert.Contains(t, body, `"status":503`)
}
