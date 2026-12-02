/**
 * JSON Schema form runtime adapter.
 *
 * The public contract is FormPresentationSpec. RJSF uiSchema is derived in
 * memory only and must not be persisted into SDK/OpenAPI/PageSpec snapshots.
 */

import { Segmented, Select } from 'antd';
import React, {
  useCallback,
  forwardRef,
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from 'react';
import Form from '@rjsf/antd';
import type CoreForm from '@rjsf/core';
import type { IChangeEvent } from '@rjsf/core';
import validator from '@rjsf/validator-ajv8';
import { getIntl } from '@umijs/max';
import type { ErrorSchema, RJSFValidationError, RJSFSchema, UiSchema } from '@rjsf/utils';
import type {
  FormFieldSpec,
  FormPresentationSpec,
  FormValues,
  FormWidget,
  JSONSchema,
  JSONValue,
} from '@/types/dashboard';
import { currentUiLocale } from '@/utils/uiLocale';
import { localizedText } from '@/utils/localizedText';
import { humanizeFieldKey } from '@/utils/humanize';
import { deriveDefaultPresentationSpec } from '@/utils/schemaHints';
import { resolveVariantPresentation } from '@/utils/formVariants';
import { primarySchemaType } from '@/utils/schemaDialect';
import { matchesCondition } from '@/components/PageRenderer/sectionCondition';
import {
  deleteAtPath,
  isPointerFieldKey,
  resolveFieldSchema,
  setAtPath,
  toggleRequiredAt,
  uiSchemaNodeAt,
  unknownFieldPaths,
  valueAtFieldPath,
} from '@/utils/fieldPath';
import { customWidgets } from './widgets';
import { uploadFields, uploadWidgets } from './widgets-upload';
import { customTemplates } from './templates';
import {
  mergeBranchIntoSchema,
  pruneValuesToBranch,
  resolveDiscriminatorBranches,
} from './branchSelection';
import type { DiscriminatorBranch, DiscriminatorResolution } from './branchSelection';
import SchemaFormErrorBoundary from './ErrorBoundary';
import JsonRootEditor, { isJsonRootSpec } from './JsonRootEditor';

export interface SchemaFormRendererHandle {
  submit: () => void;
  validate: () => boolean;
  /** Live form values (including hidden fields) - for state mirroring/display only; must never be used directly as the submission value */
  getValues: () => FormValues;
  /** SUI-014 unified submission value: shares the same projection rule as native submission (onFinish)
   *  (projectSubmitValues, hidden keys stripped by current values). Debug pages, resource create/edit,
   *  row actions and other imperative submissions must all use this interface; assembling the payload with getValues is forbidden. */
  getSubmitValues: () => FormValues;
}

export interface SchemaFormRendererProps {
  spec: FormPresentationSpec;
  initialValues?: FormValues;
  onFinish?: (values: FormValues) => Promise<boolean | void> | boolean | void;
  onValuesChange?: (changedValues: FormValues, allValues: FormValues) => void;
  readonly?: boolean;
  disabled?: boolean;
  hideSubmit?: boolean;
  /** RJSF container element tag: defaults to 'form'. When embedding into ProForm (ModalForm/DrawerForm)
   * pass 'div' to avoid nested <form> elements; the same RJSF engine still collects/validates the dynamic params. */
  containerTagName?: 'form' | 'div';
  /** D4: external field-level errors (details of server-side parameter validation), injected below the
   * control by field name (RJSF extraErrors); coexists with local validation and does not replace it. Keys are
   * top-level schema property names (nest nested properties per the RJSF ErrorSchema). Omitted or empty object means no injection. */
  externalErrors?: Record<string, string[]>;
}

type JsonObject = Record<string, JSONValue>;
type RJSFFormRef = CoreForm<FormValues, RJSFSchema, Record<string, never>>;

function isObject(value: unknown): value is JsonObject {
  return !!value && typeof value === 'object' && !Array.isArray(value);
}

function normalizeJsonValue(value: unknown): JSONValue {
  if (value === null) return null;
  if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') {
    return value;
  }
  if (Array.isArray(value)) {
    return value.map((item) => normalizeJsonValue(item));
  }
  if (isObject(value)) {
    return Object.fromEntries(
      Object.entries(value)
        .filter(([, item]) => item !== undefined)
        .map(([key, item]) => [key, normalizeJsonValue(item)]),
    );
  }
  return null;
}

function normalizeFormValues(value: unknown): FormValues {
  if (!isObject(value)) return {};
  // SUI-022: keys with undefined values are dropped outright, not folded to null. In rjsf v6 a cleared
  // leaf lingers as an undefined key in state.formData (AJV strips it during JSON serialization for
  // validation, but folding it to null here would resurrect it into the submission payload and hit the server-side type validation).
  return Object.fromEntries(
    Object.entries(value)
      .filter(([, item]) => item !== undefined)
      .map(([key, item]) => [key, normalizeJsonValue(item)]),
  );
}

/** Resolve a field schema by field identifier: bare top-level keys (legacy contract) and JSON Pointers both funnel into resolveFieldSchema. */
function getFieldSchema(schema: JSONSchema, key: string): JSONSchema {
  return (resolveFieldSchema(schema, key).schema ?? {}) as JSONSchema;
}

/** SUI-023: associate visible labels by enum value - the declaration order of enumOptions is unrelated to schema.enum;
 *  keys are matched via normalized String(value); enum values without a match fall back to the raw value string (no fabricated labels).
 *  Without schema.enum, fall back to declaration order (legacy contract, equivalent to the old behavior). */
function getEnumNames(
  field: FormFieldSpec | undefined,
  schemaEnum?: unknown[],
): string[] | undefined {
  if (!field?.enumOptions?.length) return undefined;
  const labelByValue = new Map<string, string>();
  for (const option of field.enumOptions) {
    labelByValue.set(
      String(option.value),
      localizedText(option.label, currentLocale(), String(option.value)),
    );
  }
  if (!schemaEnum?.length) {
    return field.enumOptions.map(
      (option) => labelByValue.get(String(option.value)) ?? String(option.value),
    );
  }
  return schemaEnum.map((value) => labelByValue.get(String(value)) ?? String(value));
}

/** Schema-level x-enum-options -> a localized label array aligned with schema.enum (missing entries fall back to the raw value).
 *  SUI-023: labels are associated by enum value - numeric/boolean (including false) values have the same standing
 *  as strings, normalized via String as keys; hints order is unrelated to enum. rjsf optionsList takes enumNames by
 *  enum index, so the output array must be the same length and order as the value domain. */
function asEnumNamesFromSchemaHints(child: Record<string, unknown>): string[] | undefined {
  const values = Array.isArray(child.enum) ? child.enum : [];
  if (!values.length) return undefined;
  const hints = Array.isArray(child['x-enum-options']) ? child['x-enum-options'] : [];
  if (!hints.length) return undefined;
  const labelByValue = new Map<string, string>();
  for (const item of hints) {
    if (!item || typeof item !== 'object') continue;
    const entry = item as Record<string, unknown>;
    if (!['string', 'number', 'boolean'].includes(typeof entry.value)) continue;
    const label = localizedText(
      entry.label as string | Record<string, string>,
      currentLocale(),
      String(entry.value),
    );
    if (label) labelByValue.set(String(entry.value), label);
  }
  if (!labelByValue.size) return undefined;
  return values.map((value) => labelByValue.get(String(value)) ?? String(value));
}

function shouldUseTextarea(schema: JSONSchema): boolean {
  return schema.format === 'textarea' || Number(schema.maxLength || 0) > 120;
}

// ---------------------------------------------------------------------------
// AJV validation error localization (F6): follows the platform locale; titles use the human
// title of the derived schema (x-label > schema.title > humanize, see F5).
// ---------------------------------------------------------------------------

const ERROR_TEMPLATES: Record<string, { zh: string; en: string }> = {
  required: { zh: '「{title}」为必填项', en: '"{title}" is required' },
  minLength: { zh: '至少需要 {limit} 个字符', en: 'must be at least {limit} characters' },
  maxLength: { zh: '最多允许 {limit} 个字符', en: 'must be at most {limit} characters' },
  minimum: { zh: '不能小于 {limit}', en: 'must be greater than or equal to {limit}' },
  maximum: { zh: '不能大于 {limit}', en: 'must be less than or equal to {limit}' },
  minItems: { zh: '至少需要 {limit} 项', en: 'must have at least {limit} items' },
  maxItems: { zh: '最多允许 {limit} 项', en: 'must have at most {limit} items' },
  pattern: { zh: '格式不正确', en: 'does not match the expected pattern' },
  format: { zh: '格式不正确（{format}）', en: 'invalid format ({format})' },
  type: { zh: '类型应为 {type}', en: 'must be of type {type}' },
  enum: { zh: '可选值：{values}', en: 'allowed values: {values}' },
  oneOf: { zh: '不满足任一允许的组合', en: 'does not match any of the allowed variants' },
  anyOf: { zh: '不满足任一允许的组合', en: 'does not match any of the allowed variants' },
  const: { zh: '必须为 {allowedValue}', en: 'must be equal to {allowedValue}' },
};

function resolveFieldTitle(error: RJSFValidationError, schema: RJSFSchema): string {
  const rawPath = String(error.property ?? '')
    .replace(/^\./, '')
    .replace(/['\[\]]/g, '');
  const segments =
    error.name === 'required'
      ? [...rawPath.split('.').filter(Boolean), String(error.params?.missingProperty ?? '')]
      : rawPath.split('.').filter(Boolean);
  const leafKey = segments[segments.length - 1] ?? '';
  // Drill down along the property path and take the last human title found on the path
  let title = '';
  let node: RJSFSchema = schema;
  for (const segment of segments) {
    if (!segment) continue;
    const props = node.properties as Record<string, RJSFSchema> | undefined;
    const child = props?.[segment];
    if (!child) break;
    if (typeof child.title === 'string' && child.title) title = child.title;
    node = child;
  }
  return title || leafKey || '该字段';
}

/** The platform's current locale; always goes through @/utils/uiLocale (SUI-024, one entry point inside and outside the renderer). */
function currentLocale(): string {
  return currentUiLocale();
}

/** Reads the Form's live values: prefer the rjsf class's internal state (avoids the delayed onChange callback race), fall back to the mirror. */
function getLiveFormValues(
  form: CoreForm<FormValues, RJSFSchema, Record<string, never>> | null,
  fallback: FormValues,
): FormValues {
  const state = (form as unknown as { state?: { formData?: FormValues } } | null)?.state?.formData;
  return (state !== undefined ? normalizeFormValues(state) : fallback) as FormValues;
}

/** AJV errors -> platform-language messages; keywords not covered keep the original message. */
export function localizeFormErrors(
  errors: RJSFValidationError[],
  schema: RJSFSchema,
  locale: string,
): RJSFValidationError[] {
  const isZh = !locale.toLowerCase().startsWith('en');
  return errors.map((error) => {
    const template = ERROR_TEMPLATES[error.name ?? ''];
    if (!template) return error;
    let text = isZh ? template.zh : template.en;
    // minLength:1 (a derived constraint for required string = non-empty) reports "cannot be empty" instead of "must be at least 1 character"
    if (error.name === 'minLength' && error.params?.limit === 1) {
      text = isZh ? '「{title}」不能为空' : '"{title}" cannot be empty';
    }
    text = text
      .replaceAll('{title}', resolveFieldTitle(error, schema))
      .replaceAll('{limit}', String(error.params?.limit ?? ''))
      .replaceAll('{type}', String(error.params?.type ?? ''))
      .replaceAll('{format}', String(error.params?.format ?? ''))
      .replaceAll('{allowedValue}', String(error.params?.allowedValue ?? ''));
    if (error.name === 'enum' && Array.isArray(error.params?.allowedValues)) {
      text = text.replaceAll('{values}', error.params.allowedValues.map(String).join('、'));
    }
    return { ...error, message: text };
  });
}

function widgetToRjsf(widget?: FormWidget, schema?: JSONSchema): string | undefined {
  if (!widget && schema && shouldUseTextarea(schema)) return 'textarea';
  switch (widget) {
    case 'TextArea':
    case 'Code':
    case 'JSON':
      return 'textarea';
    case 'Password':
      return 'password';
    case 'Radio':
      return 'radio';
    case 'Checkbox':
      return 'checkbox';
    case 'Switch':
      return 'checkbox';
    case 'DatePicker':
      // format:date-time resolves to the date-time override widget (DateTimeWidget, with explicit
      // offset serialization); format:date resolves to date. Type-default derivation (SUI-025) derives
      // both formats into a DatePicker hint, and dispatch by schema format happens here.
      return schema?.format === 'date-time' ? 'date-time' : 'date';
    case 'TimePicker':
      return 'time';
    case 'Color':
      return 'color';
    case 'Slider':
      return 'range';
    case 'Select':
      return 'select';
    case 'TreeSelect':
      return 'treeSelect';
    case 'Cascader':
      return 'cascader';
    case 'Rate':
      return 'rate';
    case 'Upload':
    case 'ImageUpload':
    case 'FileUpload':
      return 'upload';
    case 'KeyValue':
      // object types go through ObjectField (ui:widget ignored); KeyValue hooks in via ui:field
      return undefined;
    case 'MultiSelect':
    case 'Input':
    case 'InputNumber':
    case 'DateRange':
    case 'RichText':
    case 'Array':
    case 'Object':
    default:
      return undefined;
  }
}

function applyFieldPresentation(
  jsonSchema: RJSFSchema,
  uiSchema: UiSchema,
  field: FormFieldSpec,
  rootSchema: JSONSchema,
): boolean {
  const target = resolveFieldSchema(jsonSchema, field.key);
  const fieldSchema = getFieldSchema(rootSchema, field.key);
  // SUI-019: ui metadata for pointer-identified fields is injected into the nested branch (array items via '-'); bare key behavior unchanged
  const nextUi = uiSchemaNodeAt(uiSchema as Record<string, unknown>, target.uiTokens);
  const widget = widgetToRjsf(field.widget, fieldSchema);

  if (field.label && target.container && target.property) {
    target.container[target.property] = {
      ...(target.container[target.property] as Record<string, unknown>),
      title: localizedText(field.label, currentLocale(), field.key),
    };
  }
  if (field.description && target.container && target.property) {
    target.container[target.property] = {
      ...(target.container[target.property] as Record<string, unknown>),
      description: localizedText(field.description, currentLocale(), ''),
    };
  }
  if (field.enumOptions?.length && target.container && target.property) {
    const names = getEnumNames(
      field,
      Array.isArray(fieldSchema.enum) ? fieldSchema.enum : undefined,
    );
    target.container[target.property] = {
      ...(target.container[target.property] as Record<string, unknown>),
      enumNames: names,
    };
    // rjsf v5's optionsList only reads dropdown labels from ui:options.enumNames; writing only the
    // schema-level enumNames makes the dropdown show raw enum values (found in GUX-017 testing).
    // The schema level is kept for panels that consume the schema themselves, like CompositeEditor.
    nextUi['ui:options'] = {
      ...(nextUi['ui:options'] || {}),
      enumNames: names,
    };
  }
  if (field.disabled) nextUi['ui:disabled'] = true;
  if (field.placeholder)
    nextUi['ui:placeholder'] = localizedText(field.placeholder, currentLocale(), '');
  if (widget) nextUi['ui:widget'] = widget;
  if (field.widget === 'KeyValue') nextUi['ui:field'] = 'keyValue';
  if (field.widget === 'MultiSelect') {
    // F3: multi-select = built-in select + multiple; enum comes from schema enum/enumNames
    nextUi['ui:widget'] = 'select';
    nextUi['ui:options'] = { ...(nextUi['ui:options'] || {}), multiple: true };
  }
  if (field.remoteOptions) {
    // F9: the remote option source reaches the widget via ui:options (consumed by
    // Select/TreeSelect; the widget name is still decided by x-widget, not forced here)
    nextUi['ui:options'] = {
      ...(nextUi['ui:options'] || {}),
      remoteOptions: field.remoteOptions,
    };
  }
  if (field.widgetProps)
    nextUi['ui:options'] = { ...(nextUi['ui:options'] || {}), ...field.widgetProps };
  mergeFieldValidity(jsonSchema, field);
  return field.visible !== false;
}

// FormFieldSpec.required / validationRules take effect (3.1 fix): the editor can publish
// these fields (versioning manual-merge); previously the renderer silently dropped them = false configuration success.
// min/max map to ajv keywords by field type (array->Items, number/integer->imum,
// the rest->Length); pattern goes straight into schema.pattern; custom cannot be expressed as JSON
// Schema, so warn explicitly instead of silently swallowing. required:false can revoke an existing schema required.
// With pointer identifiers (SUI-019), required/validation rules land on the host schema owning the field,
// following the same resolution path as resolveFieldSchema (bare key behavior unchanged).
function mergeFieldValidity(schema: RJSFSchema, field: FormFieldSpec): void {
  const target = resolveFieldSchema(schema, field.key);
  const child = target.schema;
  const required: string[] = Array.isArray(target.parent?.['required'])
    ? [...(target.parent['required'] as string[])]
    : [];
  const requiredKey = target.property ?? field.key;
  let changed = false;
  const addRequired = () => {
    if (!required.includes(requiredKey)) {
      required.push(requiredKey);
      changed = true;
    }
  };
  if (field.required === true) addRequired();
  if (field.required === false) {
    const index = required.indexOf(requiredKey);
    if (index >= 0) {
      required.splice(index, 1);
      changed = true;
    }
  }
  if (child) {
    for (const rule of field.validationRules ?? []) {
      switch (rule.type) {
        case 'required':
          addRequired();
          break;
        case 'min':
        case 'max': {
          if (typeof rule.value !== 'number') break;
          // SUI-009: type arrays (nullable/union) use the primary type to decide widget semantics.
          const childType = primarySchemaType(child);
          const isArray = childType === 'array';
          const isNumber = childType === 'number' || childType === 'integer';
          if (rule.type === 'min') {
            if (isArray) child['minItems'] = rule.value;
            else if (isNumber) child['minimum'] = rule.value;
            else child['minLength'] = rule.value;
          } else {
            if (isArray) child['maxItems'] = rule.value;
            else if (isNumber) child['maximum'] = rule.value;
            else child['maxLength'] = rule.value;
          }
          changed = true;
          break;
        }
        case 'pattern':
          if (typeof rule.value === 'string') {
            child['pattern'] = rule.value;
            changed = true;
          }
          break;
        case 'custom':
          // eslint-disable-next-line no-console
          console.warn(
            `[SchemaFormRenderer] field "${field.key}" validation rule "custom" is not supported and ignored`,
          );
          break;
      }
    }
  }
  if (changed && target.parent) {
    target.parent['required'] = required;
  }
}

/** Seeds spec.fields[].defaultValue into the initial form values (only fills fields with no value;
 *  explicitly passed initialValues take precedence; empty string/null count as provided values and are not overwritten).
 *  Pointer identifiers (SUI-019) locate/write by path; paths crossing an array are not written (arrays submit as a whole). */
export function applySpecDefaults(spec: FormPresentationSpec, values: FormValues): FormValues {
  const fields = spec.fields ?? [];
  if (!fields.some((field) => field.defaultValue !== undefined)) return values;
  let next = values;
  for (const field of fields) {
    if (field.defaultValue === undefined) continue;
    if (isPointerFieldKey(field.key)) {
      if (valueAtFieldPath(next, field.key) === undefined) {
        next = setAtPath(next, field.key, field.defaultValue) as unknown as FormValues;
      }
      continue;
    }
    if (next[field.key] === undefined) {
      next = { ...next, [field.key]: field.defaultValue };
    }
  }
  return next;
}

function cloneSchema(schema: JSONSchema): RJSFSchema {
  return JSON.parse(JSON.stringify(schema || {})) as RJSFSchema;
}

/** Unified visibility predicate (SUI-014): hidden when `visible === false` or visibleWhen is not satisfied.
 *  Rendering (deriveRuntimeSchema) and submission projection (projectSubmitValues) share the same predicate,
 *  keeping "what is seen" and "what is submitted" identical for the same values; the two sides never drift. */
function isFieldHidden(field: FormFieldSpec, values: FormValues): boolean {
  return field.visible === false || !matchesCondition(field.visibleWhen, values);
}

/** Hidden field key list under the current values (same source as deriveRuntimeSchema's hiddenKeys). */
export function computeHiddenKeys(spec: FormPresentationSpec, values: FormValues): string[] {
  return (spec.fields ?? [])
    .filter((field) => isFieldHidden(field, values))
    .map((field) => field.key);
}

/** SUI-014, the single submission projection rule: compute hidden keys from current values and strip them from the payload; all other keys
 *  are kept as-is (hidden field values stay in form state and come back when visibility returns). Native submission
 *  (onSubmit) and imperative getSubmitValues() share it; submission payloads are produced only through this.
 *  Pointer identifiers (SUI-019) are stripped by path (deleteAtPath); paths crossing an array are not trimmed -
 *  arrays are submitted/trimmed as a whole. Bare key behavior unchanged. */
export function projectSubmitValues(values: FormValues, spec: FormPresentationSpec): FormValues {
  const hidden = new Set(computeHiddenKeys(spec, values));
  if (hidden.size === 0) return values;
  const pointerKeys = [...hidden].filter(isPointerFieldKey);
  const bareKeys = [...hidden].filter((key) => !isPointerFieldKey(key));
  if (pointerKeys.length === 0) {
    return Object.fromEntries(
      Object.entries(values).filter(([key]) => !hidden.has(key)),
    ) as FormValues;
  }
  let next: FormValues = bareKeys.length
    ? (Object.fromEntries(
        Object.entries(values).filter(([key]) => !bareKeys.includes(key)),
      ) as FormValues)
    : values;
  for (const key of pointerKeys) {
    next = deleteAtPath(next, key) as unknown as FormValues;
  }
  return next;
}

/** Required strings get minLength:1 added (recursive: nested objects and array items included).
 *  SUI-009: a nullable string (type:["string","null"]) still has the primary type string, and the
 *  required-non-empty rule applies as usual (null is an explicit value and does not waive the non-empty requirement).
 *  Drills down only along schema keywords (properties/items/definitions etc.), never straying into
 *  data objects inside `default`/`examples` that merely look like schema. */
function enforceRequiredStringMinLength(node: Record<string, unknown>): void {
  const properties = node['properties'];
  const required = node['required'];
  if (isObject(properties) && Array.isArray(required)) {
    for (const key of required) {
      if (typeof key !== 'string') continue;
      const child = properties[key];
      if (
        isObject(child) &&
        primarySchemaType(child as JSONSchema) === 'string' &&
        child['minLength'] === undefined
      ) {
        child['minLength'] = 1;
      }
    }
  }
  if (isObject(properties)) {
    for (const child of Object.values(properties)) {
      if (isObject(child)) enforceRequiredStringMinLength(child as Record<string, unknown>);
    }
  }
  for (const keyword of ['items', 'additionalProperties'] as const) {
    const child = node[keyword];
    if (isObject(child)) {
      enforceRequiredStringMinLength(child as Record<string, unknown>);
    } else if (Array.isArray(child)) {
      for (const item of child) {
        if (isObject(item)) enforceRequiredStringMinLength(item as Record<string, unknown>);
      }
    }
  }
  for (const keyword of ['definitions', '$defs'] as const) {
    const defs = node[keyword];
    if (!isObject(defs)) continue;
    for (const child of Object.values(defs)) {
      if (isObject(child)) enforceRequiredStringMinLength(child as Record<string, unknown>);
    }
  }
  for (const keyword of ['allOf', 'anyOf', 'oneOf'] as const) {
    const list = node[keyword];
    if (!Array.isArray(list)) continue;
    for (const item of list) {
      if (isObject(item)) enforceRequiredStringMinLength(item as Record<string, unknown>);
    }
  }
}

export function deriveRuntimeSchema(
  spec: FormPresentationSpec,
  values: FormValues,
): {
  schema: RJSFSchema;
  uiSchema: UiSchema;
  formContext: Record<string, unknown>;
  /** F8: field keys currently hidden by visibleWhen (values stay in the form and are stripped at submission) */
  hiddenKeys: string[];
} {
  const schema = cloneSchema(spec.jsonSchema);
  const uiSchema: UiSchema = {
    'ui:submitButtonOptions': {
      // Pure functions cannot useIntl: getIntl is evaluated at the call site (test mocks return defaultMessage)
      submitText: localizedText(
        spec.submitButton?.text,
        currentLocale(),
        getIntl().formatMessage({
          id: 'component.schemaFormRenderer.submitFallback',
          defaultMessage: '提交',
        }),
      ),
      norender: false,
    },
  };

  // Derive the formContext layout config from spec.layout
  const formContext: Record<string, unknown> = {};
  switch (spec.layout) {
    case 'horizontal':
      formContext.labelCol = { span: 6 };
      formContext.wrapperCol = { span: 18 };
      formContext.labelAlign = 'right';
      break;
    case 'inline':
      formContext.labelCol = { flex: '80px' };
      formContext.wrapperCol = { flex: 'auto' };
      formContext.labelAlign = 'right';
      break;
    case 'grid':
      formContext.colSpan = 12;
      formContext.rowGutter = 16;
      break;
    case 'vertical':
    default:
      // vertical is the default layout and needs no extra config
      break;
  }

  // F7: group and field-width metadata injected into formContext for GroupedObjectFieldTemplate to consume
  if (spec.groups?.length) {
    formContext.__groups = spec.groups;
    formContext.__fieldGroups = Object.fromEntries(
      spec.groups.flatMap((group) => group.fields.map((fieldKey) => [fieldKey, group.key])),
    );
  }
  const fieldWidths: Record<string, number> = {};
  for (const field of spec.fields || []) {
    if (typeof field.width === 'number') fieldWidths[field.key] = field.width;
  }
  if (Object.keys(fieldWidths).length) formContext.__fieldWidths = fieldWidths;

  if (!schema.type) schema.type = 'object';
  if (!schema.properties) schema.properties = {};

  const rootSchema = spec.jsonSchema || {};
  const hiddenFields = new Set<string>();
  for (const field of spec.fields || []) {
    // Presentation side effects apply to all fields (hidden fields still need ui metadata); visibility
    // uses the same predicate as computeHiddenKeys/projectSubmitValues (SUI-014)
    applyFieldPresentation(schema, uiSchema, field, rootSchema);
    if (isFieldHidden(field, values)) hiddenFields.add(field.key);
  }

  // F8: conditional hiding is done via ui:widget hidden - fields are no longer deleted from
  // schema.properties, so data the user already entered survives linkage toggles; only removal from
  // required exempts validation. Pointer identifiers (SUI-019) inject ui into the nested branch and remove required on the host schema.
  if (hiddenFields.size > 0) {
    const unresolved: string[] = [];
    for (const key of hiddenFields) {
      const target = resolveFieldSchema(schema, key);
      if (!target.container || !target.property) {
        unresolved.push(key);
        continue;
      }
      // rjsf SchemaField reads hidden from uiSchema's uiOptions, keeping the schema pristine
      const nextUi = uiSchemaNodeAt(uiSchema as Record<string, unknown>, target.uiTokens);
      nextUi['ui:widget'] = 'hidden';
      toggleRequiredAt(target, target.property, false);
    }
    // Hidden keys absent from the schema keep the old behavior: removed only from the root required
    // (key names may come from historical versioning-merged configs); no ui branch is injected.
    if (unresolved.length && Array.isArray(schema.required)) {
      const drop = new Set(unresolved);
      const filtered = schema.required.filter((key) => !drop.has(key));
      if (filtered.length !== schema.required.length) schema.required = filtered;
    }
  }

  // Required string = non-empty: AJV required only checks key presence; "" is a legal value that slips
  // through and only errors on the game side (BUG-038 related observation: an empty-string templateId
  // submission in the demo inventory.grant manifested as a 15s timeout before the fix). Fields that are required, type:string,
  // and without an explicit minLength get minLength:1; explicit declarations (including validationRules mapping output) are not overwritten.
  // SUI-019: recursion covers nested objects (pointer-field required merged into the host required takes effect the same way).
  enforceRequiredStringMinLength(schema as Record<string, unknown>);

  // Label fallback chain (F5): x-label hint (fields) > schema.title > humanized key,
  // covering fields outside spec.fields so bare English keys never leak through.
  const props = schema.properties as Record<string, RJSFSchema> | undefined;
  if (props) {
    for (const [key, child] of Object.entries(props)) {
      if (child && typeof child === 'object' && !child.title) {
        child.title = humanizeFieldKey(key);
      }
    }
  }

  // Enum label fallback (found in GUX-017 testing): when spec provides no fields (a resource
  // template createForm supplying jsonSchema directly), rjsf v5 optionsList only honors ui:options.enumNames;
  // schema-level enumNames / x-enum-options are not consumed and the dropdown shows raw enum values.
  // Label source precedence: x-enum-options (platform hints contract) > schema.enumNames > raw value.
  if (props) {
    for (const [key, child] of Object.entries(props)) {
      if (!child || typeof child !== 'object' || !Array.isArray(child.enum)) continue;
      const existing = (uiSchema[key] || {}) as UiSchema;
      const existingOptions = existing['ui:options'] as Record<string, unknown> | undefined;
      if (existingOptions && Array.isArray(existingOptions.enumNames)) continue;
      const hinted = asEnumNamesFromSchemaHints(child as unknown as Record<string, unknown>);
      const names =
        hinted ??
        (Array.isArray(child.enumNames)
          ? child.enum.map((value, i) =>
              typeof child.enumNames[i] === 'string'
                ? (child.enumNames[i] as string)
                : String(value),
            )
          : undefined);
      if (!names) continue;
      existing['ui:options'] = { ...(existingOptions || {}), enumNames: names };
      uiSchema[key] = existing;
    }
  }

  // ui:order skips hidden fields, but hidden fields remain in the schema (value preservation).
  // SUI-019 boundary: ui:order only accepts root property names (rjsf contract); pointer identifiers do not participate in ordering.
  const order = spec.fields
    ?.map((field) => field.key)
    .filter((key) => Boolean(key) && !hiddenFields.has(key) && !isPointerFieldKey(key));
  if (order?.length) {
    uiSchema['ui:order'] = [...order, '*'];
  }

  // Diagnostics (SUI-019): fields unresolvable in the presentation config are not silently dropped; console.warn reports the reason;
  // upgrading this to a save/publish-time blocking validation is tracked in SUI-021.
  const unknown = unknownFieldPaths(
    (spec.fields ?? []).map((field) => ({ key: field.key })),
    spec.groups?.flatMap((group) => group.fields) ?? [],
    spec.jsonSchema,
  );
  for (const reason of unknown) {
    // eslint-disable-next-line no-console
    console.warn(`[SchemaFormRenderer] presentation field path unknown: ${reason}`);
  }

  return { schema, uiSchema, formContext, hiddenKeys: [...hiddenFields] };
}

/**
 * SUI-025: when spec carries no fields (no config = standard vertical form), synthesize fields
 * from jsonSchema as a fallback (including type-default widgets); rendering, initial-value seeding,
 * and submission projection all share the same effective spec - the debug page and the published page
 * behave identically for the unconfigured shape of the same schema. layout/groups are backfilled only
 * when spec does not declare them (a published spec's layout always has a value; derived groups are produced only when hints exist, by which time fields already exist so the fallback is never hit).
 *
 * SUI-035: the renderer-side resolution chain lands here - defaultVariant -> base presentation -> derived vertical.
 * The published `defaultVariant` is merged via resolveVariantPresentation (SUI-031 overlay semantics,
 * the same merge rules as editor preview/runtime switching); a key that fails to resolve to a declared
 * variant (stale cache) falls back to the base as-is; old pages without variant config merge to identity.
 *
 * SUI-036: the explicit selection at the head of the chain is realized inside this component - the
 * switcher maintains a session-scoped `explicitKey`; when non-empty it overrides `defaultVariant` into
 * the same resolution; the schema never changes, form state is addressed by schema path, switching preserves input and error states, and the submission payload stays identical.
 */
function effectivePresentationSpec(
  spec: FormPresentationSpec,
  explicitKey?: string,
): FormPresentationSpec {
  const resolved = resolveVariantPresentation(spec, explicitKey || spec.defaultVariant);
  if (resolved.fields?.length) return resolved;
  const derived = deriveDefaultPresentationSpec(resolved.jsonSchema);
  if (!derived.fields?.length) return resolved;
  return {
    ...resolved,
    layout: resolved.layout ?? derived.layout,
    fields: derived.fields,
    groups: resolved.groups ?? derived.groups,
  };
}

/**
 * SUI-042: build the effective presentation spec for the selected branch. After the schema is swapped
 * for the branch-merge product, fields follow the same fallback decision as SUI-025: when spec has no
 * configured fields (or fields are derived from the original schema), re-derive from the merged schema
 * so branch-specific fields get type-default widgets and label fallbacks; explicitly configured fields are kept as-is (how branch fields present in the config face is the author's call, never guessed).
 */
function branchMergedSpec(
  resolvedSpec: FormPresentationSpec,
  resolution: DiscriminatorResolution & { propertyName: string },
  branch: DiscriminatorBranch,
): FormPresentationSpec {
  const mergedJsonSchema = mergeBranchIntoSchema(
    resolvedSpec.jsonSchema as JSONSchema,
    branch,
    resolution.propertyName,
  );
  const base: FormPresentationSpec = { ...resolvedSpec, jsonSchema: mergedJsonSchema };
  const deriveOn = (schema: JSONSchema): FormPresentationSpec | null => {
    const derived = deriveDefaultPresentationSpec(schema);
    if (!derived.fields?.length) return null;
    return {
      ...base,
      layout: base.layout ?? derived.layout,
      fields: derived.fields,
      groups: base.groups ?? derived.groups,
    };
  };
  if (!base.fields?.length) return deriveOn(mergedJsonSchema) ?? base;
  // fields byte-identical to the "derivation of the original schema" -> treat as an SUI-025 derived product
  const originalDerived = deriveDefaultPresentationSpec(resolvedSpec.jsonSchema as JSONSchema);
  if (
    originalDerived.fields?.length &&
    JSON.stringify(originalDerived.fields) === JSON.stringify(resolvedSpec.fields)
  ) {
    return deriveOn(mergedJsonSchema) ?? base;
  }
  return base;
}

/** SUI-027: field ID isolation for multiple instances on one page. rjsf builds widget id/label htmlFor/aria
 * associations as `{idPrefix}_{path}` with the default prefix `root`, so when two forms with the same schema
 * mount on one page both instances produce identical ids and labels and error descriptions crosstalk across
 * instances. This keeps a set of live prefixes: the first instance holds the default `root` (existing use cases
 * and page selectors `#root_*` unchanged), concurrent instances claim `root-2`/`root-3`... in turn; an unmounted
 * instance returns its prefix and serialized re-renders return to `root`; the prefix stays put for the instance's lifetime (claimed on first render via useRef), re-renders do not renumber. */
const liveIdPrefixes = new Set<string>();

function nextIdPrefix(): string {
  let n = 1;
  let candidate = 'root';
  while (liveIdPrefixes.has(candidate)) {
    n += 1;
    candidate = `root-${n}`;
  }
  liveIdPrefixes.add(candidate);
  return candidate;
}

const SchemaFormRenderer = forwardRef<SchemaFormRendererHandle, SchemaFormRendererProps>(
  (
    {
      spec,
      initialValues,
      onFinish,
      onValuesChange,
      readonly = false,
      disabled = false,
      hideSubmit = false,
      containerTagName = 'form',
      externalErrors,
    },
    ref,
  ) => {
    const formRef = useRef<RJSFFormRef | null>(null);
    // SUI-027: instance-level field ID prefix (the first instance keeps the default `root`, concurrent
    // instances claim `root-2`/`root-3`...; returned on unmount, stable across re-renders, see the allocator comment above).
    const idPrefixRef = useRef<string | null>(null);
    if (idPrefixRef.current === null) idPrefixRef.current = nextIdPrefix();
    const idPrefix = idPrefixRef.current;
    useEffect(() => {
      const allocated = idPrefix;
      return () => {
        liveIdPrefixes.delete(allocated);
      };
    }, [idPrefix]);
    // SUI-026: schemas declaring a non-object root type (array/scalar/null) render as the JSON edit shape,
    // with the same handle contract, validator, and binding execution chain as object forms.
    const jsonRoot = useMemo(() => isJsonRootSpec(spec.jsonSchema), [spec]);
    const jsonRootRef = useRef<SchemaFormRendererHandle | null>(null);
    const initialValuesJson = useMemo(
      () => JSON.stringify(normalizeFormValues(initialValues || {})),
      [initialValues],
    );

    // SUI-024: language switching with reload=false is broadcast via the languagechange event (umi
    // plugin-locale setLocale emits the system event on the non-refresh path); after subscribing, the derived
    // schema/uiSchema are recomputed with the locale (copy changes language), the formData mirror stays put
    // (the mirror is the live value), and already-entered data is not reset. Refresh-style switching (the default) reloads the whole page; this mechanism is not involved.
    const [localeTick, setLocaleTick] = useState(0);
    useEffect(() => {
      const bump = (): void => setLocaleTick((tick) => tick + 1);
      window.addEventListener('languagechange', bump);
      return () => window.removeEventListener('languagechange', bump);
    }, []);

    // SUI-036: session-scoped explicit selection of a named style. An empty initial value = follow the published defaultVariant;
    // the schema always stays the base, switching style only swaps the uiSchema derivation, and input/error states are not reset.
    const variantOptions = useMemo(
      () =>
        (spec.variants || [])
          .filter((variant) => variant && typeof variant.key === 'string' && variant.key !== '')
          .map((variant) => ({
            value: variant.key,
            label: localizedText(variant.title, currentLocale(), variant.key),
            // title fixed to the key (antd6 uses the label text as title by default) - a stable
            // identifier for the switch item; tests and accessibility hints stay language-independent
            title: variant.key,
          })),
      // localeTick input: recompute style names after a language switch
      // eslint-disable-next-line react-hooks/exhaustive-deps -- deliberate invalidation trigger
      [spec.variants, localeTick],
    );
    const [explicitVariant, setExplicitVariant] = useState<string | undefined>(undefined);
    const variantKeySet = useMemo(
      () => (spec.variants || []).map((variant) => variant.key).join('\n'),
      [spec.variants],
    );
    useEffect(() => {
      // Page/function change: reset the explicit selection to the published default (a stale key can fall
      // back safely, but the switcher would show an option that no longer exists)
      setExplicitVariant(undefined);
    }, [variantKeySet]);
    // The explicit selection at the head of the chain overrides the published default; SUI-035's same-source resolution continues to handle fallback.
    const resolvedSpec = useMemo(
      () => effectivePresentationSpec(spec, explicitVariant),
      // localeTick does not participate in resolution (only style names change with language); re-resolve only when spec or the explicit key changes
      [spec, explicitVariant],
    );
    // SUI-042: the discriminator branch layer - a resolvable polymorphic root merges the schema per the
    // selected branch for rendering; an unresolvable combination is not guessed and hands back to JSON
    // degradation (diagnostics explain why). A non-polymorphic root returns null with zero change to existing flows.
    const branchResolution = useMemo(
      () => resolveDiscriminatorBranches(resolvedSpec.jsonSchema),
      [resolvedSpec],
    );
    // SUI-042: unresolvable branches also go through the JSON editor; the imperative handle and submission
    // path must share the same source as the rendered shape, and cannot rely only on the non-object-root check.
    const branchDegraded = branchResolution?.status === 'unresolved';
    const jsonEditor = jsonRoot || branchDegraded;
    const [explicitBranch, setExplicitBranch] = useState<string | undefined>(undefined);
    const branchKeys = useMemo(
      () =>
        branchResolution?.status === 'resolved'
          ? branchResolution.branches.map((branch) => branch.value).join('\n')
          : '',
      [branchResolution],
    );
    useEffect(() => {
      // Page/function change (branch set changed): reset the explicit branch to the first declared branch
      setExplicitBranch(undefined);
    }, [branchKeys]);
    const selectedBranch = useMemo(() => {
      if (branchResolution?.status !== 'resolved') return null;
      const branches = branchResolution.branches;
      const seeded = (initialValues as FormValues | undefined)?.[branchResolution.propertyName];
      const seededBranch =
        typeof seeded === 'string' ? branches.find((branch) => branch.value === seeded) : undefined;
      return (
        branches.find((branch) => branch.value === explicitBranch) ??
        seededBranch ??
        branches[0] ??
        null
      );
    }, [branchResolution, explicitBranch, initialValues]);
    const branchSpec = useMemo(() => {
      if (branchResolution?.status !== 'resolved' || !selectedBranch) return resolvedSpec;
      return branchMergedSpec(resolvedSpec, branchResolution, selectedBranch);
    }, [branchResolution, resolvedSpec, selectedBranch]);
    const seededInitial = useMemo(() => {
      const values = applySpecDefaults(branchSpec, normalizeFormValues(initialValues || {}));
      // The discriminator is a required property of the merged schema: branch values beyond the explicit
      // initial values/default config are filled in by the selector, ensuring the first-screen submission payload carries the selected branch identifier.
      if (branchResolution?.status === 'resolved' && selectedBranch) {
        const key = branchResolution.propertyName;
        if (values[key] === undefined || values[key] !== selectedBranch.value) {
          return { ...values, [key]: selectedBranch.value };
        }
      }
      return values;
    }, [branchSpec, branchResolution, selectedBranch, initialValues]);
    const currentValuesRef = useRef<FormValues>(seededInitial);
    const [formValues, setFormValues] = useState<FormValues>(seededInitial);
    const lastInitJsonRef = useRef<string | null>(null);

    useEffect(() => {
      // Sync only when initial values are reset externally (JSON changed); the component's own onChange echo is skipped by JSON equality
      if (lastInitJsonRef.current === initialValuesJson) return;
      lastInitJsonRef.current = initialValuesJson;
      currentValuesRef.current = seededInitial;
      setFormValues(currentValuesRef.current);
    }, [initialValuesJson, seededInitial]);

    // SUI-042: branch switch - build the merged spec for the target branch, prune form values (keeping only
    // keys allowed by the selected branch, with the discriminator value pre-seeded), then fill defaults. Already-entered shared keys are preserved.
    const handleBranchChange = useCallback(
      (key: string) => {
        setExplicitBranch(key);
        if (branchResolution?.status !== 'resolved') return;
        const branch = branchResolution.branches.find((item) => item.value === key);
        if (!branch) return;
        const nextSpec = branchMergedSpec(resolvedSpec, branchResolution, branch);
        const pruned = pruneValuesToBranch(
          currentValuesRef.current,
          nextSpec.jsonSchema as JSONSchema,
          branchResolution.propertyName,
          key,
        );
        const next = applySpecDefaults(nextSpec, pruned);
        currentValuesRef.current = next;
        setFormValues(next);
        onValuesChange?.({}, next);
      },
      [branchResolution, resolvedSpec, onValuesChange],
    );
    const { schema, uiSchema, formContext } = useMemo(() => {
      const derived = deriveRuntimeSchema(branchSpec, formValues);
      if (hideSubmit || readonly) {
        derived.uiSchema['ui:submitButtonOptions'] = {
          ...(derived.uiSchema['ui:submitButtonOptions'] || {}),
          norender: true,
        };
      }
      return derived;
      // localeTick input: a language-switch tick triggers derivation recompute (currentLocale() is read inside the pure function)
      // eslint-disable-next-line react-hooks/exhaustive-deps -- localeTick is a deliberate invalidation trigger
    }, [formValues, hideSubmit, readonly, branchSpec, localeTick]);
    // handler references stay stable (see the rjsf comment below); spec is read via ref for the current value
    const specRef = useRef(resolvedSpec);
    specRef.current = branchSpec;

    useImperativeHandle(
      ref,
      () => ({
        submit: () => {
          if (jsonEditor) {
            jsonRootRef.current?.submit();
            return;
          }
          formRef.current?.submit();
        },
        validate: () =>
          jsonEditor
            ? Boolean(jsonRootRef.current?.validate())
            : Boolean(formRef.current?.validateForm()),
        getValues: () =>
          jsonEditor
            ? (jsonRootRef.current?.getValues() ?? {})
            : getLiveFormValues(formRef.current, currentValuesRef.current),
        getSubmitValues: () =>
          jsonEditor
            ? (jsonRootRef.current?.getSubmitValues() ?? {})
            : projectSubmitValues(
                getLiveFormValues(formRef.current, currentValuesRef.current),
                specRef.current,
              ),
      }),
      [jsonEditor],
    );

    // The rjsf Form resets its internal state back to props.formData on any props change;
    // therefore all handlers must be reference-stable so props differ only when content truly changes;
    // otherwise mirror lag (React 19 delayed callbacks) would roll the Form state back to old values.
    const handleChangeEvent = useCallback(
      (event: IChangeEvent<FormValues>) => {
        const next = normalizeFormValues(event.formData);
        currentValuesRef.current = next;
        setFormValues(next);
        onValuesChange?.({}, next);
      },
      [onValuesChange],
    );
    const handleSubmitEvent = useCallback(
      async (event: IChangeEvent<FormValues>) => {
        // SUI-014: the submission payload is produced via the single projection projectSubmitValues (hidden
        // keys stripped by current values); hidden field values stay in form state (currentValuesRef
        // untouched) and return when visibility flips back. Exactly the same value logic as imperative getSubmitValues().
        const next = projectSubmitValues(normalizeFormValues(event.formData), specRef.current);
        await onFinish?.(next);
      },
      [onFinish],
    );
    const transformErrors = useCallback(
      (errors: RJSFValidationError[]): RJSFValidationError[] =>
        localizeFormErrors(errors, schema, currentLocale()),
      [schema],
    );
    const widgets = useMemo(() => ({ ...customWidgets, ...uploadWidgets }), []);
    // 2.2: reset the error boundary when spec content changes (switching function/page leaves no stale crash state)
    const boundaryKey = useMemo(() => {
      try {
        // The crash boundary keys on the base spec (SUI-036): a style switch only changes the resolution
        // product, the key stays the same -> no remount, and rjsf internal error state is preserved; a
        // page/function change (base spec changed) still resets it.
        return JSON.stringify(spec);
      } catch {
        return `spec-${Date.now()}`;
      }
    }, [spec]);

    // D4: external field errors injected per RJSF ErrorSchema - a field's own error key is __errors,
    // but @rjsf/utils' ErrorSchema type only declares the nested structure, so the runtime convention needs an asserted narrowing
    const extraErrors = useMemo<ErrorSchema | undefined>(() => {
      if (!externalErrors) return undefined;
      const schema: Record<string, { __errors: string[] }> = {};
      for (const [field, messages] of Object.entries(externalErrors)) {
        if (!field || !messages || messages.length === 0) continue;
        schema[field] = { __errors: messages };
      }
      return Object.keys(schema).length > 0 ? (schema as unknown as ErrorSchema) : undefined;
    }, [externalErrors]);

    if (jsonRoot) {
      // SUI-026: the JSON root shape bypasses rjsf (the object form engine cannot express a non-object
      // root); JsonRootEditor provides the same-contract editing entry.
      return (
        <JsonRootEditor
          ref={jsonRootRef}
          spec={resolvedSpec}
          initialValues={initialValues}
          onFinish={onFinish}
          onValuesChange={onValuesChange}
          readonly={readonly}
          disabled={disabled}
          hideSubmit={hideSubmit}
        />
      );
    }

    if (branchDegraded) {
      // SUI-042: the discriminator is declared but branches cannot be resolved unambiguously - the
      // structured form does not guess semantics, degrading to full request JSON editing (the same execution and validation chain), with diagnostics giving the reason.
      const degradeReason = getIntl().formatMessage(
        {
          id: 'component.schemaFormRenderer.branch.degraded',
          defaultMessage:
            '多态分支无法明确解析：{reason}；结构化表单不猜测语义，请编辑完整请求 JSON——提交仍经本页面绑定的同一执行与 schema 校验链。',
        },
        { reason: branchResolution.reason },
      );
      return (
        <JsonRootEditor
          ref={jsonRootRef}
          spec={resolvedSpec}
          initialValues={initialValues}
          onFinish={onFinish}
          onValuesChange={onValuesChange}
          readonly={readonly}
          disabled={disabled}
          hideSubmit={hideSubmit}
          reasonOverride={degradeReason}
        />
      );
    }

    const showBranchSelector =
      branchResolution?.status === 'resolved' && branchResolution.branches.length > 1;

    return (
      <SchemaFormErrorBoundary key={boundaryKey}>
        {showBranchSelector && selectedBranch && (
          // SUI-042: branch switcher - the selected branch decides the merged schema (both structured
          // rendering and validation face only the selected branch); switching prunes form values via handleBranchChange.
          <Select
            size="small"
            data-testid="branch-select"
            style={{ marginBottom: 12, minWidth: 200 }}
            value={selectedBranch.value}
            options={branchResolution.branches.map((branch) => ({
              value: branch.value,
              label: branch.label,
            }))}
            onChange={handleBranchChange}
            aria-label={getIntl().formatMessage({
              id: 'component.schemaFormRenderer.branchLabel',
              defaultMessage: 'Branch',
            })}
          />
        )}
        {variantOptions.length > 1 && (
          // SUI-036: style switcher (published default + session-scoped explicit selection, same resolution chain).
          // Switching only re-derives uiSchema; the form instance does not remount - input and error states are preserved.
          <Segmented
            size="small"
            data-testid="variant-switch"
            value={explicitVariant || spec.defaultVariant || undefined}
            options={variantOptions}
            onChange={(key) => setExplicitVariant(String(key))}
            aria-label={getIntl().formatMessage({
              id: 'component.schemaFormRenderer.variantSwitchLabel',
              defaultMessage: 'Style',
            })}
          />
        )}
        <Form
          ref={formRef as React.Ref<RJSFFormRef>}
          schema={schema}
          uiSchema={uiSchema}
          idPrefix={idPrefix}
          tagName={containerTagName}
          formContext={formContext}
          validator={validator}
          widgets={widgets}
          fields={uploadFields}
          extraErrors={extraErrors}
          templates={customTemplates}
          formData={formValues}
          readonly={readonly}
          disabled={disabled}
          liveValidate={false}
          omitExtraData
          noHtml5Validate
          transformErrors={transformErrors}
          onChange={handleChangeEvent}
          onSubmit={handleSubmitEvent}
        />
      </SchemaFormErrorBoundary>
    );
  },
);

SchemaFormRenderer.displayName = 'SchemaFormRenderer';

export default SchemaFormRenderer;
