/**
 * The data-source management dialog unit test (coverage inspection:
 * Dev/ConfigExplorer/SourceManageModal.tsx 400 lines 0% -> closed, the
 * ConfigExplorer cluster's second piece; the entry page has its own
 * index.test.tsx, where this component appears as a stub stand-in).
 *
 * Locked contracts:
 * - the open-gated load: only open && gameId && env fetches the list
 *   (open=false does not); the list matrix: name/type/read-write Tags
 *   (writable orange / read-only default) / the edit/delete action
 *   column; the title `Manage data sources ({gameId} / {env})`; a
 *   silent notice on load failure;
 * - the create main chain: defaults (empty name / type git / the git
 *   config template), the name-required interception (required), the
 *   config JSON validation failure arm (must be valid JSON), a type
 *   switch -> formRef.setFieldValue refreshing the config template in
 *   tandem (the redis template), the submit payload (id: undefined +
 *   gameId/env context filled in), saved + re-fetch + onChanged;
 * - the edit main chain: backfill (name/type/config masked value), the
 *   type Select disabled, the masking notice copy, the submit payload
 *   (id passed through), saved;
 * - save failure: Error.message passed through / a non-Error falling
 *   back to the save-failed copy, the form staying open;
 * - the delete main chain: deleteConfigSource(id) -> deleted + re-fetch
 *   + onChanged; failure silently the delete-failed copy.
 *
 * Mock scope: the three services/api/configExplorer functions
 * jest.mocked; a local @umijs/max mock (defaultMessage is the copy);
 * antd/pro-components real implementations.
 *
 * Measured pits (carried over from antd6): the manage Modal has
 * footer=null, and the nested ModalForm is the page's only dialog with
 * a footer (the primary-button anchor .ant-modal-footer
 * .ant-btn-primary is globally unique); the form's type Select is the
 * page's only .ant-select (the table has no dropdowns) -- mouseDown
 * the root and click the visible option content; the config TextArea
 * takes the page's only textarea; the ModalForm title shares its text
 * with the entry button (add data source), so anchor .ant-modal-title
 * and read each textContent.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import SourceManageModal from '../SourceManageModal';
import type { ConfigSourceBinding } from '@/services/api/configExplorer';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/configExplorer', () => ({
  listConfigSources: jest.fn(),
  upsertConfigSource: jest.fn(),
  deleteConfigSource: jest.fn(),
  listConfigTree: jest.fn(),
  readConfigFile: jest.fn(),
  writeConfigFile: jest.fn(),
}));

const mockIntl = {
  formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string | number>) => {
    let msg = opts.defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) {
        msg = msg.split(`{${k}}`).join(String(v));
      }
    }
    return msg;
  },
};

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
}));

import {
  listConfigSources,
  upsertConfigSource,
  deleteConfigSource,
} from '@/services/api/configExplorer';

const mList = listConfigSources as jest.MockedFunction<typeof listConfigSources>;
const mUpsert = upsertConfigSource as jest.MockedFunction<typeof upsertConfigSource>;
const mDelete = deleteConfigSource as jest.MockedFunction<typeof deleteConfigSource>;

const row1: ConfigSourceBinding = {
  id: 1,
  gameId: 'demo',
  env: 'prod',
  name: 'git-main',
  type: 'git',
  config: '{\n  "repoUrl": "******"\n}',
  writable: true,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
};
const row2: ConfigSourceBinding = {
  id: 2,
  gameId: 'demo',
  env: 'prod',
  name: 'redis-bus',
  type: 'redis',
  config: '{}',
  writable: false,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
};

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ items: [row1, row2] });
  mUpsert.mockResolvedValue(undefined);
  mDelete.mockResolvedValue(undefined);
});

function renderModal(open = true) {
  return render(
    <App>
      <SourceManageModal
        open={open}
        gameId="demo"
        env="prod"
        onClose={jest.fn()}
        onChanged={jest.fn()}
      />
    </App>,
  );
}

/** Wait for the list load to settle */
async function waitLoad() {
  expect(await screen.findByText('git-main')).toBeInTheDocument();
  await waitFor(() => expect(mList).toHaveBeenCalledWith({ gameId: 'demo', env: 'prod' }));
}

function rowOf(text: string) {
  return screen.getByText(text).closest('tr') as HTMLElement;
}

/** The form footer's save button (the manage dialog has footer=null; the globally unique primary button) */
function submitForm() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

/** Pick an option in the form's type Select (the page's only .ant-select) */
async function pickTypeSelect(label: string) {
  await new Promise((r) => setTimeout(r, 60));
  const select = document.querySelector('.ant-select') as HTMLElement;
  fireEvent.mouseDown(select);
  const dropdown = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
      (d) => !d.className.includes('ant-select-dropdown-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  fireEvent.click(
    within(dropdown).getByText(label, { selector: '.ant-select-item-option-content' }),
  );
}

describe('数据源管理 列表', () => {
  it('open 门控加载：标题/表格矩阵/读写 Tag/操作列', async () => {
    renderModal();
    await waitLoad();

    expect(document.querySelector('.ant-modal-title')?.textContent).toBe(
      '管理数据源（demo / prod）',
    );
    expect(screen.getByText('添加数据源')).toBeInTheDocument();
    expect(screen.getByText('git')).toBeInTheDocument();
    expect(screen.getByText('redis')).toBeInTheDocument();
    expect(screen.getByText('可写').closest('.ant-tag')).toHaveClass('ant-tag-orange');
    expect(screen.getByText('只读').closest('.ant-tag')).not.toHaveClass('ant-tag-orange');
    expect(screen.getAllByText('编辑')).toHaveLength(2);
    expect(screen.getAllByText('删除')).toHaveLength(2);
  });

  it('open=false：不拉列表', async () => {
    renderModal(false);
    await new Promise((r) => setTimeout(r, 100));
    expect(mList).not.toHaveBeenCalled();
  });

  it('load 失败：静默文案不白屏', async () => {
    mList.mockRejectedValueOnce(new Error('src-down'));
    renderModal();
    expect(await screen.findByText('加载数据源失败')).toBeInTheDocument();
    expect(screen.getByText('添加数据源')).toBeInTheDocument();
  });
});

describe('数据源管理 新增', () => {
  it('默认值 + required/JSON 双拦截 + type 联动模板 + 载荷 → 已保存', async () => {
    renderModal();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '添加数据源' }));
    await waitFor(() => {
      const titles = Array.from(document.querySelectorAll('.ant-modal-title')).map(
        (t) => t.textContent,
      );
      expect(titles).toContain('添加数据源');
    });

    // defaults: type git + the git template config
    expect(screen.getByDisplayValue(/repoUrl/)).toBeInTheDocument();

    // an empty-name submit -> required interception, the service never reached
    submitForm();
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(mUpsert).not.toHaveBeenCalled();

    // fill name + clear config -> the validator short-circuits resolve on an empty value (required interception)
    fireEvent.change(screen.getByPlaceholderText('如：数值表仓库 / skynet 配置总线'), {
      target: { value: '新数据源' },
    });
    const textarea = document.querySelector('.ant-modal textarea') as HTMLElement;
    fireEvent.change(textarea, { target: { value: '' } });
    submitForm();
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(mUpsert).not.toHaveBeenCalled();

    // invalid JSON -> the JSON validation failure arm
    fireEvent.change(textarea, { target: { value: 'not-json' } });
    submitForm();
    expect(await screen.findByText('必须是合法 JSON')).toBeInTheDocument();
    expect(mUpsert).not.toHaveBeenCalled();

    // type switched to redis -> the config refreshes to the redis template in tandem
    await pickTypeSelect('Redis（skynet 配置总线）');
    await waitFor(() => expect(screen.getByDisplayValue(/addr/)).toBeInTheDocument());

    submitForm();
    await waitFor(() => expect(mUpsert).toHaveBeenCalledTimes(1));
    expect(mUpsert).toHaveBeenCalledWith(
      expect.objectContaining({
        gameId: 'demo',
        env: 'prod',
        name: '新数据源',
        type: 'redis',
      }),
    );
    const config = mUpsert.mock.calls[0][0].config;
    expect(config).toContain('addr');
    expect(JSON.parse(config)).toEqual(
      expect.objectContaining({ addr: '127.0.0.1:6379', prefix: 'cfg:' }),
    );
    expect(await screen.findByText('已保存')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('保存失败两翼：Error.message 透传 / 非 Error 兜底「保存失败」，表单保持', async () => {
    renderModal();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '添加数据源' }));
    await waitFor(() => {
      const titles = Array.from(document.querySelectorAll('.ant-modal-title')).map(
        (t) => t.textContent,
      );
      expect(titles).toContain('添加数据源');
    });
    fireEvent.change(screen.getByPlaceholderText('如：数值表仓库 / skynet 配置总线'), {
      target: { value: 'x' },
    });

    mUpsert.mockRejectedValueOnce(new Error('upsert-x'));
    submitForm();
    expect(await screen.findByText('upsert-x')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('如：数值表仓库 / skynet 配置总线')).toBeInTheDocument();

    mUpsert.mockRejectedValueOnce('plain' as never);
    submitForm();
    expect(await screen.findByText('保存失败')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('如：数值表仓库 / skynet 配置总线')).toBeInTheDocument();
  });
});

describe('数据源管理 编辑与删除', () => {
  it('编辑回填：脱敏 config + type 禁用 + 脱敏提示 + id 透传载荷', async () => {
    renderModal();
    await waitLoad();

    fireEvent.click(within(rowOf('git-main')).getByText('编辑'));
    await waitFor(() => {
      const titles = Array.from(document.querySelectorAll('.ant-modal-title')).map(
        (t) => t.textContent,
      );
      expect(titles).toContain('编辑：git-main');
    });

    expect(screen.getByDisplayValue('git-main')).toBeInTheDocument();
    expect(screen.getByDisplayValue(/repoUrl/)).toBeInTheDocument();
    // in edit mode the type Select is disabled
    expect(document.querySelector('.ant-select')).toHaveClass('ant-select-disabled');
    // the masking notice
    expect(
      screen.getByText('凭据字段已脱敏显示；无需更换凭据时保持 ****** 原样提交即可沿用旧值。'),
    ).toBeInTheDocument();

    submitForm();
    await waitFor(() => expect(mUpsert).toHaveBeenCalledTimes(1));
    expect(mUpsert).toHaveBeenCalledWith({
      id: 1,
      gameId: 'demo',
      env: 'prod',
      name: 'git-main',
      type: 'git',
      config: '{\n  "repoUrl": "******"\n}',
    });
    expect(await screen.findByText('已保存')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('删除主链：deleteConfigSource + 已删除 + 重拉；失败静默', async () => {
    renderModal();
    await waitLoad();

    fireEvent.click(within(rowOf('redis-bus')).getByText('删除'));
    await waitFor(() => expect(mDelete).toHaveBeenCalledWith(2));
    expect(await screen.findByText('已删除')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    mDelete.mockRejectedValueOnce(new Error('del-x'));
    fireEvent.click(within(rowOf('redis-bus')).getByText('删除'));
    expect(await screen.findByText('删除失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(2);
  });
});
