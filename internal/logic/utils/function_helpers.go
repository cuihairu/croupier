package utils

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/helper"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"gorm.io/gorm"
)

// ValidateFunctionID ensures function ID is provided.
func ValidateFunctionID(id string) (string, error) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return "", errorx.NewBadRequest("函数ID不能为空")
	}
	return trimmed, nil
}

// BuildFunctionDTO maps model.Function to API type.
func BuildFunctionDTO(fn *model.Function) Function {
	return Function{
		Id:          fn.FunctionID,
		Name:        fn.Name,
		Description: fn.Description,
		Resource:    fn.Resource,
		GameId:      fn.GameID,
		Status:      fn.Status,
		Version:     fn.Version,
		Instances:   fn.Instances,
		SpecFormat:  fn.SpecFormat,
		OpenAPISpec: rawJSONFromValue(fn.OpenAPISpec),
		CreatedAt:   helper.FormatTimestamp(fn.CreatedAt),
		UpdatedAt:   helper.FormatTimestamp(fn.UpdatedAt),
	}
}

// BuildFunctionInstances converts instances to API type.
func BuildFunctionInstances(instances []model.FunctionInstance) []FunctionInstance {
	items := make([]FunctionInstance, 0, len(instances))
	for i := range instances {
		instance := instances[i]
		items = append(items, FunctionInstance{
			AgentId:   instance.AgentID,
			AgentName: instance.AgentName,
			Status:    instance.Status,
			UpdatedAt: helper.FormatTimestamp(instance.UpdatedAt),
		})
	}
	return items
}

// BuildFunctionPermissions converts permissions to API type.
func BuildFunctionPermissions(perms []model.FunctionPermission) []FunctionPermission {
	items := make([]FunctionPermission, 0, len(perms))
	for i := range perms {
		perm := perms[i]
		items = append(items, FunctionPermission{
			Resource: perm.Resource,
			Actions:  DecodeStringSlice(perm.Actions),
			Roles:    DecodeStringSlice(perm.Roles),
		})
	}
	return items
}

func BuildInvokeRequest(functionID string, payload []byte, metadata map[string]string) *sdkv1.InvokeRequest {
	req := &sdkv1.InvokeRequest{
		FunctionId: strings.TrimSpace(functionID),
		Payload:    payload,
	}
	if metadata != nil {
		req.Metadata = metadata
	}
	return req
}

// CheckInvokePermission enforces function-level authorization for invoking a
// function, whether synchronously or as an async task. It is shared by the
// function-invoke path and the task Start API so both entry points apply
// identical authorization and cannot drift.
func CheckInvokePermission(ctx context.Context, svcCtx *svc.ServiceContext, roleNames, permIDs []string, functionID, gameID, env string) error {
	if HasAdminRole(roleNames) {
		return nil
	}
	if svcCtx == nil || svcCtx.FunctionModel == nil {
		return NewPermissionDenied("无权调用该函数（函数权限模型未初始化）", map[string]any{"functionId": functionID})
	}
	perms, err := svcCtx.FunctionModel.ListPermissions(ctx, functionID)
	if err != nil {
		return err
	}
	if allowed, hasRule := FunctionActionAllowed(roleNames, perms, "invoke", gameID, env); hasRule {
		if allowed {
			return nil
		}
		return NewPermissionDenied("无权调用该函数", map[string]any{
			"functionId": functionID,
			"gameId":     gameID,
			"env":        env,
		})
	}
	// Default policy: function:invoke can invoke when no per-function rule exists.
	if HasPermissionID(permIDs, "*") || HasPermissionID(permIDs, "function:invoke") {
		return nil
	}
	return NewPermissionDenied("无权调用该函数（需要 function:invoke 或配置函数权限）", map[string]any{
		"functionId": functionID,
		"required":   []string{"function:invoke"},
	})
}

// EnsureFunctionEnabled is the execution gate for disabled functions (E2):
// the dashboard disable button (setFunctionEnabled) writes functions.status,
// but invoke and task-start paths never read it back, so a "disabled"
// function kept executing. Both entries (functionInvoke and /tasks Start)
// call this before dispatch so the two paths cannot drift — same rationale
// as CheckInvokePermission. The stable error code function_disabled and the
// page generator's same-named diagnostic (dashboard/generator) use one shared semantic vocabulary.
// A missing row in the functions table (not materialized) is not blocked -- the disable write path likewise
// cannot write to a nonexistent row, so blocking semantics and the disable entry point share one truth table.
func EnsureFunctionEnabled(ctx context.Context, svcCtx *svc.ServiceContext, functionID string) error {
	if svcCtx == nil || svcCtx.FunctionModel == nil {
		return nil
	}
	fn, err := svcCtx.FunctionModel.FindByFunctionID(ctx, functionID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil // No materialized row: the disable write path cannot reach it either, so do not block
		}
		return err
	}
	if fn.Status == model.StatusDisabled {
		return errorx.NewConflictWithCode("function_disabled", "函数已禁用，不能执行（可在函数目录重新启用）", nil)
	}
	return nil
}

// ConvertFunctionPermissions converts API permissions to model records.
func ConvertFunctionPermissions(functionID string, perms []FunctionPermission) ([]model.FunctionPermission, error) {
	result := make([]model.FunctionPermission, 0, len(perms))
	for _, perm := range perms {
		if strings.TrimSpace(perm.Resource) == "" {
			return nil, errorx.NewBadRequest("权限资源名称不能为空")
		}
		result = append(result, model.FunctionPermission{
			FunctionID: functionID,
			Resource:   strings.TrimSpace(perm.Resource),
			Actions:    EncodeStringSlice(perm.Actions),
			Roles:      EncodeStringSlice(perm.Roles),
		})
	}
	return result, nil
}

type Function struct {
	Id          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Resource    string          `json:"resource"`
	GameId      string          `json:"gameId"`
	Status      int             `json:"status"`
	Version     string          `json:"version"`
	Instances   int             `json:"instances"`
	SpecFormat  string          `json:"specFormat"`
	OpenAPISpec json.RawMessage `json:"openapiSpec,omitempty"`
	CreatedAt   string          `json:"createdAt"`
	UpdatedAt   string          `json:"updatedAt"`
}

type FunctionInstance struct {
	AgentId   string `json:"agentId"`
	AgentName string `json:"agentName"`
	Status    string `json:"status"`
	UpdatedAt string `json:"updatedAt"`
}

type FunctionPermission struct {
	Resource string   `json:"resource"`
	Actions  []string `json:"actions"`
	Roles    []string `json:"roles"`
}
