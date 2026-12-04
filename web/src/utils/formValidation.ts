/**
 * SUI-021: pre-save/pre-publish validation of form presentation config.
 *
 * Aligned item by item with `internal/dashboard/spec/form_validation.go`
 * (`ValidateFormPresentations`): configs the server would reject are caught
 * up front before the draft is submitted, with locatable errors. Rules:
 *
 * - field keys are non-empty and unique; a field that cannot be resolved in
 *   jsonSchema reports `form_field_unknown`;
 * - group keys are non-empty and unique; group fields must be declared in
 *   `form.fields` (undeclared or unresolvable ones report
 *   `form_group_field_unknown`); fields are not repeated within a group
 *   (`form_group_field_duplicate`) and a field is not claimed by two groups
 *   (`form_group_field_conflict`);
 * - widget names must be inside the controlled enum (`form_widget_invalid`)
 *   and the schema types a widget accepts must match the field type
 *   (`form_widget_incompatible`) — DateRange/RichText are declared but not
 *   implemented, so no compatibility check runs; unknown/absent schema types
 *   skip the check; type arrays match loosely;
 * - field width must be within 0..12 (`form_width_invalid`).
 *
 * SUI-033 named presentation variants (SUI-031 protocol): variant keys are
 * non-empty and unique (`form_variant_key_missing` /
 * `form_variant_key_conflict`), defaultVariant must resolve to a declared
 * variant (`form_variant_default_unknown`), variant field keys must resolve
 * in jsonSchema (`form_variant_field_unknown`), presentation overrides follow
 * the same widget/width rules as base fields, and call-related key overrides
 * are illegal (`form_variant_illegal_override`, equivalent to the UnknownKeys
 * audit in the Go side's `FormVariantFieldSpec.UnmarshalJSON` — browser JSON
 * parsing does not drop keys, so out-of-whitelist keys are counted directly).
 *
 * Unknown field paths are decided uniformly by `unknownFieldPaths` /
 * `resolveFieldSchema` from `fieldPath.ts` (covering group fields and JSON
 * Pointer `~0`/`~1` escaping). Field resolution runs only when jsonSchema is
 * an object with non-empty `properties`; root arrays/scalars/schemas without
 * properties are skipped to avoid false positives on valid configs.
 *
 * Pure function, no side effects, idempotent: it only reads its input and can
 * be reused on both the save and publish paths.
 */
import type {
  FormFieldSpec,
  FormGroupSpec,
  FormPresentationSpec,
  FormVariantFieldSpec,
  FormVariantSpec,
  FormWidget,
  JSONSchema,
} from '@/types/dashboard';
import { resolveFieldSchema, unknownFieldPaths, type SchemaNode } from './fieldPath';
import { widgetCapability } from './widgetCapabilities';

/** One validation issue: field points at the concrete entry (such as
    `operation.form.fields[2].width`). */
export interface FormValidationIssue {
  field: string;
  message: string;
  code: string;
}

/** Whether the field schema is resolvable: root is an object with non-empty
    top-level properties. */
function hasObjectProperties(schema: unknown): boolean {
  if (typeof schema !== 'object' || schema === null || Array.isArray(schema)) return false;
  const properties = (schema as SchemaNode)['properties'];
  return (
    typeof properties === 'object' &&
    properties !== null &&
    !Array.isArray(properties) &&
    Object.keys(properties as Record<string, unknown>).length > 0
  );
}

/** Field schema type (a string or a type array); undefined when
    unknown/absent. */
function schemaTypesOf(node: SchemaNode | null): string[] | undefined {
  if (!node) return undefined;
  const type = node['type'];
  if (typeof type === 'string') return type ? [type] : undefined;
  if (Array.isArray(type)) {
    const list = type.filter((item): item is string => typeof item === 'string');
    return list.length ? list : undefined;
  }
  return undefined;
}

/** Widget-to-schema-type compatibility: type arrays match loosely; unknown
    types or unimplemented widgets are skipped. */
function widgetCompatible(widget: FormWidget, types: string[] | undefined): boolean | undefined {
  if (types === undefined) return undefined;
  const capability = widgetCapability(widget);
  // DateRange/RichText are declared but unimplemented; the capability table has
  // no rule for them, so the compatibility check is skipped.
  if (!capability) return undefined;
  return types.some((type) => capability.acceptedTypes.includes(type));
}

/** Narrow an unknown value to "object and not array". */
function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

/** Set of presentation-override keys allowed on variant fields (aligned with
 *  the Go `variantFieldKnownKeys`; keep both sides in sync when adding a
 *  presentation override field). */
const variantFieldKnownKeys: ReadonlySet<string> = new Set([
  'key',
  'widget',
  'label',
  'placeholder',
  'description',
  'role',
  'unit',
  'perTarget',
  'width',
  'order',
  'enumOptions',
  'remoteOptions',
  'widgetProps',
]);

/** Illegal override keys on variant fields (keys outside the whitelist;
    sorted so diagnostics stay stable). */
export function unknownVariantOverrideKeys(field: unknown): string[] {
  const record = asRecord(field);
  if (!record) return [];
  return Object.keys(record)
    .filter((key) => !variantFieldKnownKeys.has(key))
    .sort();
}

/** Unknown-field detection: reuses fieldPath's unknownFieldPaths (group
 *  fields included) and returns a `key: reason` map so callers can locate
 *  issues per field and carry the resolution failure reason verbatim. */
function unknownReasons(
  fields: Array<{ key: string }>,
  groupFields: string[],
  schema: unknown,
): Map<string, string> {
  const entries = unknownFieldPaths(fields, groupFields, schema);
  const result = new Map<string, string>();
  for (const entry of entries) {
    const at = entry.indexOf('：');
    const key = at < 0 ? entry : entry.slice(0, at);
    const reason = at < 0 ? '' : entry.slice(at + 1);
    result.set(key, reason);
  }
  return result;
}

/** Validate a single FormPresentationSpec. */
export function validateFormPresentation(
  spec: FormPresentationSpec,
  fieldPrefix: string,
): FormValidationIssue[] {
  const issues: FormValidationIssue[] = [];
  if (!spec || typeof spec !== 'object') return issues;

  const schema = spec.jsonSchema;
  const resolvable = hasObjectProperties(schema);

  const fields = Array.isArray(spec.fields) ? spec.fields : [];
  const groups = Array.isArray(spec.groups) ? spec.groups : [];
  const groupFields = groups.flatMap((group) =>
    Array.isArray(group?.fields)
      ? group.fields.filter((item): item is string => typeof item === 'string')
      : [],
  );
  // Run the shared diagnostics once (same source as the renderer's SUI-019 warning).
  const unknown = resolvable
    ? unknownReasons(
        fields.map((field) => ({ key: typeof field?.key === 'string' ? field.key : '' })),
        groupFields,
        schema,
      )
    : new Map<string, string>();

  const declaredKeys = new Set<string>();
  fields.forEach((field, index) => {
    const base = `${fieldPrefix}.fields[${index}]`;
    const rawKey = typeof field?.key === 'string' ? field.key : '';
    const key = rawKey.trim();
    if (key === '') {
      issues.push({
        field: `${base}.key`,
        message: 'form field key is required',
        code: 'form_field_key_missing',
      });
      return;
    }
    if (declaredKeys.has(key)) {
      issues.push({
        field: `${base}.key`,
        message: `form field key ${JSON.stringify(key)} is declared more than once`,
        code: 'form_field_duplicate',
      });
    }
    declaredKeys.add(key);

    const reason = unknown.get(rawKey);
    if (reason !== undefined) {
      issues.push({
        field: `${base}.key`,
        message: `form field ${JSON.stringify(rawKey)} cannot be resolved in jsonSchema: ${reason}`,
        code: 'form_field_unknown',
      });
    }

    const widget = field?.widget as FormWidget | string | undefined;
    if (widget !== undefined && widget !== '') {
      if (!widgetCapability(widget)) {
        issues.push({
          field: `${base}.widget`,
          message: `unknown form widget ${JSON.stringify(widget)}`,
          code: 'form_widget_invalid',
        });
      } else if (resolvable && reason === undefined) {
        const target = resolveFieldSchema(schema, rawKey);
        const types = schemaTypesOf(target.schema);
        if (widgetCompatible(widget as FormWidget, types) === false) {
          issues.push({
            field: `${base}.widget`,
            message: `widget ${JSON.stringify(widget)} is not compatible with schema type ${
              types?.join('/') ?? 'unknown'
            }`,
            code: 'form_widget_incompatible',
          });
        }
      }
    }

    const width = field?.width;
    if (typeof width === 'number' && !Number.isNaN(width) && (width < 0 || width > 12)) {
      issues.push({
        field: `${base}.width`,
        message: 'form field width must be 0 (unset) or between 1 and 12',
        code: 'form_width_invalid',
      });
    }
  });

  const seenGroups = new Set<string>();
  const fieldGroups = new Map<string, string>();
  groups.forEach((group, index) => {
    const base = `${fieldPrefix}.groups[${index}]`;
    const groupKey = typeof group?.key === 'string' ? group.key.trim() : '';
    if (groupKey === '') {
      issues.push({
        field: `${base}.key`,
        message: 'form group key is required',
        code: 'form_group_key_missing',
      });
    } else if (seenGroups.has(groupKey)) {
      issues.push({
        field: `${base}.key`,
        message: `form group key ${JSON.stringify(groupKey)} is declared more than once`,
        code: 'form_group_key_duplicate',
      });
    }
    seenGroups.add(groupKey);

    const groupID = groupKey === '' ? `#${index}` : groupKey;
    const rawFields = Array.isArray(group?.fields) ? group.fields : [];
    const seenInGroup = new Set<string>();
    rawFields.forEach((rawKey, itemIndex) => {
      const itemField = `${base}.fields[${itemIndex}]`;
      const key = typeof rawKey === 'string' ? rawKey.trim() : '';
      if (key === '') {
        issues.push({
          field: itemField,
          message: 'form group field key is empty',
          code: 'form_group_field_unknown',
        });
        return;
      }

      let reason = unknown.get(rawKey) ?? '';
      if (!declaredKeys.has(key)) {
        reason = reason ? `${reason}; ` : '';
        reason += 'field is not declared in form.fields';
      }
      if (reason) {
        issues.push({
          field: itemField,
          message: `form group field ${JSON.stringify(rawKey)} is invalid: ${reason}`,
          code: 'form_group_field_unknown',
        });
      }

      if (seenInGroup.has(key)) {
        issues.push({
          field: itemField,
          message: `form group field ${JSON.stringify(rawKey)} is declared more than once in group ${JSON.stringify(
            group?.key ?? '',
          )}`,
          code: 'form_group_field_duplicate',
        });
        return;
      }
      seenInGroup.add(key);

      const owner = fieldGroups.get(key);
      if (owner !== undefined && owner !== groupID) {
        issues.push({
          field: itemField,
          message: `form field ${JSON.stringify(rawKey)} is assigned to both group ${JSON.stringify(
            owner,
          )} and group ${JSON.stringify(group?.key ?? '')}`,
          code: 'form_group_field_conflict',
        });
        return;
      }
      fieldGroups.set(key, groupID);
    });
  });

  // Named display variants (SUI-031 protocol, SUI-033 validation) - aligned
  // with the Go validateFormPresentation.
  const variants: FormVariantSpec[] = Array.isArray(spec.variants) ? spec.variants : [];
  const variantKeys = new Set<string>();
  variants.forEach((variant, index) => {
    const base = `${fieldPrefix}.variants[${index}]`;
    const variantRaw = asRecord(variant);
    if (!variantRaw) return;
    const variantKey = typeof variantRaw['key'] === 'string' ? variantRaw['key'].trim() : '';
    if (variantKey === '') {
      issues.push({
        field: `${base}.key`,
        message: 'form variant key is required',
        code: 'form_variant_key_missing',
      });
    } else if (variantKeys.has(variantKey)) {
      issues.push({
        field: `${base}.key`,
        message: `form variant key ${JSON.stringify(variantKey)} is declared more than once`,
        code: 'form_variant_key_conflict',
      });
    }
    if (variantKey !== '') variantKeys.add(variantKey);

    const variantFields = Array.isArray(variantRaw['fields'])
      ? (variantRaw['fields'] as unknown[]).filter(
          (item): item is FormVariantFieldSpec => typeof item === 'object' && item !== null,
        )
      : [];
    const variantGroupFields = Array.isArray(variantRaw['groups'])
      ? (variantRaw['groups'] as unknown[]).flatMap((group) => {
          const fields = asRecord(group)?.['fields'];
          return Array.isArray(fields)
            ? fields.filter((item): item is string => typeof item === 'string')
            : [];
        })
      : [];
    // Schema resolution for variant field keys (variant group fields
    // included), sharing the same detection as the base fields.
    const variantUnknown = resolvable
      ? unknownReasons(
          variantFields.map((item) => ({
            key: (asRecord(item)?.['key'] as string | undefined) ?? '',
          })),
          variantGroupFields,
          schema,
        )
      : new Map<string, string>();

    const seenVariantFields = new Set<string>();
    variantFields.forEach((item, itemIndex) => {
      const vbase = `${base}.fields[${itemIndex}]`;
      const illegal = unknownVariantOverrideKeys(item);
      if (illegal.length > 0) {
        issues.push({
          field: `${vbase}.key`,
          message: `form variant field overrides call-affecting keys: ${illegal.join(', ')}`,
          code: 'form_variant_illegal_override',
        });
      }
      const rawKey = (asRecord(item)?.['key'] as string | undefined) ?? '';
      const key = rawKey.trim();
      if (key === '') {
        issues.push({
          field: `${vbase}.key`,
          message: 'form variant field key is required',
          code: 'form_variant_field_key_missing',
        });
        return;
      }
      if (seenVariantFields.has(key)) {
        issues.push({
          field: `${vbase}.key`,
          message: `form variant field key ${JSON.stringify(key)} is declared more than once`,
          code: 'form_variant_field_duplicate',
        });
      }
      seenVariantFields.add(key);

      const reason = variantUnknown.get(rawKey);
      if (reason !== undefined) {
        issues.push({
          field: `${vbase}.key`,
          message: `form variant field ${JSON.stringify(rawKey)} cannot be resolved in jsonSchema: ${reason}`,
          code: 'form_variant_field_unknown',
        });
      }

      const widget = asRecord(item)?.['widget'] as FormWidget | string | undefined;
      if (widget !== undefined && widget !== '') {
        if (!widgetCapability(widget)) {
          issues.push({
            field: `${vbase}.widget`,
            message: `unknown form widget ${JSON.stringify(widget)}`,
            code: 'form_widget_invalid',
          });
        } else if (resolvable && reason === undefined) {
          const target = resolveFieldSchema(schema, rawKey);
          const types = schemaTypesOf(target.schema);
          if (widgetCompatible(widget as FormWidget, types) === false) {
            issues.push({
              field: `${vbase}.widget`,
              message: `widget ${JSON.stringify(widget)} is not compatible with schema type ${
                types?.join('/') ?? 'unknown'
              }`,
              code: 'form_widget_incompatible',
            });
          }
        }
      }

      const width = asRecord(item)?.['width'];
      if (typeof width === 'number' && !Number.isNaN(width) && (width < 0 || width > 12)) {
        issues.push({
          field: `${vbase}.width`,
          message: 'form field width must be 0 (unset) or between 1 and 12',
          code: 'form_width_invalid',
        });
      }
    });

    const variantGroups = Array.isArray(variantRaw['groups'])
      ? (variantRaw['groups'] as unknown[]).filter(
          (item): item is FormGroupSpec => typeof item === 'object' && item !== null,
        )
      : [];
    const seenVariantGroups = new Set<string>();
    const variantFieldGroups = new Map<string, string>();
    variantGroups.forEach((group, groupIndex) => {
      const gbase = `${base}.groups[${groupIndex}]`;
      const groupKey = typeof group?.key === 'string' ? group.key.trim() : '';
      if (groupKey === '') {
        issues.push({
          field: `${gbase}.key`,
          message: 'form variant group key is required',
          code: 'form_group_key_missing',
        });
      } else if (seenVariantGroups.has(groupKey)) {
        issues.push({
          field: `${gbase}.key`,
          message: `form variant group key ${JSON.stringify(groupKey)} is declared more than once`,
          code: 'form_group_key_duplicate',
        });
      }
      seenVariantGroups.add(groupKey);

      const variantGroupID = groupKey === '' ? `#${groupIndex}` : groupKey;
      const rawFields = Array.isArray(group?.fields) ? group.fields : [];
      const seenInVariantGroup = new Set<string>();
      rawFields.forEach((rawKey, itemIndex) => {
        const itemField = `${gbase}.fields[${itemIndex}]`;
        const key = typeof rawKey === 'string' ? rawKey.trim() : '';
        if (key === '') {
          issues.push({
            field: itemField,
            message: 'form variant group field key is empty',
            code: 'form_group_field_unknown',
          });
          return;
        }

        // Variant group field reference targets: jsonSchema must resolve and
        // the field must be declared in the base fields or this variant's
        // fields (rendering uses the merged field set).
        let reason = variantUnknown.get(rawKey) ?? '';
        if (!declaredKeys.has(key) && !seenVariantFields.has(key)) {
          reason = reason ? `${reason}; ` : '';
          reason += 'field is not declared in form.fields or variant fields';
        }
        if (reason) {
          issues.push({
            field: itemField,
            message: `form variant group field ${JSON.stringify(rawKey)} is invalid: ${reason}`,
            code: 'form_group_field_unknown',
          });
        }

        if (seenInVariantGroup.has(key)) {
          issues.push({
            field: itemField,
            message: `form group field ${JSON.stringify(rawKey)} is declared more than once in group ${JSON.stringify(
              group?.key ?? '',
            )}`,
            code: 'form_group_field_duplicate',
          });
          return;
        }
        seenInVariantGroup.add(key);

        const owner = variantFieldGroups.get(key);
        if (owner !== undefined && owner !== variantGroupID) {
          issues.push({
            field: itemField,
            message: `form field ${JSON.stringify(rawKey)} is assigned to both group ${JSON.stringify(
              owner,
            )} and group ${JSON.stringify(group?.key ?? '')}`,
            code: 'form_group_field_conflict',
          });
          return;
        }
        variantFieldGroups.set(key, variantGroupID);
      });
    });
  });

  const defaultVariant = typeof spec.defaultVariant === 'string' ? spec.defaultVariant.trim() : '';
  if (defaultVariant !== '' && !variantKeys.has(defaultVariant)) {
    issues.push({
      field: `${fieldPrefix}.defaultVariant`,
      message: `form defaultVariant ${JSON.stringify(spec.defaultVariant)} does not match any declared variant`,
      code: 'form_variant_default_unknown',
    });
  }

  return issues;
}

// ---------------------------------------------------------------------------
// Walk every FormPresentationSpec of a whole PageSpec (aligned with the Go
// ValidateFormPresentations)
// ---------------------------------------------------------------------------

/** Normalize a loosely shaped form object into a FormPresentationSpec, then validate. */
function validateLooseForm(value: unknown, fieldPrefix: string, out: FormValidationIssue[]): void {
  const form = asRecord(value);
  if (!form) return;
  const rawSchema = form['jsonSchema'];
  const rawFields = form['fields'];
  const rawGroups = form['groups'];
  const rawVariants = form['variants'];
  const defaultVariant = form['defaultVariant'];
  const spec: FormPresentationSpec = {
    jsonSchema: (asRecord(rawSchema) as JSONSchema | null) ?? {},
    fields: Array.isArray(rawFields)
      ? rawFields.filter((item): item is FormFieldSpec => typeof item === 'object' && item !== null)
      : [],
    groups: Array.isArray(rawGroups)
      ? rawGroups.filter((item): item is FormGroupSpec => typeof item === 'object' && item !== null)
      : [],
    variants: Array.isArray(rawVariants)
      ? rawVariants.filter(
          (item): item is FormVariantSpec => typeof item === 'object' && item !== null,
        )
      : [],
    defaultVariant: typeof defaultVariant === 'string' ? defaultVariant : undefined,
  };
  out.push(...validateFormPresentation(spec, fieldPrefix));
}

/** Walk all form locations of a PageSpec-like object (resource/operation/task/report/composite). */
export function collectFormValidationIssues(page: unknown): FormValidationIssue[] {
  const issues: FormValidationIssue[] = [];
  const root = asRecord(page);
  if (!root) return issues;

  const resource = asRecord(root['resource']);
  if (resource) {
    validateLooseForm(resource['createForm'], 'resource.createForm', issues);
    validateLooseForm(resource['updateForm'], 'resource.updateForm', issues);
    const actions = resource['actions'];
    if (Array.isArray(actions)) {
      actions.forEach((action, index) => {
        validateLooseForm(asRecord(action)?.['form'], `resource.actions[${index}].form`, issues);
      });
    }
  }

  validateLooseForm(asRecord(root['operation'])?.['form'], 'operation.form', issues);
  validateLooseForm(asRecord(root['task'])?.['form'], 'task.form', issues);
  validateLooseForm(asRecord(root['report'])?.['queryForm'], 'report.queryForm', issues);

  const composite = asRecord(root['composite']);
  if (composite) {
    const sections = composite['sections'];
    if (Array.isArray(sections)) {
      sections.forEach((section, index) => {
        validateLooseForm(asRecord(section)?.['form'], `composite.sections[${index}].form`, issues);
      });
    }
  }

  return issues;
}
