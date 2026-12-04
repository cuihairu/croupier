/**
 * SUI-042: discriminator branch selection.
 *
 * The branches declared by OpenAPI polymorphism (`oneOf`/`anyOf` + `discriminator`) are decided
 * by the discriminator property value; the structured form merges the schema for the selected
 * branch, renders that branch's fields and validates them, and after a branch switch keeps only
 * the values the selected branch allows. Combinations whose branch cannot be resolved
 * unambiguously are not guessed; they fall back to JSON (with a diagnostic giving the reason).
 */
import type { FormValues, JSONSchema, JSONValue } from '@/types/dashboard';

/** One resolvable branch: the discriminator value, the display label and the branch's own schema. */
export interface DiscriminatorBranch {
  /** The discriminator property value (a mapping key or the branch's sole const/enum item). */
  value: string;
  /** The dropdown display label: the branch title first, otherwise the discriminator value. */
  label: string;
  /** The branch subschema (resolved from a `$ref` or inlined as-is). */
  schema: JSONSchema;
}

/** Three-state resolution result: non-polymorphic root (null, existing flow) / resolvable / unresolvable. */
export type DiscriminatorResolution =
  | { status: 'resolved'; propertyName: string; branches: DiscriminatorBranch[] }
  | { status: 'unresolved'; reason: string };

interface DiscriminatorObject {
  propertyName?: unknown;
  mapping?: unknown;
}

function isObjectNode(value: JSONValue | undefined): value is Record<string, JSONValue> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** Resolves `#/...` references inside the document root by pointer (`$defs`/`definitions`/`components.schemas`). */
function resolveInlineRef(root: JSONSchema, ref: string): JSONSchema | null {
  if (!ref.startsWith('#/')) return null;
  let node: JSONValue = root;
  for (const raw of ref.slice(2).split('/')) {
    const segment = raw.replace(/~1/g, '/').replace(/~0/g, '~');
    if (!isObjectNode(node) || !(segment in node)) return null;
    node = node[segment];
  }
  return isObjectNode(node) ? (node as JSONSchema) : null;
}

/** Reads the declared discriminator value on the branch subschema (a const or the sole enum item). */
function declaredBranchValue(schema: JSONSchema, propertyName: string): string | null {
  const props = schema.properties;
  if (!isObjectNode(props) || !isObjectNode(props[propertyName])) return null;
  const decl = props[propertyName];
  if ('const' in decl) {
    const c = decl.const;
    return typeof c === 'string' ? c : String(c as JSONValue);
  }
  if (Array.isArray(decl.enum) && decl.enum.length === 1) {
    return String(decl.enum[0] as JSONValue);
  }
  return null;
}

/** Resolves (value, schema) from the branch subschema: a mapping reference that fails to resolve marks the branch unresolvable. */
function resolveBranchNode(
  root: JSONSchema,
  node: JSONValue,
  propertyName: string,
  mapping: Record<string, string>,
): { value: string; schema: JSONSchema } | null {
  if (typeof node === 'string') {
    // the branch is a `$ref`: when mapping[value] = ref, name it by the mapped value; with no mapping, give up (the value cannot be determined).
    const schema = resolveInlineRef(root, node);
    if (!schema) return null;
    const mapped = Object.entries(mapping).find(([, target]) => target === node);
    if (mapped) return { value: mapped[0], schema };
    return null;
  }
  if (!isObjectNode(node)) return null;
  const schema = node as JSONSchema;
  if (typeof node.$ref === 'string') {
    const resolved = resolveInlineRef(root, node.$ref);
    if (!resolved) return null;
    const mapped = Object.entries(mapping).find(([, target]) => target === node.$ref);
    const value = mapped ? mapped[0] : declaredBranchValue(resolved, propertyName);
    if (value === null) return null;
    return { value, schema: resolved };
  }
  const value = declaredBranchValue(schema, propertyName);
  if (value === null) return null;
  return { value, schema };
}

/**
 * Resolves the discriminator branch declaration of an object root. A root without
 * `oneOf`/`anyOf`+`discriminator` returns null (non-polymorphic, existing flow); when a
 * discriminator is declared but the branch values cannot be resolved unambiguously (missing
 * propertyName, a branch without const/enum, a dangling reference, conflicting branch values),
 * unresolved and the specific reason are returned -- the caller falls back to JSON, no guessing.
 */
export function resolveDiscriminatorBranches(
  schema: JSONSchema | null | undefined,
): DiscriminatorResolution | null {
  if (!isObjectNode(schema as JSONValue)) return null;
  const root = schema as JSONSchema;
  const disc = root.discriminator;
  if (!isObjectNode(disc as JSONValue)) return null;
  const { propertyName, mapping: rawMapping } = disc as DiscriminatorObject;
  if (typeof propertyName !== 'string' || propertyName === '') {
    return { status: 'unresolved', reason: 'discriminator.propertyName missing' };
  }
  const mapping: Record<string, string> = {};
  if (isObjectNode(rawMapping as JSONValue)) {
    for (const [value, target] of Object.entries(rawMapping as Record<string, JSONValue>)) {
      if (typeof target === 'string') mapping[value] = target;
    }
  }
  const variants: JSONValue[] | undefined = (
    Array.isArray(root.oneOf) ? root.oneOf : Array.isArray(root.anyOf) ? root.anyOf : undefined
  ) as JSONValue[] | undefined;
  if (!variants || variants.length === 0) {
    return {
      status: 'unresolved',
      reason: `no oneOf/anyOf variants under discriminator "${propertyName}"`,
    };
  }
  const branches: DiscriminatorBranch[] = [];
  for (const node of variants) {
    const resolvedBranch = resolveBranchNode(root, node, propertyName, mapping);
    if (!resolvedBranch) {
      return {
        status: 'unresolved',
        reason: `branch ${branches.length + 1}/${variants.length} does not declare discriminator "${propertyName}" via const/enum or mapping`,
      };
    }
    branches.push({
      value: resolvedBranch.value,
      label:
        (typeof resolvedBranch.schema.title === 'string' && resolvedBranch.schema.title) ||
        resolvedBranch.value,
      schema: resolvedBranch.schema,
    });
  }
  const seen = new Set<string>();
  for (const branch of branches) {
    if (seen.has(branch.value)) {
      return {
        status: 'unresolved',
        reason: `duplicate discriminator value "${branch.value}" across branches`,
      };
    }
    seen.add(branch.value);
  }
  return { status: 'resolved', propertyName, branches };
}

/**
 * Merges the selected branch into the base schema (the base keeps title/description/baseline
 * properties, the branch overrides its own properties/required; `oneOf`/`anyOf`/`discriminator`
 * are removed -- rendering and validation target only the selected branch, see pruneValuesToBranch).
 * Deep copy; the input is not mutated.
 */
export function mergeBranchIntoSchema(
  base: JSONSchema,
  branch: DiscriminatorBranch,
  propertyName: string,
): JSONSchema {
  const merged: JSONSchema = JSON.parse(JSON.stringify(base)) as JSONSchema;
  delete merged.oneOf;
  delete merged.anyOf;
  delete merged.discriminator;
  const branchSchema = branch.schema;
  const branchProps = isObjectNode(branchSchema.properties as JSONValue)
    ? (branchSchema.properties as Record<string, JSONSchema>)
    : {};
  const baseProps = isObjectNode(merged.properties as JSONValue)
    ? (merged.properties as Record<string, JSONSchema>)
    : {};
  const props: Record<string, JSONSchema> = { ...baseProps };
  for (const [key, value] of Object.entries(branchProps)) {
    props[key] = value;
  }
  merged.properties = props;
  const baseRequired = Array.isArray(merged.required)
    ? (merged.required as JSONValue[]).filter((v): v is string => typeof v === 'string')
    : [];
  const branchRequired = Array.isArray(branchSchema.required)
    ? (branchSchema.required as JSONValue[]).filter((v): v is string => typeof v === 'string')
    : [];
  const required = Array.from(new Set([...baseRequired, ...branchRequired, propertyName]));
  if (required.length > 0) merged.required = required;
  if (!merged.type) merged.type = 'object';
  return merged;
}

/**
 * Prunes form values against the merged schema after a branch switch: keeps only the top-level
 * keys the selected branch allows, and presets the discriminator property to that branch's
 * value (SUI-042: after a branch switch only values the selected branch allows are submitted).
 * Shared keys (properties declared on both sides) keep their filled values.
 */
export function pruneValuesToBranch(
  values: FormValues,
  mergedSchema: JSONSchema,
  propertyName: string,
  branchValue: string,
): FormValues {
  const props = isObjectNode(mergedSchema.properties as JSONValue)
    ? (mergedSchema.properties as Record<string, JSONValue>)
    : {};
  const allowed = new Set(Object.keys(props));
  allowed.add(propertyName);
  const next: FormValues = { [propertyName]: branchValue };
  for (const [key, value] of Object.entries(values)) {
    if (allowed.has(key) && key !== propertyName) next[key] = value;
  }
  return next;
}
