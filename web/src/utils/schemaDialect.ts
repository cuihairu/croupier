/**
 * Schema dialect normalization and capability checks (SUI-009) -- the frontend side.
 *
 * Judgments match the Go side (internal/dashboard/spec/schema_dialect.go) on the same sample set:
 * the normalization contract unifies OpenAPI 3.0 `nullable: true` and 3.1 `type: [T, "null"]` into a
 * `type` array ("null" always last), with the primary type = the array's first non-null element. Form-control
 * derivation, required checks, and capability classification all read the primary type/nullable mark from here,
 * avoiding strict equality like `type === 'string'` failing on `["string","null"]` (or multi-type unions).
 *
 * Capability checks follow the same rules as Go's `ClassifySchemaSupport` (conditional schema / tuple /
 * multi-type union -> degraded); the sample set is pinned in the support-matrix doc and locked by unit tests on both ends.
 */

export type SchemaCapability = 'supported' | 'degraded' | 'unsupported';

type SchemaType = string | string[] | undefined;

type SchemaLike = {
  type?: SchemaType;
  nullable?: boolean;
  [key: string]: unknown;
};

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** The primary type: the type string, or the type array's first non-null element; undefined when there is no type. */
export function primarySchemaType(schema: SchemaLike | undefined): string | undefined {
  const t = schema?.type;
  if (typeof t === 'string') return t;
  if (Array.isArray(t)) {
    const nonNull = t.filter((item) => item !== 'null');
    return nonNull.length ? nonNull[0] : 'null';
  }
  return undefined;
}

/** Whether the field accepts an explicit null (the type array contains "null", or the legacy 3.0 `nullable: true`). */
export function isNullableSchema(schema: SchemaLike | undefined): boolean {
  if (Array.isArray(schema?.type)) return (schema?.type as string[]).includes('null');
  return schema?.nullable === true;
}

function isMultiTypeUnion(type: unknown): boolean {
  if (!Array.isArray(type)) return false;
  const nonNull = type.filter((item) => item !== 'null');
  return nonNull.length > 1;
}

function hasConditionalSchema(node: Record<string, unknown>): boolean {
  return ['if', 'then', 'else', 'dependentSchemas'].some((key) => key in node);
}

function hasTuple(node: Record<string, unknown>): boolean {
  if ('prefixItems' in node) return true;
  return Array.isArray(node.items);
}

/** Capability check: same rules as Go's `ClassifySchemaSupport`, recursing through every subschema position. */
export function classifySchemaSupport(schema: unknown): SchemaCapability {
  if (!isObject(schema)) return 'supported';
  if (hasConditionalSchema(schema) || hasTuple(schema) || isMultiTypeUnion(schema.type)) {
    return 'degraded';
  }
  for (const sub of subschemasOf(schema)) {
    if (classifySchemaSupport(sub) !== 'supported') return 'degraded';
  }
  return 'supported';
}

/** Returns every subschema node under one schema key (same positions as Go's `subschemasOf`). */
function subschemasOf(node: Record<string, unknown>): unknown[] {
  const mapKeys = [
    'properties',
    'patternProperties',
    '$defs',
    'definitions',
    'dependentSchemas',
    'dependencies',
  ];
  const arrayKeys = ['allOf', 'anyOf', 'oneOf', 'prefixItems', 'items'];
  const singleKeys = [
    'additionalProperties',
    'contains',
    'propertyNames',
    'if',
    'then',
    'else',
    'not',
  ];

  const out: unknown[] = [];
  for (const key of mapKeys) {
    const value = node[key];
    if (isObject(value)) {
      for (const sub of Object.values(value)) if (isObject(sub)) out.push(sub);
    }
  }
  for (const key of arrayKeys) {
    const value = node[key];
    if (isObject(value)) {
      out.push(value);
    } else if (Array.isArray(value)) {
      for (const sub of value) if (isObject(sub)) out.push(sub);
    }
  }
  for (const key of singleKeys) {
    const value = node[key];
    if (isObject(value)) out.push(value);
  }
  return out;
}
