import { Empty, Pagination, Spin } from 'antd';
import { createStyles } from 'antd-style';
import type { ReactNode } from 'react';
import React from 'react';

// antd 6 deprecated the List component outright (removed in v7; the runtime warning is in docs/BUGS.md BUG-015).
// every list usage in this repo is "read-only items + Meta + a few actions", carried by this internal stand-in,
// with the visual contract aligned to the antd List default shape (separators / title / secondary description / bottom pagination).
// after the migration, the component-level guard in web/tests/antd6Deprecations.test.ts forbids re-introducing antd List.

const useStyles = createStyles(({ token }) => ({
  list: {
    background: token.colorBgContainer,
  },
  item: {
    display: 'flex',
    justifyContent: 'space-between',
    alignItems: 'center',
    gap: token.sizeUnit * 2,
    padding: `${token.paddingContentVerticalSM}px 0`,
    borderTop: `1px solid ${token.colorSplit}`,
    '&:first-child': {
      borderTop: 'none',
    },
  },
  content: {
    flex: 1,
    minWidth: 0,
  },
  actions: {
    display: 'flex',
    alignItems: 'center',
    gap: token.sizeUnit,
    flexShrink: 0,
  },
  metaTitle: {
    marginBottom: token.marginXXS,
    color: token.colorText,
    fontSize: token.fontSize,
    lineHeight: token.lineHeight,
  },
  metaDescription: {
    color: token.colorTextDescription,
    fontSize: token.fontSize,
    lineHeight: token.lineHeight,
  },
  pagination: {
    marginTop: token.marginLG,
    textAlign: 'right',
  },
  empty: {
    padding: `${token.paddingContentVerticalLG}px 0`,
    textAlign: 'center',
  },
}));

export interface SimpleListItemProps extends Omit<React.LiHTMLAttributes<HTMLLIElement>, 'style'> {
  children?: ReactNode;
  /** The item's right-side action area (buttons/links), aligned with antd List.Item's actions. */
  actions?: ReactNode[];
  style?: React.CSSProperties;
  onClick?: React.MouseEventHandler<HTMLLIElement>;
}

function ItemBase({ children, actions, style, onClick, ...rest }: SimpleListItemProps) {
  const { styles } = useStyles();
  return (
    // the remaining DOM attributes (data-testid / data-* / aria-*) pass through to the root node:
    // callers need to locate items by id and assert state (e.g. the unread marker in the notification list),
    // and antd's List.Item passes them through too; the previous implementation silently dropped them.
    <li className={styles.item} style={style} onClick={onClick} {...rest}>
      <div className={styles.content}>{children}</div>
      {actions && actions.length > 0 && (
        <div className={styles.actions}>
          {actions.map((action, i) => (
            // action elements get their key from the caller; the position is the fallback here
            <React.Fragment key={i}>{action}</React.Fragment>
          ))}
        </div>
      )}
    </li>
  );
}

export interface SimpleListItemMetaProps {
  title?: ReactNode;
  description?: ReactNode;
  /** A reserved visual slot aligned with antd List.Item.Meta; no current caller uses an avatar. */
  avatar?: ReactNode;
}

function MetaBase({ title, description, avatar }: SimpleListItemMetaProps) {
  const { styles } = useStyles();
  return (
    <div style={{ display: 'flex', alignItems: 'flex-start', gap: 16 }}>
      {avatar}
      <div style={{ flex: 1, minWidth: 0 }}>
        {title != null && <div className={styles.metaTitle}>{title}</div>}
        {description != null && <div className={styles.metaDescription}>{description}</div>}
      </div>
    </div>
  );
}

export interface SimpleListPagination {
  current: number;
  pageSize: number;
  total: number;
  showSizeChanger?: boolean;
  onChange: (page: number, pageSize: number) => void;
}

export interface SimpleListProps<T> {
  dataSource?: T[];
  renderItem: (item: T, index: number) => ReactNode;
  rowKey?: (item: T, index: number) => React.Key;
  locale?: { emptyText?: ReactNode };
  loading?: boolean;
  pagination?: SimpleListPagination;
  style?: React.CSSProperties;
}

function SimpleListBase<T>({
  dataSource,
  renderItem,
  rowKey,
  locale,
  loading = false,
  pagination,
  style,
}: SimpleListProps<T>) {
  const { styles } = useStyles();
  const items = dataSource ?? [];
  const keyOf = (item: T, index: number): React.Key => (rowKey ? rowKey(item, index) : index);

  let body: ReactNode;
  if (items.length === 0) {
    body = (
      <div className={styles.empty}>
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={locale?.emptyText} />
      </div>
    );
  } else {
    body = (
      <ul style={{ margin: 0, padding: 0, listStyle: 'none' }}>
        {items.map((item, index) => (
          <React.Fragment key={keyOf(item, index)}>{renderItem(item, index)}</React.Fragment>
        ))}
      </ul>
    );
  }

  return (
    <div className={styles.list} style={style}>
      {loading ? <Spin spinning>{body}</Spin> : body}
      {pagination && items.length > 0 && (
        <div className={styles.pagination}>
          <Pagination
            current={pagination.current}
            pageSize={pagination.pageSize}
            total={pagination.total}
            showSizeChanger={pagination.showSizeChanger}
            onChange={pagination.onChange}
            size="small"
          />
        </div>
      )}
    </div>
  );
}

// generic function components cannot carry namespace properties directly; type assertions attach .Item / .Item.Meta,
// so the call site reads the same as the original antd List (<SimpleList<T> renderItem={...>} +
// <SimpleList.Item><SimpleList.Item.Meta /></SimpleList.Item>）。
type ItemWithMeta = typeof ItemBase & { Meta: typeof MetaBase };

type SimpleListComponent = (<T>(props: SimpleListProps<T>) => ReactNode) & {
  Item: ItemWithMeta;
};

const ItemWithMetaHost = ItemBase as ItemWithMeta;
ItemWithMetaHost.Meta = MetaBase;

export const SimpleList = SimpleListBase as unknown as SimpleListComponent;

SimpleList.Item = ItemWithMetaHost;

export default SimpleList;
