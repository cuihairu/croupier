/**
 * metricState unit test (DATA-007).
 *
 * The shared vocabulary every analytics page uses to answer "why is this
 * number missing?". The contract that matters: only `ok` may render a number,
 * so a gap (no_data / unavailable / disabled / unknown / absent) is never
 * allowed to look like a 0.
 */
import {
  freshnessLabel,
  hasAuthoritativeNumber,
  metricStateKind,
  metricStateTone,
} from '../metricState';

describe('metricStateKind', () => {
  it('识别四个契约状态，大小写无关', () => {
    expect(metricStateKind('ok')).toBe('ok');
    expect(metricStateKind('OK')).toBe('ok');
    expect(metricStateKind('no_data')).toBe('no_data');
    expect(metricStateKind('unavailable')).toBe('unavailable');
    expect(metricStateKind('disabled')).toBe('disabled');
    expect(metricStateKind('Unavailable')).toBe('unavailable');
  });

  it('缺省 / 空串 / 未登记状态 → unknown（不猜成 ok）', () => {
    for (const input of [undefined, null, '', 'partial', 'stale']) {
      expect(metricStateKind(input)).toBe('unknown');
    }
  });
});

describe('hasAuthoritativeNumber', () => {
  it('只有 ok 可以渲染数字', () => {
    expect(hasAuthoritativeNumber('ok')).toBe(true);
    for (const state of ['no_data', 'unavailable', 'disabled', 'partial', '', undefined]) {
      expect(hasAuthoritativeNumber(state)).toBe(false);
    }
  });
});

describe('metricStateTone', () => {
  it('状态到情绪色的映射（ok 绿 / no_data 黄 / unavailable 红 / 其余中性）', () => {
    expect(metricStateTone('ok')).toBe('success');
    expect(metricStateTone('no_data')).toBe('warning');
    expect(metricStateTone('unavailable')).toBe('error');
    expect(metricStateTone('disabled')).toBe('default');
    expect(metricStateTone('unknown')).toBe('default');
  });
});

describe('freshnessLabel', () => {
  it('原样返回后端披露的截至时间，缺省为空（不编造）', () => {
    expect(freshnessLabel('2026-09-05T03:00:00Z')).toBe('2026-09-05T03:00:00Z');
    expect(freshnessLabel('  2026-09-05  ')).toBe('2026-09-05');
    expect(freshnessLabel(undefined)).toBe('');
    expect(freshnessLabel(null)).toBe('');
    expect(freshnessLabel('   ')).toBe('');
  });
});
