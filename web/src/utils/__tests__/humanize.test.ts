/**
 * utils/humanize: the humanizeFieldKey tokenization
 * matrix.
 *
 * The form-label fallback when the schema title is
 * missing (todo.md F5): separator normalization,
 * camelCase splitting, consecutive-separator collapsing,
 * CJK kept as-is, and an empty string falling back to
 * the original key.
 */
import { humanizeFieldKey } from '../humanize';

describe('humanizeFieldKey', () => {
  it('snake_case / kebab-case / 点路径 → 空格分词 + 首字母大写', () => {
    expect(humanizeFieldKey('player_name')).toBe('Player Name');
    expect(humanizeFieldKey('player-level')).toBe('Player Level');
    expect(humanizeFieldKey('user.profile.email')).toBe('User Profile Email');
  });

  it('camelCase 驼峰切分（小写数字→大写边界）', () => {
    expect(humanizeFieldKey('createdAt')).toBe('Created At');
    expect(humanizeFieldKey('httpStatus')).toBe('Http Status');
    expect(humanizeFieldKey('itemID2Value')).toBe('Item ID2 Value');
  });

  it('混合分隔符与连续分隔符折叠', () => {
    expect(humanizeFieldKey('a__b--c..d')).toBe('A B C D');
    expect(humanizeFieldKey('  player_name  ')).toBe('Player Name');
  });

  it('无词可分（空串/纯分隔符）回退原 key', () => {
    expect(humanizeFieldKey('')).toBe('');
    expect(humanizeFieldKey('___')).toBe('___');
  });

  it('中文与全大写单词原样保留分词', () => {
    expect(humanizeFieldKey('玩家名称')).toBe('玩家名称');
    expect(humanizeFieldKey('ABC')).toBe('ABC');
  });
});
