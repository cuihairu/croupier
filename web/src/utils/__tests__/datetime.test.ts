/**
 * The SUI-022 pure-function acceptance: the date/time
 * serialization contract and timezone-seed normalization.
 *
 * The tests assert self-consistently in the process
 * timezone (a jest process-level TZ pin: TZ=UTC and
 * TZ=America/New_York each run a round, see the delivery
 * notes); serializeDateValue uses the local calendar day,
 * serializeDateTimeValue uses dayjs's explicit `Z` token
 * offset, and serializeTimeValue keeps the real
 * minute/second. Only dayjs core APIs are used (the utc
 * plugin is not loaded).
 */
import dayjs from 'dayjs';
import {
  hasTimezoneDesignator,
  normalizeDateTimeSeed,
  parseDateTimeSeed,
  parseTimeSeed,
  serializeDateValue,
  serializeDateTimeValue,
  serializeTimeValue,
} from '../datetime';

const LOCAL_TZ_OFFSET = dayjs('2026-01-31T08:00:00').format('Z');

describe('SUI-022: 日期/时间值序列化', () => {
  it('serializeDateValue：本地日历日期 YYYY-MM-DD（无时间、无偏移）', () => {
    expect(serializeDateValue(dayjs('2026-01-31T08:00:00'))).toBe('2026-01-31');
    expect(serializeDateValue(dayjs('2026-01-01T00:30:00'))).toBe('2026-01-01');
  });

  it('serializeDateTimeValue：带显式偏移的 RFC3339 YYYY-MM-DDTHH:mm:ssZ', () => {
    const value = dayjs('2026-01-31T08:00:00');
    expect(serializeDateTimeValue(value)).toBe(`2026-01-31T08:00:00${LOCAL_TZ_OFFSET}`);
    // the difference from the built-in toISOString: the local wall clock is kept, no longer shifted into a UTC Z
    if (LOCAL_TZ_OFFSET !== '+00:00') {
      expect(serializeDateTimeValue(value)).not.toBe(value.toISOString());
    }
  });

  it('serializeTimeValue：HH:mm:ss（分秒真实，不拼 :00 覆盖分钟）', () => {
    expect(serializeTimeValue(dayjs('2026-01-31T08:37:19'))).toBe('08:37:19');
    expect(serializeTimeValue(dayjs('2026-01-31T00:00:00'))).toBe('00:00:00');
  });

  it('清空/非法值 → undefined（键移除语义，不产生 null）', () => {
    expect(serializeDateValue(null)).toBeUndefined();
    expect(serializeDateValue(undefined)).toBeUndefined();
    expect(serializeDateValue(dayjs('invalid'))).toBeUndefined();
    expect(serializeDateTimeValue(null)).toBeUndefined();
    expect(serializeDateTimeValue(undefined)).toBeUndefined();
    expect(serializeDateTimeValue(dayjs('invalid'))).toBeUndefined();
    expect(serializeTimeValue(null)).toBeUndefined();
    expect(serializeTimeValue(undefined)).toBeUndefined();
    expect(serializeTimeValue(dayjs('invalid'))).toBeUndefined();
  });
});

describe('SUI-022: 显示种子归一', () => {
  it('hasTimezoneDesignator：Z / ±HH:MM / ±HHMM 识别，naive 串不识别', () => {
    expect(hasTimezoneDesignator('2026-01-01T00:00:00Z')).toBe(true);
    expect(hasTimezoneDesignator('2026-01-01T00:00:00z')).toBe(true);
    expect(hasTimezoneDesignator('2026-01-01T00:00:00+08:00')).toBe(true);
    expect(hasTimezoneDesignator('2026-01-01T00:00:00-0500')).toBe(true);
    expect(hasTimezoneDesignator('2026-01-01T00:00:00')).toBe(false);
    expect(hasTimezoneDesignator('2026-01-01')).toBe(false);
  });

  it('normalizeDateTimeSeed：naive 串保持本地墙钟原样；带偏移串保持瞬时原样', () => {
    expect(normalizeDateTimeSeed('2026-01-01T08:00:00')).toBe('2026-01-01T08:00:00');
    expect(normalizeDateTimeSeed('2026-01-01T08:00:00+08:00')).toBe('2026-01-01T08:00:00+08:00');
    expect(normalizeDateTimeSeed('2026-01-01T00:00:00Z')).toBe('2026-01-01T00:00:00Z');
    expect(normalizeDateTimeSeed('')).toBe('');
  });

  it('parseDateTimeSeed：naive 按本地墙钟解析，带偏移按瞬时解析；非法得 undefined', () => {
    const naive = parseDateTimeSeed('2026-01-31T08:00:00');
    expect(naive?.format('YYYY-MM-DDTHH:mm:ss')).toBe('2026-01-31T08:00:00');
    expect(naive?.format('Z')).toBe(LOCAL_TZ_OFFSET);

    const offset = parseDateTimeSeed('2026-01-31T08:00:00+08:00');
    // instant equivalence: 08:00 at +08:00 is 00:00 in UTC (the same valueOf; the utc plugin not needed)
    expect(offset?.valueOf()).toBe(dayjs('2026-01-31T00:00:00Z').valueOf());
    // the "preserve the instant" semantics: the display converts to the local timezone (the naive string is the raw wall clock)
    expect(offset?.format('YYYY-MM-DDTHH:mm:ssZ')).toBe(
      dayjs('2026-01-31T00:00:00Z').format('YYYY-MM-DDTHH:mm:ssZ'),
    );

    expect(parseDateTimeSeed(undefined)).toBeUndefined();
    expect(parseDateTimeSeed('')).toBeUndefined();
    expect(parseDateTimeSeed('not-a-date')).toBeUndefined();
  });

  it('parseTimeSeed：HH:mm / HH:mm:ss → 当日同刻；越界/非法 → undefined', () => {
    const parsed = parseTimeSeed('08:37');
    expect(parsed?.format('HH:mm:ss')).toBe('08:37:00');
    expect(parseTimeSeed('08:37:19')?.format('HH:mm:ss')).toBe('08:37:19');
    expect(parseTimeSeed('25:00')).toBeUndefined();
    expect(parseTimeSeed('08:60')).toBeUndefined();
    expect(parseTimeSeed('08:00:99')).toBeUndefined();
    expect(parseTimeSeed('nope')).toBeUndefined();
    expect(parseTimeSeed(undefined)).toBeUndefined();
  });
});
