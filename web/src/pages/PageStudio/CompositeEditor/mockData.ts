/** V5 preview mock data: synthesizes fake data dynamically from a function's outputSchema (no real function invoked).
 *
 * Structure traversal (object/array/enum/type) + @faker-js/faker zh_CN value generation --
 * field-name heuristics map to faker APIs (uid/nickname/email/phone/time/city...),
 * so assembling expressions/links needs no real agent online; the whole chain works on fake data.
 */
import { fakerZH_CN as faker } from '@faker-js/faker';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { JSONSchema, JSONValue } from '@/types/dashboard';

type SchemaObj = Record<string, JSONValue>;

function asSchemaObj(v: unknown): SchemaObj | undefined {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as SchemaObj) : undefined;
}

/** Field-name heuristics -> faker generators (zh_CN, human-readable Chinese data). */
function mockStringByField(field: string, index: number): string {
  const f = field.toLowerCase();
  if (/(uid|uuid|_id|^id$)/.test(f)) return `u-${1001 + index}`;
  if (/(nickname|nick)/.test(f)) return faker.person.fullName();
  if (/(name|title|label)$/.test(f)) return `${faker.word.noun()}${index + 1}`;
  if (/(time|_at|date|day)$/.test(f)) {
    return faker.date.recent({ days: 7 + index }).toISOString();
  }
  if (/(phone|mobile)/.test(f)) return faker.phone.number();
  if (/(mail|email)/.test(f)) return faker.internet.email();
  if (/(url|link|avatar|icon)$/.test(f)) return faker.internet.url();
  if (/(status|state)$/.test(f)) {
    return faker.helpers.arrayElement(['active', 'normal', 'enabled', 'frozen']);
  }
  if (/(region|area|city|country)$/.test(f)) return faker.location.city();
  if (/(address|addr)$/.test(f)) return faker.location.streetAddress();
  if (/(level|grade|rank)$/.test(f)) return `Lv.${(index % 9) + 1}`;
  return `${faker.word.noun()}${index + 1}`;
}

/** Generates a single value from the schema; index varies across array rows. */
function mockValueBySchema(
  field: string,
  schema: JSONValue | undefined,
  index: number,
  depth: number,
): JSONValue {
  const s = asSchemaObj(schema);
  if (!s) return mockStringByField(field, index);

  // enum: rotate through candidates
  if (Array.isArray(s.enum) && s.enum.length > 0) {
    return s.enum[index % s.enum.length] as JSONValue;
  }
  switch (s.type) {
    case 'integer':
    case 'number': {
      const min = typeof s.minimum === 'number' ? s.minimum : 1;
      const max = typeof s.maximum === 'number' ? s.maximum : 999;
      return faker.number.int({ min, max: Math.max(min, max) });
    }
    case 'boolean':
      return index % 2 === 0;
    case 'array': {
      const items = s.items;
      const element = asSchemaObj(items);
      if (!element) return [];
      return [0, 1, 2].map((i) => mockValueBySchema(field, items, index * 3 + i, depth + 1));
    }
    case 'object': {
      const props = asSchemaObj(s.properties);
      if (!props || depth >= 3) return {};
      const out: Record<string, JSONValue> = {};
      for (const [k, ps] of Object.entries(props)) {
        out[k] = mockValueBySchema(k, ps, index, depth + 1);
      }
      return out;
    }
    default:
      return mockStringByField(field, index);
  }
}

/**
 * Generates fake function output: walks outputSchema.properties at the top level; array fields
 * (collection semantics like items) get 3 rows of element data, other fields get a single value
 * by heuristic. Returns undefined when there is no outputSchema (the caller falls back to a real
 * invocation or an empty state).
 */
export function generateMockOutput(
  outputSchema: JSONSchema | JSONValue | undefined,
  options?: { rowCount?: number },
): JSONValue | undefined {
  const s = asSchemaObj(outputSchema);
  const props = asSchemaObj(s?.properties);
  if (!props) return undefined;
  const rowCount = options?.rowCount ?? 3;

  const out: Record<string, JSONValue> = {};
  for (const [field, ps] of Object.entries(props)) {
    const p = asSchemaObj(ps);
    if (p?.type === 'array') {
      const element = asSchemaObj(p.items);
      const elementProps = element ? asSchemaObj(element.properties) : undefined;
      if (elementProps) {
        out[field] = Array.from({ length: rowCount }, (_, i) => {
          const row: Record<string, JSONValue> = {};
          for (const [k, v] of Object.entries(elementProps)) {
            row[k] = mockValueBySchema(k, v, i, 1);
          }
          return row;
        });
      } else {
        out[field] = Array.from({ length: rowCount }, (_, i) =>
          mockValueBySchema(field, p.items, i, 1),
        );
      }
      continue;
    }
    out[field] = mockValueBySchema(field, ps, 0, 1);
  }
  return out;
}

/** Table columns for fallback data (BUG-033: unregistered functions used to get schemaProperties(undefined)=[],
 * a zero-column empty table where fallback rows showed a row count but no cells). Aligned with
 * generateFallbackMockData's row shape; column-set changes need both sides synced. */
export const FALLBACK_ROW_FIELDS = ['id', 'name', 'status', 'createdAt'];

/** Generic fallback fake data: when a function is unregistered (no fnById record), placeholder data is generated
 *  from common patterns to keep the preview usable -- tables at least get an items array, details at least an object field. */
function generateFallbackMockData(functionId: string): JSONValue {
  // collection semantics like *.list / *.query: generate an items array
  if (/(^|\.)list$|(^|\.)query$|(^|\.)search$/.test(functionId)) {
    return {
      items: Array.from({ length: 3 }, (_, i) => ({
        id: `mock-${1001 + i}`,
        name: `${faker.word.noun()}${i + 1}`,
        status: faker.helpers.arrayElement(['active', 'normal', 'enabled']),
        createdAt: faker.date.recent({ days: 7 }).toISOString(),
      })),
      total: 3,
    };
  }
  // other functions: generate a single object
  return {
    id: 'mock-1001',
    name: faker.word.noun(),
    status: 'active',
    message: 'mock data',
  };
}

/** Generates a mock response from the function contract (same shape as invokeFunction's return: { data }). */
export function generateMockResponse(
  fn: FunctionDescriptor | undefined,
  functionId?: string,
): { data: JSONValue } | undefined {
  if (!fn) {
    // function unregistered: generate fallback fake data from the functionId so the preview stays usable
    if (functionId) return { data: generateFallbackMockData(functionId) };
    return undefined;
  }
  const data = generateMockOutput(fn.outputSchema);
  if (data !== undefined) return { data };
  // a function descriptor exists but there is no outputSchema: give fallback data all the same
  if (functionId) return { data: generateFallbackMockData(functionId) };
  return undefined;
}
