/**
 * Console/index - operations console home page
 *
 * Reads published pages dynamically from ConsoleMenuSpec.
 * Routes: /console/home or /console/:categoryKey
 */

import { FormattedMessage, history, useAccess, useIntl, useParams } from '@umijs/max';
import { Alert, Button, Card, Empty, Space, Spin, Tag, Typography } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import { AppstoreOutlined, CheckCircleOutlined, FolderOutlined } from '@ant-design/icons';
import { getConsoleMenu, listPublishedPages } from '@/services/console';
import type { ConsoleMenuItem, ConsoleMenuSpec, PublishedPageSpec } from '@/types/dashboard';
import { localizedText } from '@/utils/localizedText';
import ConsoleWorkbench from './Workbench';

type ConsoleAccess = {
  canConsoleRead?: boolean;
  canPageRead?: boolean;
};

// findMenuItem recursively finds the node with the given key in the menu tree (menus can nest at arbitrary depth).
const findMenuItem = (items: ConsoleMenuItem[], key: string): ConsoleMenuItem | undefined => {
  for (const item of items) {
    if (item.key === key) return item;
    if (item.children?.length) {
      const found = findMenuItem(item.children, key);
      if (found) return found;
    }
  }
  return undefined;
};

/** Merged empty state (GUX-014): when all visible menus have no pages, one card replaces the
 * repeated "no pages under this menu yet" placeholder per menu, and distinguishes
 * "no published pages / pages not mounted to a menu".
 * Next steps are role-based: canPageRead → page workbench / menu management entry; operations role →
 * a contact-admin hint, with no privileged jump. */
function ConsoleEmptyState({
  pages,
  canManage,
}: {
  pages: PublishedPageSpec[];
  canManage: boolean;
}) {
  const mounted = pages.length > 0;
  return (
    <Card data-testid="console-empty-state">
      <Empty
        description={
          mounted ? (
            <FormattedMessage
              id="pages.console.home.empty.notMounted"
              defaultMessage="页面尚未挂载到菜单"
            />
          ) : (
            <FormattedMessage
              id="pages.console.home.empty.noPages"
              defaultMessage="暂无已发布页面"
            />
          )
        }
      >
        <Space orientation="vertical" size={8}>
          <Typography.Text type="secondary">
            {mounted ? (
              <FormattedMessage
                id="pages.console.home.empty.notMountedHint"
                defaultMessage="已发布 {count} 个页面，但还没有挂载到任何菜单；挂载后会显示在这里。"
                values={{ count: pages.length }}
              />
            ) : (
              <FormattedMessage
                id="pages.console.home.empty.noPagesHint"
                defaultMessage="菜单结构已就绪。页面在页面工作台发布并挂载到菜单后，会显示在这里。"
              />
            )}
          </Typography.Text>
          {canManage ? (
            <Space wrap size={[8, 8]}>
              {!mounted && (
                <Button type="primary" onClick={() => history.push('/functions/pages')}>
                  <FormattedMessage
                    id="pages.console.home.empty.goPages"
                    defaultMessage="去页面工作台"
                  />
                </Button>
              )}
              <Button
                type={mounted ? 'primary' : 'default'}
                onClick={() => history.push('/functions/menus')}
              >
                <FormattedMessage
                  id="pages.console.home.empty.goMenus"
                  defaultMessage="去菜单管理"
                />
              </Button>
            </Space>
          ) : (
            <Typography.Text type="secondary">
              <FormattedMessage
                id="pages.console.home.empty.contactAdmin"
                defaultMessage="如需启用页面，请联系管理员。"
              />
            </Typography.Text>
          )}
        </Space>
      </Empty>
    </Card>
  );
}

export default function ConsoleIndex() {
  const access = useAccess() as ConsoleAccess;
  const intl = useIntl();
  // The useIntl mock returns a new instance on every render; effects read messages through a ref,
  // keeping intl out of dependencies so it does not trigger repeated loading
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const params = useParams<{ categoryKey?: string }>();
  const categoryKey = decodeURIComponent(params?.categoryKey || '');

  const [loading, setLoading] = useState(true);
  const [menu, setMenu] = useState<ConsoleMenuSpec | null>(null);
  const [pages, setPages] = useState<PublishedPageSpec[]>([]);
  const [error, setError] = useState('');

  // Load menu and page data
  useEffect(() => {
    let mounted = true;

    const loadData = async () => {
      setLoading(true);
      setError('');

      try {
        const [menuData, pagesData] = await Promise.all([getConsoleMenu(), listPublishedPages()]);

        if (!mounted) return;
        setMenu(menuData);
        setPages(Array.isArray(pagesData) ? pagesData : []);
      } catch (err: unknown) {
        if (!mounted) return;
        setError(
          err instanceof Error
            ? err.message
            : intlRef.current.formatMessage({
                id: 'pages.console.home.error.loadConsoleFailed',
                defaultMessage: '加载控制台失败',
              }),
        );
      } finally {
        if (mounted) setLoading(false);
      }
    };

    loadData();
    return () => {
      mounted = false;
    };
  }, []);

  // Get the page category title
  const getCategoryTitle = (item: ConsoleMenuItem): string => {
    if (!item.title) return item.key;
    if (typeof item.title === 'string') return item.title;
    return item.title[intl.locale] || localizedText(item.title, intl.locale, item.key);
  };

  // Recursive menu tree lookup: a categoryKey route pointing at a sub-menu (at arbitrary depth) also resolves
  const visibleCategories = useMemo(() => {
    const items = menu?.items || [];
    if (!categoryKey) return items;
    const found = findMenuItem(items, categoryKey);
    return found ? [found] : [];
  }, [categoryKey, menu?.items]);

  const activeCategory = categoryKey ? visibleCategories[0] : undefined;
  const pagesByKey = useMemo(() => {
    const next = new Map<string, PublishedPageSpec>();
    pages.forEach((page) => next.set(page.pageKey, page));
    return next;
  }, [pages]);
  // GUX-014: when all visible menus have no pages, merge them into a single empty-state card (also applies
  // when the category view hits an empty menu; when categoryKey does not match, visibleCategories is empty
  // and the "menu does not exist" branch below is taken)
  const allVisibleEmpty =
    visibleCategories.length > 0 &&
    visibleCategories.every((category) => (category.children?.length || 0) === 0);

  const renderPageCard = (item: ConsoleMenuItem) => {
    const page = pagesByKey.get(item.key);
    const staleCount = page?.bindingFreshness?.length || 0;
    // Sub-menu group: a non-page node (not found in pagesByKey and carrying children) renders as a group card;
    // clicking navigates to the categoryKey page of that sub-menu
    const isMenuGroup = !page && (item.children?.length || 0) > 0;
    return (
      <Card
        key={item.key}
        hoverable
        size="small"
        style={{ width: 280 }}
        onClick={() => history.push(item.path)}
      >
        <Card.Meta
          avatar={
            <div
              style={{
                width: 40,
                height: 40,
                borderRadius: 12,
                display: 'grid',
                placeItems: 'center',
                background: isMenuGroup
                  ? 'linear-gradient(135deg, var(--brand-3) 0%, var(--brand-2) 100%)'
                  : 'linear-gradient(135deg, var(--brand-2) 0%, var(--rose-1) 100%)',
                color: '#fff',
              }}
            >
              {isMenuGroup ? (
                <FolderOutlined style={{ fontSize: 18 }} />
              ) : (
                <AppstoreOutlined style={{ fontSize: 18 }} />
              )}
            </div>
          }
          title={
            <Space wrap size={[8, 8]}>
              <Typography.Text strong>
                {localizedText(item.title, intl.locale, item.key)}
              </Typography.Text>
              {isMenuGroup ? (
                <Tag color="purple">
                  <FormattedMessage
                    id="pages.console.home.tag.menuGroup"
                    defaultMessage="菜单组 · {count} 项"
                    values={{ count: item.children?.length || 0 }}
                  />
                </Tag>
              ) : staleCount > 0 ? (
                <Tag color="error">
                  <FormattedMessage
                    id="pages.console.home.tag.stale"
                    defaultMessage="契约失效 {count}"
                    values={{ count: staleCount }}
                  />
                </Tag>
              ) : (
                <Tag color="success" icon={<CheckCircleOutlined />}>
                  <FormattedMessage id="pages.console.home.tag.published" defaultMessage="已发布" />
                </Tag>
              )}
            </Space>
          }
          description={
            <Typography.Text code style={{ fontSize: 12 }}>
              {item.key}
            </Typography.Text>
          }
        />
      </Card>
    );
  };

  // Permission check
  if (!access?.canConsoleRead) {
    return (
      <Card>
        <Typography.Title level={4}>
          {intl.formatMessage({
            id: 'pages.console.home.permission.title',
            defaultMessage: '权限受限',
          })}
        </Typography.Title>
        <Typography.Text>
          {intl.formatMessage({
            id: 'pages.console.home.permission.deniedText',
            defaultMessage: '你没有查看运行控制台的权限。',
          })}
        </Typography.Text>
      </Card>
    );
  }

  // Loading
  if (loading) {
    return (
      <div style={{ textAlign: 'center', padding: '100px 0' }}>
        <Spin
          size="large"
          description={intl.formatMessage({
            id: 'pages.console.home.loading',
            defaultMessage: '加载控制台...',
          })}
        />
      </div>
    );
  }

  // Error state
  if (error) {
    return (
      <Card>
        <Alert
          type="error"
          title={intl.formatMessage({
            id: 'pages.console.home.error.load',
            defaultMessage: '加载失败',
          })}
          description={error}
          showIcon
        />
      </Card>
    );
  }

  // Page title
  const pageTitle = categoryKey
    ? intl.formatMessage(
        {
          id: 'pages.console.home.title.category',
          defaultMessage: '运行控制台 / {category}',
        },
        { category: activeCategory ? getCategoryTitle(activeCategory) : categoryKey },
      )
    : intl.formatMessage({ id: 'pages.console.home.title.root', defaultMessage: '运行控制台' });

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      {/* Operations workbench (GUX-003): only the home page shows to-dos / anomalies / recent handling / quick entries;
          category pages (categoryKey) stay as pure page navigation */}
      {!categoryKey && <ConsoleWorkbench pages={pages} />}

      {/* Overview */}
      <Card>
        <Space orientation="vertical" size={8}>
          <Typography.Title level={4} style={{ margin: 0 }}>
            {pageTitle}
          </Typography.Title>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.console.home.description',
              defaultMessage:
                '运行控制台的导航由菜单管理（menu_items）驱动：菜单节点分组展示，挂载到菜单且已发布的页面才会出现在这里。',
            })}
          </Typography.Text>
          <Space wrap size={[8, 8]}>
            <Tag color="blue">
              <FormattedMessage
                id="pages.console.home.tag.pages"
                defaultMessage="已发布 {count} 个页面"
                values={{ count: pages.length }}
              />
            </Tag>
            {menu?.items && (
              <Tag color="green">
                <FormattedMessage
                  id="pages.console.home.tag.categories"
                  defaultMessage="{count} 个菜单"
                  values={{ count: menu.items.length }}
                />
              </Tag>
            )}
          </Space>
        </Space>
      </Card>

      {/* Category list */}
      {menu?.items && menu.items.length > 0 ? (
        allVisibleEmpty ? (
          // GUX-014: all visible menus have no pages → one merged empty-state card (distinguishes no published pages / not mounted)
          <ConsoleEmptyState pages={pages} canManage={Boolean(access.canPageRead)} />
        ) : (
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            {visibleCategories.map((category) => (
              <Card
                key={category.key}
                title={
                  <Space wrap size={[8, 8]}>
                    <AppstoreOutlined />
                    {/* GUX-015: no longer shows the internal key code string side by side; menus without a title
                        fall back to the key per the existing fallback logic (getCategoryTitle), appearing only once */}
                    <span>{getCategoryTitle(category)}</span>
                  </Space>
                }
              >
                {category.children && category.children.length > 0 ? (
                  <Space wrap size={[12, 12]}>
                    {category.children.map(renderPageCard)}
                  </Space>
                ) : (
                  // Keep the per-menu placeholder when some menus have pages (here the placeholder conveys that
                  // the menu exists, and does not amount to a screen full of repeated empty cards)
                  <Typography.Text type="secondary">
                    <FormattedMessage
                      id="pages.console.home.empty.category"
                      defaultMessage="该菜单下暂无页面"
                    />
                  </Typography.Text>
                )}
              </Card>
            ))}
            {categoryKey && visibleCategories.length === 0 ? (
              // GUX-014: the menu the link points to does not exist (distinct from the merged empty state for "menu exists but has no pages")
              <Card data-testid="console-menu-missing">
                <Empty
                  description={
                    <FormattedMessage
                      id="pages.console.home.empty.menuMissing"
                      defaultMessage="菜单不存在或未发布"
                    />
                  }
                >
                  <Space orientation="vertical" size={8}>
                    <Typography.Text type="secondary">
                      <FormattedMessage
                        id="pages.console.home.empty.menuMissingHint"
                        defaultMessage="链接指向的菜单可能已被删除、尚未创建，或没有已发布页面。"
                      />
                    </Typography.Text>
                    <Button onClick={() => history.push('/console/home')}>
                      <FormattedMessage
                        id="pages.console.home.empty.backHome"
                        defaultMessage="返回控制台首页"
                      />
                    </Button>
                  </Space>
                </Empty>
              </Card>
            ) : null}
          </Space>
        )
      ) : (
        <Card>
          <Empty
            description={intl.formatMessage({
              id: 'pages.console.home.empty.pages',
              defaultMessage: '暂无菜单',
            })}
          >
            <Space orientation="vertical" size={8}>
              <Typography.Text type="secondary">
                <FormattedMessage
                  id="pages.console.home.empty.hint"
                  defaultMessage="请先在菜单管理中创建菜单并挂载已发布页面（页面工作台发布），然后在这里查看。"
                />
              </Typography.Text>
              {access.canPageRead ? (
                <Button type="primary" onClick={() => history.push('/functions/menus')}>
                  <FormattedMessage
                    id="pages.console.home.empty.goMenus"
                    defaultMessage="去菜单管理"
                  />
                </Button>
              ) : (
                <Typography.Text type="secondary">
                  <FormattedMessage
                    id="pages.console.home.empty.contactAdmin"
                    defaultMessage="如需启用页面，请联系管理员。"
                  />
                </Typography.Text>
              )}
            </Space>
          </Empty>
        </Card>
      )}
    </Space>
  );
}
