/*
 * Functions/SdkDistribution instance-metadata (the BUG-028 follow-up
 * feature) regression test
 *
 * User metadata declared at provider registration (say serverId=s1) must:
 * 1. render as k=v tags in the instance-detail table (more than 3
 *    collapse into +N with a Tooltip summary);
 * 2. participate in instance search -- pasting a metadata value ("s1")
 *    directly, or a key name / the whole pair, all hit;
 * 3. #2: metadata filtering goes through the server-side aggregate
 *    dropdown (meta-options), not derivable from the filtered list.
 */
import React from 'react';
import { act, configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import SdkDistributionPage from '../index';
import { setScope } from '@/stores/scope';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/sdkStats', () => ({
  fetchSdkStats: jest.fn(),
  fetchProviderMetaOptions: jest.fn(),
}));
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { id: string; defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, v);
      }
      return text;
    },
  }),
}));

const { fetchSdkStats, fetchProviderMetaOptions } = jest.requireMock('@/services/api/sdkStats') as {
  fetchSdkStats: jest.Mock;
  fetchProviderMetaOptions: jest.Mock;
};

// #2: the meta-options aggregate (key -> value -> instance count), server-scoped
const META_OPTIONS = [
  { key: 'serverId', values: [{ value: 's1', count: 1 }] },
  { key: 'pod', values: [{ value: 'game-7c4d', count: 1 }] },
];

const INSTANCES = [
  {
    providerId: 'game-demo',
    agentId: 'agent-1',
    gameId: 'default',
    env: 'dev',
    sdkLanguage: 'go',
    sdkVersion: '1.4.0',
    sdkName: 'croupier-go-sdk',
    metadata: { serverId: 's1', pod: 'game-7c4d', region: 'cn-north', extra: 'x' },
    firstSeenUnix: 1788900000,
    lastSeenUnix: 1789000000,
  },
  {
    providerId: 'prom-adapter',
    agentId: 'agent-2',
    gameId: 'default',
    env: 'dev',
    sdkLanguage: 'js',
    sdkVersion: '1.5.0',
    metadata: undefined,
    // after the server's zero-value normalization fallback, firstSeen===lastSeen (the old snapshot has no registration time)
    firstSeenUnix: 1789000001,
    lastSeenUnix: 1789000001,
  },
];

const renderPage = () =>
  render(
    <App>
      <ConfigProvider>
        <SdkDistributionPage />
      </ConfigProvider>
    </App>,
  );

beforeEach(() => {
  jest.clearAllMocks();
  act(() => setScope({ gameId: 'default', env: 'dev' }));
  fetchSdkStats.mockResolvedValue({
    totalInstances: INSTANCES.length,
    languages: [
      { language: 'go', count: 1, versions: [{ version: '1.4.0', count: 1 }] },
      { language: 'js', count: 1, versions: [{ version: '1.5.0', count: 1 }] },
    ],
    instances: INSTANCES,
  });
  fetchProviderMetaOptions.mockResolvedValue(META_OPTIONS);
});

describe('SdkDistribution 实例元数据', () => {
  it('渲染元数据 k=v 标签，超过 3 个折叠为 +N', async () => {
    renderPage();
    await screen.findByText('game-demo');

    expect(screen.getByText('serverId=s1')).toBeInTheDocument();
    expect(screen.getByText('pod=game-7c4d')).toBeInTheDocument();
    expect(screen.getByText('region=cn-north')).toBeInTheDocument();
    // the 4th key collapses into +N instead of rendering separately
    expect(screen.getByText('+1')).toBeInTheDocument();
    expect(screen.queryByText('extra=x')).not.toBeInTheDocument();
    // instances without metadata show the placeholder
    expect(screen.getByText('prom-adapter')).toBeInTheDocument();
  });

  // #38: SDK instances are isolated by game (the server filters by X-Game-ID/X-Env),
  // so after switching games in the top bar the page must re-fetch, or the list stays on the old game.
  it('切换全局游戏 scope 后重新拉取 sdk-stats', async () => {
    renderPage();
    await screen.findByText('game-demo');
    const before = fetchSdkStats.mock.calls.length;

    act(() => setScope({ gameId: 'other-game', env: 'prod' }));
    await waitFor(() => expect(fetchSdkStats).toHaveBeenCalledTimes(before + 1));
  });

  it('搜索元数据值可直接命中实例', async () => {
    renderPage();
    await screen.findByText('game-demo');

    const input = screen.getByPlaceholderText('搜索 provider / agent / 版本 / 元数据…');
    fireEvent.change(input, { target: { value: 's1' } });
    // Input.Search's Enter triggers onSearch (antd v6's search button class names are unstable; Enter is equivalent)
    fireEvent.keyDown(input, { key: 'Enter' });

    await waitFor(() => {
      expect(screen.getByText('game-demo')).toBeInTheDocument();
      expect(screen.queryByText('prom-adapter')).not.toBeInTheDocument();
    });
  });

  // #44: the registration-time column -- process-window semantics (an online session's in-memory state, counting from zero after restart);
  // comparing against last-active distinguishes how long the instance has lived from merely being unresponsive.
  it('注册时间列：firstSeenUnix 渲染为可悬停时间（含零值归一回退）', async () => {
    renderPage();
    await screen.findByText('game-demo');

    expect(screen.getByText('注册时间')).toBeInTheDocument();
    // instance 1's registration time renders independently; instance 2 is the fallback firstSeen===lastSeen,
    // the same moment appearing in both the registration-time and last-active columns -> duplicated text, so use *AllBy*
    expect(screen.getByText(new Date(1788900000 * 1000).toLocaleTimeString())).toBeInTheDocument();
    expect(screen.getAllByText(new Date(1789000001 * 1000).toLocaleTimeString()).length).toBe(2);
  });
});

describe('SdkDistribution 元数据过滤下拉（#2）', () => {
  const openKeySelect = async () => {
    renderPage();
    await screen.findByText('game-demo');
    const comboboxes = screen.getAllByRole('combobox');
    fireEvent.mouseDown(comboboxes[0]);
    await waitFor(() => {
      expect(screen.getByTitle('serverId (1)')).toBeInTheDocument();
    });
  };

  it('键下拉选项来自服务端 meta-options 聚合（含实例数 count）', async () => {
    await openKeySelect();
    expect(screen.getByTitle('pod (1)')).toBeInTheDocument();
    expect(screen.queryByTitle('不存在的键 (1)')).not.toBeInTheDocument();
    expect(fetchProviderMetaOptions).toHaveBeenCalled();
  });

  it('选键后以 metaKey 走服务端过滤并重拉；值下拉选项跟随所选键', async () => {
    await openKeySelect();
    fireEvent.click(screen.getByTitle('serverId (1)'));

    await waitFor(() => {
      expect(fetchSdkStats).toHaveBeenLastCalledWith({ metaKey: 'serverId', metaValue: undefined });
    });

    // the value dropdown follows the chosen key (after the epoch re-fetch it holds only that key's values)
    const comboboxes = screen.getAllByRole('combobox');
    fireEvent.mouseDown(comboboxes[1]);
    await waitFor(() => {
      expect(screen.getByTitle('s1 (1)')).toBeInTheDocument();
    });
    expect(screen.queryByTitle('game-7c4d (1)')).not.toBeInTheDocument();

    fireEvent.click(screen.getByTitle('s1 (1)'));
    await waitFor(() => {
      expect(fetchSdkStats).toHaveBeenLastCalledWith({ metaKey: 'serverId', metaValue: 's1' });
    });
  });
});
