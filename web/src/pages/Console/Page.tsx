/**
 * Console/Page - runtime console page renderer
 *
 * Uses PageRenderer to render published PageSpec pages.
 * Route: /console/:categoryKey/:pageKey
 */

import { FormattedMessage, useParams, history, useIntl } from '@umijs/max';
import { Alert, Button, Result, Space, Spin, Tag, Typography } from 'antd';
import { PageContainer } from '@ant-design/pro-components';
import { useEffect, useState } from 'react';
import PageRenderer from '@/components/PageRenderer';
import { extractErrorMessage } from '@/utils/errors';
import SelectorSyncReportModal from '@/components/SelectorSync/SelectorSyncReportModal';
import {
  cancelTask,
  executePageBinding,
  getConsoleMenu,
  getPublishedPage,
  queryApprovalStatus,
  queryTaskStatus,
} from '@/services/console';
import type { ConsoleMenuSpec, PublishedPageSpec } from '@/types/dashboard';
import {
  buildConsolePagePath,
  resolveConsolePageCanonicalPath,
  resolveLocalizedText,
  resolveMenuItemTitle,
} from '@/utils/consoleMenu';
import { humanizeFieldKey } from '@/utils/humanize';
import { getScope, subscribeScope } from '@/stores/scope';

export default function ConsolePage() {
  const params = useParams<{ categoryKey?: string; pageKey: string }>();
  const categoryKey = decodeURIComponent(params?.categoryKey || '');
  const pageKey = decodeURIComponent(params?.pageKey || '');
  const intl = useIntl();

  const [page, setPage] = useState<PublishedPageSpec | null>(null);
  const [menu, setMenu] = useState<ConsoleMenuSpec | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string>('');
  const [errorCode, setErrorCode] = useState<string>('');
  const [syncOpen, setSyncOpen] = useState(false);
  // The canonical path takes the menu tree as the sole arbiter: the URL segment is the mounted menu key,
  // no longer read from the published PageSpec's category.key (the canonical source after menu management took over).
  const canonicalPath = resolveConsolePageCanonicalPath(menu, pageKey);
  const currentPath = categoryKey
    ? buildConsolePagePath(categoryKey, pageKey)
    : `/console/${encodeURIComponent(pageKey)}`;
  const shouldRedirect = canonicalPath !== '' && canonicalPath !== currentPath;

  useEffect(() => {
    let mounted = true;
    // The menu tree serves canonical arbitration; failure does not block page rendering (just skip the redirect)
    getConsoleMenu()
      .then((data) => {
        if (mounted) setMenu(data);
      })
      .catch(() => {
        if (mounted) setMenu(null);
      });
    return () => {
      mounted = false;
    };
  }, []);

  useEffect(() => {
    if (!pageKey) return;

    let mounted = true;
    const loadPage = async () => {
      setLoading(true);
      setError('');
      setErrorCode('');
      // Clear the old page immediately: when route params change the component does not remount —
      // a stale page would make the canonical redirect point at "the previous page", bouncing back any new page.
      setPage(null);

      try {
        const data = await getPublishedPage(pageKey);
        if (!mounted) return;
        setPage(data);
      } catch (err: unknown) {
        if (!mounted) return;
        // AUD-030: display copy does not surface the raw exception message — prefer the unified backend error body's message.
        setError(
          extractErrorMessage(
            err,
            intl.formatMessage({ id: 'app.request.error.default', defaultMessage: '请求失败' }),
          ),
        );

        // Error-code detection is judged on the raw exception (status code/keywords), decoupled from
        // display copy — the raw string is kept here only for logic decisions, not "surfaced" as display (AUD-030 boundary).
        const raw = err instanceof Error ? err.message : String(err);
        if (raw.includes('404') || raw.includes('not found')) {
          setErrorCode('not_found');
        } else if (raw.includes('403') || raw.includes('forbidden')) {
          setErrorCode('forbidden');
        } else {
          setErrorCode('error');
        }
      } finally {
        if (mounted) setLoading(false);
      }
    };

    loadPage();
    return () => {
      mounted = false;
    };
  }, [pageKey]);

  useEffect(() => {
    if (!shouldRedirect) return;
    // canonical depends only on the menu tree and pageKey (independent of page data): after pageKey
    // switches, the new canonical is available immediately — there is no window where "the old page
    // bounces the new one back".
    history.replace(canonicalPath);
  }, [canonicalPath, shouldRedirect]);

  // Reload the published page after a scope switch: the old scope's data and menu must be invalidated immediately.
  useEffect(() => {
    // Full page refresh only when the scope actually changed (game/env either one changes);
    // equal-value emits (the login flow calls setScope twice) must not trigger a reload loop.
    let last = JSON.stringify(getScope());
    const unsubscribe = subscribeScope((next) => {
      const serialized = JSON.stringify(next);
      if (serialized === last) return;
      last = serialized;
      window.location.reload();
    });
    return unsubscribe;
  }, []);

  // Breadcrumb category key: the URL segment is the mounted menu key (menu-management driven)
  const breadcrumbCategoryKey = categoryKey;
  // Page title: resolve the published PageSpec's LocalizedText by current locale;
  // when the page is not ready, fall back to a humanized pageKey (a raw key reads poorly as a title)
  const pageTitle = resolveLocalizedText(page?.title, intl.locale, humanizeFieldKey(pageKey));
  // Breadcrumb category title: the LocalizedText delivered by the menu tree wins; the humanized menu
  // key is only a fallback when the menu tree is not ready / the key is not mounted (exposing a raw
  // key in the breadcrumb is a cosmetic defect)
  const breadcrumbCategoryTitle = resolveMenuItemTitle(
    menu,
    breadcrumbCategoryKey,
    intl.locale,
    humanizeFieldKey(breadcrumbCategoryKey),
  );
  // Page subtitle: localized description; not rendered when absent (a raw pageKey never enters the display surface)
  const pageSubtitle = page?.description
    ? resolveLocalizedText(page.description, intl.locale, '') || undefined
    : undefined;

  // 404 state
  if (!loading && errorCode === 'not_found') {
    return (
      <PageContainer
        title={intl.formatMessage({
          id: 'pages.console.page.notFound.title',
          defaultMessage: '页面不存在',
        })}
      >
        <Result
          status="404"
          title={intl.formatMessage({
            id: 'pages.console.page.notFound.title',
            defaultMessage: '页面不存在',
          })}
          subTitle={intl.formatMessage(
            {
              id: 'pages.console.page.notFound.subtitle',
              defaultMessage: '已发布页面 "{pageKey}" 未找到',
            },
            { pageKey },
          )}
          extra={
            <Button type="primary" onClick={() => history.push('/console')}>
              <FormattedMessage id="pages.console.page.backToConsole" defaultMessage="返回控制台" />
            </Button>
          }
        />
      </PageContainer>
    );
  }

  // 403 state
  if (!loading && errorCode === 'forbidden') {
    return (
      <PageContainer
        title={intl.formatMessage({
          id: 'pages.console.page.forbidden.title',
          defaultMessage: '无权限',
        })}
      >
        <Result
          status="403"
          title={intl.formatMessage({
            id: 'pages.console.page.forbidden.resultTitle',
            defaultMessage: '无访问权限',
          })}
          subTitle={intl.formatMessage({
            id: 'pages.console.page.forbidden.subtitle',
            defaultMessage: '您没有权限访问此页面',
          })}
          extra={
            <Button type="primary" onClick={() => history.push('/console')}>
              <FormattedMessage id="pages.console.page.backToConsole" defaultMessage="返回控制台" />
            </Button>
          }
        />
      </PageContainer>
    );
  }

  // Loading state
  if (loading) {
    return (
      <PageContainer
        title={intl.formatMessage({
          id: 'pages.console.page.loading.title',
          defaultMessage: '加载中...',
        })}
      >
        <div style={{ textAlign: 'center', padding: '100px 0' }}>
          <Spin
            size="large"
            description={intl.formatMessage({
              id: 'pages.console.page.loading.spin',
              defaultMessage: '加载页面中...',
            })}
          />
        </div>
      </PageContainer>
    );
  }

  // Error state
  if (error) {
    return (
      <PageContainer
        title={intl.formatMessage({
          id: 'pages.console.page.error.title',
          defaultMessage: '加载失败',
        })}
      >
        <Result
          status="error"
          title={intl.formatMessage({
            id: 'pages.console.page.error.title',
            defaultMessage: '加载失败',
          })}
          subTitle={error}
          extra={[
            <Button key="retry" type="primary" onClick={() => window.location.reload()}>
              <FormattedMessage id="pages.console.page.error.retry" defaultMessage="重试" />
            </Button>,
            <Button key="back" onClick={() => history.push('/console')}>
              <FormattedMessage id="pages.console.page.backToConsole" defaultMessage="返回控制台" />
            </Button>,
          ]}
        />
      </PageContainer>
    );
  }

  if (shouldRedirect) {
    return (
      <PageContainer
        title={intl.formatMessage({
          id: 'pages.console.page.redirecting.title',
          defaultMessage: '正在跳转...',
        })}
      >
        <div style={{ textAlign: 'center', padding: '100px 0' }}>
          <Spin
            size="large"
            description={intl.formatMessage({
              id: 'pages.console.page.redirecting.spin',
              defaultMessage: '正在跳转到页面发布分类...',
            })}
          />
        </div>
      </PageContainer>
    );
  }

  // Render the page
  const bindingFreshness = page?.bindingFreshness || [];

  return (
    <PageContainer
      title={pageTitle}
      subTitle={pageSubtitle}
      breadcrumb={{
        items: [
          { title: intl.formatMessage({ id: 'menu.ControlConsole' }), href: '/console' },
          ...(breadcrumbCategoryKey
            ? [
                {
                  title: breadcrumbCategoryTitle,
                  href: `/console/${encodeURIComponent(breadcrumbCategoryKey)}`,
                },
              ]
            : []),
          { title: pageTitle },
        ],
      }}
    >
      {bindingFreshness.length > 0 ? (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16 }}
          title={intl.formatMessage({
            id: 'pages.console.page.staleAlert.message',
            defaultMessage: '页面绑定的函数契约已变化，执行已被阻断',
          })}
          description={
            <Space orientation="vertical" size={4}>
              {bindingFreshness.map((item) => (
                <Space key={`${item.bindingId}:${item.status}:${item.diagnostic.code}`} wrap>
                  <Tag color="red">{item.status}</Tag>
                  <Typography.Text code>{item.bindingId}</Typography.Text>
                  {item.functionId ? (
                    <Typography.Text code>{item.functionId}</Typography.Text>
                  ) : null}
                  <Typography.Text>{item.diagnostic.message}</Typography.Text>
                </Space>
              ))}
              <Space size={8} style={{ marginTop: 8 }} wrap>
                <Button
                  type="primary"
                  size="small"
                  onClick={() =>
                    history.push(`/functions/pages?focus=${encodeURIComponent(pageKey)}`)
                  }
                >
                  <FormattedMessage
                    id="pages.console.page.staleAlert.resolve"
                    defaultMessage="前往处理（diff / 合并 / 重新发布）"
                  />
                </Button>
                <Button
                  size="small"
                  onClick={() =>
                    // inbox=1: only let ProposalInbox locate the item (switch tab + row highlight),
                    // do not auto-open the editor — distinct from "Resolve".
                    history.push(`/functions/pages?focus=${encodeURIComponent(pageKey)}&inbox=1`)
                  }
                >
                  <FormattedMessage
                    id="pages.console.page.staleAlert.openInbox"
                    defaultMessage="打开 Proposal Inbox"
                  />
                </Button>
                <Button size="small" onClick={() => setSyncOpen(true)}>
                  <FormattedMessage
                    id="pages.console.page.staleAlert.syncSelectors"
                    defaultMessage="一键同步 Selector"
                  />
                </Button>
              </Space>
            </Space>
          }
        />
      ) : null}
      <SelectorSyncReportModal
        open={syncOpen}
        pageKey={pageKey}
        onClose={() => setSyncOpen(false)}
      />
      {page && (
        <PageRenderer
          pageSpec={page}
          onExecute={
            bindingFreshness.length > 0
              ? async () => {
                  throw new Error(
                    intl.formatMessage({
                      id: 'pages.console.page.staleBlocked',
                      defaultMessage:
                        '页面绑定的函数契约已变化，执行已被阻断；请同步 Selector 或重新发布后重试',
                    }),
                  );
                }
              : async (bindingId, context) => {
                  return executePageBinding(page.pageKey, bindingId, context);
                }
          }
          onQueryStatus={queryTaskStatus}
          onCancelTask={cancelTask}
          onQueryApprovalStatus={queryApprovalStatus}
        />
      )}
    </PageContainer>
  );
}
