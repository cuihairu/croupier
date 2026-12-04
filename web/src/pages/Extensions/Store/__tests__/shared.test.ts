/**
 * The Store shared pure-logic unit test (the coverage
 * patrol: the buildSchemaDefaults /
 * normalizeConfigBySchema matrix closure, the Extensions
 * cluster's closing piece).
 *
 * buildSchemaDefaults: schema missing/non-object,
 * properties missing/non-object -> {}; only properties
 * explicitly carrying a default key are picked up (the
 * hasOwnProperty criterion, not truthiness -- default:
 * false/0 must be picked up too); null property entries
 * are safely skipped.
 * normalizeConfigBySchema: with no schema/no properties
 * the rawConfig passes through as-is (a missing rawConfig
 * -> {}); number/integer numeric-string conversion (a NaN
 * string keeps the original text, integer truncates);
 * boolean 'true'/'1'/'false'/'0' (case and whitespace
 * included), other strings untouched; array/object
 * JSON-string parsing (bad JSON keeps the original text
 * for the backend to validate); null values skipped;
 * unknown types untouched.
 */
import { buildSchemaDefaults, normalizeConfigBySchema } from '../shared';

describe('buildSchemaDefaults', () => {
  it('schema 缺省/非对象 → {}', () => {
    expect(buildSchemaDefaults(undefined)).toEqual({});
    expect(buildSchemaDefaults(null as never)).toEqual({});
  });

  it('properties 缺省/非对象 → {}', () => {
    expect(buildSchemaDefaults({})).toEqual({});
    expect(buildSchemaDefaults({ properties: 'x' as never })).toEqual({});
  });

  it('仅拾取显式 default 键（falsy default 也拾取），null 条目跳过', () => {
    expect(
      buildSchemaDefaults({
        properties: {
          withDefault: { type: 'string', default: 'a' },
          falseDefault: { type: 'boolean', default: false },
          zeroDefault: { type: 'number', default: 0 },
          noDefault: { type: 'string' },
          nullEntry: null as never,
        },
      }),
    ).toEqual({ withDefault: 'a', falseDefault: false, zeroDefault: 0 });
  });
});

describe('normalizeConfigBySchema', () => {
  const schema = {
    properties: {
      port: { type: 'number' },
      count: { type: 'integer' },
      enabled: { type: 'boolean' },
      tags: { type: 'array' },
      extra: { type: 'object' },
      plain: { type: 'string' },
    },
  };

  it('无 schema / 无 properties：rawConfig 原样透传，rawConfig 缺省 → {}', () => {
    const raw = { a: 1 };
    expect(normalizeConfigBySchema(raw, undefined)).toBe(raw);
    expect(normalizeConfigBySchema(raw, {})).toBe(raw);
    expect(normalizeConfigBySchema(undefined as never, undefined)).toEqual({});
    // schema/properties non-object (truthy but wrongly shaped) -> passed through as-is the same
    expect(normalizeConfigBySchema(raw, 'x' as never)).toBe(raw);
    expect(normalizeConfigBySchema(raw, { properties: 'x' as never })).toBe(raw);
  });

  it('键缺省（value undefined）→ 跳过归一，配置原样', () => {
    expect(normalizeConfigBySchema({}, schema)).toEqual({});
  });

  it('rawConfig 缺省但 schema 有效 → {} 起点（防御翼）', () => {
    expect(normalizeConfigBySchema(undefined as never, schema)).toEqual({});
    // the rawConfig||{} fallback of the two lines 31/33: a missing rawConfig paired with a bad-shaped schema
    expect(normalizeConfigBySchema(undefined as never, { properties: 'x' as never })).toEqual({});
  });

  it('属性条目 null / 缺 type → 不归一，值原样保留', () => {
    const oddSchema = { properties: { a: null as never, b: {} } };
    expect(normalizeConfigBySchema({ a: '1', b: 'x' }, oddSchema)).toEqual({
      a: '1',
      b: 'x',
    });
  });

  it('number/integer：数字串转换、integer 截断、NaN 串保留原文', () => {
    expect(normalizeConfigBySchema({ port: '8080', count: '3.7' }, schema)).toEqual({
      port: 8080,
      count: 3,
    });
    expect(normalizeConfigBySchema({ port: 'not-a-num' }, schema)).toEqual({
      port: 'not-a-num',
    });
  });

  it('boolean：true/1/false/0（含大小写空白）识别，其他串不动', () => {
    expect(normalizeConfigBySchema({ enabled: ' True ', port: '1', count: '0' }, schema)).toEqual({
      enabled: true,
      port: 1,
      count: 0,
    });
    expect(normalizeConfigBySchema({ enabled: 'yes' }, schema)).toEqual({
      enabled: 'yes',
    });
    // the false/0 two arms (whitespace included)
    expect(normalizeConfigBySchema({ enabled: 'false' }, schema)).toEqual({
      enabled: false,
    });
    expect(normalizeConfigBySchema({ enabled: ' 0 ' }, schema)).toEqual({
      enabled: false,
    });
  });

  it('array/object：JSON 串解析，坏 JSON 保留原文（后端校验兜底）', () => {
    expect(normalizeConfigBySchema({ tags: '[1,2]', extra: '{"k":"v"}' }, schema)).toEqual({
      tags: [1, 2],
      extra: { k: 'v' },
    });
    expect(normalizeConfigBySchema({ tags: '[broken' }, schema)).toEqual({
      tags: '[broken',
    });
  });

  it('null 值跳过、未知类型/非串值不动', () => {
    expect(normalizeConfigBySchema({ enabled: null, plain: 42, tags: [3] }, schema)).toEqual({
      enabled: null,
      plain: 42,
      tags: [3],
    });
  });
});
