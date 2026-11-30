package profile

// Coverage sweep follow-up tests: the HTTP layer and production config source
// of notification-channels.
//
// Existing notification_channels_test.go all use the WithNotifyBaseStatus injection
// path, leaving the production reader readBaseStatus (settings singleton) and the
// GetNotificationChannels handler at 0%. This file covers:
//   - handler layer (401 when username is missing / 200 with all three channels);
//   - readBaseStatus zero-config defaults (the settings singleton is nil in this
//     test package, and all Layered getters have nil guards, so behavior is deterministic);
//   - the fallback branch when baseStatus is not injected;
//   - WithObjectStore wiring plus the resolveAvatar branch that degrades to a
//     placeholder when signing fails.
//
// Known unreachable (no forced path): ChangePassword's UpdatePassword/Update/
// BumpTokenVersion error branches require the model layer to fail only after
// both ValidatePassword and FindByUsername succeed -- this cannot be constructed
// against the same live DB without an intrusive mock model, and the package has
// no model mock facilities; left as a documented gap per existing practice.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/platform/objstore"
)

// errStore is a Store stand-in whose SignedURL always fails: simulates an unavailable signing service.
type errStore struct{}

func (errStore) Put(context.Context, string, objstore.ReadSeeker, int64, string) error {
	return errors.New("not implemented")
}
func (errStore) SignedURL(context.Context, string, string, time.Duration) (string, error) {
	return "", errors.New("sign failed")
}
func (errStore) Get(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("not implemented")
}
func (errStore) Delete(context.Context, string) error { return errors.New("not implemented") }
func (errStore) List(context.Context, string, string, string, int) (objstore.ListResult, error) {
	return objstore.ListResult{}, errors.New("not implemented")
}
func (errStore) CreatePrefix(context.Context, string) error { return errors.New("not implemented") }
func (errStore) RenamePrefix(context.Context, string, string) error {
	return errors.New("not implemented")
}

var _ objstore.Store = errStore{}

// Handler returns 401 when username is missing (this handler was previously at 0%).
func TestHandler_GetNotificationChannels_RequiresUsername(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewHandler(&Service{})
	ctx, rec := newProfileTestContext("GET", "/api/v1/profile/notification-channels", "")
	handler.GetNotificationChannels(ctx)
	assertProfileHTTPStatus(t, rec, http.StatusUnauthorized)
	assertProfileErrorCode(t, rec, "unauthorized")
}

// Handler happy path: 200 with all three channels present (in_app/email/sms).
func TestHandler_GetNotificationChannels_ReturnsAllChannels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, _ := newChannelService(t, "13800000000", "a@b.c", nil)
	handler := NewHandler(svc)
	ctx, rec := newProfileTestContext("GET", "/api/v1/profile/notification-channels", "")
	ctx.Set("username", "chanuser")
	handler.GetNotificationChannels(ctx)

	assertProfileHTTPStatus(t, rec, http.StatusOK)
	var body struct {
		Channels []NotificationChannelState `json:"channels"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Channels, 3)
	keys := map[string]bool{}
	for _, ch := range body.Channels {
		keys[ch.Key] = true
	}
	assert.True(t, keys["in_app"] && keys["email"] && keys["sms"], "channels = %v", body.Channels)
}

// readBaseStatus is the production config source: with a nil settings singleton
// (not initialized by this package's tests), each getter's zero-value guard yields
// zero-config defaults -- in-app enabled, email disabled, SMTP unconfigured.
func TestReadBaseStatus_NilSingletonYieldsZeroConfigDefaults(t *testing.T) {
	st := readBaseStatus()
	assert.True(t, st.InAppEnabled, "站内信零配置即通")
	assert.False(t, st.EmailEnabled)
	assert.False(t, st.SMTPConfigured)
}

// Without an injected notifyBase it falls back to the production reader (the
// baseStatus fallback branch): under zero config, email correctly reports
// unavailable while in-app is available.
func TestGetNotificationChannels_FallsBackToProductionBaseStatus(t *testing.T) {
	svc, _ := newChannelService(t, "", "", nil)
	// Override the seam injected by newChannelService to exercise the production path.
	svc.notifyBase = nil

	resp := svc.GetNotificationChannels(context.Background(), "chanuser")
	inApp := channelByKey(t, resp, "in_app")
	assert.True(t, inApp.Available)
	assert.True(t, inApp.UserEnabled)
	email := channelByKey(t, resp, "email")
	assert.False(t, email.Available, "零配置 SMTP 不得声称可用")
	assert.Equal(t, "smtp_not_configured", email.Reason)
}

// Effective once WithObjectStore is wired: when signing fails the avatar degrades
// to an empty string (frontend placeholder), while reading the profile itself
// does not error.
func TestWithObjectStore_SignedURLFailureDegradesAvatar(t *testing.T) {
	service, _, admin := newAvatarService(t)
	service.WithObjectStore(errStore{})

	require.NotNil(t, service.objectStore, "WithObjectStore 应装配 store")
	resp, err := service.GetProfile(context.Background(), admin.Username)
	require.NoError(t, err)
	assert.Empty(t, resp.Avatar, "签名失败应退化为占位图而非报错")
}
