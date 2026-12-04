import React, { useCallback, useEffect, useState } from 'react';
import { history, useAccess, useIntl } from '@umijs/max';
import { App, Button, Card, Empty, Spin } from 'antd';
import { createStyles } from 'antd-style';
import { PlusOutlined } from '@ant-design/icons';
import { PageContainer } from '@ant-design/pro-components';
import {
  createMenu,
  deleteMenu,
  listMenus,
  updateMenu,
  updateMenuSort,
  type MenuItem,
} from '@/services/api/menu';
import { useScopeReload } from '@/hooks/useScopeReload';
import { listPageDrafts } from '@/services/api/pages';
import MenuForm, { type MenuFormValues } from './MenuForm';
import MenuTree, { type MenuMountedPage } from './MenuTree';
import { type SortUpdate } from './sortUtils';

// #7: menu-tree row spacing. The antd Tree default row height is 24px with zero row gaps; this page's node titles carry
// tags/action buttons (naturally taller content), so adjacent rows visually stick together at the default density. Row nodes
// get vertical padding for breathing room; the indent unit grows with the row so the showLine guides stay
// unbroken. The styles live on the page layer (index) instead of the MenuTree component, avoiding coupling with parallel changes.
const useStyles = createStyles(({ token }) => ({
  treeSpacing: {
    '.ant-tree-treenode': {
      paddingBlock: 4,
      borderRadius: token.borderRadius,
    },
    '.ant-tree-node-content-wrapper': {
      lineHeight: '26px',
    },
  },
}));

/** The page-draft fetch cap the mount-page mapping needs.
 *
 * The menu tree must fetch drafts over the largest window in one shot to get the "menu node <-> mounted page"
 * association; the value aligns with the server's hard cap (maxPageDraftPageSize=200 in internal/api/page/dto.go --
 * anything above is clamped server-side, so raising it further is meaningless).
 *
 * Known boundary: when drafts in scope exceed this cap, the overflowing menuId associations never reach the mount
 * selector -- a silent gap. It does not trigger at "tens" of pages; if in-scope drafts can grow to hundreds, switch to
 * the server querying directly by menuId or fetching all pages, rather than raising this cap.
 */
const ALL_DRAFTS_PAGE_SIZE = 200;

/** MenuManagement page: tree view + create/edit/delete + drag sorting. */
export default function MenuManagementPage() {
  const intl = useIntl();
  const { message } = App.useApp();
  const { styles } = useStyles();
  const access = useAccess?.() || {};
  const canManage = Boolean(access.canMenuManage);

  const [items, setItems] = useState<MenuItem[]>([]);
  const [pages, setPages] = useState<MenuMountedPage[]>([]);
  const [loading, setLoading] = useState(false);
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<MenuItem | null>(null);
  const [presetParentId, setPresetParentId] = useState<number | undefined>(undefined);

  const fmt = (id: string, defaultMessage: string) => intl.formatMessage({ id, defaultMessage });

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const [menus, drafts] = await Promise.all([
        listMenus(),
        listPageDrafts({ pageSize: ALL_DRAFTS_PAGE_SIZE }),
      ]);
      setItems(menus);
      setPages(
        drafts.items
          .filter((d) => typeof d.menuId === 'number' && d.menuId > 0)
          .map((d) => ({
            pageKey: d.pageKey,
            type: d.type,
            menuId: d.menuId as number,
            title: d.title ?? {},
            status: d.status,
            order: (d as { order?: number }).order,
          })),
      );
    } catch {
      // Error toasts are handled by the global request interceptor
    } finally {
      setLoading(false);
    }
  }, []);
  // Menu data is filtered by the global scope (/api/v1/menus); a game switch re-fetches (#38 family)
  useScopeReload(load);

  useEffect(() => {
    void load();
  }, [load]);

  const openCreate = () => {
    setEditing(null);
    setPresetParentId(undefined);
    setModalOpen(true);
  };

  const handleEdit = (menu: MenuItem, mode: 'edit' | 'createChild') => {
    if (mode === 'edit') {
      setEditing(menu);
      setPresetParentId(undefined);
    } else {
      setEditing(null);
      setPresetParentId(menu.id);
    }
    setModalOpen(true);
  };

  const handleSubmit = async (values: MenuFormValues): Promise<boolean> => {
    const payload = {
      menuKey: values.menuKey.trim(),
      parentId: values.parentId ?? 0,
      labels: values.labels,
      icon: values.icon,
      sortOrder: values.sortOrder ?? 0,
      permission: (values.permission ?? '').trim(),
      isVisible: values.isVisible !== false,
    };
    try {
      if (editing) {
        await updateMenu(editing.id, payload);
        message.success(fmt('pages.menuManagement.updateSuccess', '菜单已更新'));
      } else {
        await createMenu(payload);
        message.success(fmt('pages.menuManagement.createSuccess', '菜单已创建'));
      }
      await load();
      return true;
    } catch {
      // The global interceptor already notified; keep the modal open for the user to fix
      return false;
    }
  };

  const handleDelete = async (menu: MenuItem) => {
    try {
      await deleteMenu(menu.id);
      message.success(fmt('pages.menuManagement.deleteSuccess', '菜单已删除'));
    } finally {
      await load();
    }
  };

  const handleMove = async (updates: SortUpdate[]) => {
    const originalParent = new Map<number, number | null>();
    const walk = (nodes: MenuItem[], parent: number | null) => {
      for (const node of nodes) {
        originalParent.set(node.id, parent);
        walk(node.children, node.id);
      }
    };
    walk(items, null);
    try {
      for (const update of updates) {
        const before = originalParent.get(update.id);
        if (before !== undefined && before !== update.parentId) {
          // Cross-parent move: parentId=0 means top level (the backend contract)
          await updateMenu(update.id, { parentId: update.parentId ?? 0 });
        }
        await updateMenuSort(update.id, update.sortOrder);
      }
      message.success(fmt('pages.menuManagement.sortUpdated', '菜单排序已更新'));
    } catch {
      message.error(fmt('pages.menuManagement.sortFailed', '菜单排序更新失败'));
    } finally {
      await load();
    }
  };

  return (
    <PageContainer
      header={{
        title: fmt('pages.menuManagement.title', '菜单管理'),
        breadcrumb: {},
      }}
      content={fmt(
        'pages.menuManagement.description',
        '维护看板导航菜单：层级、名称、图标与访问权限',
      )}
      extra={
        canManage
          ? [
              <Button key="create" type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                {fmt('pages.menuManagement.action.create', '新建菜单')}
              </Button>,
            ]
          : []
      }
    >
      <Card>
        <Spin spinning={loading}>
          {items.length === 0 && !loading ? (
            <Empty
              description={fmt(
                'pages.menuManagement.empty',
                '暂无菜单，点击「新建菜单」创建第一个菜单',
              )}
            />
          ) : (
            <div className={styles.treeSpacing} data-testid="menu-tree-spacing">
              <MenuTree
                items={items}
                pages={pages}
                canManage={canManage}
                onEditPage={(pageKey) =>
                  history.push(`/functions/pages?focus=${encodeURIComponent(pageKey)}`)
                }
                onEdit={handleEdit}
                onDelete={handleDelete}
                onMove={handleMove}
              />
            </div>
          )}
        </Spin>
      </Card>
      <MenuForm
        open={modalOpen}
        editing={editing}
        items={items}
        presetParentId={presetParentId}
        onOpenChange={setModalOpen}
        onSubmit={handleSubmit}
      />
    </PageContainer>
  );
}
