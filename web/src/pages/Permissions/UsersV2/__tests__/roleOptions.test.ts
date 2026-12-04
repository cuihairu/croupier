/**
 * The OPEN-ISSUES #19 regression: the create-user role dropdown
 * carries short Chinese descriptions.
 *
 * The dropdown options are built by buildRoleOptions (label = the
 * role name for the selected tag, description going to the
 * optionRender's sub-row); the search hits both the name and the
 * description via roleOptionFilter.
 */
import { buildRoleOptions, roleOptionFilter } from '../roleOptions';

describe('buildRoleOptions', () => {
  it('选项 value/label 为角色名，description 原样透传', () => {
    const options = buildRoleOptions([
      { id: 1, name: 'super_admin', description: '拥有全部权限（超管）' },
      { id: 2, name: 'producer', description: '整体项目负责人，产品方向/上线决策' },
    ]);
    expect(options).toEqual([
      { value: 'super_admin', label: 'super_admin', description: '拥有全部权限（超管）' },
      {
        value: 'producer',
        label: 'producer',
        description: '整体项目负责人，产品方向/上线决策',
      },
    ]);
  });

  it('缺省/空白描述归一为空串（副行不渲染由组件判断）', () => {
    const options = buildRoleOptions([
      { id: 1, name: 'ops' },
      { id: 2, name: 'viewer', description: '   ' },
    ]);
    expect(options.map((o) => o.description)).toEqual(['', '']);
  });
});

describe('roleOptionFilter', () => {
  const option = { value: 'super_admin', description: '拥有全部权限（超管）' };

  it('按角色名命中（不区分大小写）', () => {
    expect(roleOptionFilter('SUPER', option)).toBe(true);
    expect(roleOptionFilter('admin', option)).toBe(true);
  });

  it('按中文描述命中', () => {
    expect(roleOptionFilter('超管', option)).toBe(true);
    expect(roleOptionFilter('权限', option)).toBe(true);
  });

  it('名称与描述都未命中时过滤掉', () => {
    expect(roleOptionFilter('财务', option)).toBe(false);
  });

  it('空输入不过滤（展示全部选项）', () => {
    expect(roleOptionFilter('  ', option)).toBe(true);
  });

  it('option 缺失或键缺失：安全兜底为空串，不命中即过滤（antd 索引签名形状容错）', () => {
    expect(roleOptionFilter('admin')).toBe(false); // the option not passed
    expect(roleOptionFilter('admin', null)).toBe(false); // the option is null
    expect(roleOptionFilter('admin', {})).toBe(false); // both value and description missing
    expect(roleOptionFilter('admin', { value: 'ops' })).toBe(false); // only the description missing
    expect(roleOptionFilter('admin', { description: '运营' })).toBe(false); // only the value missing
    expect(roleOptionFilter('运营', { description: '运营' })).toBe(true); // the description alone can match
    expect(roleOptionFilter('ops', { value: 'ops' })).toBe(true); // the name alone can match
  });
});
