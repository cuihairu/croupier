/** The P0 regression lock: an edit in the config form
 * (the SchemaFormRenderer) must actually propagate to
 * onPatch -- SchemaFormRenderer's onValuesChange contract
 * has {} as its first arg forever, and consumers take
 * the second. Taking the wrong arg makes the edit look
 * live but never land in the tree (the whole save is
 * lost). */
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import PropsPanel from '../PropsPanel';
import { registerBuiltinComponents } from '../components/builtin';
import type { PageNode } from '../model';

beforeAll(() => registerBuiltinComponents());

const textNode: PageNode = {
  id: 'text-1',
  type: 'text',
  props: { content: '说明文本', level: 'p', span: 24 },
};

function renderPanel(node: PageNode, onPatch: jest.Mock) {
  return render(
    <App>
      <PropsPanel
        node={node}
        nodes={[node]}
        allFns={[]}
        fnById={new Map()}
        onPatch={onPatch}
        onDelete={() => undefined}
      />
    </App>,
  );
}

describe('PropsPanel 配置表单编辑传播（P0 回归）', () => {
  it('修改「内容」后 onPatch 收到真实变更（非空对象、含新值）', async () => {
    const onPatch = jest.fn();
    renderPanel(textNode, onPatch);

    const input = await screen.findByLabelText(/内容/);
    expect(input).toBeTruthy();

    fireEvent.change(input, { target: { value: '新文案' } });

    await waitFor(() => expect(onPatch).toHaveBeenCalled());
    const last = onPatch.mock.calls[onPatch.mock.calls.length - 1][0] as Record<string, unknown>;
    // the key assertion: not an empty object, and it contains the modified value
    expect(Object.keys(last).length).toBeGreaterThan(0);
    expect(last.content).toBe('新文案');
  });

  it('onPatch 只发发生变化的键（未编辑的 span/level 不在 patch 中）', async () => {
    const onPatch = jest.fn();
    renderPanel(textNode, onPatch);

    const input = await screen.findByLabelText(/内容/);
    fireEvent.change(input, { target: { value: 'x' } });

    await waitFor(() => expect(onPatch).toHaveBeenCalled());
    const last = onPatch.mock.calls[onPatch.mock.calls.length - 1][0] as Record<string, unknown>;
    expect(last.span).toBeUndefined();
    expect(last.level).toBeUndefined();
  });
});
