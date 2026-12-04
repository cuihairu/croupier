/** The varname boundary-branch additions: camelize with a
 * digit-leading tail segment, consecutive-occupation
 * skip-ahead (base3), the no-op side for a function id
 * with no operations, the three no-title fallbacks of the
 * base components, the unknown type's default,
 * renameVariable's leaf node and non-matching sibling
 * node, and assignVarNames using content as the title
 * source plus the unchanged-children path. */
import {
  assignVarNames,
  baseVarName,
  camelize,
  generateVarName,
  renameVariable,
  type VarNameSource,
} from '../varname';
import type { PageNode } from '../model';

const node = (over: Partial<PageNode>): PageNode => ({
  id: 'x',
  type: 'text',
  props: {},
  ...over,
});

describe('varname 边界分支补齐', () => {
  it('camelize：数字开头的后续段保持原样拼接（不大写化）', () => {
    expect(camelize('a 1abc')).toBe('a1abc');
  });

  it('generateVarName：base 与 base2 均被占用时跳到 base3（最小可用后缀）', () => {
    expect(
      generateVarName(
        { type: 'fnTable', functionId: 'player' },
        new Set(['playerTable', 'playerTable2']),
      ),
    ).toBe('playerTable3');
  });

  it('函数组件 functionId 无操作段：op 为空仍产出合法基名', () => {
    expect(baseVarName({ type: 'fnTable', functionId: 'player' })).toBe('playerTable');
  });

  it('基础组件无标题/不可命名标题：三种类型各自回退默认名', () => {
    expect(baseVarName({ type: 'staticForm', title: '筛选' })).toBe('filterForm');
    expect(baseVarName({ type: 'modal', title: '' })).toBe('modal');
    expect(baseVarName({ type: 'button', title: undefined })).toBe('button');
  });

  it('未知组件类型：default 分支回退 node', () => {
    expect(baseVarName({ type: 'tabs' as VarNameSource['type'] })).toBe('node');
  });

  it('renameVariable：叶子节点（无 children）同样完成改名', () => {
    const tree = [node({ props: { sectionKey: 'playerList', title: '{{playerList}}' } })];
    const out = renameVariable(tree, 'playerList', 'newList');
    expect(out[0]?.props.sectionKey).toBe('newList');
    expect(out[0]?.props.title).toBe('{{newList}}');
  });

  it('renameVariable：sectionKey 不匹配的兄弟节点保持原值', () => {
    const tree = [
      node({ id: 'a', props: { sectionKey: 'playerList' } }),
      node({ id: 'b', props: { sectionKey: 'otherVar', title: '{{otherVar.name}}' } }),
    ];
    const out = renameVariable(tree, 'playerList', 'newList');
    expect(out[0]?.props.sectionKey).toBe('newList');
    expect(out[1]?.props.sectionKey).toBe('otherVar');
    expect(out[1]?.props.title).toBe('{{otherVar.name}}');
  });

  it('assignVarNames：text 节点以 content 作命名来源；已声明无冲突子树原样保留', () => {
    // existing holds only the occupied names: kept is unoccupied -> keep the declared key (under occupation it would be judged a conflict and renamed)
    const existing = new Set(['unrelated']);
    const out = assignVarNames(
      [
        node({ props: { content: '说明文案' } }),
        node({ props: { sectionKey: 'kept' }, children: [node({ props: {} })] }),
      ],
      existing,
    );
    // content-source naming (text has no suffix path -> the camelize result of the content copy is empty -> 'text')
    expect(out[0]?.props.sectionKey).toBe('text');
    // declared and non-conflicting: keep the original key; recursion keeps assigning for unnamed children (text2)
    expect(out[1]?.props.sectionKey).toBe('kept');
    expect(out[1]?.children?.[0]?.props.sectionKey).toBe('text2');
  });
});
