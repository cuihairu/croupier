import { getIntl } from '@umijs/max';
import type { PageSpecDraftSummary, PageType } from '@/types/dashboard';

/** Shared page-workbench helpers (used by the list columns / version history / change chain alike). */

// Display labels resolve through getIntl (helpers have no component context; switching the language via SelectLang refreshes the
// whole page and they re-resolve; precedent: services/api/bugs.ts); the PageType enum values are a logic contract and stay fixed
const intl = getIntl();

export function statusColor(status: PageSpecDraftSummary['status']) {
  if (status === 'published') return 'green';
  if (status === 'archived') return 'default';
  return 'blue';
}

export function formatDate(value?: string): string {
  if (!value) return '-';
  const time = new Date(value);
  return Number.isNaN(time.getTime()) ? value : time.toLocaleString();
}

export function pageTypeLabel(type: PageType): string {
  switch (type) {
    case 'resource':
      return intl.formatMessage({
        id: 'pages.pageStudio.studio.pageType.resource',
        defaultMessage: '资源页面',
      });
    case 'operation':
      return intl.formatMessage({
        id: 'pages.pageStudio.studio.pageType.operation',
        defaultMessage: '操作页面',
      });
    case 'task':
      return intl.formatMessage({
        id: 'pages.pageStudio.studio.pageType.task',
        defaultMessage: '任务页面',
      });
    case 'report':
      return intl.formatMessage({
        id: 'pages.pageStudio.studio.pageType.report',
        defaultMessage: '报表页面',
      });
    default:
      return type;
  }
}

/** The URL ?focus= parameter: focuses the given page when entering the workbench (the ProposalInbox linkage). */
export function currentFocusPageKey(): string {
  if (typeof window === 'undefined') {
    return '';
  }
  return new URLSearchParams(window.location.search).get('focus') || '';
}

/** The URL ?mount=1 parameter: together with focus, opens that page's mount-menu dialog automatically after entering the workbench. */
export function currentMountFlag(): boolean {
  if (typeof window === 'undefined') {
    return false;
  }
  return new URLSearchParams(window.location.search).get('mount') === '1';
}

/** Clears the mount parameter after consuming it once, so a refresh/back never reopens the mount dialog. */
export function clearMountParam(): void {
  if (typeof window === 'undefined') {
    return;
  }
  const url = new URL(window.location.href);
  if (!url.searchParams.has('mount')) {
    return;
  }
  url.searchParams.delete('mount');
  window.history.replaceState(null, '', `${url.pathname}${url.search}${url.hash}`);
}
