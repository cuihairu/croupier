import SimpleList from '@/components/SimpleList';
import { useCallback } from 'react';
import { Badge, Button, Card, Modal, Space, Tag, Typography } from 'antd';
import { FormattedMessage, useIntl } from '@umijs/max';
import type { MessageItem } from '@/services/api/messages';
import { formatDateTime } from '@/utils/format';
import NotificationChannels from './NotificationChannels';
import type { NotificationChannelState } from './shared';

const { Text, Paragraph } = Typography;

/**
 * The "notifications" tab: 1) notifications I received 2) notification channel preferences.
 *
 * Before the fix this tab carried the admin-only primary button "send message" at the top; the profile center is a page
 * every user has, so putting the broadcast entry here was both an over-permission and semantically confusing (docs/BUGS.md BUG-021).
 * Broadcasts moved to the admin console `/admin/announcements` (`access: 'canAdmin'`); regular users can neither see nor
 * enter it from the profile center.
 *
 * The channel preferences share one source with the security center's channel status (the backend's
 * `GET /api/v1/profile/notification-channels` decides "whether a provider is actually connected",
 * see docs/BUGS.md BUG-016); the two places must stay consistent.
 *
 * The read-marking logic (openMessage/markAllRead) lives in useProfileData (the data-ownership side).
 */
export default function NotificationsTab({
  items,
  loading,
  detailMessage,
  notificationChannels,
  onOpenMessage,
  onMarkAllRead,
  onMarkRead,
  onDetailClose,
}: {
  items: MessageItem[];
  loading: boolean;
  detailMessage: MessageItem | null;
  /** The backend-reported real status of the notification channels */
  notificationChannels: NotificationChannelState[];
  onOpenMessage: (item: MessageItem) => void;
  onMarkAllRead: () => void;
  /** Marks one item as read */
  onMarkRead: (item: MessageItem) => void;
  onDetailClose: () => void;
}) {
  const intl = useIntl();
  const formatMessage = useCallback((id: string) => intl.formatMessage({ id }), [intl]);
  const unreadCount = items.filter((m) => m.status !== 'read').length;

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      {/* 2) Notification channel preferences: all status comes from the backend; channels not connected get a disabled switch */}
      <NotificationChannels channels={notificationChannels} />

      {/* 1) Notifications I received */}
      <Card
        loading={loading}
        title={
          <Space>
            {formatMessage('profile.notifications.title')}
            {unreadCount > 0 && (
              <Badge
                count={unreadCount}
                data-testid="notifications-unread-count"
                overflowCount={99}
              />
            )}
          </Space>
        }
        extra={
          unreadCount > 0 ? (
            <Button size="small" onClick={onMarkAllRead} data-testid="notifications-mark-all-read">
              <FormattedMessage
                id="pages.profile.notifications.action.markAllRead"
                defaultMessage="全部标为已读"
              />
            </Button>
          ) : null
        }
      >
        <SimpleList
          dataSource={items}
          locale={{ emptyText: formatMessage('profile.notifications.empty') }}
          renderItem={(item) => {
            const unread = item.status !== 'read';
            return (
              <SimpleList.Item
                actions={
                  unread
                    ? [
                        <Button
                          key="read"
                          type="link"
                          size="small"
                          // stopPropagation: clicking "mark as read" must not also open the details
                          onClick={(e) => {
                            e.stopPropagation();
                            onMarkRead(item);
                          }}
                          data-testid={`notification-mark-read-${item.id}`}
                        >
                          <FormattedMessage
                            id="pages.profile.notifications.action.markRead"
                            defaultMessage="标为已读"
                          />
                        </Button>,
                      ]
                    : undefined
                }
                // Unread rows get a background tint + a left bar: not distinguished by "bold" alone
                data-testid={`notification-${item.id}`}
                data-unread={String(unread)}
                style={{
                  cursor: 'pointer',
                  borderRadius: 6,
                  padding: '10px 8px',
                  background: unread ? 'rgba(22, 119, 255, 0.06)' : undefined,
                  borderLeft: unread ? '3px solid var(--brand-2)' : '3px solid transparent',
                }}
                onClick={() => onOpenMessage(item)}
              >
                <SimpleList.Item.Meta
                  title={
                    <Space>
                      <Badge status={unread ? 'processing' : 'default'} />
                      <Text strong={unread}>
                        {item.title || formatMessage('profile.notifications.untitled')}
                      </Text>
                      <Tag style={{ fontSize: 10 }}>{item.type}</Tag>
                      {item.data != null && (
                        <Tag style={{ fontSize: 10 }} color="blue">
                          <FormattedMessage
                            id="pages.profile.notifications.tag.withData"
                            defaultMessage="含数据"
                          />
                        </Tag>
                      )}
                      {typeof item.data === 'object' &&
                        item.data !== null &&
                        'approvalId' in item.data && (
                          <a
                            style={{ fontSize: 12 }}
                            href={`/approvals?approvalId=${encodeURIComponent(
                              String((item.data as Record<string, unknown>).approvalId),
                            )}`}
                          >
                            <FormattedMessage
                              id="pages.profile.notifications.link.viewApproval"
                              defaultMessage="查看审批"
                            />
                          </a>
                        )}
                    </Space>
                  }
                  description={
                    <Space orientation="vertical" size={0}>
                      <Text
                        type="secondary"
                        ellipsis
                        style={{
                          maxWidth: 560,
                          color: item.status !== 'read' ? undefined : undefined,
                        }}
                      >
                        {item.content}
                      </Text>
                      <Text type="secondary" style={{ fontSize: 12 }}>
                        {item.createdAt ? formatDateTime(item.createdAt) : ''}
                        {unread ? (
                          <>
                            {' · '}
                            <FormattedMessage
                              id="pages.profile.notifications.status.unread"
                              defaultMessage="未读"
                            />
                          </>
                        ) : null}
                      </Text>
                    </Space>
                  }
                />
              </SimpleList.Item>
            );
          }}
        />
      </Card>

      <Modal
        open={!!detailMessage}
        title={detailMessage?.title || formatMessage('profile.notifications.untitled')}
        footer={null}
        onCancel={onDetailClose}
        width={560}
      >
        {detailMessage && (
          <div>
            <Space style={{ marginBottom: 12 }}>
              <Tag>{detailMessage.type}</Tag>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {detailMessage.createdAt ? formatDateTime(detailMessage.createdAt) : ''}
              </Text>
              <Text type="secondary" style={{ fontSize: 12 }}>
                {detailMessage.status === 'read' ? (
                  <FormattedMessage
                    id="pages.profile.notifications.status.read"
                    defaultMessage="已读"
                  />
                ) : (
                  <FormattedMessage
                    id="pages.profile.notifications.status.unread"
                    defaultMessage="未读"
                  />
                )}
              </Text>
            </Space>
            <Paragraph style={{ whiteSpace: 'pre-wrap' }}>
              {detailMessage.content ||
                intl.formatMessage({
                  id: 'pages.profile.notifications.content.empty',
                  defaultMessage: '（无正文）',
                })}
            </Paragraph>
            {typeof detailMessage.data === 'object' && detailMessage.data !== null && (
              <pre
                style={{
                  maxHeight: 220,
                  overflow: 'auto',
                  background: 'rgba(0,0,0,0.03)',
                  padding: 8,
                  borderRadius: 4,
                  fontSize: 12,
                }}
              >
                {JSON.stringify(detailMessage.data, null, 2)}
              </pre>
            )}
          </div>
        )}
      </Modal>
    </Space>
  );
}
