package utils

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

var ErrCurrentUserNotFound = errors.New("未找到登录用户")

// CurrentUsername extracts the authenticated username from context.
func CurrentUsername(ctx context.Context) (string, error) {
	if ctx == nil {
		return "", errors.New("请求上下文不存在")
	}
	username, _ := ctx.Value("username").(string)
	username = strings.TrimSpace(username)
	if username == "" {
		return "", ErrCurrentUserNotFound
	}
	return username, nil
}

// LoadCurrentAdmin fetches the admin record + roles for the current request.
func LoadCurrentAdmin(ctx context.Context, svcCtx *svc.ServiceContext) (*model.Admin, []model.Role, error) {
	if svcCtx == nil || svcCtx.AdminModel == nil {
		return nil, nil, errors.New("管理员模型未初始化")
	}

	username, err := CurrentUsername(ctx)
	if err != nil {
		return nil, nil, err
	}

	// Query admin info via cache. CurrentUsername already guarantees a non-empty name + an empty name now
	// raises an error directly + FindByUsername errors for nonexistent users, so nil only occurs
	// together with err (already checked above); there is no need to check admin == nil again.
	admin, err := svcCtx.GetAdminByUsernameCached(ctx, username)
	if err != nil {
		return nil, nil, errorx.NewInternalError("查询管理员失败")
	}

	// Query role info via cache
	roles, err := svcCtx.GetAdminRolesCached(ctx, admin.ID)
	if err != nil {
		return nil, nil, errorx.NewInternalError("查询管理员角色失败")
	}
	return admin, roles, nil
}

// DecodeStringSlice decodes a JSON array into a slice of strings.
func DecodeStringSlice(data model.JSON) []string {
	if len(data) == 0 {
		return nil
	}
	var values []string
	if err := json.Unmarshal(data, &values); err != nil {
		return nil
	}
	return values
}

// EncodeStringSlice encodes a string slice into JSON for persistence.
func EncodeStringSlice(values []string) model.JSON {
	bytes, _ := json.Marshal(values)
	return model.JSON(bytes)
}

// HasAdminRole reports whether the provided role names contain an admin-level role.
func HasAdminRole(roles []string) bool {
	for _, role := range roles {
		switch strings.ToLower(strings.TrimSpace(role)) {
		case "admin", "super_admin":
			return true
		}
	}
	return false
}
