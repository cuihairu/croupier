/**
 * JSON utility functions
 */

import { isPlainObject } from 'lodash';

import { primarySchemaType } from './schemaDialect';

/**
 * Safely parse a JSON string
 * @param jsonString JSON string
 * @param defaultValue default value
 * @returns parsed object, or the default value
 */
export function jsonParse<T = unknown>(jsonString: string, defaultValue?: T): T {
  try {
    return JSON.parse(jsonString);
  } catch (error) {
    console.error('JSON parse error:', error);
    return defaultValue as T;
  }
}

/**
 * Safely serialize an object to a JSON string
 * @param obj object to serialize
 * @param space number of indentation spaces
 * @returns JSON string
 */
export function jsonStringify(obj: unknown, space?: number): string {
  try {
    return JSON.stringify(obj, null, space);
  } catch (error) {
    console.error('JSON stringify error:', error);
    return '{}';
  }
}

/**
 * Deep-merge two objects
 * @param target target object
 * @param source source object
 * @returns merged object
 */
type JsonRecord = Record<string, unknown>;

export function deepMerge<T extends JsonRecord>(target: T, source: Partial<T>): T {
  if (!isPlainObject(target) || !isPlainObject(source)) {
    return source as T;
  }

  const result: JsonRecord = { ...target };

  for (const key in source) {
    if (source.hasOwnProperty(key)) {
      const value = source[key];
      if (isPlainObject(value) && isPlainObject(result[key])) {
        result[key] = deepMerge(result[key] as JsonRecord, value as JsonRecord);
      } else {
        result[key] = value;
      }
    }
  }

  return result as T;
}

/**
 * Check whether a value is valid JSON
 * @param str string
 * @returns whether it is valid JSON
 */
export function isValidJSON(str: string): boolean {
  try {
    JSON.parse(str);
    return true;
  } catch {
    return false;
  }
}

/**
 * Clone an object (deep)
 * @param obj object to clone
 * @returns cloned object
 */
export function cloneDeep<T = unknown>(obj: T): T {
  if (obj === null || typeof obj !== 'object') {
    return obj;
  }

  if (obj instanceof Date) {
    return new Date(obj.getTime()) as T;
  }

  if (obj instanceof Array) {
    return obj.map((item) => cloneDeep(item)) as T;
  }

  if (isPlainObject(obj)) {
    const source = obj as JsonRecord;
    const cloned: JsonRecord = {};
    for (const key in source) {
      if (source.hasOwnProperty(key)) {
        cloned[key] = cloneDeep(source[key]);
      }
    }
    return cloned as T;
  }

  return obj;
}

// ============================================================================
// JSON Schema handling functions
// ============================================================================

export type JSONSchemaType = {
  type?: string;
  properties?: Record<string, JSONSchemaType>;
  required?: string[];
  title?: string;
  description?: string;
  format?: string;
  enum?: JSONSchemaValue[];
  items?: JSONSchemaType;
  minimum?: number;
  maximum?: number;
  minLength?: number;
  maxLength?: number;
  pattern?: string;
  default?: JSONSchemaValue;
  example?: JSONSchemaValue;
};

export type JSONSchemaValue =
  null | boolean | number | string | JSONSchemaValue[] | { [key: string]: JSONSchemaValue };

/**
 * Parse the input_schema string into a JSON Schema object
 * @param inputSchema JSON Schema string (from proto)
 * @returns parsed JSON Schema object
 */
export function parseInputSchema(inputSchema?: string): JSONSchemaType | null {
  // Prefer input_schema
  if (inputSchema && typeof inputSchema === 'string' && inputSchema.trim()) {
    const parsed = jsonParse<JSONSchemaType | null>(inputSchema, undefined);
    if (parsed && typeof parsed === 'object') {
      // Ensure it is an object type
      if (!parsed.type) {
        parsed.type = 'object';
      }
      return parsed;
    }
  }

  return null;
}

/**
 * Derive an invocation parameter template from JSON Schema (the example
 * layer).
 * Priority: schema.default > schema.example > first enum entry > type-based
 * placeholder.
 * SUI-018: this is the full template layer produced by the "fill in example"
 * button — examples and type placeholders appear in this layer (visible to
 * the user, editable and removable), but are not auto-submitted as form
 * initial values; form initial values go through deriveFormDefaults (only
 * the default declared by the schema).
 *
 * SUI-017: the root skeleton follows the root type — root arrays and root
 * scalars get a type-correct seed (an empty array, false, 0, and explicit
 * null survive the edit/read/submit round trip as the original JSON type)
 * instead of always being wrapped in an object shell; object roots keep the
 * existing per-field derivation (the old object-form behavior is unchanged).
 * Root type is decided via primarySchemaType (SUI-009: pick the primary type
 * from a type array).
 */
export function deriveSchemaDefaults(schema?: JSONSchemaType | null): JSONSchemaValue {
  if (!schema) {
    return {};
  }
  const root = primarySchemaType(schema);
  switch (root) {
    case 'array': {
      if (schema.default !== undefined) return schema.default;
      if (schema.example !== undefined) return schema.example;
      if (Array.isArray(schema.enum) && schema.enum.length > 0) return schema.enum[0];
      const itemDefault = schema.items ? deriveFieldDefault(schema.items) : undefined;
      return itemDefault === undefined ? [] : [itemDefault];
    }
    case 'string':
      if (schema.default !== undefined) return schema.default;
      if (schema.example !== undefined) return schema.example;
      if (Array.isArray(schema.enum) && schema.enum.length > 0) return schema.enum[0];
      return '';
    case 'integer':
    case 'number':
      if (schema.default !== undefined) return schema.default;
      if (schema.example !== undefined) return schema.example;
      if (Array.isArray(schema.enum) && schema.enum.length > 0) return schema.enum[0];
      return typeof schema.minimum === 'number' ? schema.minimum : 0;
    case 'boolean':
      if (schema.default !== undefined) return schema.default;
      if (schema.example !== undefined) return schema.example;
      if (Array.isArray(schema.enum) && schema.enum.length > 0) return schema.enum[0];
      return false;
    case 'object':
    default: {
      // The old object-form path is unchanged: root-level default/example do
      // not participate (to avoid changing the seeding semantics of existing
      // forms); derivation stays per-field via properties.
      if (!schema.properties) {
        return {};
      }
      const out: Record<string, JSONSchemaValue> = {};
      for (const [key, field] of Object.entries(schema.properties)) {
        const value = deriveFieldDefault(field);
        if (value !== undefined) {
          out[key] = value;
        }
      }
      return out;
    }
  }
}

/**
 * SUI-018 form initial-value seed (the defaults layer): derives only the
 * default explicitly declared by the schema (recursing into nested object
 * fields; an explicit null counts as "no default declared" and is left
 * absent so the server can fall back). Examples (example), first enum
 * entries, and type placeholders never enter this layer — examples are
 * filled in explicitly via "fill in example" (the deriveSchemaDefaults
 * template layer), and placeholders are input hints only (x-placeholder).
 * Effect: an optional field left unfilled does not appear in form values,
 * and the submit projection (projectSubmitValues) keeps the absence as is;
 * a false/0/null the user explicitly enters is submitted as an ordinary
 * form value and is not overridden by anything. Root arrays/scalars without
 * a default get a type skeleton (JSON mode needs a sendable initial value;
 * structured forms do not express non-object roots, see SUI-017).
 */
export function deriveFormDefaults(schema?: JSONSchemaType | null): JSONSchemaValue {
  if (!schema) {
    return {};
  }
  const root = primarySchemaType(schema);
  switch (root) {
    case 'array':
      return schema.default !== undefined ? schema.default : [];
    case 'string':
      return schema.default !== undefined ? schema.default : '';
    case 'integer':
    case 'number':
      return schema.default !== undefined
        ? schema.default
        : typeof schema.minimum === 'number'
          ? schema.minimum
          : 0;
    case 'boolean':
      return schema.default !== undefined ? schema.default : false;
    case 'object':
    default:
      if (!schema.properties) {
        return {};
      }
      return collectDeclaredDefaults(schema.properties);
  }
}

/** Collect declarative defaults from object properties: only explicit
    defaults (non-null) enter the layer. */
function collectDeclaredDefaults(
  properties: Record<string, JSONSchemaType>,
): Record<string, JSONSchemaValue> {
  const out: Record<string, JSONSchemaValue> = {};
  for (const [key, field] of Object.entries(properties)) {
    const value = declaredFieldDefault(field);
    if (value !== undefined) {
      out[key] = value;
    }
  }
  return out;
}

function declaredFieldDefault(field: JSONSchemaType): JSONSchemaValue | undefined {
  if (field.default !== undefined && field.default !== null) {
    return field.default;
  }
  // When a nested object has no default of its own, collect the declarative
  // defaults of its sub-fields; an optional object with no declared defaults
  // stays absent as a whole (it does not appear in the submit payload).
  const type = primarySchemaType(field);
  if (type === 'object' && field.properties) {
    const nested = collectDeclaredDefaults(field.properties);
    if (Object.keys(nested).length > 0) {
      return nested;
    }
  }
  return undefined;
}

function deriveFieldDefault(field: JSONSchemaType): JSONSchemaValue | undefined {
  if (field.default !== undefined && field.default !== null) {
    return field.default;
  }
  if (field.example !== undefined && field.example !== null) {
    return field.example;
  }
  if (Array.isArray(field.enum) && field.enum.length > 0) {
    return field.enum[0];
  }
  switch (field.type) {
    case 'string':
      return '';
    case 'integer':
    case 'number':
      return typeof field.minimum === 'number' ? field.minimum : 0;
    case 'boolean':
      return false;
    case 'array': {
      // Arrays also derive one example element (including the full field
      // skeleton of the items object), so the user is not left guessing the
      // structure from an empty [] that cannot be copied (2026-09 feedback:
      // parameters were not filled in per the schema).
      const itemDefault = field.items ? deriveFieldDefault(field.items) : undefined;
      return itemDefault === undefined ? [] : [itemDefault];
    }
    case 'object':
      return deriveSchemaDefaults(field);
    default:
      return undefined;
  }
}
