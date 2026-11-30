package generator

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
)

func defaultListView() *spec.ListViewSpec {
	return &spec.ListViewSpec{
		Columns: []spec.ColumnSpec{},
	}
}

func buildFiltersFromContract(contract *model.FunctionContract, semantics *model.CapabilitySemantics) []spec.FilterSpec {
	if contract == nil || len(contract.InputSchema) == 0 {
		return nil
	}
	properties := objectProperty(parseJSONObject(json.RawMessage(contract.InputSchema)), "properties")
	if len(properties) == 0 {
		return nil
	}
	pageField := strings.TrimSpace(semantics.PageFieldName)
	pageSizeField := strings.TrimSpace(semantics.PageSizeFieldName)
	keys := make([]string, 0, len(properties))
	for key := range properties {
		if key == pageField || key == pageSizeField {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	filters := make([]spec.FilterSpec, 0, len(keys))
	for _, key := range keys {
		prop := properties[key]
		humanTitle := fallbackLabel(key)
		if humanTitle == "" {
			humanTitle = key
		}
		filters = append(filters, spec.FilterSpec{
			Key:     key,
			Title:   spec.LocalizedText{"zh-CN": humanTitle, "en-US": humanTitle},
			Type:    inferFilterType(prop),
			Options: enumOptionsFromSchema(prop),
		})
	}
	return filters
}

func paginationFromContract(contract *model.FunctionContract, semantics *model.CapabilitySemantics) *spec.PaginationSpec {
	if contract == nil || len(contract.InputSchema) == 0 || semantics == nil {
		return nil
	}
	properties := objectProperty(parseJSONObject(json.RawMessage(contract.InputSchema)), "properties")
	if len(properties) == 0 {
		return nil
	}
	// Pagination is enabled as soon as page matches; page_size participates in the
	// selector mapping only when declared in semantics and present in the schema.
	// Previously a missing either returned nil: with page but no page_size, listQuerySchema
	// lost current while the selector already mapped page to /current, so publish validation always failed (page unpublishable).
	pageField := strings.TrimSpace(semantics.PageFieldName)
	if pageField == "" {
		return nil
	}
	if _, ok := properties[pageField]; !ok {
		return nil
	}
	return &spec.PaginationSpec{
		Enabled:     true,
		DefaultSize: 20,
		PageSizes:   []int{10, 20, 50, 100},
	}
}

// commonPageFieldVariants holds common naming variants for pagination fields. SDK-side payload key
// naming follows each game's style (snake/camel); if the semantics-aggregated default page/page_size
// is absent from the contract schema, probe the variant table as a fallback and write back to semantics,
// so the pagination selector and UI do not silently break on naming differences.
var (
	commonPageFieldVariants     = []string{"page", "pageNo", "pageNum", "current", "offset"}
	commonPageSizeFieldVariants = []string{"page_size", "pageSize", "perPage", "limit"}
)

// resolvePaginationFields corrects the semantics pagination field names to fields actually
// present in the contract schema (write back in place), returning whether both are usable.
func resolvePaginationFields(properties map[string]json.RawMessage, semantics *model.CapabilitySemantics) bool {
	if semantics == nil {
		return false
	}
	pageField := strings.TrimSpace(semantics.PageFieldName)
	if _, ok := properties[pageField]; !ok {
		for _, candidate := range commonPageFieldVariants {
			if _, ok := properties[candidate]; ok {
				pageField = candidate
				break
			}
		}
	}
	pageSizeField := strings.TrimSpace(semantics.PageSizeFieldName)
	if _, ok := properties[pageSizeField]; !ok {
		for _, candidate := range commonPageSizeFieldVariants {
			if _, ok := properties[candidate]; ok {
				pageSizeField = candidate
				break
			}
		}
	}
	if pageField == "" || pageSizeField == "" {
		return false
	}
	if _, ok := properties[pageField]; !ok {
		return false
	}
	if _, ok := properties[pageSizeField]; !ok {
		return false
	}
	semantics.PageFieldName = pageField
	semantics.PageSizeFieldName = pageSizeField
	return true
}

func findCollectionItemsSchema(raw spec.JSONSchema, semantics *model.CapabilitySemantics) json.RawMessage {
	root := parseJSONObject(json.RawMessage(raw))
	if len(root) == 0 {
		return nil
	}
	if items := objectProperty(root, "items"); len(items) > 0 {
		return rawObject(items)
	}

	properties := objectProperty(root, "properties")
	if len(properties) == 0 {
		return nil
	}
	for _, key := range collectionArrayKeys(semantics) {
		prop := objectProperty(properties, key)
		if len(prop) == 0 {
			continue
		}
		if items := objectProperty(prop, "items"); len(items) > 0 {
			return rawObject(items)
		}
	}
	return nil
}

func collectionArrayKeys(semantics *model.CapabilitySemantics) []string {
	keys := []string{}
	if semantics != nil {
		if key := strings.TrimSpace(semantics.ItemsFieldName); key != "" {
			keys = append(keys, key)
		}
	}
	return append(keys, "items", "list", "rows", "data")
}
