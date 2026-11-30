package function

import (
	"context"
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/logic/utils"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
)

type FunctionDetailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// Get function details
func NewFunctionDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *FunctionDetailLogic {
	return &FunctionDetailLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *FunctionDetailLogic) FunctionDetail(req *FunctionDetailRequest) (*FunctionDetailResponse, error) {
	functionID, err := utils.ValidateFunctionID(req.ID)
	if err != nil {
		return nil, err
	}

	// Check whether the function exists in the database or the runtime registry
	fn, err := l.svcCtx.FunctionModel.FindByFunctionID(l.ctx, functionID)
	if err != nil {
		// Not found in the database, check the runtime registry
		rt := loadRuntimeFunctionDetail(l.svcCtx.RegistryStore, functionID)
		if rt == nil {
			// Not found in the runtime registry either, return an error
			return nil, errorx.NewNotFound("函数不存在: " + functionID)
		}
		// Found in the runtime registry, create a database record
		fn, err = getOrCreateFunctionRecord(l.ctx, l.svcCtx, functionID)
		if err != nil {
			return nil, err
		}
	}

	rt := loadRuntimeFunctionDetail(l.svcCtx.RegistryStore, functionID)
	desc := FunctionDescriptor{}
	descs, err := l.svcCtx.FunctionModel.ListDescriptors(l.ctx, functionID)
	if err == nil && len(descs) > 0 {
		desc = FunctionDescriptor{
			Input:  rawJSONFromValue(descs[0].Input),
			Output: rawJSONFromValue(descs[0].Output),
			Schema: rawJSONFromValue(descs[0].Schema),
		}
	} else if rt != nil {
		desc = rt.descriptor
	}

	name := strings.TrimSpace(fn.Name)
	if name == "" {
		name = functionID
	}
	gameID := strings.TrimSpace(fn.GameID)
	if gameID == "" && rt != nil {
		gameID = rt.gameID
	}
	version := strings.TrimSpace(fn.Version)
	if version == "" && rt != nil {
		version = rt.version
	}
	instances := fn.Instances
	if instances == 0 && rt != nil {
		instances = rt.instances
	}

	return &FunctionDetailResponse{
		Function: Function{
			ID:          fn.FunctionID,
			Name:        name,
			Description: fn.Description,
			Resource:    fn.Resource,
			GameId:      gameID,
			Status:      fn.Status,
			Version:     version,
			Instances:   instances,
			SpecFormat:  fn.SpecFormat,
			OpenAPISpec: rawJSONFromValue(fn.OpenAPISpec),
			CreatedAt:   utils.FormatTimestamp(fn.CreatedAt),
			UpdatedAt:   utils.FormatTimestamp(fn.UpdatedAt),
		},
		Descriptor: desc,
	}, nil
}

type runtimeFunctionDetail struct {
	version    string
	gameID     string
	instances  int
	descriptor FunctionDescriptor
}

func loadRuntimeFunctionDetail(store *registry.Store, functionID string) *runtimeFunctionDetail {
	if store == nil {
		return nil
	}

	store.Mu().RLock()
	defer store.Mu().RUnlock()

	out := &runtimeFunctionDetail{}
	for _, sess := range store.AgentsUnsafe() {
		if sess == nil {
			continue
		}
		if meta, ok := sess.Functions[functionID]; ok {
			out.instances++
			if out.version == "" && meta.Version != "" {
				out.version = meta.Version
			}
			if out.gameID == "" && sess.GameID != "" {
				out.gameID = sess.GameID
			}
		}
	}
	if op, err := store.GetOpenAPI(functionID); err == nil && op != nil {
		out.descriptor.Schema = rawJSONFromValue(extractOperationRequestSchema(op))
		if op.RequestBody != nil && op.RequestBody.Value != nil {
			out.descriptor.Input = rawJSONFromValue(op.RequestBody.Value)
		}
		if op.Responses != nil {
			out.descriptor.Output = rawJSONFromValue(op.Responses)
		}
	} else if out.instances > 0 {
		if op := BuildFallbackOpenAPIOperation(functionID); op != nil {
			out.descriptor.Schema = rawJSONFromValue(extractOperationRequestSchema(op))
			if op.RequestBody != nil && op.RequestBody.Value != nil {
				out.descriptor.Input = rawJSONFromValue(op.RequestBody.Value)
			}
			if op.Responses != nil {
				out.descriptor.Output = rawJSONFromValue(op.Responses)
			}
		}
	}
	if out.instances == 0 && out.version == "" && out.gameID == "" &&
		len(out.descriptor.Input) == 0 && len(out.descriptor.Output) == 0 && len(out.descriptor.Schema) == 0 {
		return nil
	}
	return out
}
