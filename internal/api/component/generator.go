// Package component includes the template generator: function contracts →
// default component templates.
//
// Design: every registered function automatically gets a corresponding
// component template (a single-function component) that users can drag in and
// use directly; users can also select multiple canvas nodes and save them as a
// new composite component (a multi-function wrapper).
package component

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
)

// buildSingleFunctionTemplateFn is the injectable seam for
// buildSingleFunctionTemplate (defaults to production behavior; replaced in
// tests to cover the tpl==nil defensive branch).
var buildSingleFunctionTemplateFn = buildSingleFunctionTemplate

// generateSingleFunctionTemplates is the injectable seam for
// Handler.GenerateSingleFunctionTemplates (defaults to production behavior;
// replaced in tests to cover the error propagation branch).
var generateSingleFunctionTemplates = func(h *Handler, ctx context.Context, contracts []*model.FunctionContract) error {
	return h.GenerateSingleFunctionTemplates(ctx, contracts)
}

// GenerateSingleFunctionTemplates generates default component templates for a
// batch of function contracts. One component per function:
// list→table, get→field card, others→form.
// An existing builtin template with the same key is updated (idempotent).
func (h *Handler) GenerateSingleFunctionTemplates(ctx context.Context, contracts []*model.FunctionContract) error {
	for _, c := range contracts {
		if c == nil || strings.TrimSpace(c.FunctionID) == "" {
			continue
		}
		tpl := buildSingleFunctionTemplateFn(c)
		if tpl == nil {
			continue
		}
		if err := h.model.UpsertBuiltin(ctx, tpl); err != nil {
			slog.WarnContext(ctx, "component template generate", "functionId", c.FunctionID, "err", err)
		}
	}
	return nil
}

// buildSingleFunctionTemplate derives a component template from a single
// contract.
func buildSingleFunctionTemplate(c *model.FunctionContract) *model.ComponentTemplate {
	fid := c.FunctionID
	resource := c.ResourceKey
	if resource == "" {
		parts := strings.SplitN(fid, ".", 2)
		if len(parts) > 0 {
			resource = parts[0]
		}
	}

	// Derive the view type
	view := "form" // default: form
	switch c.Capability {
	case dbenum.CapabilityCollectionQuery:
		view = "table"
	case dbenum.CapabilityItemQuery:
		view = "fields"
	}

	// Build the minimal tree (isomorphic to the editor's PageNode)
	tree := buildNodeJSON(fid, view, resource)

	// Name
	name := fmt.Sprintf(`{"zh-CN":%q}`, resource+"·"+lastSegment(fid))
	desc := fmt.Sprintf(`{"zh-CN":%q}`, fid)

	return &model.ComponentTemplate{
		Key:               "fn--" + sanitizeKey(fid),
		Name:              model.JSON(name),
		Description:       model.JSON(desc),
		Category:          "函数组件",
		Icon:              iconForView(view),
		RequiredFunctions: model.JSON(fmt.Sprintf(`[%q]`, fid)),
		Tree:              model.JSON(tree),
		Builtin:           true,
	}
}

// buildNodeJSON builds the PageNode JSON of a single-function component.
func buildNodeJSON(fid, view, resource string) string {
	var node string
	switch view {
	case "table":
		node = fmt.Sprintf(`[{"id":"fn","type":"fnTable","props":{"functionId":%q,"title":%q,"span":24,"autoRun":true,"columns":[],"rowActions":[]}}]`, fid, resource)
	case "fields":
		node = fmt.Sprintf(`[{"id":"fn","type":"fnFields","props":{"functionId":%q,"title":%q,"span":12,"autoRun":true}}]`, fid, resource)
	default:
		node = fmt.Sprintf(`[{"id":"fn","type":"fnForm","props":{"functionId":%q,"title":%q,"span":24,"display":"inline"}}]`, fid, resource)
	}
	return node
}

// GenerateCRUDTemplate generates a "resource management" composite component
// for resources with full CRUD capability.
// Requires collection_query + item_query + at least one write operation.
func (h *Handler) GenerateCRUDTemplate(ctx context.Context, resource string, contracts []*model.FunctionContract) error {
	var listFn, getFn, createFn, updateFn, deleteFn *model.FunctionContract
	for _, c := range contracts {
		if c.ResourceKey != resource {
			continue
		}
		switch c.Capability {
		case dbenum.CapabilityCollectionQuery:
			listFn = c
		case dbenum.CapabilityItemQuery:
			getFn = c
		case dbenum.CapabilityCreate:
			createFn = c
		case dbenum.CapabilityUpdate:
			updateFn = c
		case dbenum.CapabilityDelete:
			deleteFn = c
		}
	}

	// At least list + get are required
	if listFn == nil || getFn == nil {
		return nil
	}

	var fns []string
	fns = append(fns, listFn.FunctionID, getFn.FunctionID)

	// Build the composite tree: table + detail modal + action modal
	tree := buildCRUDTree(listFn, getFn, createFn, updateFn, deleteFn, &fns)

	name := fmt.Sprintf(`{"zh-CN":%q}`, resource+" 管理")
	desc := crudTemplateDescription(crudMissingCapabilities(createFn, updateFn, deleteFn))

	tpl := &model.ComponentTemplate{
		Key:               "crud--" + sanitizeKey(resource),
		Name:              model.JSON(name),
		Description:       desc,
		Category:          "资源管理",
		Icon:              "AppstoreOutlined",
		RequiredFunctions: model.JSON(toJSONStringArray(fns)),
		Tree:              model.JSON(tree),
		Builtin:           true,
	}
	return h.model.UpsertBuiltin(ctx, tpl)
}

// crudMissingCapabilities lists the write capabilities a CRUD template does not
// cover (capability names match the dbenum capability machine identifiers).
// Entries for missing capabilities are not generated (no empty nodes left in
// the tree), so the gap must be declared explicitly — otherwise the template
// card looks like full CRUD while actually offering only the read flow.
func crudMissingCapabilities(createFn, updateFn, deleteFn *model.FunctionContract) []string {
	missing := make([]string, 0, 3)
	for _, op := range []struct {
		cap dbenum.Capability
		fn  *model.FunctionContract
	}{
		{dbenum.CapabilityCreate, createFn},
		{dbenum.CapabilityUpdate, updateFn},
		{dbenum.CapabilityDelete, deleteFn},
	} {
		if op.fn == nil {
			missing = append(missing, op.cap.String())
		}
	}
	return missing
}

// crudTemplateDescription generates the CRUD template description: the full
// flow when capabilities are complete; names the gaps when write capabilities
// are missing. Both the template list and the "start from template" cards show
// this description, so users know the flow is incomplete before instantiating
// rather than having to infer it from "no corresponding node in the tree".
func crudTemplateDescription(missing []string) model.JSON {
	if len(missing) == 0 {
		return model.JSON(`{"zh-CN":"列表查看 → 详情 → 增删改操作（自动生成）"}`)
	}
	return model.JSON(fmt.Sprintf(`{"zh-CN":"列表查看 → 详情（自动生成）；缺 %s 能力，未生成对应入口"}`,
		strings.Join(missing, "/")))
}

// crudInputKey derives the identity/primary-key field name from a contract's
// input schema: preferred common names first (id/uid/uuid), then the sole
// property, falling back to the first property name. It maps table row fields
// into the detail/edit/delete form parameters — without this mapping, modals
// opened from row actions cannot get the current row's identity.
func crudInputKey(c *model.FunctionContract) string {
	if c == nil {
		return "id"
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(c.InputSchema, &schema); err != nil || len(schema.Properties) == 0 {
		return "id"
	}
	names := make([]string, 0, len(schema.Properties))
	for n := range schema.Properties {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, preferred := range []string{"id", "uid", "uuid"} {
		for _, n := range names {
			if n == preferred {
				return n
			}
		}
	}
	return names[0]
}

// buildCRUDTree builds the PageNode tree of a CRUD composite component. Row
// actions map the current row into the detail/edit/delete forms via the "row
// identity field"; delete goes through a dangerous-action confirm modal;
// create goes through the table toolbar entry.
// Write operations with missing capabilities get no entry (no empty nodes left
// in the tree).
func buildCRUDTree(listFn, getFn, createFn, updateFn, deleteFn *model.FunctionContract, fns *[]string) string {
	nodes := []string{}

	// Row identity field (the list's output column name) is the item_query
	// contract's primary key
	rowKey := crudInputKey(getFn)
	// Target parameter name → row field expression (normalized at compile time
	// into a row.<field> mapping)
	paramOf := func(c *model.FunctionContract) string {
		return fmt.Sprintf(`{"%s":"{{row.%s}}"}`, crudInputKey(c), rowKey)
	}

	// Main table + row actions (detail/edit/delete)
	rowActions := []string{
		fmt.Sprintf(`{"label":"查看详情","targetSection":"detail-modal","params":%s}`, paramOf(getFn)),
	}
	if updateFn != nil {
		rowActions = append(rowActions,
			fmt.Sprintf(`{"label":"编辑","targetSection":"edit-modal","params":%s}`, paramOf(updateFn)))
	}
	if deleteFn != nil {
		rowActions = append(rowActions,
			fmt.Sprintf(`{"label":"删除","targetSection":"delete-modal","params":%s,"danger":true}`, paramOf(deleteFn)))
	}
	tableNode := fmt.Sprintf(`{"id":"table","type":"fnTable","props":{"functionId":%q,"title":%q,"span":24,"autoRun":true,"columns":[],"rowActions":[%s]}}`,
		listFn.FunctionID, listFn.ResourceKey, strings.Join(rowActions, ","))
	nodes = append(nodes, tableNode)

	// Detail modal
	detailModal := fmt.Sprintf(`{"id":"detail-modal","type":"modal","props":{"title":%q,"width":"medium","sectionKey":"detail-modal"},"children":[{"id":"detail-fields","type":"fnFields","props":{"functionId":%q,"span":24,"autoRun":true}}]}`,
		"详情", getFn.FunctionID)
	nodes = append(nodes, detailModal)

	// Create entry (root-level button compiles into the table toolbar) + create
	// modal (when create exists)
	if createFn != nil {
		*fns = append(*fns, createFn.FunctionID)
		nodes = append(nodes,
			`{"id":"create-btn","type":"button","props":{"title":"新建","onClick":{"kind":"openModal","target":"create-modal"}}}`,
			fmt.Sprintf(`{"id":"create-modal","type":"modal","props":{"title":%q,"width":"medium","sectionKey":"create-modal"},"children":[{"id":"create-form","type":"fnForm","props":{"functionId":%q,"span":24,"display":"inline","onSuccess":{"kind":"refreshNode","target":"table"}}}]}`,
				"新建", createFn.FunctionID))
	}

	// Edit modal (when update exists)
	if updateFn != nil {
		*fns = append(*fns, updateFn.FunctionID)
		updateModal := fmt.Sprintf(`{"id":"edit-modal","type":"modal","props":{"title":%q,"width":"medium","sectionKey":"edit-modal"},"children":[{"id":"edit-form","type":"fnForm","props":{"functionId":%q,"span":24,"display":"inline","onSuccess":{"kind":"refreshNode","target":"table"}}}]}`,
			"编辑", updateFn.FunctionID)
		nodes = append(nodes, updateModal)
	}

	// Delete modal (row action carries danger → confirm first on open)
	// (when delete exists)
	if deleteFn != nil {
		*fns = append(*fns, deleteFn.FunctionID)
		deleteModal := fmt.Sprintf(`{"id":"delete-modal","type":"modal","props":{"title":%q,"width":"medium","sectionKey":"delete-modal"},"children":[{"id":"delete-form","type":"fnForm","props":{"functionId":%q,"span":24,"display":"inline","onSuccess":{"kind":"refreshNode","target":"table"}}}]}`,
			"删除确认", deleteFn.FunctionID)
		nodes = append(nodes, deleteModal)
	}

	return "[" + strings.Join(nodes, ",") + "]"
}

// GenerateQueryTemplate generates a "query panel + result table" composite
// template (query--<fid>) for collection_query functions with required/optional
// query parameters: fill the form → refreshOn links the table to re-run
// automatically with the parameters.
func (h *Handler) GenerateQueryTemplate(ctx context.Context, c *model.FunctionContract) error {
	tpl := buildQueryTemplate(c)
	if tpl == nil {
		return nil
	}
	return h.model.UpsertBuiltin(ctx, tpl)
}

// buildQueryTemplate derives a "query composite" template from the contract;
// returns nil when there are no query parameters.
func buildQueryTemplate(c *model.FunctionContract) *model.ComponentTemplate {
	if c == nil || c.Capability != dbenum.CapabilityCollectionQuery {
		return nil
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(c.InputSchema, &schema); err != nil || len(schema.Properties) == 0 {
		return nil // no query parameters: the single-table template already covers it
	}

	fid := c.FunctionID
	resource := c.ResourceKey
	if resource == "" {
		resource = lastSegment(fid)
	}
	// refreshOnNode references the form node id: after instantiateTemplate
	// remaps node ids, it resolves at compile time to the form section key
	// (safe against key drift).
	tree := fmt.Sprintf(`[
	  {"id":"qform","type":"fnForm","props":{"functionId":%q,"title":"查询条件","span":24,"display":"inline","autoRun":false,"refreshOnNode":["qform"]}},
	  {"id":"qtable","type":"fnTable","props":{"functionId":%q,"title":"查询结果","span":24,"autoRun":false,"columns":[],"rowActions":[],"refreshOnNode":["qform"]}}
	]`, fid, fid)

	return &model.ComponentTemplate{
		Key:               "query--" + sanitizeKey(fid),
		Name:              model.JSON(fmt.Sprintf(`{"zh-CN":%q}`, resource+"·查询")),
		Description:       model.JSON(`{"zh-CN":"查询条件 + 结果表格（条件变化自动刷新）"}`),
		Category:          "查询组合",
		Icon:              "SearchOutlined",
		RequiredFunctions: model.JSON(fmt.Sprintf(`[%q]`, fid)),
		Tree:              model.JSON(tree),
		Builtin:           true,
	}
}

// RegenerateFromContracts scans all contracts and generates single-function
// templates + CRUD composite templates.
func (h *Handler) RegenerateFromContracts(ctx context.Context, contracts []*model.FunctionContract) error {
	// 1. Single-function templates
	if err := generateSingleFunctionTemplates(h, ctx, contracts); err != nil {
		return fmt.Errorf("single function templates: %w", err)
	}

	// 2. collection_query with query parameters → query composite templates
	for _, c := range contracts {
		if err := h.GenerateQueryTemplate(ctx, c); err != nil {
			slog.WarnContext(ctx, "query template generate", "functionId", c.FunctionID, "err", err)
		}
	}

	// 3. Group by resource and generate CRUD templates
	byResource := make(map[string][]*model.FunctionContract)
	for _, c := range contracts {
		if c.ResourceKey != "" {
			byResource[c.ResourceKey] = append(byResource[c.ResourceKey], c)
		}
	}
	for resource := range byResource {
		if err := h.GenerateCRUDTemplate(ctx, resource, byResource[resource]); err != nil {
			slog.WarnContext(ctx, "crud template generate", "resource", resource, "err", err)
		}
	}

	return nil
}

// Helper functions

func sanitizeKey(s string) string {
	var b strings.Builder
	for _, ch := range strings.ToLower(s) {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' || ch == '.' {
			b.WriteRune(ch)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func lastSegment(s string) string {
	parts := strings.Split(s, ".")
	return parts[len(parts)-1]
}

func iconForView(view string) string {
	switch view {
	case "table":
		return "TableOutlined"
	case "fields":
		return "ProfileOutlined"
	default:
		return "FormOutlined"
	}
}

func toJSONStringArray(arr []string) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, s := range arr {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(fmt.Sprintf("%q", s))
	}
	b.WriteByte(']')
	return b.String()
}
