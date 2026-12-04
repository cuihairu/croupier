/** FormPresentationEditor coverage: the schema empty-fields fallback and
 * notice, the layout dropdown switch, the per-field widget re-selection and
 * visible/disabled switches (non-target fields keep their positions),
 * multilingual label and placeholder edit merging, SortableList reorder
 * propagation, and readonly hiding the drag handle and disabling the layout
 * selector (the Form disabled context). */
import React from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import FormPresentationEditor from '../FormPresentationEditor';
import type { FormFieldSpec, FormPresentationSpec } from '@/types/dashboard';

jest.setTimeout(15000);

jest.mock('@umijs/max', () => ({
  __esModule: true,
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => <>{defaultMessage}</>,
  useIntl: () => ({
    locale: 'zh-CN',
    formatMessage: (
      { defaultMessage }: { defaultMessage?: string },
      values?: Record<string, unknown>,
    ) =>
      Object.entries(values || {}).reduce(
        (msg, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage ?? '',
      ),
  }),
}));

// SortableList stand-in: renders items + a reorder button (clicking calls back reversed),
// covering the editor's onReorder -> onChange propagation branches (the real implementation has its own tests)
jest.mock('@/components/SortableList', () => {
  const R = require('react') as typeof import('react');
  interface StubProps {
    items: unknown[];
    onReorder: (items: unknown[]) => void;
    children: (
      item: unknown,
      index: number,
      dragHandleProps: React.HTMLAttributes<HTMLElement>,
    ) => React.ReactNode;
  }
  return {
    __esModule: true,
    SortableList: (props: StubProps) =>
      R.createElement(
        'div',
        { 'data-testid': 'sortable-stub' },
        R.createElement(
          'button',
          {
            type: 'button',
            'data-testid': 'stub-reorder',
            onClick: () => props.onReorder([...props.items].reverse()),
          },
          '重排',
        ),
        ...props.items.map((item, index) =>
          R.createElement(R.Fragment, { key: index }, props.children(item, index, {})),
        ),
      ),
  };
});

/** Open a Select dropdown and click the option matching the copy (scoped to the currently visible dropdown to avoid stale interference) */
const pickOption = async (combobox: HTMLElement, label: string): Promise<void> => {
  fireEvent.mouseDown(combobox);
  const option = await waitForOption(label);
  fireEvent.click(option);
};

const waitForOption = async (label: string): Promise<HTMLElement> => {
  let found: HTMLElement | undefined;
  for (let i = 0; i < 60 && !found; i += 1) {
    await new Promise((resolve) => setTimeout(resolve, 25));
    const dropdowns = document.querySelectorAll<HTMLElement>(
      '.ant-select-dropdown:not(.ant-select-dropdown-hidden)',
    );
    for (const dropdown of dropdowns) {
      const hit = Array.from(
        dropdown.querySelectorAll<HTMLElement>('.ant-select-item-option'),
      ).find((item) => item.textContent?.includes(label));
      if (hit) {
        found = hit;
        break;
      }
    }
  }
  if (!found) throw new Error(`下拉选项未出现：${label}`);
  return found;
};

const fieldA: FormFieldSpec = {
  key: 'name',
  widget: 'Input',
  label: { 'zh-CN': '角色名', 'en-US': 'Role name' },
  placeholder: { 'zh-CN': '请输入角色名' },
  visible: true,
};
const fieldB: FormFieldSpec = {
  key: 'age',
  widget: undefined,
  visible: false,
  disabled: true,
};

const twoFields = (): FormFieldSpec[] => [fieldA, fieldB];

const cardOf = (key: string): HTMLElement => {
  const el = screen.getByText(key).closest('.ant-card');
  if (!el) throw new Error(`未找到字段卡片：${key}`);
  return el as HTMLElement;
};

describe('FormPresentationEditor：空字段与布局', () => {
  it('fields 缺省：显示兜底 Tag、不渲染字段列表，顶部提示常驻', async () => {
    render(<FormPresentationEditor value={{ jsonSchema: {} }} onChange={jest.fn()} />);
    expect(await screen.findByText('Schema 未生成可配置字段')).toBeInTheDocument();
    expect(screen.queryByTestId('sortable-stub')).not.toBeInTheDocument();
    expect(screen.getByText(/这里只调整展示/)).toBeInTheDocument();
  });

  it('布局下拉：未配置时回退选中纵向，换选横向触发布局变更', async () => {
    const onChange =
      jest.fn<(value: { jsonSchema: Record<string, unknown>; layout?: string }) => void>();
    render(<FormPresentationEditor value={{ jsonSchema: {} }} onChange={onChange} />);
    // layout missing -> value.layout || 'vertical'
    expect(await screen.findByText('纵向')).toBeInTheDocument();
    await pickOption(screen.getByRole('combobox'), '横向');
    expect(onChange).toHaveBeenLastCalledWith({ jsonSchema: {}, layout: 'horizontal' });
  });
});

describe('FormPresentationEditor：字段编辑', () => {
  it('字段卡片：key、组件选择（widget 缺省回退占位）、可见/禁用开关状态与拖拽手柄', async () => {
    const { container } = render(
      <FormPresentationEditor
        value={{ jsonSchema: {}, fields: twoFields() }}
        onChange={jest.fn()}
      />,
    );
    expect(await screen.findByText('name')).toBeInTheDocument();

    const cardA = cardOf('name');
    // the in-title widget select + the language pickers of the label/placeholder LocalizedTextEditors
    expect(within(cardA).getAllByRole('combobox')).toHaveLength(3);
    expect(cardA.querySelector('.anticon-holder')).toBeTruthy();
    const switchesA = within(cardA).getAllByRole('switch');
    expect(switchesA[0]).toBeChecked(); // visible: true
    expect(switchesA[1]).not.toBeChecked(); // disabled missing

    const cardB = cardOf('age');
    // widget missing -> the widget dropdown shows the widget placeholder copy
    expect(within(cardB).getByText('组件')).toBeInTheDocument();
    const switchesB = within(cardB).getAllByRole('switch');
    expect(switchesB[0]).not.toBeChecked(); // visible: false
    expect(switchesB[1]).toBeChecked(); // disabled: true
    expect(container).toBeInTheDocument();
  });

  it('组件换选：onChange 只更新目标字段，其余字段保位', async () => {
    const onChange = jest.fn();
    render(
      <FormPresentationEditor
        value={{ jsonSchema: {}, fields: twoFields() }}
        onChange={onChange}
      />,
    );
    await screen.findByText('name');
    const widgetSelect = within(cardOf('name')).getAllByRole('combobox')[0];
    await pickOption(widgetSelect, '多行文本');
    expect(onChange).toHaveBeenLastCalledWith({
      jsonSchema: {},
      fields: [{ ...fieldA, widget: 'TextArea' }, fieldB],
    });
  });

  it('可见与禁用开关切换：onChange 携带布尔更新', async () => {
    const onChange = jest.fn();
    render(
      <FormPresentationEditor
        value={{ jsonSchema: {}, fields: twoFields() }}
        onChange={onChange}
      />,
    );
    await screen.findByText('name');
    const switches = within(cardOf('name')).getAllByRole('switch');
    fireEvent.click(switches[0]); // visible: true -> false
    expect(onChange).toHaveBeenLastCalledWith({
      jsonSchema: {},
      fields: [{ ...fieldA, visible: false }, fieldB],
    });
    fireEvent.click(switches[1]); // disabled: undefined -> true
    expect(onChange).toHaveBeenLastCalledWith({
      jsonSchema: {},
      fields: [{ ...fieldA, disabled: true }, fieldB],
    });
  });

  it('标签与占位编辑：合并多语言并保留另一语言', async () => {
    const onChange = jest.fn();
    render(
      <FormPresentationEditor
        value={{ jsonSchema: {}, fields: twoFields() }}
        onChange={onChange}
      />,
    );
    await screen.findByText('name');
    fireEvent.change(screen.getByDisplayValue('角色名'), { target: { value: '角色名称' } });
    expect(onChange).toHaveBeenLastCalledWith({
      jsonSchema: {},
      fields: [{ ...fieldA, label: { 'zh-CN': '角色名称', 'en-US': 'Role name' } }, fieldB],
    });
    fireEvent.change(screen.getByDisplayValue('请输入角色名'), { target: { value: '填写角色名' } });
    expect(onChange).toHaveBeenLastCalledWith({
      jsonSchema: {},
      fields: [{ ...fieldA, placeholder: { 'zh-CN': '填写角色名' } }, fieldB],
    });
  });

  it('重排：onReorder 回调倒序数组透传给 onChange', async () => {
    const onChange = jest.fn();
    render(
      <FormPresentationEditor
        value={{ jsonSchema: {}, fields: twoFields() }}
        onChange={onChange}
      />,
    );
    await screen.findByText('name');
    fireEvent.click(screen.getByTestId('stub-reorder'));
    expect(onChange).toHaveBeenLastCalledWith({
      jsonSchema: {},
      fields: [fieldB, fieldA],
    });
  });
});

describe('FormPresentationEditor：表单分组（SUI-029）', () => {
  const withGroups = (): FormPresentationSpec => ({
    jsonSchema: {},
    fields: twoFields(),
    groups: [
      { key: 'basic', title: { 'zh-CN': '基本信息' }, fields: ['name'] },
      { key: 'advanced', fields: ['age'], collapsible: true, collapsed: true },
    ],
  });

  it('分组回读：key/标题/字段归属/折叠行为原样呈现', async () => {
    render(<FormPresentationEditor value={withGroups()} onChange={jest.fn()} />);
    expect(await screen.findByDisplayValue('基本信息')).toBeInTheDocument();
    expect(screen.getByDisplayValue('basic')).toBeInTheDocument();
    expect(screen.getByDisplayValue('advanced')).toBeInTheDocument();
    // each group's field Select reads back that group's fields
    const selects = screen.getAllByTestId(/^group-fields-/);
    expect(selects).toHaveLength(2);
    expect(selects[0].textContent).toContain('name');
    expect(selects[1].textContent).toContain('age');
    // the collapsible switch on and default-collapsed on; the first group has no collapse config
    expect(screen.getByTestId('group-collapsible-0')).not.toBeChecked();
    expect(screen.getByTestId('group-collapsible-1')).toBeChecked();
    expect(screen.getByTestId('group-collapsed-1')).toBeChecked();
  });

  it('新增分组：key 唯一顺延，空分组写入 groups', async () => {
    const onChange = jest.fn();
    render(<FormPresentationEditor value={withGroups()} onChange={onChange} />);
    await screen.findByDisplayValue('基本信息');
    fireEvent.click(screen.getByTestId('group-add'));
    expect(onChange).toHaveBeenLastCalledWith({
      ...withGroups(),
      groups: [...(withGroups().groups || []), { key: 'group-3', fields: [] }],
    });
  });

  it('重命名/折叠行为/删除：只改目标分组，顺序保留', async () => {
    const onChange = jest.fn();
    const value = withGroups();
    render(<FormPresentationEditor value={value} onChange={onChange} />);
    await screen.findByDisplayValue('基本信息');
    fireEvent.change(screen.getByTestId('group-key-input-0'), { target: { value: 'contact' } });
    expect(onChange).toHaveBeenLastCalledWith({
      ...value,
      groups: [{ ...value.groups?.[0], key: 'contact' }, value.groups?.[1]],
    });
    fireEvent.click(screen.getByTestId('group-collapsible-0'));
    expect(onChange).toHaveBeenLastCalledWith({
      ...value,
      groups: [{ ...value.groups?.[0], collapsible: true }, value.groups?.[1]],
    });
    fireEvent.click(screen.getByTestId('group-delete-0'));
    expect(onChange).toHaveBeenLastCalledWith({ ...value, groups: [value.groups?.[1]] });
  });

  it('分组重排：onReorder 透传新的 groups 顺序', async () => {
    const onChange = jest.fn();
    render(<FormPresentationEditor value={withGroups()} onChange={onChange} />);
    await screen.findByDisplayValue('基本信息');
    // two SortableLists inside the editor (fields, groups); the second is the group list
    const reorderButtons = screen.getAllByTestId('stub-reorder');
    expect(reorderButtons).toHaveLength(2);
    fireEvent.click(reorderButtons[1]);
    expect(onChange).toHaveBeenLastCalledWith({
      ...withGroups(),
      groups: [withGroups().groups?.[1], withGroups().groups?.[0]],
    });
  });

  it('readonly：分组新增/删除手柄隐藏、分组字段选择器禁用', async () => {
    const { container } = render(
      <FormPresentationEditor value={withGroups()} onChange={jest.fn()} readonly />,
    );
    await screen.findByDisplayValue('基本信息');
    expect(screen.queryByTestId('group-add')).not.toBeInTheDocument();
    expect(screen.queryByTestId('group-delete-0')).not.toBeInTheDocument();
    expect(container.querySelector('.anticon-holder')).toBeNull();
  });
});

describe('FormPresentationEditor：readonly', () => {
  it('readonly：隐藏拖拽手柄，布局选择器走 Form disabled 上下文禁用', async () => {
    const { container } = render(
      <FormPresentationEditor
        value={{ jsonSchema: {}, fields: twoFields() }}
        onChange={jest.fn()}
        readonly
      />,
    );
    await screen.findByText('name');
    expect(container.querySelector('.anticon-holder')).toBeNull();
    // the layout dropdown sits inside the outermost <Form disabled>; the in-title widget select sits outside the Form
    const layoutSelect = screen.getAllByRole('combobox')[0].closest('.ant-select');
    expect(layoutSelect).toHaveClass('ant-select-disabled');
  });
});
