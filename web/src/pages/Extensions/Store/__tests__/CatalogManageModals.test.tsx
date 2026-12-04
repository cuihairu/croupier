/**
 * The catalog management dialogs unit test (coverage inspection:
 * CatalogManageModals.tsx 291 lines 0% -> closed, fourth in the
 * Extensions cluster's remaining order; the Store page suite previously
 * never touched the management actions).
 *
 * Locked contracts -- CatalogRegisterModal: opening resets fields +
 * prefill kind=community/status=active, the extensionId required
 * interception, the pattern rule (transform trims first then validates;
 * the submit payload keeps the raw value, trimming is the parent's job
 * -- the comment framing agrees on both sides), the default-value
 * payload and the all-fields payload (kind/status switching),
 * confirmLoading pass-through.
 * ReleasePublishModal: the title's displayName-falls-back-to-name and
 * the item-undefined empty setTitle arm, releaseChannel prefilled
 * stable, version required + the semver pattern (pre-release suffixes
 * pass), the manifest custom validator's four arms (empty/
 * whitespace-only -> required, non-JSON -> format error, an array ->
 * must be an object, a valid object passes), the all-fields payload
 * submit.
 *
 * Mock scope: a local @umijs/max mock; the components have zero service
 * dependencies (type imports only). Select interactions anchor inside
 * .ant-modal by DOM order (in the register dialog kind precedes
 * status).
 *
 * Boundary (honest): validation failures are swallowed by onOk's
 * validateFields().catch -- inline errors are normal UX and produce no
 * unhandled rejection (stated in the component's comments; swallowing
 * is by design).
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { CatalogRegisterModal, ReleasePublishModal } from '../CatalogManageModals';
import type { ExtensionCatalogItem } from '@/services/api/extensions';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
  }),
}));

const item: ExtensionCatalogItem = {
  extensionId: 'chatops',
  name: 'chatops',
  displayName: 'ChatOps',
  vendor: 'example',
  kind: 'integration',
  summary: '',
  latestVersion: '1.4.0',
  status: 'active',
  tags: [],
  installed: false,
};

/** Pick an option in the dialog's idx-th Select (antd6: mouseDown lands
 * on the .ant-select root, clicking the visible option content bubbles;
 * after several open/close cycles hidden old dropdowns remain in the
 * DOM -- take the one currently not hidden) */
async function pickOption(modal: HTMLElement, selectIdx: number, label: string) {
  const select = modal.querySelectorAll('.ant-select')[selectIdx] as HTMLElement;
  fireEvent.mouseDown(select);
  const dropdown = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
    (d) => !d.className.includes('ant-select-dropdown-hidden'),
  ) as HTMLElement;
  expect(dropdown).not.toBeUndefined();
  fireEvent.click(
    within(dropdown).getByText(label, { selector: '.ant-select-item-option-content' }),
  );
}

/** Click the dialog footer's primary button (the OK label gets antd's two-character spacing, so click by selector) */
function clickOk() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLButtonElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

/** Wait for the validation error copy to appear (inline errors) */
async function expectError(text: string) {
  expect(
    await screen.findByText(text, { selector: '.ant-form-item-explain-error' }),
  ).toBeInTheDocument();
}

describe('CatalogRegisterModal 登记扩展', () => {
  it('打开预填 kind=community/status=active，其余空', async () => {
    render(
      <CatalogRegisterModal open confirmLoading={false} onClose={jest.fn()} onSubmit={jest.fn()} />,
    );
    const modal = (await screen.findByText('登记扩展到目录')).closest('.ant-modal') as HTMLElement;
    expect(modal).not.toBeNull();
    // the prefill display assertion anchors the .ant-select root's textContent (antd6's selected item has no stable class name;
    // the prefill semantics are separately locked by the payload cases' kind/status default values as a double guarantee)
    const selects = modal.querySelectorAll('.ant-select');
    await waitFor(() => expect(selects[0]?.textContent).toContain('community'));
    await waitFor(() => expect(selects[1]?.textContent).toContain('active'));
    expect((screen.getByLabelText('Extension ID') as HTMLInputElement).value).toBe('');
  });

  it('extensionId required 拦截：onSubmit 不触达', async () => {
    const onSubmit = jest.fn();
    render(
      <CatalogRegisterModal open confirmLoading={false} onClose={jest.fn()} onSubmit={onSubmit} />,
    );
    await screen.findByText('登记扩展到目录');
    clickOk();
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it('pattern 拦截（大写非法）→ trim 变换后合法提交：载荷为原始值（父层 trim）+ 默认 kind/status', async () => {
    const onSubmit = jest.fn();
    render(
      <CatalogRegisterModal open confirmLoading={false} onClose={jest.fn()} onSubmit={onSubmit} />,
    );
    await screen.findByText('登记扩展到目录');

    fireEvent.change(screen.getByLabelText('Extension ID'), { target: { value: 'X-Bad' } });
    clickOk();
    await expectError('小写字母或数字开头，仅含小写字母、数字、点、下划线、连字符');
    expect(onSubmit).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('Extension ID'), {
      target: { value: '  com.example.x  ' },
    });
    clickOk();
    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    // untouched fields are undefined at runtime (the antd store's empty value); the type-level string is
    // backstopped by the parent; here the semantic key fields are anchored
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({
        extensionId: '  com.example.x  ', // transform only applies to validation; the payload keeps the raw value
        kind: 'community',
        status: 'active',
      }),
    );
  });

  it('全字段载荷：kind 切 ui、status 切 delisted、文本字段全填', async () => {
    const onSubmit = jest.fn();
    render(
      <CatalogRegisterModal open confirmLoading={false} onClose={jest.fn()} onSubmit={onSubmit} />,
    );
    await screen.findByText('登记扩展到目录');
    const modal = document.querySelector('.ant-modal') as HTMLElement;

    fireEvent.change(screen.getByLabelText('Extension ID'), {
      target: { value: 'com.example.demo' },
    });
    fireEvent.change(screen.getByLabelText('显示名'), { target: { value: 'Demo Ext' } });
    fireEvent.change(screen.getByLabelText('Vendor'), { target: { value: 'example' } });
    fireEvent.change(screen.getByLabelText('简介'), { target: { value: 'demo pack' } });
    fireEvent.change(screen.getByLabelText('Icon URL'), {
      target: { value: 'https://example.com/i.png' },
    });
    fireEvent.change(screen.getByLabelText('Homepage URL'), {
      target: { value: 'https://example.com' },
    });
    await pickOption(modal, 0, 'ui');
    await pickOption(modal, 1, 'delisted');

    clickOk();
    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    expect(onSubmit).toHaveBeenCalledWith({
      extensionId: 'com.example.demo',
      displayName: 'Demo Ext',
      vendor: 'example',
      kind: 'ui',
      summary: 'demo pack',
      iconUrl: 'https://example.com/i.png',
      homepageUrl: 'https://example.com',
      status: 'delisted',
    });
  });

  it('confirmLoading 透传：OK 按钮进入 loading', async () => {
    render(<CatalogRegisterModal open confirmLoading onClose={jest.fn()} onSubmit={jest.fn()} />);
    await screen.findByText('登记扩展到目录');
    await waitFor(() =>
      expect(
        document.querySelector('.ant-modal-footer .ant-btn-primary.ant-btn-loading'),
      ).not.toBeNull(),
    );
  });
});

describe('ReleasePublishModal 发布版本', () => {
  function renderRelease(withItem?: { item?: ExtensionCatalogItem; onSubmit?: jest.Mock }) {
    const onSubmit = withItem?.onSubmit ?? jest.fn();
    // the item passed through explicitly (the ?? default would swallow the undefined-item case)
    const itemProp = withItem && 'item' in withItem ? withItem.item : item;
    const utils = render(
      <ReleasePublishModal
        open
        item={itemProp}
        confirmLoading={false}
        onClose={jest.fn()}
        onSubmit={onSubmit}
      />,
    );
    return { ...utils, onSubmit };
  }

  it('标题 displayName；releaseChannel 预填 stable；item undefined 标题无后缀', async () => {
    const first = renderRelease();
    expect(await screen.findByText('发布版本: ChatOps')).toBeInTheDocument();
    // the prefill display anchors the .ant-select root's textContent (no stable class-name shape; the payload cases are the double guarantee)
    await waitFor(() =>
      expect(document.querySelector('.ant-modal .ant-select')?.textContent).toContain('stable'),
    );
    first.unmount();

    renderRelease({ item: undefined });
    expect(await screen.findByText('发布版本')).toBeInTheDocument();
  });

  it('标题兜底翼：displayName 空 → name', async () => {
    renderRelease({ item: { ...item, displayName: '' } });
    expect(await screen.findByText('发布版本: chatops')).toBeInTheDocument();
  });

  it('version required/pattern 拦截；semver 预发布后缀通过', async () => {
    const onSubmit = jest.fn();
    renderRelease({ onSubmit });
    await screen.findByText('发布版本: ChatOps');

    clickOk();
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(onSubmit).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('版本号'), { target: { value: '1.2' } });
    clickOk();
    await expectError('须为 semver 形态，如 1.2.3 或 1.0.0-beta.1');
    expect(onSubmit).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText('版本号'), {
      target: { value: '1.0.0-beta.1+build' },
    });
    fireEvent.change(screen.getByLabelText('Manifest (JSON)'), {
      target: { value: '{"capabilities":[]}' },
    });
    clickOk();
    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({ version: '1.0.0-beta.1+build' }),
    );
  });

  it('manifest 校验器四翼：空/纯空白 → 必填；非 JSON → 格式错；数组 → 须为对象', async () => {
    const onSubmit = jest.fn();
    renderRelease({ onSubmit });
    await screen.findByText('发布版本: ChatOps');
    fireEvent.change(screen.getByLabelText('版本号'), { target: { value: '1.2.3' } });

    const manifest = screen.getByLabelText('Manifest (JSON)');

    clickOk();
    await expectError('manifest 必填（发布版本须携带能力/页面清单）');
    expect(onSubmit).not.toHaveBeenCalled();

    fireEvent.change(manifest, { target: { value: '   ' } });
    clickOk();
    await expectError('manifest 必填（发布版本须携带能力/页面清单）');

    fireEvent.change(manifest, { target: { value: 'nope' } });
    clickOk();
    await expectError('Manifest JSON 格式不正确');

    fireEvent.change(manifest, { target: { value: '[1,2]' } });
    clickOk();
    await expectError('manifest 须为 JSON 对象');
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it('全字段载荷：channel 切 beta + 文本字段全填', async () => {
    const onSubmit = jest.fn();
    renderRelease({ onSubmit });
    await screen.findByText('发布版本: ChatOps');
    const modal = document.querySelector('.ant-modal') as HTMLElement;

    fireEvent.change(screen.getByLabelText('版本号'), { target: { value: '2.0.0' } });
    await pickOption(modal, 0, 'beta');
    fireEvent.change(screen.getByLabelText('最低核心版本'), { target: { value: '0.0.1' } });
    fireEvent.change(screen.getByLabelText('包引用'), {
      target: { value: 'packs/com.example-2.0.0.tgz' },
    });
    fireEvent.change(screen.getByLabelText('校验和'), {
      target: { value: 'sha256:abc' },
    });
    fireEvent.change(screen.getByLabelText('Changelog'), { target: { value: 'second' } });
    fireEvent.change(screen.getByLabelText('Manifest (JSON)'), {
      target: { value: '{"capabilities":["x"]}' },
    });

    clickOk();
    await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
    expect(onSubmit).toHaveBeenCalledWith({
      version: '2.0.0',
      releaseChannel: 'beta',
      minCoreVersion: '0.0.1',
      packageRef: 'packs/com.example-2.0.0.tgz',
      checksum: 'sha256:abc',
      changelog: 'second',
      manifestJson: '{"capabilities":["x"]}',
    });
  });
});
