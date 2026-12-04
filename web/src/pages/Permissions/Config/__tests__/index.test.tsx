/** Permissions/Config regression and main-path coverage.
 *
 * Regression points (fixed this round; must stay guarded):
 * 1. the decorative no-op search button is gone; Input onChange filters
 *    in real time (controlled state);
 * 2. search takes effect across both the permission-domain overview and
 *    permission-detail tabs.
 *
 * Other main paths: the four tabs (the domains table / the details
 * collapse panel / the matrix stat cards / the security static
 * policies) rendering and the filter degradation (no matches). */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import ConfigPage from '../index';

// 25 permission domains render in full + the permission-detail collapse panel; under full parallel load this used to hit the default 5s
// timeout (always green in isolation) -- relaxed to a case-level budget, same as heavy suites like Ops/Jobs.
jest.setTimeout(20000);

const ALL_DOMAINS = 25;
const PAGE_SIZE = 10;

function tableRows(): number {
  return document.querySelectorAll('.ant-table-row').length;
}

function searchInput(): HTMLInputElement {
  return screen.getAllByPlaceholderText('搜索权限域或权限')[0] as HTMLInputElement;
}

describe('Permissions/Config', () => {
  it('默认渲染权限域总览：标题、统计文本与表格（首页 10 行）', async () => {
    render(<ConfigPage />);
    expect(screen.getByText('权限配置管理')).toBeInTheDocument();
    expect(
      screen.getAllByText(
        (_content, element) => element?.textContent?.includes('个权限域') ?? false,
      ).length,
    ).toBeGreaterThan(0);
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
    expect(screen.getByText('system:*')).toBeInTheDocument();
    expect(screen.getByText('user:*')).toBeInTheDocument();
  });

  it('搜索按权限域关键字实时过滤（受控 state）', async () => {
    render(<ConfigPage />);
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
    fireEvent.change(searchInput(), { target: { value: 'system' } });
    // matches the domains whose domain/description/permissions contain system (cross-domain matching)
    await waitFor(() => expect(tableRows()).toBeLessThan(PAGE_SIZE));
    expect(screen.getByText('system:*')).toBeInTheDocument();
    expect(screen.queryByText('user:*')).not.toBeInTheDocument();
    // clearing restores the full set
    fireEvent.change(searchInput(), { target: { value: '' } });
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
  });

  it('搜索按权限名过滤且大小写不敏感', async () => {
    render(<ConfigPage />);
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
    fireEvent.change(searchInput(), { target: { value: 'SYSTEM:RESTART' } });
    await waitFor(() => expect(tableRows()).toBe(1));
    expect(screen.getByText('system:*')).toBeInTheDocument();
  });

  it('搜索按描述过滤', async () => {
    render(<ConfigPage />);
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
    fireEvent.change(searchInput(), { target: { value: '用户管理权限' } });
    await waitFor(() => expect(tableRows()).toBe(1));
    expect(screen.getByText('user:*')).toBeInTheDocument();
  });

  it('无匹配时列表为空', async () => {
    render(<ConfigPage />);
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
    fireEvent.change(searchInput(), { target: { value: '不存在的权限域zzz' } });
    await waitFor(() => expect(tableRows()).toBe(0));
  });

  it('权限详情 Tab：折叠面板渲染，展开显示权限 Tag 与说明；搜索同样生效', async () => {
    render(<ConfigPage />);
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
    fireEvent.click(screen.getByRole('tab', { name: '权限详情' }));
    const headers = document.querySelectorAll('.ant-collapse-header');
    expect(headers.length).toBe(ALL_DOMAINS);
    // expand the first panel: the permission Tags and their descriptions
    fireEvent.click(headers[0]);
    await screen.findByText('system:config');
    expect(
      screen.getAllByText(
        (_content, element) => element?.textContent?.includes('个具体权限') ?? false,
      ).length,
    ).toBeGreaterThan(0);
    // search is shared on the details tab: after filtering, only matching domains remain in the collapse panel
    fireEvent.change(searchInput(), { target: { value: 'system:restart' } });
    await waitFor(() => expect(document.querySelectorAll('.ant-collapse-header').length).toBe(1));
    fireEvent.change(searchInput(), { target: { value: '' } });
    await waitFor(() =>
      expect(document.querySelectorAll('.ant-collapse-header').length).toBe(ALL_DOMAINS),
    );
  });

  it('权限矩阵 Tab：域卡片渲染，超过 5 个权限显示 +N 溢出标记', async () => {
    render(<ConfigPage />);
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
    fireEvent.click(screen.getByRole('tab', { name: '权限矩阵' }));
    expect(screen.getByText('权限域统计')).toBeInTheDocument();
    // the system domain's 6 permissions: the first 5 Tags + a '+1' overflow
    expect(screen.getAllByText('system:config').length).toBeGreaterThan(0);
    expect(screen.getAllByText('+1').length).toBeGreaterThan(0);
  });

  it('安全配置 Tab：安全原则与高风险权限说明渲染', async () => {
    render(<ConfigPage />);
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
    fireEvent.click(screen.getByRole('tab', { name: '安全配置' }));
    expect(screen.getByText('最小权限原则')).toBeInTheDocument();
    expect(screen.getByText('权限分离')).toBeInTheDocument();
    expect(screen.getByText('定期审查')).toBeInTheDocument();
    expect(screen.getByText('审计记录')).toBeInTheDocument();
    expect(screen.getByText('以下权限需要特别注意')).toBeInTheDocument();
    expect(screen.getByText('超级权限，拥有所有系统权限')).toBeInTheDocument();
  });

  it('权限详情 Tab 的搜索框（第二个 Input 实例）同样受控过滤', async () => {
    render(<ConfigPage />);
    await waitFor(() => expect(tableRows()).toBe(PAGE_SIZE));
    fireEvent.click(screen.getByRole('tab', { name: '权限详情' }));
    await waitFor(() =>
      expect(document.querySelectorAll('.ant-collapse-header').length).toBe(ALL_DOMAINS),
    );

    // the two tabs' search boxes share the searchText state but are separate Input onChange instances:
    // [0] is the domain overview's, [1] is the input inside the details panel
    const detailInput = screen.getAllByPlaceholderText('搜索权限域或权限')[1] as HTMLInputElement;
    fireEvent.change(detailInput, { target: { value: 'system:restart' } });
    await waitFor(() => expect(document.querySelectorAll('.ant-collapse-header').length).toBe(1));
    // clearing restores the full set
    fireEvent.change(detailInput, { target: { value: '' } });
    await waitFor(() =>
      expect(document.querySelectorAll('.ant-collapse-header').length).toBe(ALL_DOMAINS),
    );
  });
});
