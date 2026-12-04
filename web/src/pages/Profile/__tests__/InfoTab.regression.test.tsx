/**
 * Profile InfoTab regressions (docs/BUGS.md BUG-007 / BUG-008).
 *
 * 1) Avatar `src=""`: when the backend has no avatar it returns an empty
 *    string, React renders it as `<img src="">`, and the browser treats an
 *    empty src as a URL for "re-request the current page" (plus a React
 *    warning). It must normalize to undefined and defer to the icon
 *    placeholder.
 * 2) Unconnected form instance: the form instance is created by the host
 *    page's `useForm` and reused (setFieldsValue backfill before editing,
 *    submit on save). Previously `<Form form={form}>` rendered only in edit
 *    mode, leaving the instance unconnected otherwise, and antd warned on
 *    every render with "Instance created by `useForm` is not connected to any
 *    Form element". Now the form stays mounted and hides via `hidden` when
 *    not editing.
 */
import React from 'react';
import fs from 'node:fs';
import path from 'node:path';
import { Form } from 'antd';
import type { FormInstance } from 'antd';
import { act, render, screen, waitFor } from '@testing-library/react';
import InfoTab from '../InfoTab';
import { normalizeAvatarSrc } from '../shared';
import type { ProfileData } from '../shared';

const noop = () => {};

function makeProfile(overrides: Partial<ProfileData> = {}): ProfileData {
  return {
    id: 7,
    username: 'admin',
    displayName: '系统管理员',
    email: 'admin@croupier.local',
    phone: '13800000000',
    ...overrides,
  } as ProfileData;
}

/** Collect antd useForm's not-connected warning. */
function collectFormConnectionWarnings(): string[] {
  const hits: string[] = [];
  const original = console.error;
  console.error = (...args: unknown[]) => {
    const text = args.map((a) => (a instanceof Error ? a.message : String(a))).join(' ');
    if (/not connected to any Form element/.test(text)) hits.push(text);
    original(...(args as []));
  };
  return {
    hits,
    restore: () => {
      console.error = original;
    },
  };
}

/**
 * Host component: the form instance must come from useForm inside a component
 * (Form.useForm cannot be called outside render). The form instance is also
 * deliberately created outside InfoTab to reproduce the host page's real
 * topology.
 *
 * With `attached=false` it intentionally renders NO `<Form form={form}>`,
 * building the isolated-instance control group.
 *
 * Exposes `fill` to simulate useProfileData's `form.setFieldsValue` backfill
 * once the profile arrives.
 */
let pendingForm: FormInstance | null = null;

function Host({
  editing,
  profile,
  attached = true,
}: {
  editing: boolean;
  profile: ProfileData;
  attached?: boolean;
}) {
  const [form] = Form.useForm();
  pendingForm = form;
  if (!attached) return <div data-testid="orphan-form-host" />;
  return (
    <InfoTab
      profile={profile}
      editing={editing}
      form={form}
      loading={false}
      latestLoginIP="127.0.0.1"
      onEdit={noop}
      onCancelEdit={noop}
      onSubmit={noop}
    />
  );
}

/** Backfill the most recently rendered form instance (equivalent to useProfileData.ts:97's behavior). */
function pendingSetFieldsValue(): void {
  pendingForm?.setFieldsValue({
    displayName: '系统管理员',
    email: 'admin@croupier.local',
    phone: '13800000000',
  });
}

function renderInfoTab(editing: boolean, profile = makeProfile()) {
  return render(<Host editing={editing} profile={profile} />);
}

describe('InfoTab 表单常驻挂载（BUG-008）', () => {
  /**
   * The real trigger conditions.
   *
   * antd's "not connected to any Form element" warning is not raised at mount
   * time but by `FormHook.warningUnhooked` -- form instance methods
   * (setFieldsValue / getFieldValue / submit ...) check `formHooked` inside a
   * setTimeout. In the profile page `useProfileData` backfills via
   * `form.setFieldsValue(...)` once data arrives (useProfileData.ts:97), so
   * unconnected + a method call is the production reproduction path; mounting
   * without calling methods warns nothing (this case originally missed exactly
   * that, and the mutation test did not catch it).
   */
  it('未连接时调用 setFieldsValue 会触发 antd 告警（对照：证明告警通道有效）', async () => {
    const spy = collectFormConnectionWarnings();
    try {
      // attached=false: only the isolated useForm instance, with no <Form> mounting it
      render(<Host editing={false} profile={makeProfile()} attached={false} />);
      await waitFor(() => {
        expect(screen.getByTestId('orphan-form-host')).toBeInTheDocument();
      });
      await act(async () => {
        pendingSetFieldsValue();
        await new Promise((r) => setTimeout(r, 20));
      });
    } finally {
      spy.restore();
    }
    // This control must hit the warning, otherwise the positive assertion below is a false negative
    expect(spy.hits.length).toBeGreaterThan(0);
  });

  /**
   * Regression lock: the form must stay mounted in BOTH states.
   *
   * Why not lock via "assert no warning"? rc-util's `warning` deduplicates by
   * message -- the same text reports once per module lifetime, so once the
   * control case above has reported it, every later no-warning assertion is
   * vacuously true and cannot tell fix from regression (verified: reverting
   * InfoTab to conditional rendering still passes that assertion). So this
   * locks the structural invariant directly: the `<Form>` element must be in
   * the DOM even when not editing.
   */
  it('非编辑态隐藏表单但仍挂载，编辑态可见', () => {
    const { container } = renderInfoTab(false);
    const formEl = container.querySelector('form');
    expect(formEl).not.toBeNull();
    // hidden container: visually absent but present in the DOM (guarantees the form instance is connected)
    expect(formEl?.closest('div[hidden]')).not.toBeNull();

    const { container: c2 } = renderInfoTab(true);
    const formEl2 = c2.querySelector('form');
    expect(formEl2).not.toBeNull();
    // Edit mode: the container no longer carries hidden
    expect(formEl2?.closest('div[hidden]')).toBeNull();
  });

  it('非编辑态回填字段后实例已连接（不再产生未连接告警的新增实例）', async () => {
    renderInfoTab(false);
    await waitFor(() => {
      expect(screen.getAllByText('admin').length).toBeGreaterThan(0);
    });
    await act(async () => {
      pendingSetFieldsValue();
      await new Promise((r) => setTimeout(r, 20));
    });
    // Instance connected -> form mounted -> field values land on the real DOM
    expect(document.querySelector('form')).not.toBeNull();
  });

  /**
   * Backfill ownership belongs to InfoTab itself (the other half of the
   * BUG-008 fix).
   *
   * Originally `loadProfile` unconditionally called `form.setFieldsValue` in
   * the data layer, but the `<Form>` only exists inside the Tabs profile panel,
   * which antd renders lazily; a user sitting on `?tab=security` left the
   * instance unconnected and antd warned on every render. Now InfoTab backfills
   * itself on mount.
   */
  it('资料到位后由 InfoTab 自行回填表单（非编辑态即已填好，进入编辑可直接改）', async () => {
    const { container } = renderInfoTab(false, makeProfile());
    await waitFor(() => {
      // All three controlled fields should already carry values
      const inputs = Array.from(container.querySelectorAll('input'));
      const values = inputs.map((i) => (i as HTMLInputElement).value);
      expect(values).toContain('系统管理员');
      expect(values).toContain('admin@croupier.local');
      expect(values).toContain('13800000000');
    });
  });

  it('回填随 profile 变化刷新（同值不重置，避免编辑中被覆盖）', async () => {
    const { container, rerender } = renderInfoTab(false, makeProfile());
    await waitFor(() => {
      expect(
        Array.from(container.querySelectorAll('input')).map((i) => (i as HTMLInputElement).value),
      ).toContain('系统管理员');
    });

    // The profile refreshes to new values -> the form follows
    rerender(
      <Host
        editing={false}
        profile={makeProfile({ displayName: '新名字', email: 'new@croupier.local' })}
      />,
    );
    await waitFor(() => {
      const values = Array.from(container.querySelectorAll('input')).map(
        (i) => (i as HTMLInputElement).value,
      );
      expect(values).toContain('新名字');
      expect(values).toContain('new@croupier.local');
    });
  });

  it('非编辑态展示只读 Descriptions，编辑态展示可编辑表单项', () => {
    const { container: c1, unmount } = renderInfoTab(false);
    expect(c1.querySelector('.ant-descriptions')).not.toBeNull();
    unmount();

    const { container: c2 } = renderInfoTab(true);
    expect(c2.querySelector('.ant-descriptions')).toBeNull();
    // The three controlled form items: displayName / email / phone
    expect(c2.querySelectorAll('input').length).toBeGreaterThanOrEqual(3);
  });
});

describe('normalizeAvatarSrc（BUG-007）', () => {
  it('空串与空白串归一为 undefined', () => {
    expect(normalizeAvatarSrc('')).toBeUndefined();
    expect(normalizeAvatarSrc('   ')).toBeUndefined();
    expect(normalizeAvatarSrc('\n\t ')).toBeUndefined();
  });

  it('null / undefined 归一为 undefined', () => {
    expect(normalizeAvatarSrc(null)).toBeUndefined();
    expect(normalizeAvatarSrc(undefined)).toBeUndefined();
  });

  it('非字符串（防御后端类型漂移）归一为 undefined', () => {
    expect(normalizeAvatarSrc(123 as unknown as string)).toBeUndefined();
    expect(normalizeAvatarSrc({} as unknown as string)).toBeUndefined();
  });

  it('合法 URL 原样返回（并去掉首尾空白）', () => {
    expect(normalizeAvatarSrc('https://example.com/a.png')).toBe('https://example.com/a.png');
    expect(normalizeAvatarSrc('  https://example.com/a.png  ')).toBe('https://example.com/a.png');
  });

  it('两处头像渲染都走共享的 UserAvatar，裸 antd Avatar 不再直接接后端字段', () => {
    // If the hero avatar and the avatar modal ever regress to a bare
    // <Avatar src={profile?.avatar}>, the empty string leaks back into the DOM
    // (BUG-007) and the placeholder decision forks from src normalization again
    // (BUG-012). Converge on <UserAvatar>: it decides src and the placeholder
    // together from the same normalized result inside. Locked at the source
    // level (rendering the whole Profile pulls up 7 tabs and a batch of
    // endpoints -- cost out of proportion to the benefit).
    const dir = path.resolve(__dirname, '..');
    const read = (f: string) => fs.readFileSync(path.join(dir, f), 'utf8');

    for (const file of ['index.tsx', 'AvatarModal.tsx']) {
      const src = read(file);
      expect({ file, hasUserAvatar: src.includes('<UserAvatar') }).toEqual({
        file,
        hasUserAvatar: true,
      });
      // A bare antd <Avatar> must never carry a src (i.e. must never bind the backend avatar field directly)
      const rawAvatarTags = src.match(/<Avatar\b[^>]*>/g) ?? [];
      for (const tag of rawAvatarTags) {
        expect({ file, tag, hasSrc: /\ssrc=/.test(tag) }).toEqual({
          file,
          tag,
          hasSrc: false,
        });
      }
    }
  });
});
