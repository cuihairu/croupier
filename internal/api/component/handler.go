// Package component provides the component template CRUD API (V4 three-layer composition).
package component

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/dbenum"

	"github.com/cuihairu/croupier/internal/common/response"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/gin-gonic/gin"
)

// Handler serves /api/v1/component-templates.
type Handler struct {
	model       *model.ComponentTemplateModel
	contractMdl *model.FunctionContractModel
}

// NewHandler creates a handler.
func NewHandler(m *model.ComponentTemplateModel, contractMdl *model.FunctionContractModel) *Handler {
	return &Handler{model: m, contractMdl: contractMdl}
}

// loadContracts loads contracts for the current scope (game/env).
func (h *Handler) loadContracts(c *gin.Context) ([]*model.FunctionContract, error) {
	if h.contractMdl == nil {
		return nil, nil
	}
	gameID := c.GetHeader("X-Game-ID")
	env := c.GetHeader("X-Env")
	return h.contractMdl.ListByScope(c.Request.Context(), gameID, env)
}

// Register wires routes under the given group.
func (h *Handler) Register(g *gin.RouterGroup) {
	g.GET("", h.List)
	g.GET("/", h.List)
	g.GET("/:key", h.Get)
	g.POST("", h.Create)
	g.PUT("/:key", h.Update)
	g.DELETE("/:key", h.Delete)
	g.POST("/regenerate", h.Regenerate)
	g.POST("/seed-demo-constants", h.SeedDemoConstants)
}

// TemplateDTO is the wire shape.
type TemplateDTO struct {
	Key               string          `json:"key"`
	Name              json.RawMessage `json:"name"`
	Description       json.RawMessage `json:"description,omitempty"`
	Category          string          `json:"category,omitempty"`
	Icon              string          `json:"icon,omitempty"`
	RequiredFunctions json.RawMessage `json:"requiredFunctions,omitempty"`
	// Params parameter definitions (U6): the matching node prop is replaced by value at instantiation time.
	Params    json.RawMessage `json:"params,omitempty"`
	Tree      json.RawMessage `json:"tree"`
	Builtin   bool            `json:"builtin"`
	CreatedBy string          `json:"createdBy,omitempty"`
	// Digest fingerprint of the template content (U11 update notice): page snapshots compare against it to detect "a newer version exists".
	Digest string `json:"digest,omitempty"`
	// UpdatedAt time of the last content update (auxiliary info for "template has been revised" notices).
	UpdatedAt time.Time `json:"updatedAt"`
	// Stale marks builtin templates whose recomputation against their
	// dependent contracts no longer matches (contracts changed; refresh via
	// "regenerate from contracts"). Only builtin templates get this flag.
	Stale bool `json:"stale,omitempty"`
}

func toDTO(t *model.ComponentTemplate) TemplateDTO {
	return TemplateDTO{
		Key:               t.Key,
		Name:              json.RawMessage(t.Name),
		Description:       json.RawMessage(t.Description),
		Category:          t.Category,
		Icon:              t.Icon,
		RequiredFunctions: json.RawMessage(t.RequiredFunctions),
		Params:            json.RawMessage(t.Params),
		Tree:              json.RawMessage(t.Tree),
		Builtin:           t.Builtin,
		CreatedBy:         t.CreatedBy,
		Digest:            t.Digest,
		UpdatedAt:         t.UpdatedAt,
	}
}

// TemplateParam is a template parameter definition (U6). prop is restricted
// to a whitelist (display-only fields; execution-related configuration such
// as functionId/linkage/events may not be parameterized).
type TemplateParam struct {
	Key     string          `json:"key"`
	Label   json.RawMessage `json:"label,omitempty"`
	NodeID  string          `json:"nodeId"`
	Prop    string          `json:"prop"`
	Default json.RawMessage `json:"default,omitempty"`
}

// parameterizableProps is the whitelist of props that parameters may replace (display-only).
var parameterizableProps = map[string]bool{
	"title":   true,
	"span":    true,
	"autoRun": true,
}

// paramsJSONMarshal is an injection seam for json.Marshal (defaults to the
// production behavior; tests swap it to cover the canonical serialization
// failure branch).
var paramsJSONMarshal = json.Marshal

// validateTemplateParams validates parameter definitions: key non-empty and
// unique, nodeId present in the tree, prop within the whitelist. Returns the
// canonical JSON; empty/absent input returns nil.
func validateTemplateParams(raw, tree json.RawMessage) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "[]" {
		return nil, nil
	}
	var params []TemplateParam
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, fmt.Errorf("params 格式无效: %w", err)
	}
	// collect the set of node ids in the tree
	nodeIDs := map[string]bool{}
	collectTreeNodeIDs(tree, nodeIDs)
	seen := map[string]bool{}
	for i, p := range params {
		if strings.TrimSpace(p.Key) == "" {
			return nil, fmt.Errorf("params[%d].key 不能为空", i)
		}
		if seen[p.Key] {
			return nil, fmt.Errorf("params key 重复: %s", p.Key)
		}
		seen[p.Key] = true
		if !nodeIDs[p.NodeID] {
			return nil, fmt.Errorf("params[%d].nodeId（%s）不存在于 tree", i, p.NodeID)
		}
		if !parameterizableProps[p.Prop] {
			return nil, fmt.Errorf("params[%d].prop（%s）不在可参数化白名单（title/span/autoRun）", i, p.Prop)
		}
	}
	out, err := paramsJSONMarshal(params)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// collectTreeNodeIDs recursively collects node ids within the tree (PageNode[]).
func collectTreeNodeIDs(tree json.RawMessage, out map[string]bool) {
	var nodes []struct {
		ID       string          `json:"id"`
		Children json.RawMessage `json:"children"`
	}
	if err := json.Unmarshal(tree, &nodes); err != nil {
		return
	}
	for _, n := range nodes {
		if n.ID != "" {
			out[n.ID] = true
		}
		if len(n.Children) > 0 {
			collectTreeNodeIDs(n.Children, out)
		}
	}
}

// List serves GET /component-templates.
func (h *Handler) List(c *gin.Context) {
	opts := model.ComponentTemplateListOptions{
		PaginationOptions: model.PaginationOptions{
			Page:     queryInt(c, "page", 1),
			PageSize: queryInt(c, "pageSize", 50),
		},
		Category:    c.Query("category"),
		BuiltinOnly: c.Query("builtinOnly") == "true",
	}
	items, total, err := h.model.List(c.Request.Context(), opts)
	if err != nil {
		response.Error(c, err)
		return
	}
	staleSet := h.computeStaleKeys(c.Request.Context(), c.GetHeader("X-Game-ID"), c.GetHeader("X-Env"), items)
	response.Success(c, gin.H{
		"items": mapFn(items, func(t model.ComponentTemplate) TemplateDTO {
			dto := toDTO(&t)
			dto.Stale = staleSet[t.Key]
			return dto
		}),
		"total": total,
	})
}

func (h *Handler) listContractsByScope(ctx context.Context, gameID, env string) ([]*model.FunctionContract, error) {
	if h.contractMdl == nil {
		return nil, nil
	}
	return h.contractMdl.ListByScope(ctx, gameID, env)
}

// computeStaleKeys detects stale builtin templates: it recomputes the same
// template families (single-function/query/CRUD) in memory from the current
// scope contracts and marks a template stale when its Tree differs. Only
// builtin templates participate; returns an empty set when contracts are
// unavailable or absent (no false positives).
func (h *Handler) computeStaleKeys(ctx context.Context, gameID, env string, items []model.ComponentTemplate) map[string]bool {
	contracts, err := h.listContractsByScope(ctx, gameID, env)
	if err != nil || len(contracts) == 0 {
		return nil
	}
	expected := map[string]string{}
	for _, ct := range contracts {
		if ct == nil || strings.TrimSpace(ct.FunctionID) == "" {
			continue
		}
		if tpl := buildSingleFunctionTemplate(ct); tpl != nil {
			expected[tpl.Key] = string(tpl.Tree)
		}
		if tpl := buildQueryTemplate(ct); tpl != nil {
			expected[tpl.Key] = string(tpl.Tree)
		}
	}
	byResource := map[string][]*model.FunctionContract{}
	for _, ct := range contracts {
		if ct == nil || strings.TrimSpace(ct.ResourceKey) == "" {
			continue
		}
		byResource[ct.ResourceKey] = append(byResource[ct.ResourceKey], ct)
	}
	for resource, list := range byResource {
		var listFn, getFn, createFn, updateFn, deleteFn *model.FunctionContract
		for _, ct := range list {
			switch ct.Capability {
			case dbenum.CapabilityCollectionQuery:
				listFn = ct
			case dbenum.CapabilityItemQuery:
				getFn = ct
			case dbenum.CapabilityCreate:
				createFn = ct
			case dbenum.CapabilityUpdate:
				updateFn = ct
			case dbenum.CapabilityDelete:
				deleteFn = ct
			}
		}
		if listFn == nil || getFn == nil {
			continue
		}
		var fns []string
		fns = append(fns, listFn.FunctionID, getFn.FunctionID)
		expected["crud--"+sanitizeKey(resource)] = buildCRUDTree(listFn, getFn, createFn, updateFn, deleteFn, &fns)
	}
	stale := map[string]bool{}
	for _, item := range items {
		if !item.Builtin {
			continue
		}
		exp, ok := expected[item.Key]
		if !ok {
			// generation conditions vanished (function deleted or capability changed so this family is no longer generated)
			if isBuiltinFamily(item.Key) {
				stale[item.Key] = true
			}
			continue
		}
		if string(item.Tree) != exp {
			stale[item.Key] = true
		}
	}
	return stale
}

// isBuiltinFamily reports whether key belongs to an auto-generated family (fn--/crud--/query--).
func isBuiltinFamily(key string) bool {
	return strings.HasPrefix(key, "fn--") ||
		strings.HasPrefix(key, "crud--") ||
		strings.HasPrefix(key, "query--")
}

// Get serves GET /component-templates/:key.
func (h *Handler) Get(c *gin.Context) {
	tpl, err := h.model.FindByKey(c.Request.Context(), c.Param("key"))
	if err != nil {
		response.NotFound(c, "组件模板不存在")
		return
	}
	response.Success(c, toDTO(tpl))
}

// CreateRequest is the POST body.
type CreateRequest struct {
	Key               string          `json:"key" binding:"required"`
	Name              json.RawMessage `json:"name" binding:"required"`
	Description       json.RawMessage `json:"description,omitempty"`
	Category          string          `json:"category,omitempty"`
	Icon              string          `json:"icon,omitempty"`
	RequiredFunctions json.RawMessage `json:"requiredFunctions,omitempty"`
	Params            json.RawMessage `json:"params,omitempty"`
	Tree              json.RawMessage `json:"tree" binding:"required"`
}

// Create serves POST /component-templates.
func (h *Handler) Create(c *gin.Context) {
	var req CreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if strings.TrimSpace(req.Key) == "" {
		response.BadRequest(c, "key 不能为空")
		return
	}
	params, err := validateTemplateParams(req.Params, req.Tree)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	tpl := &model.ComponentTemplate{
		Key:               req.Key,
		Name:              model.JSON(req.Name),
		Description:       model.JSON(req.Description),
		Category:          req.Category,
		Icon:              req.Icon,
		RequiredFunctions: model.JSON(req.RequiredFunctions),
		Params:            model.JSON(params),
		Tree:              model.JSON(req.Tree),
		Builtin:           false,
		CreatedBy:         currentUser(c),
	}
	if err := h.model.Create(c.Request.Context(), tpl); err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, toDTO(tpl))
}

// Update serves PUT /component-templates/:key.
func (h *Handler) Update(c *gin.Context) {
	tpl, err := h.model.FindByKey(c.Request.Context(), c.Param("key"))
	if err != nil {
		response.NotFound(c, "组件模板不存在")
		return
	}
	var req CreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	params, err := validateTemplateParams(req.Params, req.Tree)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	updates := map[string]interface{}{
		"name":    model.JSON(req.Name),
		"tree":    model.JSON(req.Tree),
		"builtin": false,
		"digest":  model.ComputeTemplateDigest(model.JSON(req.Tree)),
	}
	if params != nil {
		updates["params"] = model.JSON(params)
	}
	if req.Description != nil {
		updates["description"] = model.JSON(req.Description)
	}
	if req.Category != "" {
		updates["category"] = req.Category
	}
	if req.Icon != "" {
		updates["icon"] = req.Icon
	}
	if req.RequiredFunctions != nil {
		updates["required_functions"] = model.JSON(req.RequiredFunctions)
	}
	if err := h.model.Update(c.Request.Context(), tpl.ID, updates); err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, gin.H{"updated": tpl.Key})
}

// Delete serves DELETE /component-templates/:key.
func (h *Handler) Delete(c *gin.Context) {
	tpl, err := h.model.FindByKey(c.Request.Context(), c.Param("key"))
	if err != nil {
		response.NotFound(c, "组件模板不存在")
		return
	}
	if err := h.model.Delete(c.Request.Context(), tpl.ID); err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, gin.H{"deleted": tpl.Key})
}

func queryInt(c *gin.Context, key string, def int) int {
	v := strings.TrimSpace(c.Query(key))
	if v == "" {
		return def
	}
	n := 0
	for _, ch := range v {
		if ch < '0' || ch > '9' {
			return def
		}
		n = n*10 + int(ch-'0')
	}
	return n
}

func mapFn[T any, R any](items []T, fn func(T) R) []R {
	out := make([]R, len(items))
	for i, item := range items {
		out[i] = fn(item)
	}
	return out
}

func currentUser(c *gin.Context) string {
	if v, ok := c.Get("username"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// Regenerate serves POST /component-templates/regenerate:
// scans all contracts in the current scope and generates/updates builtin component templates.
func (h *Handler) Regenerate(c *gin.Context) {
	// fetch the current scope contracts from FunctionContractModel
	contracts, err := h.loadContracts(c)
	if err != nil {
		response.Error(c, err)
		return
	}
	if err := h.RegenerateFromContracts(c.Request.Context(), contracts); err != nil {
		response.Error(c, err)
		return
	}
	response.Success(c, gin.H{"regenerated": len(contracts)})
}
