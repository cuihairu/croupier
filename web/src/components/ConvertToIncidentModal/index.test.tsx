/**
 * The ConvertToIncidentModal unit test
 * (docs/design/incident-reports.md section 4.3, the
 * convert-to-incident flow):
 * - prefill=null -> the dialog does not render;
 * - opening pulls the enabled categories, the prefill
 *   title/severity enter the form, and the Ref association
 *   echoes read-only;
 * - submit: createIncident receives the form values plus
 *   the prefill's detectedAt/refType/refId; on success the
 *   onConverted/onClose callbacks fire;
 * - the association row: with refType missing the
 *   association echo does not render.
 *
 * Mock conventions: the incident service is mocked
 * wholesale; the Modal is a portal -- query via document
 * (the web jest pit file: Modal portal uses document
 * queries); antd's default locale is en, so the confirm
 * button copy is OK.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import ConvertToIncidentModal, { type ConvertPrefill } from './index';
import { createIncident, fetchIncidentCategories } from '@/services/api/incident';
import type { IncidentCategory } from '@/services/api/incident';

jest.mock('@/services/api/incident', () => ({
  createIncident: jest.fn(),
  fetchIncidentCategories: jest.fn(),
}));

jest.mock('@umijs/max', () => ({
  __esModule: true,
  useIntl: () => ({
    formatMessage: ({ defaultMessage }: { defaultMessage?: string }) => defaultMessage || '',
  }),
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => defaultMessage || '',
}));

const mCreate = createIncident as jest.MockedFunction<typeof createIncident>;
const mFetch = fetchIncidentCategories as jest.MockedFunction<typeof fetchIncidentCategories>;

const CATS: IncidentCategory[] = [
  {
    id: 1,
    name: '可用性',
    slug: 'availability',
    sort: 1,
    leader: 'alice',
    subcategories: [],
    enabled: true,
    builtin: true,
    createdAt: '2026-10-01T00:00:00Z',
    updatedAt: '2026-10-01T00:00:00Z',
  },
  {
    id: 2,
    name: '运维',
    slug: 'ops',
    sort: 2,
    leader: 'bob',
    subcategories: ['编译', '探活'],
    enabled: true,
    builtin: true,
    createdAt: '2026-10-01T00:00:00Z',
    updatedAt: '2026-10-01T00:00:00Z',
  },
];

const PREFILL: ConvertPrefill = {
  title: 'HighErrorRate on game-svc',
  severity: 'critical',
  detectedAt: '2026-10-10T02:00:00Z',
  refType: 'alert',
  refId: 'HighErrorRate:10.0.0.1',
};

const getOkButton = (): HTMLElement => {
  const btns = Array.from(
    document.querySelectorAll<HTMLButtonElement>('.ant-modal .ant-btn-primary'),
  );
  const ok = btns.find((b) => /OK|确\s*定/.test(b.textContent || ''));
  if (!ok) throw new Error('OK button not found');
  return ok;
};

beforeEach(() => {
  jest.clearAllMocks();
  mFetch.mockResolvedValue({ items: CATS, total: CATS.length });
  mCreate.mockResolvedValue({ ...CATS[0] } as never);
});

describe('ConvertToIncidentModal', () => {
  it('prefill=null → 不渲染弹窗', () => {
    render(<ConvertToIncidentModal prefill={null} onClose={jest.fn()} />);
    expect(document.querySelector('.ant-modal')).toBeNull();
    expect(mFetch).not.toHaveBeenCalled();
  });

  it('打开即拉类别 + prefill 进表单 + Ref 只读回显', async () => {
    render(<ConvertToIncidentModal prefill={PREFILL} onClose={jest.fn()} />);
    await waitFor(() => expect(mFetch).toHaveBeenCalledWith(true));
    const titleInput = document.querySelector<HTMLInputElement>('.ant-modal input#title');
    expect(titleInput?.value).toBe('HighErrorRate on game-svc');
    // the Ref association is a read-only Input echo (disabled; exclude the Select's internal input)
    await waitFor(() => {
      const disabled = Array.from(
        document.querySelectorAll<HTMLInputElement>('.ant-modal input.ant-input[disabled]'),
      ).map((i) => i.value);
      expect(disabled).toContain('alert:HighErrorRate:10.0.0.1');
    });
  });

  it('提交：createIncident 收 prefill 时刻与 Ref，成功后回调', async () => {
    const onClose = jest.fn();
    const onConverted = jest.fn();
    render(
      <ConvertToIncidentModal
        prefill={{ ...PREFILL, categoryId: 2 }}
        onClose={onClose}
        onConverted={onConverted}
      />,
    );
    await waitFor(() => expect(mFetch).toHaveBeenCalled());
    fireEvent.click(getOkButton());
    await waitFor(() => expect(mCreate).toHaveBeenCalled());
    expect(mCreate).toHaveBeenCalledWith(
      expect.objectContaining({
        title: 'HighErrorRate on game-svc',
        severity: 'critical',
        categoryId: 2,
        responsibleType: 'unknown',
        detectedAt: '2026-10-10T02:00:00Z',
        refType: 'alert',
        refId: 'HighErrorRate:10.0.0.1',
      }),
    );
    await waitFor(() => expect(onConverted).toHaveBeenCalled());
    expect(onClose).toHaveBeenCalled();
  });

  it('无 refType → 不渲染关联回显行', async () => {
    render(
      <ConvertToIncidentModal
        prefill={{ title: 'x', detectedAt: '2026-10-10T02:00:00Z' }}
        onClose={jest.fn()}
      />,
    );
    await waitFor(() => expect(mFetch).toHaveBeenCalled());
    // the moment row echo is present, the Ref row is not (the only disabled ant-input is the moment one)
    await waitFor(() => {
      const disabled = Array.from(
        document.querySelectorAll<HTMLInputElement>('.ant-modal input.ant-input[disabled]'),
      );
      expect(disabled.length).toBe(1);
      expect(disabled[0].value).toContain('2026-10-10');
    });
  });
});
