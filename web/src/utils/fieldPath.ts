/**
 * JSON Pointer path addressing for presentation fields (SUI-019).
 *
 * Field identifiers in FormPresentationSpec (`FormFieldSpec.key` and `FormGroupSpec.fields`)
 * come in two shapes; the render side always resolves through this module - picking values by top-level property name directly is forbidden:
 *
 * 1. **Legacy bare top-level key**: a bare key without a leading `/`, i.e. a property name under the schema
 *    root `properties` (the Go generator `buildFormFields` and the historical frontend `derivePresentationSpec`
 *    only produce this shape, unchanged). Dot-separated nested paths are not pointers - treat them as literal
 *    property names by the bare key, never mixed with `/a/b`.
 * 2. **JSON Pointer (RFC 6901)**: `/address/city`, `/tags/-/name`. Array items use
 *    `-` (first-item semantics: points at a child of `items`); `~1` escapes `/`, `~0` escapes `~`,
 *    so keys containing dots or slashes still resolve uniquely.
 *
 * Resolution failure (any path segment missing from the schema) never silently degrades to an empty schema: the caller gets
 * `container === null` + `reason` and produces diagnostics from it (see `unknownFieldPaths`).
 */

import { primarySchemaType } from './schemaDialect';

/** schema / uiSchema node: an object with arbitrary keys and values. */
export type SchemaNode = Record<string, unknown>;

/** Pointer-shape check: leading `/`. */
export function isPointerFieldKey(key: string): boolean {
  return key.startsWith('/');
}

/** Split a field identifier into a token sequence (bare key = single token). */
export function fieldPathTokens(key: string): string[] {
  if (!isPointerFieldKey(key)) return [key];
  return key
    .slice(1)
    .split('/')
    .map((token) => token.replace(/~1/g, '/').replace(/~0/g, '~'));
}

/** Rebuild pointer form from a token sequence (bare key returned as-is). */
export function joinFieldPath(key: string, tokens: string[]): string {
  if (!isPointerFieldKey(key)) return key;
  return `/${tokens.map((token) => token.replace(/~/g, '~0').replace(/\//g, '~1')).join('/')}`;
}

function asObject(value: unknown): SchemaNode | null {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as SchemaNode)
    : null;
}

function propertiesOf(node: unknown): SchemaNode | null {
  return asObject((asObject(node) ?? {})['properties']);
}

function isArraySchema(node: unknown): boolean {
  if (typeof node !== 'object' || node === null) return false;
  const object = node as SchemaNode;
  return primarySchemaType({ type: object['type'] as string | string[] | undefined }) === 'array';
}

/** Next node for a non-final token: array schema takes `items`, object takes the matching property. */
function childNode(node: unknown, token: string): unknown | undefined {
  const object = asObject(node);
  if (!object) return undefined;
  if (isArraySchema(object)) return object['items'];
  const properties = propertiesOf(node);
  if (!properties || !Object.prototype.hasOwnProperty.call(properties, token)) return undefined;
  return properties[token];
}

export interface FieldSchemaTarget {
  /** Original field identifier */
  key: string;
  /** Token sequence of the resolved path */
  tokens: string[];
  /** Segment sequence of the same path on the uiSchema side: segments crossing arrays become `-` (rjsf array-item ui convention) */
  uiTokens: string[];
  /** The `properties` container holding this field's schema; null for unknown paths */
  container: SchemaNode | null;
  /** Host schema node of the container (`properties` and `required` both live on it); null for unknown paths */
  parent: SchemaNode | null;
  /** Property name of the field in the container; null for unknown paths */
  property: string | null;
  /** The field's own schema; null for unknown paths */
  schema: SchemaNode | null;
  /** Reason the path is unknown (for diagnostics; absent on success) */
  reason?: string;
}

/** Locate a field in the schema: bare key and pointer shapes share the same return shape. */
export function resolveFieldSchema(root: unknown, key: string): FieldSchemaTarget {
  const tokens = fieldPathTokens(key);
  // uiTokens for unknown paths fall back to bare tokens: once the caller gets container === null it no longer injects ui
  const missing = {
    key,
    tokens,
    uiTokens: tokens,
    container: null,
    parent: null,
    property: null,
    schema: null,
  };
  if (tokens.length === 0 || tokens[0] === '') return { ...missing, reason: '路径为空' };

  let current: unknown = asObject(root) ?? {};
  const uiPath: string[] = [];
  for (let i = 0; i < tokens.length - 1; i += 1) {
    uiPath.push(isArraySchema(current) ? '-' : tokens[i]);
    const next = childNode(current, tokens[i]);
    if (next === undefined) {
      return { ...missing, reason: `路径段 "${tokens[i]}" 在 schema 中不存在` };
    }
    current = next;
  }
  uiPath.push(tokens[tokens.length - 1]);

  const properties = propertiesOf(current);
  const last = tokens[tokens.length - 1];
  if (!properties || !Object.prototype.hasOwnProperty.call(properties, last)) {
    return {
      ...missing,
      reason: `字段 "${last}" 不在 ${joinFieldPath(key, tokens)} 的 properties 中`,
    };
  }
  return {
    key,
    tokens,
    uiTokens: uiPath,
    container: properties,
    parent: current as SchemaNode,
    property: last,
    schema: properties[last] as SchemaNode,
  };
}

/** Fetch the uiSchema branch by uiTokens (creating levels that do not exist) and return the deepest node. */
export function uiSchemaNodeAt(uiSchema: SchemaNode, tokens: string[]): SchemaNode {
  let current: SchemaNode = uiSchema;
  for (const token of tokens) {
    const next = asObject(current[token]);
    if (next === null) {
      const created: SchemaNode = {};
      current[token] = created;
      current = created;
    } else {
      current = next;
    }
  }
  return current;
}

/** Remove/append a field name in the required list (required belongs to the parent host schema). */
export function toggleRequiredAt(target: FieldSchemaTarget, key: string, add: boolean): boolean {
  const parent = target.parent;
  if (!parent) return false;
  const required: string[] = Array.isArray(parent['required'])
    ? [...(parent['required'] as string[])]
    : [];
  const index = required.indexOf(key);
  let changed = false;
  if (add && index < 0) {
    required.push(key);
    changed = true;
  }
  if (!add && index >= 0) {
    required.splice(index, 1);
    changed = true;
  }
  if (changed) parent['required'] = required;
  return changed;
}

/** Array-item form (containing `-` or an array-index token): the path crosses an array, value pruning does not apply. */
export function crossesArray(tokens: string[]): boolean {
  return tokens.some((token) => token === '-' || /^\d+$/.test(token));
}

/** Read a value from form values by field identifier: bare key read directly, pointer read segment by segment (arrays by integer index). */
export function valueAtFieldPath(
  values: Record<string, unknown> | undefined,
  key: string,
): unknown {
  if (!values) return undefined;
  if (!isPointerFieldKey(key)) return values[key];
  let current: unknown = values;
  for (const token of fieldPathTokens(key)) {
    if (Array.isArray(current)) {
      const index = Number(token);
      if (!Number.isInteger(index) || index < 0 || index >= current.length) return undefined;
      current = current[index];
      continue;
    }
    const object = asObject(current);
    if (!object || !Object.prototype.hasOwnProperty.call(object, token)) return undefined;
    current = object[token];
  }
  return current;
}

/** Delete this key from the values by field identifier (immutable). Returned as-is when the path
 *  crosses an array - an item-level presentation hint must not prune the whole array (SUI-019 boundary: array items submit/prune as a whole array). */
export function deleteAtPath(
  values: Record<string, unknown>,
  key: string,
): Record<string, unknown> {
  const tokens = fieldPathTokens(key);
  if (tokens.length === 1) {
    if (!Object.prototype.hasOwnProperty.call(values, tokens[0])) return values;
    const next = { ...values };
    delete next[tokens[0]];
    return next;
  }
  if (isPointerFieldKey(key) && crossesArray(tokens)) return values;

  const chain: { parent: Record<string, unknown>; token: string }[] = [];
  let current: SchemaNode | undefined = values;
  for (const token of tokens.slice(0, -1)) {
    const object = asObject(current);
    if (!object || !Object.prototype.hasOwnProperty.call(object, token)) return values;
    chain.push({ parent: object, token });
    const next: SchemaNode | null = asObject(object[token]);
    if (!next) return values;
    current = next;
  }
  if (!current || !Object.prototype.hasOwnProperty.call(current, tokens[tokens.length - 1])) {
    return values;
  }
  // Rebuild level by level from the deepest, so untouched sibling branches keep sharing references
  let rebuilt: Record<string, unknown> = { ...current };
  delete rebuilt[tokens[tokens.length - 1]];
  for (let i = chain.length - 1; i >= 0; i -= 1) {
    const { parent, token } = chain[i];
    rebuilt = { ...parent, [token]: rebuilt };
  }
  return rebuilt;
}

/** Write a value by field identifier (immutable). Returned as-is when the path crosses an array. */
export function setAtPath(
  values: Record<string, unknown>,
  key: string,
  value: unknown,
): Record<string, unknown> {
  const tokens = fieldPathTokens(key);
  if (tokens.length === 1) return { ...values, [tokens[0]]: value };
  if (isPointerFieldKey(key) && crossesArray(tokens)) return values;

  const chain: { parent: Record<string, unknown>; token: string }[] = [];
  let current: SchemaNode = values;
  for (const token of tokens.slice(0, -1)) {
    const object: SchemaNode = asObject(current) ?? {};
    chain.push({ parent: object, token });
    current = asObject(object[token]) ?? {};
  }
  let rebuilt: Record<string, unknown> = { ...current, [tokens[tokens.length - 1]]: value };
  for (let i = chain.length - 1; i >= 0; i -= 1) {
    const { parent, token } = chain[i];
    rebuilt = { ...parent, [token]: rebuilt };
  }
  return rebuilt;
}

/** Diagnostics: field identifiers that cannot be located in the presentation config (full cross-check of spec.fields and groups.fields). */
export function unknownFieldPaths(
  fields: Array<{ key: string }>,
  groupFields: string[],
  schema: unknown,
): string[] {
  const reasons: string[] = [];
  for (const key of [...fields.map((field) => field.key), ...groupFields]) {
    if (!key) continue;
    const target = resolveFieldSchema(schema, key);
    if (!target.container) reasons.push(`${key}${target.reason ? `：${target.reason}` : ''}`);
  }
  return reasons;
}
