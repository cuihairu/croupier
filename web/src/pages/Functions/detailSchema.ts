import { getIntl } from '@umijs/max';

export type DetailTabKey =
  'basic' | 'config' | 'permissions' | 'history' | 'analytics' | 'warnings' | 'versions';

export type DetailActionKey = 'reload' | 'copy' | 'delete' | 'edit';

export type DetailActionSchema = {
  key: DetailActionKey;
  label: string;
  danger?: boolean;
  primary?: boolean;
  loadingWhen?: 'loading';
  disabledWhen?: Array<'noFunction'>;
};

// Display labels are evaluated via getIntl (SelectLang language switches reload the whole page and re-evaluate, precedent
// services/api/bugs.ts); tab/action keys are the URL and behavior contract and stay untouched
const intl = getIntl();

export const FUNCTION_DETAIL_SCHEMA = {
  tabs: [
    {
      key: 'basic',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.tabs.basic',
        defaultMessage: '基本信息',
      }),
    },
    {
      key: 'config',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.tabs.config',
        defaultMessage: '函数配置',
      }),
    },
    {
      key: 'permissions',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.tabs.permissions',
        defaultMessage: '权限',
      }),
    },
    {
      key: 'history',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.tabs.history',
        defaultMessage: '调用历史',
      }),
    },
    {
      key: 'analytics',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.tabs.analytics',
        defaultMessage: '统计分析',
      }),
    },
    {
      key: 'warnings',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.tabs.warnings',
        defaultMessage: '注册告警',
      }),
    },
    {
      key: 'versions',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.tabs.versions',
        defaultMessage: '变更历史',
      }),
    },
  ] as Array<{ key: DetailTabKey; label: string }>,
  actions: [
    {
      key: 'reload',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.actions.reload',
        defaultMessage: '刷新',
      }),
      loadingWhen: 'loading',
    },
    {
      key: 'copy',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.actions.copy',
        defaultMessage: '复制',
      }),
      disabledWhen: ['noFunction'],
    },
    {
      key: 'delete',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.actions.delete',
        defaultMessage: '删除',
      }),
      danger: true,
      disabledWhen: ['noFunction'],
    },
    {
      key: 'edit',
      label: intl.formatMessage({
        id: 'pages.functionsDetail.actions.edit',
        defaultMessage: '编辑',
      }),
      primary: true,
      disabledWhen: ['noFunction'],
    },
  ] as DetailActionSchema[],
};
