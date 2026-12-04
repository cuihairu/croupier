/**
 * Descriptor presentation hints derivation.
 *
 * Derives the x-ui-* extension fields on input_schema properties (contract in
 * docs/architecture/presentation-hints.md) into a FormPresentationSpec.
 * Pure function; without hints the output equals the historical
 * { jsonSchema, layout: 'vertical' }.
 */

import { normalizeLocalizedText } from '@/services/api/functions-enhanced';
import { humanizeFieldKey } from '@/utils/humanize';
import type {
  ConditionSpec,
  EnumOption,
  FormFieldSpec,
  FormGroupSpec,
  FormLayout,
  FormPresentationSpec,
  FormWidget,
  JSONSchema,
  JSONValue,
  LocalizedText,
  RemoteOptionsSpec,
} from '@/types/dashboard';

const FORM_WIDGETS: readonly FormWidget[] = [
  'Input',
  'TextArea',
  'InputNumber',
  'Password',
  'Select',
  'MultiSelect',
  'Radio',
  'Checkbox',
  'Switch',
  'DatePicker',
  'TimePicker',
  'DateRange',
  'Upload',
  'ImageUpload',
  'FileUpload',
  'RichText',
  'Code',
  'Cascader',
  'TreeSelect',
  'Color',
  'Slider',
  'Rate',
  'JSON',
  'KeyValue',
  'Array',
  'Object',
];

const FORM_LAYOUTS: readonly FormLayout[] = ['vertical', 'horizontal', 'inline', 'grid'];

const CONDITION_KINDS: readonly ConditionSpec['kind'][] = [
  'equals',
  'notEquals',
  'exists',
  'all',
  'any',
];

type SchemaNode = Record<string, JSONValue>;

function isPlainObject(value: unknown): value is SchemaNode {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function asLocalizedText(value: unknown): LocalizedText | undefined {
  // Bare strings expand bilingually (zh-CN/en-US) per the platform contract,
  // same rule as the Go generator's hintLocalized
  // (the SUI-025 shared expectation fixture asserts both sides agree).
  if (typeof value === 'string') {
    const text = value.trim();
    return text ? { 'zh-CN': text, 'en-US': text } : undefined;
  }
  if (isPlainObject(value)) return normalizeLocalizedText(value as Record<string, string>);
  return undefined;
}

function asWidget(value: unknown): FormWidget | undefined {
  return typeof value === 'string' && (FORM_WIDGETS as readonly string[]).includes(value)
    ? (value as FormWidget)
    : undefined;
}

const FIELD_ROLES: readonly NonNullable<FormFieldSpec['role']>[] = [
  'identity',
  'status',
  'reason',
  'expiry',
  'amount',
  'quantity',
];

function asFieldRole(value: unknown): FormFieldSpec['role'] | undefined {
  return typeof value === 'string' && (FIELD_ROLES as readonly string[]).includes(value)
    ? (value as FormFieldSpec['role'])
    : undefined;
}

function asLayout(value: unknown): FormLayout | undefined {
  return typeof value === 'string' && (FORM_LAYOUTS as readonly string[]).includes(value)
    ? (value as FormLayout)
    : undefined;
}

function asIntInRange(value: unknown, min: number, max: number): number | undefined {
  if (typeof value !== 'number' || !Number.isInteger(value) || value < min || value > max) {
    return undefined;
  }
  return value;
}

function asOrder(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
}

function validateCondition(value: unknown, depth = 0): ConditionSpec | undefined {
  if (!isPlainObject(value) || depth > 4) return undefined;
  const kind = value.kind;
  if (typeof kind !== 'string' || !(CONDITION_KINDS as readonly string[]).includes(kind)) {
    return undefined;
  }
  switch (kind) {
    case 'equals':
    case 'notEquals':
      if (typeof value.path !== 'string' || !value.path.startsWith('/')) return undefined;
      if (!('value' in value)) return undefined;
      return { kind, path: value.path, value: value.value as JSONValue };
    case 'exists':
      if (typeof value.path !== 'string' || !value.path.startsWith('/')) return undefined;
      return { kind, path: value.path };
    case 'all':
    case 'any': {
      if (!Array.isArray(value.conditions) || value.conditions.length === 0) return undefined;
      const conditions = value.conditions
        .map((item) => validateCondition(item, depth + 1))
        .filter((item): item is ConditionSpec => item !== undefined);
      if (!conditions.length) return undefined;
      return { kind, conditions };
    }
    default:
      return undefined;
  }
}

function asEnumOptions(value: unknown): EnumOption[] | undefined {
  if (!Array.isArray(value) || !value.length) return undefined;
  const options: EnumOption[] = [];
  for (const item of value) {
    if (!isPlainObject(item)) continue;
    // The value domain comes from the schema enum; hints only supply labels:
    // non-string values are skipped outright
    if (typeof item.value !== 'string') continue;
    const label = asLocalizedText(item.label);
    if (!label) continue;
    options.push({ value: item.value, label });
  }
  return options.length ? options : undefined;
}

function asWidgetProps(value: unknown): Record<string, JSONValue> | undefined {
  if (!isPlainObject(value)) return undefined;
  const entries = Object.entries(value).filter(([, v]) => v !== undefined);
  return entries.length ? (Object.fromEntries(entries) as Record<string, JSONValue>) : undefined;
}

function asGroupKey(value: unknown): string | undefined {
  return typeof value === 'string' && value.trim() ? value.trim() : undefined;
}

function asRemoteOptions(value: unknown): RemoteOptionsSpec | undefined {
  if (!isPlainObject(value)) return undefined;
  const functionId = value.functionId;
  if (typeof functionId !== 'string' || !functionId.trim()) return undefined;
  const spec: RemoteOptionsSpec = { functionId: functionId.trim() };
  if (typeof value.labelPath === 'string' && value.labelPath) spec.labelPath = value.labelPath;
  if (typeof value.valuePath === 'string' && value.valuePath) spec.valuePath = value.valuePath;
  if (typeof value.searchParam === 'string' && value.searchParam) {
    spec.searchParam = value.searchParam;
  }
  return spec;
}

function schemaPrimaryType(node: SchemaNode): string {
  const raw = node['type'];
  if (typeof raw === 'string') return raw;
  if (Array.isArray(raw)) {
    // The array shape requires all entries to be strings (same rule as the Go
    // schemaTypeFromObject); the first non-null is taken
    if (!raw.every((item) => typeof item === 'string')) return '';
    const first = (raw as string[]).find((item) => item !== 'null');
    return first ?? 'null';
  }
  return '';
}

function nodeHasEnum(value: JSONValue | undefined): boolean {
  return Array.isArray(value) && value.length > 0;
}

/**
 * Type-default widget (used when x-widget is absent), same table as the Go
 * generator's defaultWidgetForSchema:
 * integer/number→InputNumber, boolean→Switch, string by format/length→
 * DatePicker/TimePicker/TextArea, array item enum→MultiSelect, enum→Select,
 * and everything else is left to the renderer default. A type default does
 * not count as a hint (it does not flip deriveLeaf's included).
 */
function typeDefaultWidgetForSchema(schema: SchemaNode): FormWidget | undefined {
  switch (schemaPrimaryType(schema)) {
    case 'integer':
    case 'number':
      return 'InputNumber';
    case 'boolean':
      return 'Switch';
    case 'string': {
      const format = typeof schema.format === 'string' ? schema.format : '';
      if (format === 'date' || format === 'date-time') return 'DatePicker';
      if (format === 'time') return 'TimePicker';
      const maxLength =
        typeof schema.maxLength === 'number' && Number.isFinite(schema.maxLength)
          ? schema.maxLength
          : 0;
      if (format === 'textarea' || maxLength > 120) return 'TextArea';
      break;
    }
    case 'array': {
      const items = isPlainObject(schema['items']) ? schema['items'] : null;
      if (items && nodeHasEnum(items['enum'])) return 'MultiSelect';
      break;
    }
    default:
      break;
  }
  if (nodeHasEnum(schema['enum'])) return 'Select';
  return undefined;
}

interface FieldDerived {
  field: FormFieldSpec;
  /** Only enters the fields output when at least one usable hint (including
    x-group) is present */
  included: boolean;
  group?: string;
}

function deriveLeaf(key: string, schema: SchemaNode): FieldDerived {
  const field: FormFieldSpec = { key };
  let included = false;

  const widget = asWidget(schema['x-widget']);
  if (widget) {
    field.widget = widget;
    included = true;
  }
  const label = asLocalizedText(schema['x-label']);
  if (label) {
    field.label = label;
    included = true;
  }
  const placeholder = asLocalizedText(schema['x-placeholder']);
  if (placeholder) {
    field.placeholder = placeholder;
    included = true;
  }
  const description = asLocalizedText(schema['x-description']);
  if (description) {
    field.description = description;
    included = true;
  }
  const role = asFieldRole(schema['x-field-role']);
  if (role) {
    field.role = role;
    included = true;
  }
  const unit = asLocalizedText(schema['x-field-unit']);
  if (unit) {
    field.unit = unit;
    included = true;
  }
  if (schema['x-field-per-target'] === true) {
    field.perTarget = true;
    included = true;
  }
  const width = asIntInRange(schema['x-width'], 1, 12);
  if (width !== undefined) {
    field.width = width;
    included = true;
  }
  const order = asOrder(schema['x-order']);
  if (order !== undefined) {
    field.order = order;
    included = true;
  }
  if (typeof schema['x-disabled'] === 'boolean') {
    field.disabled = schema['x-disabled'];
    included = true;
  }
  const visibleWhen = validateCondition(schema['x-visible-when']);
  if (visibleWhen) {
    field.visibleWhen = visibleWhen;
    included = true;
  }
  const enumOptions = asEnumOptions(schema['x-enum-options']);
  if (enumOptions) {
    field.enumOptions = enumOptions;
    included = true;
  }
  const widgetProps = asWidgetProps(schema['x-widget-props']);
  if (widgetProps) {
    field.widgetProps = widgetProps;
    included = true;
  }
  const remoteOptions = asRemoteOptions(schema['x-options-source']);
  if (remoteOptions) {
    field.remoteOptions = remoteOptions;
    included = true;
  }

  const group = asGroupKey(schema['x-group']);
  if (group) included = true;

  // SUI-025: when x-widget is absent, fill in the type-default widget (not a
  // hint, does not flip included)
  if (!field.widget) {
    const typeDefault = typeDefaultWidgetForSchema(schema);
    if (typeDefault) field.widget = typeDefault;
  }
  return { field, included, group };
}

/** Recursion depth cap for nested presentation fields (defends against
    pathological schemas). */
const NESTED_FIELD_DEPTH = 8;

/** JSON Pointer segment escaping (`~` → `~0`, `/` → `~1`, same rule as
    fieldPath parsing). */
function escapePointerToken(key: string): string {
  return key.replace(/~/g, '~0').replace(/\//g, '~1');
}

/**
 * Collect leaf fields (SUI-019):
 * - at the top level (empty `prefix`) emit bare keys, matching the historical
 *   contract of the Go generator's buildFormFields;
 * - nested object sub-fields and array item fields are identified by JSON
 *   Pointer (`/address/city`, `/tags/-/label`); only nested fields carrying
 *   hints enter fields — nested structures without hints are still rendered
 *   by rjsf from the schema as a whole (the container stays a single field,
 *   never silently split apart).
 */
function collectFields(
  properties: Record<string, JSONValue>,
  out: FieldDerived[],
  prefix = '',
  depth = 0,
): void {
  if (depth > NESTED_FIELD_DEPTH) return;
  for (const [key, child] of Object.entries(properties)) {
    if (!isPlainObject(child)) continue;
    // Top level uses bare keys; the pointer for each lower level starts from
    // `/<escaped-key>`
    const identifier = prefix ? `${prefix}/${escapePointerToken(key)}` : key;
    const childPrefix = prefix ? identifier : `/${escapePointerToken(key)}`;
    const derived = deriveLeaf(identifier, child);
    // Nested fields are emitted only when they carry hints; top-level fields are
    // always kept (to preserve ui:order integrity)
    if (!prefix || derived.included) out.push(derived);
    const childProperties = isPlainObject(child['properties']) ? child['properties'] : null;
    if (childProperties) collectFields(childProperties, out, childPrefix, depth + 1);
    const items = child['items'];
    if (isPlainObject(items)) {
      // Array items: the `-` segment points into items' sub-properties
      // (first-item semantics); the renderer resolves it the same way
      const itemProperties = isPlainObject(items['properties']) ? items['properties'] : null;
      if (itemProperties) collectFields(itemProperties, out, `${childPrefix}/-`, depth + 1);
    }
  }
}

function deriveGroups(root: SchemaNode, ordered: FieldDerived[]): FormGroupSpec[] {
  const declared = new Map<string, FormGroupSpec>();
  if (Array.isArray(root['x-ui-groups'])) {
    for (const entry of root['x-ui-groups']) {
      if (!isPlainObject(entry) || typeof entry.key !== 'string' || !entry.key.trim()) continue;
      const group: FormGroupSpec = { key: entry.key.trim(), fields: [] };
      const title = asLocalizedText(entry.title);
      if (title) group.title = title;
      if (typeof entry.collapsible === 'boolean') group.collapsible = entry.collapsible;
      if (typeof entry.collapsed === 'boolean') group.collapsed = entry.collapsed;
      declared.set(group.key, group);
    }
  }

  const groups: FormGroupSpec[] = [...declared.values()];
  const byKey = new Map(groups.map((group) => [group.key, group]));
  for (const { field, group } of ordered) {
    if (!group) continue;
    let target = byKey.get(group);
    if (!target) {
      // Undeclared group keys: create groups automatically in field appearance
      // order, with a humanized key as the title.
      // D7: normalize to a single default-language key, no longer forcing a
      // double write (the renderer reads via its fallback chain).
      const humanized = humanizeFieldKey(group);
      target = {
        key: group,
        title: { 'zh-CN': humanized },
        fields: [],
      };
      byKey.set(group, target);
      groups.push(target);
    }
    target.fields.push(field.key);
  }
  // Declared groups with no members are not rendered
  const populated = groups.filter((group) => group.fields.length);
  return populated;
}

/**
 * Derive a FormPresentationSpec from input_schema.
 * Without hints this equals the historical behavior:
 * { jsonSchema, layout: 'vertical' }; when at least one hint is present,
 * fields includes all top-level fields (preserving ui:order integrity).
 */
function sortCollectedFields(collected: FieldDerived[]): FieldDerived[] {
  return collected
    .map((item, index) => ({ item, index }))
    .sort((a, b) => {
      const orderA = a.item.field.order ?? Number.MAX_SAFE_INTEGER;
      const orderB = b.item.field.order ?? Number.MAX_SAFE_INTEGER;
      return orderA === orderB ? a.index - b.index : orderA - orderB;
    })
    .map(({ item }) => item);
}

export function derivePresentationSpec(schema?: JSONSchema | null): FormPresentationSpec {
  const root = isPlainObject(schema) ? schema : {};
  const properties = isPlainObject(root.properties) ? root.properties : {};

  const collected: FieldDerived[] = [];
  collectFields(properties, collected);
  const ordered = sortCollectedFields(collected);

  const layout = asLayout(root['x-ui-layout']) ?? 'vertical';
  const groups = deriveGroups(root, ordered);
  const hasHints =
    ordered.some(({ included }) => included) || groups.length > 0 || layout !== 'vertical';

  const spec: FormPresentationSpec = { jsonSchema: root as JSONSchema, layout };
  if (hasHints) {
    spec.fields = ordered.map(({ field }) => field);
    if (groups.length) spec.groups = groups;
  }
  return spec;
}

/**
 * SUI-025: default derivation (the standard vertical form when no config
 * exists). It differs from derivePresentationSpec only in the fields
 * fallback: even without hints it emits all top-level fields (with
 * type-default widgets), so the renderer can synthesize the standard form
 * when the spec carries no fields — matching the Go generator's published
 * page (deriveFormPresentation + DefaultFormPresentation). Nested fields are
 * still emitted only when they carry hints; the Go-side source contract is
 * in testdata/form_presentation_parity.json.
 */
export function deriveDefaultPresentationSpec(schema?: JSONSchema | null): FormPresentationSpec {
  const spec = derivePresentationSpec(schema);
  const root = isPlainObject(schema) ? schema : {};
  const properties = isPlainObject(root.properties) ? root.properties : {};
  if (spec.fields || !Object.keys(properties).length) return spec;
  const collected: FieldDerived[] = [];
  collectFields(properties, collected);
  spec.fields = sortCollectedFields(collected).map(({ field }) => field);
  return spec;
}
