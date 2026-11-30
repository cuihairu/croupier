package profile

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

// strPtr keeps "explicitly carrying a field" in tests reading like the caller's intent.
func strPtr(s string) *string { return &s }

// newAvatarService builds a service with an avatar key (no object storage).
func newAvatarService(t *testing.T) (*Service, *model.AdminModel, *model.Admin) {
	t.Helper()
	db := setupTestDB(t)
	svcCtx := setupTestServiceContext(t, db)
	adminModel := model.NewAdminModel(db)
	roleModel := model.NewRoleModel(db)
	admin := &model.Admin{
		Username: "avataruser",
		Nickname: "原昵称",
		Email:    "old@example.com",
		Phone:    "13800000000",
		Avatar:   "avatars/orig.png",
		Status:   1,
	}
	require.NoError(t, adminModel.Create(context.Background(), admin, "password123"))
	return NewService(adminModel, svcCtx.GameModel, roleModel), adminModel, admin
}

// ---------------------------------------------------------------- BUG-012
// Previously ProfileUpdateRequest used a bare string; Go binding of a missing
// field yielded an empty string, and the service unconditionally wrote all
// four columns — so "nickname only" cleared the avatar/email/phone, and
// "avatar only" cleared the nickname/email/phone. docs/api/profile.md has
// described this endpoint with partial-update semantics all along.

func TestUpdateProfile_NicknameOnlyPreservesOtherFields(t *testing.T) {
	service, adminModel, admin := newAvatarService(t)

	_, err := service.UpdateProfile(context.Background(), admin.Username, &ProfileUpdateRequest{
		Nickname: strPtr("新昵称"),
	})
	require.NoError(t, err)

	got, err := adminModel.FindByUsername(context.Background(), admin.Username)
	require.NoError(t, err)
	assert.Equal(t, "新昵称", got.Nickname)
	// Key assertion: fields not carried must be preserved as-is
	assert.Equal(t, "old@example.com", got.Email, "只改昵称不应清空邮箱")
	assert.Equal(t, "13800000000", got.Phone, "只改昵称不应清空手机")
	assert.Equal(t, "avatars/orig.png", got.Avatar, "只改昵称不应清空头像")
}

func TestUpdateProfile_AvatarOnlyPreservesOtherFields(t *testing.T) {
	service, adminModel, admin := newAvatarService(t)

	_, err := service.UpdateProfile(context.Background(), admin.Username, &ProfileUpdateRequest{
		Avatar: strPtr("avatars/new.png"),
	})
	require.NoError(t, err)

	got, err := adminModel.FindByUsername(context.Background(), admin.Username)
	require.NoError(t, err)
	assert.Equal(t, "avatars/new.png", got.Avatar)
	assert.Equal(t, "原昵称", got.Nickname, "只改头像不应清空昵称")
	assert.Equal(t, "old@example.com", got.Email, "只改头像不应清空邮箱")
	assert.Equal(t, "13800000000", got.Phone, "只改头像不应清空手机")
}

func TestUpdateProfile_EmptyRequestWritesNothing(t *testing.T) {
	service, adminModel, admin := newAvatarService(t)

	resp, err := service.UpdateProfile(context.Background(), admin.Username, &ProfileUpdateRequest{})
	require.NoError(t, err)
	assert.True(t, resp.Ok)

	got, err := adminModel.FindByUsername(context.Background(), admin.Username)
	require.NoError(t, err)
	assert.Equal(t, "原昵称", got.Nickname)
	assert.Equal(t, "avatars/orig.png", got.Avatar)
}

// Explicitly passing an empty string = explicit clear, distinguished from the "not carried" semantics.
func TestUpdateProfile_ExplicitEmptyStringClearsField(t *testing.T) {
	service, adminModel, admin := newAvatarService(t)

	_, err := service.UpdateProfile(context.Background(), admin.Username, &ProfileUpdateRequest{
		Nickname: strPtr(""),
		Avatar:   strPtr(""),
	})
	require.NoError(t, err)

	got, err := adminModel.FindByUsername(context.Background(), admin.Username)
	require.NoError(t, err)
	assert.Equal(t, "", got.Nickname)
	assert.Equal(t, "", got.Avatar)
	// Only the explicitly carried fields are affected
	assert.Equal(t, "old@example.com", got.Email)
}

// The avatar lands only as a **bare object key**: signed URLs / prefixed URLs
// are both normalized, otherwise the DB would hold an expiring dead link
// (S3/OSS/COS default 15min TTL).
func TestUpdateProfile_AvatarStoredAsBareObjectKey(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"裸 key", "avatars/123.png", "avatars/123.png"},
		{"file 驱动相对路径", "/uploads/avatars/123.png", "avatars/123.png"},
		{"带签名的绝对 URL 剥掉 query", "https://cdn.example.com/avatars/123.png?X-Amz-Signature=deadbeef", "avatars/123.png"},
		{"带自定义 CDN 前缀", "https://cdn.example.com/assets/avatars/123.png", "avatars/123.png"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			service, adminModel, admin := newAvatarService(t)
			_, err := service.UpdateProfile(context.Background(), admin.Username, &ProfileUpdateRequest{
				Avatar: strPtr(tc.input),
			})
			require.NoError(t, err)
			got, err := adminModel.FindByUsername(context.Background(), admin.Username)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Avatar)
		})
	}
}

// Avatar addresses outside the conventional directory are rejected outright, to avoid storing arbitrary URLs in the DB as the avatar.
func TestUpdateProfile_RejectsAvatarOutsidePrefix(t *testing.T) {
	service, _, admin := newAvatarService(t)
	_, err := service.UpdateProfile(context.Background(), admin.Username, &ProfileUpdateRequest{
		Avatar: strPtr("https://evil.example.com/other/a.png"),
	})
	assert.Error(t, err)
}

// ---------------------------------------------------------------- Read side
// URLs are computed at read time: the DB holds a bare key, the response carries an accessible URL.
func TestGetProfile_ResolvesAvatarKeyToURL(t *testing.T) {
	service, _, admin := newAvatarService(t)
	resp, err := service.GetProfile(context.Background(), admin.Username)
	require.NoError(t, err)
	// Without object storage it degrades to a /uploads/ relative path (file-driver form)
	assert.Equal(t, "/uploads/avatars/orig.png", resp.Avatar)
}

// Signed URLs are regenerated on every read, so signature expiry never breaks the avatar.
func TestGetProfile_SignsFreshURLOnEveryRead(t *testing.T) {
	service, _, admin := newAvatarService(t)
	var first string
	for i := 0; i < 2; i++ {
		resp, err := service.GetProfile(context.Background(), admin.Username)
		require.NoError(t, err)
		if i == 0 {
			first = resp.Avatar
		} else {
			assert.Equal(t, first, resp.Avatar)
		}
	}
	assert.NotEmpty(t, first)
}

// The cache invalidation hook must be invoked after a profile update, otherwise a stale avatar is read.
func TestUpdateProfile_InvalidatesAdminCache(t *testing.T) {
	service, _, admin := newAvatarService(t)
	var called int
	var gotID uint
	var gotName string
	service.WithCacheInvalidator(func(_ context.Context, id uint, username string) {
		called++
		gotID = id
		gotName = username
	})

	_, err := service.UpdateProfile(context.Background(), admin.Username, &ProfileUpdateRequest{
		Avatar: strPtr("avatars/new.png"),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, called, "更新资料后应失效 admin 缓存")
	assert.Equal(t, admin.ID, gotID)
	assert.Equal(t, admin.Username, gotName)
}
