/**
 * Sampling control (server-pushed) page unit tests (coverage sweep:
 * Ops/AnalyticsFilters/index.tsx went from 281 lines at 0% to closed out;
 * tenth place on the zero-test page list).
 *
 * Contracts locked:
 * - Mount: listGamesMeta once; the games mapping (gameId=String(name||''),
 *   the label chain displayName->aliasName->name, envs array taken directly /
 *   the envMeta map(env?.env).filter(Boolean) fallback / both missing -> [],
 *   an empty gameId filtered out);
 * - Game/environment linkage: switching games -> env cleared + envs options
 *   rebuilt; canQuery = the gameId && env !== '' two-condition gate (the
 *   load/save buttons stay disabled until both are set);
 * - Load: fetchAnalyticsFilters({gameId, env}) -> three normalizations:
 *   events||[], paymentsEnabled !== false, sampleGlobal ?? 100; catch -> the
 *   load-failed toast;
 * - Save: saveAnalyticsFilters({gameId, env, events, paymentsEnabled,
 *   sampleGlobal}) -> a saved toast; catch -> the save-failed toast (needs
 *   the analytics:manage permission);
 * - Interaction surface: the global sampling InputNumber (Number(v||0);
 *   clearing -> 0), the payments Switch (the allow-report / disable-all-drop
 *   copy + the summary Tag's enabled/disabled two states), the event
 *   whitelist tags Select (adding a tag -> an event-count Tag; empty -> the
 *   allow-all Tag);
 * - Summary bar: gameId/env missing '-', the sampling Tag <100 gold / >=100
 *   green, the payments Tag two states, the event-count / allow-all two arms.
 *
 * Mock setup: the two services/api/analytics functions + games' listGamesMeta
 * via jest.mock (the service boundary, returning the normalized Game shape);
 * a local @umijs/max defaultMessage mock; real antd.
 *
 * Registered unreachable (defensive branches; no fabricated cases, no branch
 * deletions):
 * - save's `if (!canQuery)` early-return body (lines 77-84, 8 statements):
 *   the save button is disabled={!canQuery} and jsdom does not dispatch
 *   clicks on disabled buttons, so it is unreachable before the picks
 *   complete (the load twin guard statement always passes in canQuery=true
 *   calls, not an early return);
 * - the label chain's trailing 'Unknown' right arm: the Boolean(gameId)
 *   filter guarantees surviving rows have non-empty names (String(name||'')
 *   truthy iff name non-empty), so g.name is always truthy and 'Unknown' is
 *   never reached;
 * - the `(r?.games || [])` both right arms: the listGamesMeta contract always
 *   returns {games: Game[]} (the real impl hard-guarantees the Array.isArray
 *   normalization); resolving undefined or a games-less shape violates the
 *   service return type -- constructing one is fabrication;
 * - `selectedGame?.envs`'s ?. right arm: gameId can only come from the games
 *   options (the Select options are that same array), so the picked value
 *   always hits the find;
 * - listGamesMeta's catch{} silent arm: after a reject games stays [] and the
 *   DOM is indistinguishable from the resolve {games:[]} shape (no copy, no
 *   blank-screen delta); no fabricated assertions.
 *
 * Pitfalls carried over from antd6: the page's three .ant-select in DOM
 * order [game, env, event tags]; rc-select option clicks need sleep >= 60ms
 * then mouseDown and a click on .ant-select-item-option-content; a picked
 * Select value has an aria-live mirrored second DOM (getByText double hits),
 * so assert via the Select root's aggregated textContent; the summary bar's
 * FormattedMessage and {gameId||'-'} are sibling text nodes (no standalone
 * element), so assert via .ant-card-body toHaveTextContent; two-CJK-char
 * Buttons get the automatic space (the load/save labels), so getByRole name
 * uses the load-save regexes; InputNumber is driven via the inner input.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import AnalyticsFiltersPage from '../index';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/analytics', () => ({
  fetchAnalyticsFilters: jest.fn(),
  saveAnalyticsFilters: jest.fn(),
}));

jest.mock('@/services/api/games', () => ({
  listGamesMeta: jest.fn(),
}));

const mockIntl = {
  formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
};
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
}));

import { fetchAnalyticsFilters, saveAnalyticsFilters } from '@/services/api/analytics';
import { listGamesMeta } from '@/services/api/games';

const mFetch = fetchAnalyticsFilters as jest.MockedFunction<typeof fetchAnalyticsFilters>;
const mSave = saveAnalyticsFilters as jest.MockedFunction<typeof saveAnalyticsFilters>;
const mGames = listGamesMeta as jest.MockedFunction<typeof listGamesMeta>;

// Covered arms: displayName first / aliasName second / name fallback; envs direct /
// the envMeta fallback (with empty-env entries and null items filtered -- the env?.env right arm) / both missing [];
// an empty name -> the whole row filtered out
const GAMES = {
  games: [
    { id: 1, name: 'demo', displayName: 'Demo Game', envs: ['dev', 'prod'] },
    {
      id: 2,
      name: 'alias-only',
      aliasName: '别名优先',
      envMeta: [{ env: 'beta' }, { env: '' }, null],
    },
    { id: 3, name: 'plain' },
    { id: 4, aliasName: '无名牌' },
  ],
};

beforeEach(() => {
  jest.clearAllMocks();
  mGames.mockResolvedValue(GAMES as never);
  mFetch.mockResolvedValue({
    events: ['e1', 'e2'],
    paymentsEnabled: false,
    sampleGlobal: 50,
  });
  mSave.mockResolvedValue(undefined);
});

function renderPage() {
  return render(
    <App>
      <AnalyticsFiltersPage />
    </App>,
  );
}

/** The page's three Selects in DOM order: [game, env, event tags] */
function selectAt(idx: number) {
  return document.querySelectorAll('.ant-select')[idx] as HTMLElement;
}

/** Open a dropdown and click the visible option text */
async function pickOption(idx: number, label: string) {
  await new Promise((r) => setTimeout(r, 60));
  fireEvent.mouseDown(selectAt(idx));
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

/** Pick both game+env (sets canQuery true) */
async function selectGameEnv(gameLabel: string, envLabel: string) {
  await pickOption(0, gameLabel);
  await new Promise((r) => setTimeout(r, 120));
  await pickOption(1, envLabel);
  await new Promise((r) => setTimeout(r, 120));
}

describe('采样控制 游戏映射与联动', () => {
  it('挂载映射矩阵：label 三臂 + envs 直取/envMeta 回退/双缺 + 空名过滤', async () => {
    renderPage();
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));

    // Open the game dropdown: three surviving items (the nameless one filtered by Boolean(gameId))
    await pickOption(0, 'Demo Game');
    // Demo Game picked; reopen to see the full option set
    await new Promise((r) => setTimeout(r, 300));
    fireEvent.mouseDown(selectAt(0));
    const dropdown = await waitFor(() => {
      const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
        (d) => !d.className.includes('ant-select-dropdown-hidden'),
      ) as HTMLElement;
      expect(visible).not.toBeUndefined();
      return visible;
    });
    const labels = Array.from(dropdown.querySelectorAll('.ant-select-item-option-content')).map(
      (o) => o.textContent,
    );
    expect(labels).toEqual(['Demo Game', '别名优先', 'plain']);
  });

  it('未选齐 canQuery 门：加载/保存 disabled；摘要缺省 + 全部允许 + 采样 100 绿 + 支付绿', async () => {
    renderPage();
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));

    expect(screen.getByRole('button', { name: /加\s*载/ })).toBeDisabled();
    expect(screen.getByRole('button', { name: /保\s*存/ })).toBeDisabled();

    // Summary defaults: the current dash-dash pair (FormattedMessage and the interpolation are sibling text nodes; assert
    // via the card body's aggregated text); events empty -> allow-all; sample 100 green; payments enabled green
    const body = document.querySelector('.ant-card-body') as HTMLElement;
    expect(body).toHaveTextContent('当前：- | -');
    expect(screen.getByText('全部允许').closest('.ant-tag')).not.toHaveClass('ant-tag-blue');
    expect(screen.getByText('100%').closest('.ant-tag')).toHaveClass('ant-tag-green');
    expect(screen.getByText('启用').closest('.ant-tag')).toHaveClass('ant-tag-green');
    expect(screen.getByText('允许上报')).toBeInTheDocument();
  });

  it('切游戏清空 env + envs 选项重建（envMeta 回退）', async () => {
    renderPage();
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));

    // Pick demo (envs direct: dev/prod) -> pick prod
    await selectGameEnv('Demo Game', 'prod');
    expect(screen.getByRole('button', { name: /加\s*载/ })).toBeEnabled();

    // Switch to the alias-first game (the envMeta fallback -> beta; empty-env entries and null items filtered)
    // -- the antd6 Select's picked value has an aria-live mirrored second DOM; assert via the env Select root's aggregated text
    await new Promise((r) => setTimeout(r, 300));
    await pickOption(0, '别名优先');
    await new Promise((r) => setTimeout(r, 120));
    await pickOption(1, 'beta');
    await waitFor(() => expect(selectAt(1).textContent).toContain('beta'));

    // Switch to plain (envs both missing -> the selectedGame?.envs || [] right arm): env is already
    // cleared by the linkage + the env dropdown has no options + canQuery back to disabled
    await new Promise((r) => setTimeout(r, 300));
    await pickOption(0, 'plain');
    await new Promise((r) => setTimeout(r, 120));
    await waitFor(() => expect(screen.getByRole('button', { name: /加\s*载/ })).toBeDisabled());
    fireEvent.mouseDown(selectAt(1));
    const envDropdown = await waitFor(() => {
      const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
        (d) => !d.className.includes('ant-select-dropdown-hidden'),
      ) as HTMLElement;
      expect(visible).not.toBeUndefined();
      return visible;
    });
    expect(envDropdown.querySelectorAll('.ant-select-item-option')).toHaveLength(0);
  });
});

describe('采样控制 加载与保存', () => {
  it('加载主链：载荷 + 三归一（events/支付关/采样 50 gold）+ 摘要事件数', async () => {
    renderPage();
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));
    await selectGameEnv('Demo Game', 'prod');

    fireEvent.click(screen.getByRole('button', { name: /加\s*载/ }));
    await waitFor(() => expect(mFetch).toHaveBeenCalledWith({ gameId: 'demo', env: 'prod' }));

    // events 2 -> the event-count Tag; payments false -> the red disabled Tag + the disable-all-drop copy;
    // sample 50 → gold
    expect(await screen.findByText('· 事件数')).toBeInTheDocument();
    expect(screen.getByText('2').closest('.ant-tag')).toHaveClass('ant-tag-blue');
    expect(screen.getByText('禁用').closest('.ant-tag')).toHaveClass('ant-tag-red');
    expect(screen.getByText('禁用（全部丢弃）')).toBeInTheDocument();
    expect(screen.getByText('50%').closest('.ant-tag')).toHaveClass('ant-tag-gold');
  });

  it('加载缺省归一：{} → events [] / paymentsEnabled true / sampleGlobal 100；失败 → 加载失败', async () => {
    renderPage();
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));
    await selectGameEnv('Demo Game', 'prod');

    mFetch.mockResolvedValueOnce({} as never);
    fireEvent.click(screen.getByRole('button', { name: /加\s*载/ }));
    await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByText('允许上报')).toBeInTheDocument());
    expect(screen.getByText('100%').closest('.ant-tag')).toHaveClass('ant-tag-green');
    expect(screen.getByText('全部允许')).toBeInTheDocument();

    mFetch.mockRejectedValueOnce(new Error('down'));
    fireEvent.click(screen.getByRole('button', { name: /加\s*载/ }));
    expect(await screen.findByText('加载失败')).toBeInTheDocument();
  });

  it('保存主链：全字段落库 + 已保存；失败 → 权限文案', async () => {
    renderPage();
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));
    await selectGameEnv('Demo Game', 'prod');

    // Let the load settle first, then change sampling and payments; the save passes through the changed shape
    fireEvent.click(screen.getByRole('button', { name: /加\s*载/ }));
    await waitFor(() => expect(screen.getByText('50%')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('switch'));
    fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }));
    await waitFor(() =>
      expect(mSave).toHaveBeenCalledWith({
        gameId: 'demo',
        env: 'prod',
        events: ['e1', 'e2'],
        paymentsEnabled: true,
        sampleGlobal: 50,
      }),
    );
    expect(await screen.findByText('已保存')).toBeInTheDocument();

    mSave.mockRejectedValueOnce(new Error('denied'));
    fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }));
    expect(await screen.findByText('保存失败（需要 analytics:manage 权限）')).toBeInTheDocument();
  });
});

describe('采样控制 交互面', () => {
  it('采样 InputNumber：改 30 → gold 30%；清空 → 0', async () => {
    renderPage();
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));

    const input = document.querySelector('.ant-input-number input') as HTMLInputElement;
    fireEvent.change(input, { target: { value: '30' } });
    await waitFor(() =>
      expect(screen.getByText('30%').closest('.ant-tag')).toHaveClass('ant-tag-gold'),
    );

    // Clear -> onChange(null) -> Number(null || 0) -> 0
    fireEvent.change(input, { target: { value: '' } });
    await waitFor(() => expect(screen.getByText('0%')).toBeInTheDocument());
  });

  it('事件 tags Select：增 tag → 事件数 1；支付 Switch 切换双态文案', async () => {
    renderPage();
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));

    const tagsSelect = selectAt(2);
    const input = tagsSelect.querySelector('input') as HTMLInputElement;
    fireEvent.change(input, { target: { value: 'evt.click' } });
    fireEvent.keyDown(input, { key: 'Enter', code: 'Enter', keyCode: 13 });
    expect(await screen.findByText('· 事件数')).toBeInTheDocument();
    expect(screen.getByText('1').closest('.ant-tag')).toHaveClass('ant-tag-blue');

    fireEvent.click(screen.getByRole('switch'));
    expect(await screen.findByText('禁用（全部丢弃）')).toBeInTheDocument();
    expect(screen.getByText('禁用').closest('.ant-tag')).toHaveClass('ant-tag-red');
  });
});
