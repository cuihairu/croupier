import { useMemo, useState } from 'react';
import { Badge, Button, Card, Empty, Space, Tag, Tooltip, Tree, Typography } from 'antd';
import { CheckOutlined, CloseOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { buildPermissionTree, type PermissionCatalogEntry, type RoleGrant } from './permissionTree';

const { Text } = Typography;

/** Green = has permission, gray = none, with a check/cross so distinction never relies on color alone (color-vision-deficient users). */
export const GRANTED_COLOR = '#52c41a';
export const DENIED_COLOR = '#bfbfbf';

/**
 * Permission tree: role -> resource -> operation.
 *
 * Before the fix this was a single-level `SimpleList` mixing "authorized" and "unauthorized" entries with
 * no two-state distinction at all (BUG-020). Now:
 *   - three expandable levels, the role level expanded by default and the resource level expanded by default;
 *   - every operation leaf carries a green/gray palette + check/cross icon, and a gray item can still be expanded to see "you do not have it";
 *   - the candidate set for resources and operations comes from the **permission catalog** (not the authorized ids); otherwise
 *     unauthorized entries would have no data source at all and the page would look like "everything is permitted".
 */
export default function PermissionTreeView({
  roles,
  catalog,
  fullAccess,
}: {
  /** Per-role authorization details (the backend /profile/permissions rolePermissions) */
  roles: RoleGrant[];
  /** Full permission catalog (GET /api/v1/permissions) */
  catalog: PermissionCatalogEntry[];
  /** Account holds wildcard permission: the tree renders as "all green" with an explanation */
  fullAccess: boolean;
}) {
  const intl = useIntl();
  const formatMessage = (id: string, fallback?: string) =>
    intl.formatMessage({ id, defaultMessage: fallback });

  const tree = useMemo(
    () =>
      buildPermissionTree(roles || [], catalog || [], (id) =>
        formatMessage('profile.permissions.tree.rawId', id),
      ),
    // formatMessage is a new function on every render; keying dependencies on catalog/roles content is enough
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [roles, catalog],
  );

  const treeData = useMemo(
    () =>
      tree.roles.map((role) => ({
        key: role.key,
        title: <RoleTitle role={role} />,
        children: role.resources.map((res) => ({
          key: res.key,
          title: <ResourceTitle resource={res} />,
          children: res.actions.map((act) => ({
            key: `${role.key}/${res.key}/${act.key}`,
            title: <ActionTitle action={act} />,
          })),
        })),
      })),
    [tree],
  );

  // Expandable nodes: role level + resource level (operation leaves do not expand).
  // useState must come after treeData: lazy initialization reads branchKeys, and keeping the hook order
  // consistent across renders makes that legal.
  const branchKeys = useMemo(
    () => treeData.flatMap((r) => [r.key, ...r.children.map((c) => c.key)]),
    [treeData],
  );
  const [expandedKeys, setExpandedKeys] = useState<React.Key[]>(() => branchKeys);
  // After permissions or roles change, newly appearing branches expand automatically
  const [seenBranchKeys, setSeenBranchKeys] = useState<string[]>(() => branchKeys.map(String));
  if (branchKeys.map(String).join('|') !== seenBranchKeys.join('|')) {
    setSeenBranchKeys(branchKeys.map(String));
    setExpandedKeys(branchKeys);
  }

  if (tree.roles.length === 0) {
    return (
      <Card title={formatMessage('profile.permissions.tree.title', '权限树')}>
        <Empty
          description={formatMessage('profile.permissions.tree.noRole', '当前账号没有任何角色')}
        />
      </Card>
    );
  }

  return (
    <Card
      title={formatMessage('profile.permissions.tree.title', '权限树')}
      extra={
        <Space wrap>
          {fullAccess && (
            <Tag color="success" data-testid="perm-tree-full-access">
              {formatMessage('profile.permissions.tree.fullAccess', '持有全部权限')}
            </Tag>
          )}
          <Tag data-testid="perm-tree-summary">
            {intl.formatMessage(
              {
                id: 'profile.permissions.tree.summary',
                defaultMessage: '已授权 {granted}/{total} 项操作',
              },
              { granted: tree.totalGranted, total: tree.totalActions },
            )}
          </Tag>
          <Button
            size="small"
            onClick={() => {
              // full expand <-> roles-only <-> full expand (three-state cycle)
              const roleOnly = treeData.map((r) => r.key);
              const allOpen = branchKeys.every((k) => expandedKeys.includes(k));
              const roleOnlyNow =
                expandedKeys.length === roleOnly.length &&
                roleOnly.every((k) => expandedKeys.includes(k));
              setExpandedKeys(allOpen ? roleOnly : roleOnlyNow ? branchKeys : roleOnly);
            }}
            data-testid="perm-tree-toggle-all"
          >
            {formatMessage('profile.permissions.tree.toggleAll', '展开/收起全部')}
          </Button>
        </Space>
      }
    >
      <Space orientation="vertical" size="small" style={{ width: '100%' }}>
        <Space wrap data-testid="perm-tree-legend">
          <LegendItem
            color={GRANTED_COLOR}
            icon={<CheckOutlined />}
            label={formatMessage('profile.permissions.tree.granted', '已授权')}
          />
          <LegendItem
            color={DENIED_COLOR}
            icon={<CloseOutlined />}
            label={formatMessage('profile.permissions.tree.denied', '未授权')}
          />
        </Space>
        {fullAccess && (
          <Badge
            status="success"
            text={formatMessage(
              'profile.permissions.tree.fullAccess.hint',
              '该账号持有通配权限（* / admin:all），下列所有操作均可用；灰色仅表示「未由具体角色显式授予」。',
            )}
            data-testid="perm-tree-full-access-hint"
          />
        )}
        <Tree
          showLine
          selectable={false}
          treeData={treeData}
          expandedKeys={expandedKeys}
          onExpand={(keys) => setExpandedKeys(keys)}
          data-testid="perm-tree"
        />
      </Space>
    </Card>
  );
}

function LegendItem({
  color,
  icon,
  label,
}: {
  color: string;
  icon: React.ReactNode;
  label: string;
}) {
  return (
    <Space size={4}>
      <span style={{ color }} data-testid={`legend-${label}`}>
        {icon}
      </span>
      <Text type="secondary" style={{ color }}>
        {label}
      </Text>
    </Space>
  );
}

function RoleTitle({ role }: { role: ReturnType<typeof buildPermissionTree>['roles'][number] }) {
  return (
    <Space wrap data-testid={`role-${role.role}`}>
      <Text strong>{role.role}</Text>
      <Tag color={role.empty ? 'default' : 'blue'}>
        {role.grantedCount}/{role.actionCount}
      </Tag>
      {role.empty && (
        <Tag color="warning" data-testid={`role-${role.role}-empty`}>
          无显式权限
        </Tag>
      )}
    </Space>
  );
}

function ResourceTitle({
  resource,
}: {
  resource: ReturnType<typeof buildPermissionTree>['roles'][number]['resources'][number];
}) {
  return (
    <Space wrap data-testid={`resource-${resource.resource}`}>
      <Text>{resource.name}</Text>
      <Text type="secondary" style={{ fontSize: 12 }}>
        {resource.resource}
      </Text>
      <Tag color={resource.grantedCount === resource.actions.length ? 'success' : 'default'}>
        {resource.grantedCount}/{resource.actions.length}
      </Tag>
    </Space>
  );
}

function ActionTitle({
  action,
}: {
  action: ReturnType<
    typeof buildPermissionTree
  >['roles'][number]['resources'][number]['actions'][number];
}) {
  const color = action.granted ? GRANTED_COLOR : DENIED_COLOR;
  return (
    <Tooltip
      title={
        action.granted
          ? action.description
          : action.grantedBy === 'wildcard'
            ? '当前角色未显式授予，但账号持有通配权限，实际可用'
            : action.description
      }
    >
      <span data-testid={`action-${action.key}`} data-granted={String(action.granted)}>
        <Space size={4}>
          <span style={{ color }} data-testid={`action-icon-${action.key}`}>
            {action.granted ? <CheckOutlined /> : <CloseOutlined />}
          </span>
          <Text style={{ color }}>{action.name}</Text>
          <Text type="secondary" style={{ fontSize: 12 }}>
            {action.id}
          </Text>
        </Space>
      </span>
    </Tooltip>
  );
}
