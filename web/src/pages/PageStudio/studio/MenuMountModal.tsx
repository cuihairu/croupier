import React, { useEffect, useMemo, useState } from 'react';
import { Alert, Form, Modal, TreeSelect } from 'antd';
import { useIntl } from '@umijs/max';
import type { MenuItem } from '@/services/api/menu';
import type { PageSpecDraftSummary } from '@/types/dashboard';
import { toMenuTreeData, type MenuTreeDatum } from './menuTree';

export interface MenuMountModalProps {
  /** The page being opened (null = closed); a draft page reaches the console only after being mounted and published. */
  page: PageSpecDraftSummary | null;
  /** The current scope's menu tree (listMenus). */
  menus: MenuItem[];
  saving: boolean;
  onCancel: () => void;
  /** Submit: a null menuId means unmount. */
  onSubmit: (pageKey: string, menuId: number | null) => void;
}

/**
 * The page-mount-menu dialog: a single-select TreeSelect (allowClear unmounts).
 * Console navigation is decided jointly by the three factors "menu + mount + published" (driven solely by menu_items).
 */
const MenuMountModal: React.FC<MenuMountModalProps> = ({
  page,
  menus,
  saving,
  onCancel,
  onSubmit,
}) => {
  const intl = useIntl();
  const [form] = Form.useForm<{ menuId: number | null }>();
  const [treeData, setTreeData] = useState<MenuTreeDatum[]>([]);

  useEffect(() => {
    setTreeData(toMenuTreeData(menus, intl.locale));
  }, [menus, intl.locale]);

  useEffect(() => {
    if (page) {
      // An unmounted page preselects the first menu (a default exists on entry; clearing it unmounts)
      form.setFieldsValue({ menuId: page.menuId ?? (menus.length > 0 ? menus[0].id : null) });
    }
  }, [page, form, menus]);

  const empty = useMemo(() => menus.length === 0, [menus]);

  return (
    <Modal
      open={page !== null}
      title={intl.formatMessage(
        {
          id: 'pages.pageStudio.studio.mountMenu.title',
          defaultMessage: '挂载菜单：{pageKey}',
        },
        { pageKey: page?.pageKey ?? '' },
      )}
      confirmLoading={saving}
      onOk={async () => {
        // With no menus the Form never renders and validateFields returns an empty object -- just close, nothing to submit
        if (empty) {
          onCancel();
          return;
        }
        const values = await form.validateFields();
        onSubmit(page?.pageKey ?? '', values.menuId ?? null);
      }}
      onCancel={onCancel}
      okButtonProps={{ style: empty ? { display: 'none' } : undefined }}
      destroyOnHidden
    >
      {empty ? (
        <Alert
          type="info"
          showIcon
          title={intl.formatMessage({
            id: 'pages.pageStudio.studio.mountMenu.emptyMenus',
            defaultMessage: '当前环境暂无菜单，请先在「菜单管理」中创建菜单。',
          })}
        />
      ) : (
        <Form form={form} layout="vertical">
          <Form.Item
            name="menuId"
            label={intl.formatMessage({
              id: 'pages.pageStudio.studio.mountMenu.field',
              defaultMessage: '所属菜单',
            })}
            extra={intl.formatMessage({
              id: 'pages.pageStudio.studio.mountMenu.extra',
              defaultMessage:
                '清空即解除挂载（页面从运行控制台导航消失，发布状态保留）。改挂载即时生效，无需重新发布。',
            })}
          >
            <TreeSelect
              treeData={treeData}
              treeDefaultExpandAll
              allowClear
              placeholder={intl.formatMessage({
                id: 'pages.pageStudio.studio.mountMenu.placeholder',
                defaultMessage: '选择挂载的菜单（可清空）',
              })}
            />
          </Form.Item>
          {page?.status === 'draft' ? (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'pages.pageStudio.studio.mountMenu.draftHint',
                defaultMessage:
                  '该页面尚未发布：挂载关系会保存，但发布后才会出现在运行控制台导航。',
              })}
            />
          ) : null}
        </Form>
      )}
    </Modal>
  );
};

export default MenuMountModal;
