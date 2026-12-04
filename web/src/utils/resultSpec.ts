/**
 * F10: derives the structured-result-view spec from outputSchema.
 *
 * - top-level object + properties -> field cards (Descriptions)
 * - top-level array + items.properties -> table columns
 * - the rest (scalar / no schema / parse failure) return undefined -> JSON viewer fallback
 */

import type {
  JSONSchema,
  JSONValue,
  LocalizedText,
  ResultFieldSpec,
  ResultViewSpec,
} from '@/types/dashboard';
import { humanizeFieldKey } from '@/utils/humanize';

type SchemaNode = Record<string, JSONValue>;

function isPlainObject(value: unknown): value is SchemaNode {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isRecord(value: JSONValue | null | undefined): value is Record<string, JSONValue> {
  return !!value && typeof value === 'object' && !Array.isArray(value);
}

/** Humanizes the key as a fallback when a schema property's title is missing (the LocalizedText contract shape) */
function fieldTitle(key: string, schema: SchemaNode): LocalizedText {
  const title = schema.title;
  const text = typeof title === 'string' && title ? title : humanizeFieldKey(key);
  return { 'zh-CN': text, 'en-US': text };
}

function fieldsFromProperties(properties: SchemaNode): ResultFieldSpec[] {
  return Object.entries(properties).map(([key, child]) => {
    const node = isPlainObject(child) ? child : {};
    const type = typeof node.type === 'string' ? node.type : 'string';
    return {
      key,
      title: fieldTitle(key, node),
      dataType: type,
    };
  });
}

export interface DerivedResultSpec {
  /** fields: the object fields or table columns */
  spec: ResultViewSpec;
  /** The data shape: object -> field cards; arrayOfObjects -> table */
  shape: 'object' | 'arrayOfObjects';
}

/**
 * Derives the structured-result spec from outputSchema; returns undefined when it cannot be structured.
 * A pure function: equivalent results for the same schema (deterministic humanize).
 */
export function deriveResultSpec(outputSchema?: JSONSchema | null): DerivedResultSpec | undefined {
  const root = isPlainObject(outputSchema) ? outputSchema : {};
  const type = typeof root.type === 'string' ? root.type : '';

  if (type === 'object' || (!type && isPlainObject(root.properties))) {
    const properties = isPlainObject(root.properties) ? root.properties : {};
    const keys = Object.keys(properties);
    if (!keys.length) return undefined;
    return { spec: { fields: fieldsFromProperties(properties) }, shape: 'object' };
  }

  if (type === 'array' || (!type && isPlainObject(root.items))) {
    const items = isPlainObject(root.items) ? root.items : {};
    const properties = isPlainObject(items.properties) ? items.properties : {};
    const keys = Object.keys(properties);
    if (!keys.length) return undefined;
    return { spec: { fields: fieldsFromProperties(properties) }, shape: 'arrayOfObjects' };
  }

  return undefined;
}

/** Decides whether the actual data is an array of objects (used with the arrayOfObjects column rendering). */
export function isArrayOfObjects(
  data: JSONValue | null | undefined,
): data is Record<string, JSONValue>[] {
  return Array.isArray(data) && data.length > 0 && data.every((item) => isRecord(item));
}
