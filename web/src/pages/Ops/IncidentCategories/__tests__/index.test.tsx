/**
 * The incident category settings page unit test
 * (docs/design/incident-reports.md section 6):
 * - deleting a built-in category -> intercepted by Modal.warning
 *   (no delete, no usage call);
 * - deleting a custom category -> queries usage first, then a
 *   second confirmation; after confirm deleteIncidentCategory;
 * - the editor: slug regex validation (an invalid slug blocks the
 *   submit).
 *
 * Mock conventions: the incident service fully mocked; @umijs/max
 * goes through defaultMessage; Modal.confirm is a static portal --
 * queried via document.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import IncidentCategoriesPage from '../index';
import {
  createIncidentCategory,
  deleteIncidentCategory,
  fetchIncidentCategories,
  fetchIncidentCategoryUsage,
  type IncidentCategory,
} from '@/services/api/incident';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(30000);

jest.mock('@umijs/max', () => ({
  __esModule: true,
  useIntl: () => ({
    formatMessage: ({ defaultMessage }: { defaultMessage?: string }) => defaultMessage || '',
  }),
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => defaultMessage || '',
}));

jest.mock('@/services/api/incident', () => ({
  createIncidentCategory: jest.fn(),
  deleteIncidentCategory: jest.fn(),
  fetchIncidentCategories: jest.fn(),
  fetchIncidentCategoryUsage: jest.fn(),
  updateIncidentCategory: jest.fn(),
}));

const mList = fetchIncidentCategories as jest.MockedFunction<typeof fetchIncidentCategories>;
const mUsage = fetchIncidentCategoryUsage as jest.MockedFunction<typeof fetchIncidentCategoryUsage>;
const mDelete = deleteIncidentCategory as jest.MockedFunction<typeof deleteIncidentCategory>;
const mCreate = createIncidentCategory as jest.MockedFunction<typeof createIncidentCategory>;

const BUILTIN: IncidentCategory = {
  id: 1,
  name: '可用性',
  slug: 'availability',
  sort: 1,
  leader: 'alice',
  subcategories: [],
  enabled: true,
  builtin: true,
  createdAt: '',
  updatedAt: '',
};

const CUSTOM: IncidentCategory = {
  id: 2,
  name: '性能',
  slug: 'perf',
  sort: 2,
  leader: '',
  subcategories: [],
  enabled: true,
  builtin: false,
  createdAt: '',
  updatedAt: '',
};

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ items: [BUILTIN, CUSTOM], total: 2 });
  mUsage.mockResolvedValue({ incidents: 3, bugs: 1 });
  mDelete.mockResolvedValue(undefined);
  mCreate.mockResolvedValue({ ...CUSTOM, id: 3 });
});

const clickDelete = async (name: string) => {
  const row = await screen.findByText(name);
  const rowEl = row.closest('tr');
  // row actions are now focusable semantic controls (a/Button link); take the last clickable element
  const actions = rowEl!.querySelectorAll('a, button');
  fireEvent.click(actions[actions.length - 1]);
};

/** Static Modal residue across cases stacks multiple confirm dialogs -- the button query is limited to the last one */
const lastModalButton = (re: RegExp): HTMLButtonElement => {
  const confirms = document.querySelectorAll('.ant-modal-confirm');
  const btns = Array.from(
    confirms[confirms.length - 1].querySelectorAll<HTMLButtonElement>('button'),
  );
  const hit = btns.find((b) => re.test(b.textContent || ''));
  if (!hit) throw new Error(`button ${re} not found`);
  return hit;
};

describe('IncidentCategories 页', () => {
  it('内建类别：删除被 Modal.warning 拦截，不调 usage/删除', async () => {
    render(<IncidentCategoriesPage />);
    await clickDelete('可用性');
    // the antd6 static Modal title renders twice in the aria snapshot
    expect((await screen.findAllByText('内建类别不可删除')).length).toBeGreaterThan(0);
    expect(mUsage).not.toHaveBeenCalled();
    expect(mDelete).not.toHaveBeenCalled();
    // close the warning dialog (its only button is the confirm) so residue does not pollute later cases
    fireEvent.click(lastModalButton(/./));
  });

  it('自定义类别：usage 统计 → 二次确认 → 删除', async () => {
    render(<IncidentCategoriesPage />);
    await clickDelete('性能');
    // the first confirmation's body is the usage copy; the usage query happens in its onOk (after clicking OK)
    await screen.findByText('正在统计该类别下的存量数据…');
    fireEvent.click(lastModalButton(/删除并归并/));
    await waitFor(() => expect(mUsage).toHaveBeenCalledWith(2));
    expect((await screen.findAllByText('确认删除并归并？')).length).toBeGreaterThan(0);
    fireEvent.click(lastModalButton(/OK|确\s*定/));
    await waitFor(() => expect(mDelete).toHaveBeenCalledWith(2));
  });

  it('编辑器：非法 slug 拦截提交', async () => {
    render(<IncidentCategoriesPage />);
    fireEvent.click(await screen.findByRole('button', { name: /新建类别/ }));
    const nameInput = document.querySelector<HTMLInputElement>('.ant-modal input#name');
    fireEvent.change(nameInput!, { target: { value: '新类别' } });
    const slugInput = document.querySelector<HTMLInputElement>('.ant-modal input#slug');
    fireEvent.change(slugInput!, { target: { value: 'Bad_Slug' } });
    fireEvent.click(screen.getByRole('button', { name: /保存/ }));
    await screen.findByText('小写字母/数字/中划线');
    expect(mCreate).not.toHaveBeenCalled();
  });
});
