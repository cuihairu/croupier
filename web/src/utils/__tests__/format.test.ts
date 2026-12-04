/** Full direct tests of utils/format: previously covered only indirectly via LoginLogs/OperationLogs. */
import {
  formatBytes,
  formatDateTime,
  formatDuration,
  formatNumber,
  formatPercent,
} from '../format.ts';

describe('formatBytes', () => {
  it('按数量级选择单位与小数位', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(-5)).toBe('-');
    expect(formatBytes(5)).toBe('5.00 B'); // value < 10 -> two decimals
    expect(formatBytes(99)).toBe('99.0 B'); // 10 <= value < 100 -> one decimal
    expect(formatBytes(512)).toBe('512 B'); // value >= 100 -> rounded
    expect(formatBytes(4096)).toBe('4.00 KB');
    expect(formatBytes(153600)).toBe('150 KB');
    expect(formatBytes(1048576)).toBe('1.00 MB');
    expect(formatBytes(1073741824)).toBe('1.00 GB');
  });
});

describe('formatPercent', () => {
  it('上下界封顶；区间值保留一位小数', () => {
    expect(formatPercent(120)).toBe('100%');
    expect(formatPercent(-3)).toBe('0%');
    expect(formatPercent(75.5)).toBe('75.5%');
  });
});

describe('formatDuration', () => {
  it('秒/分/时/天分级取整', () => {
    expect(formatDuration(30)).toBe('30秒');
    expect(formatDuration(90)).toBe('1分钟');
    expect(formatDuration(7200)).toBe('2小时');
    expect(formatDuration(90000)).toBe('1天');
  });
});

describe('formatNumber / formatDateTime', () => {
  it('千分位分隔', () => {
    expect(formatNumber(1234567)).toBe('1,234,567');
    expect(formatNumber(999)).toBe('999');
  });

  it('日期时间本地化；空串回退 -', () => {
    expect(formatDateTime('')).toBe('-');
    const formatted = formatDateTime('2024-01-01T12:00:00Z');
    expect(formatted).toMatch(/2024/);
    expect(formatted).not.toBe('2024-01-01T12:00:00Z'); // already localized and re-ordered
  });

  it('withTz（D5）：追加显式浏览器时区标签 UTC±HH:MM，默认不带', () => {
    const plain = formatDateTime('2024-01-01T12:00:00Z');
    const withTz = formatDateTime('2024-01-01T12:00:00Z', true);
    expect(plain).not.toMatch(/\(UTC/);
    expect(withTz).toMatch(/\(UTC[+-]\d{2}:\d{2}\)$/);
    // the same input's local-time parts agree; only the label is appended
    expect(withTz.startsWith(plain)).toBe(true);
  });

  it('非法日期字符串 → 原值透传（catch 分支）', () => {
    // under Node/certain environments toLocaleString does not throw but returns "Invalid Date"
    // here only that it does not throw and returns a string is verified
    expect(typeof formatDateTime('not-a-date')).toBe('string');
    expect(typeof formatDateTime('invalid')).toBe('string');
  });

  it('toLocaleString 抛异常 → catch 回退原串', () => {
    // force the catch: simulate toLocaleString throwing on an invalid Date
    const origLocaleString = Date.prototype.toLocaleString;
    Date.prototype.toLocaleString = function () {
      throw new RangeError('Invalid time value');
    };
    try {
      expect(formatDateTime('not-a-date')).toBe('not-a-date');
    } finally {
      Date.prototype.toLocaleString = origLocaleString;
    }
  });
});
