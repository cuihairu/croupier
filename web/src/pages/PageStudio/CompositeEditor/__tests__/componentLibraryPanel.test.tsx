/** The component library panel UI (the V1 discoverability):
 * 1. the header keeps a permanent create-from-canvas-selection
 *    entry -- with a callback passed it renders and fires;
 *    without a callback it does not render (zero change for
 *    old callers);
 * 2. template cards render the structure thumbnail (the
 *    TemplateThumb wireframe, the tpl-thumb class name).
 * request uses setupTests' global virtual mock (jest.fn);
 * individual cases override it to return template lists. */
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { request } from '@umijs/max';
import ComponentLibrary, { type ComponentTemplateDTO } from '../ComponentLibrary';
import type { PageNode } from '../model';

const mockedRequest = request as unknown as jest.Mock;

// the template fetch and render chain runs slow under jsdom + antd; relax the per-case budget (same as previewAlignment)
jest.setTimeout(20000);

const tplWithThumb: ComponentTemplateDTO = {
  key: 'crud--player',
  name: { 'zh-CN': '玩家 CRUD', 'en-US': 'Player CRUD' },
  requiredFunctions: ['player.list'],
  tree: [
    { id: 't1', type: 'fnTable', props: { functionId: 'player.list', title: '列表' } },
    { id: 'b1', type: 'button', props: { title: '发邮件' } },
  ] as PageNode[],
  builtin: false,
};

function renderLibrary(onCreateFromCanvas?: () => void) {
  return render(
    <App>
      <ComponentLibrary
        availableFnIds={new Set(['player.list'])}
        onInsert={() => undefined}
        onCreateFromCanvas={onCreateFromCanvas}
      />
    </App>,
  );
}

beforeEach(() => {
  mockedRequest.mockImplementation(async (url: string) => {
    if (typeof url === 'string' && url.includes('/api/v1/component-templates')) {
      return { items: [tplWithThumb] };
    }
    return {};
  });
});

describe('ComponentLibrary「从画布选中创建」入口（V1）', () => {
  it('传 onCreateFromCanvas 时渲染入口，点击回调一次', async () => {
    const onCreate = jest.fn();
    renderLibrary(onCreate);
    // the template fetch chain runs slow under jsdom + antd; findBy* relaxed to 5s (the fast-test default of 1s is not enough);
    // name uses a regex: antd's icon aria-label (plus) gets concatenated into the accessible name
    const btn = await screen.findByRole('button', { name: /从画布选中创建/ }, { timeout: 5000 });
    expect(btn).toBeInTheDocument();
    fireEvent.click(btn);
    expect(onCreate).toHaveBeenCalledTimes(1);
  });

  it('未传 onCreateFromCanvas 时不渲染入口（模板列表不受影响）', async () => {
    renderLibrary();
    await screen.findByText('玩家 CRUD', undefined, { timeout: 5000 });
    expect(screen.queryByRole('button', { name: /从画布选中创建/ })).not.toBeInTheDocument();
  });
});

describe('ComponentLibrary 模板卡片缩略图（V1）', () => {
  it('卡片渲染 TemplateThumb 线框（表格 + 按钮形态）', async () => {
    const { container } = renderLibrary();
    await screen.findByText('玩家 CRUD', undefined, { timeout: 5000 });
    await waitFor(() => {
      expect(container.querySelector('.tpl-thumb')).toBeInTheDocument();
    });
    expect(container.querySelector('.tpl-thumb__table')).toBeInTheDocument();
    expect(container.querySelector('.tpl-thumb__btn')).toBeInTheDocument();
  });
});
