import { useCallback } from 'react';
import type { ReactNode } from 'react';
import { Alert, Card, Space, Switch, Tag, Tooltip, Typography } from 'antd';
import { HistoryOutlined, PhoneOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import type { NotificationChannelState } from './shared';

const { Text } = Typography;

/**
 * Real status of the notification channels (in-app / email / SMS).
 *
 * The single responsibility is to present the backend-judged availability truthfully: a channel
 * that is not wired up must be labeled "not wired up" with its toggle disabled; a fake status
 * derived from unrelated signals ("a filled phone number counts as enabled") must never appear
 * (docs/BUGS.md BUG-016). Both judgment and rendering live in this file, shared by the
 * security-center and message-notification pages.
 */
/** Translates the backend's stable reason phrases into display copy; unknown phrases fall back per channel. */
function reasonText(
  ch: NotificationChannelState,
  formatMessage: (id: string, fallback: string) => string,
): string {
  switch (ch.reason) {
    case 'smtp_not_configured':
      return formatMessage('profile.channel.reason.smtpMissing', '未配置 SMTP 服务器');
    case 'in_app_disabled':
      return formatMessage('profile.channel.reason.inAppOff', '站内信已被管理员关闭');
    default:
      // 'sms provider not configured' and every future not-wired reason falls to the channel-level fallback
      return ch.key === 'sms'
        ? formatMessage('profile.channel.reason.smsMissing', '未接入短信服务')
        : formatMessage('profile.channel.reason.notConnected', '未接入该通知通道');
  }
}

/**
 * From the backend-reported channel status, compute whether the channel can deliver
 * notifications, plus the reason text when it cannot.
 *
 * The check order matters:
 *   1) **reason first**: it carries platform-side facts such as "channel closed by admin /
 *      not wired up". In-app mail's `available` is always true (the message table is always
 *      ready) and "closed by the admin" only shows up in reason -- if available were checked
 *      first, this reason would never be shown.
 *   2) then available: false when the provider is not wired up.
 *   3) finally whether the user filled a recipient: a usable channel without a phone number
 *      / email still cannot deliver.
 */
export function channelAvailability(
  ch: NotificationChannelState,
  formatMessage: (id: string, fallback: string) => string,
): { enabled: boolean; reason: string | null } {
  if (ch.reason) {
    return { enabled: false, reason: reasonText(ch, formatMessage) };
  }
  if (!ch.available) {
    // available=false without a reason: it must still be treated as unreachable (otherwise an unexplained gray toggle appears),
    // with the reason degrading to the channel-level fallback.
    return { enabled: false, reason: reasonText(ch, formatMessage) };
  }
  if (ch.requiresTarget && !ch.hasTarget) {
    return {
      enabled: false,
      reason:
        ch.key === 'sms'
          ? formatMessage('profile.channel.reason.noPhone', '未填写手机号，填了才能接收')
          : formatMessage('profile.channel.reason.noEmail', '未填写邮箱，填了才能接收'),
    };
  }
  return { enabled: true, reason: null };
}

/** One notification-channel row: the real status, plus a clear reason when unavailable. */
function ChannelRow({
  channel,
  formatMessage,
}: {
  channel: NotificationChannelState;
  formatMessage: (id: string, fallback: string) => string;
}) {
  const { enabled: operational, reason } = channelAvailability(channel, formatMessage);
  const label =
    {
      in_app: formatMessage('profile.channel.inApp', '站内消息'),
      email: formatMessage('profile.channel.email', '邮件通知'),
      sms: formatMessage('profile.channel.sms', '短信通知'),
    }[channel.key] ?? channel.key;

  // the toggle renders `userEnabled` read-only (currently from platform-level settings; no user-side write entry).
  // a clickable toggle with no effect is a fake status too -- once a "user notification preference" write API
  // appears, remove the disabled attribute then.
  const switchNode = (
    <Switch
      checked={channel.userEnabled}
      disabled
      data-testid={`channel-switch-${channel.key}`}
      aria-label={label}
    />
  );

  // status tag three branches: unreachable (warning: not wired up / closed by admin), delivered and enabled (success),
  // delivered but not enabled (default). The last branch is the key one -- otherwise "SMTP configured but the platform turned
  // off email notifications" would render as a green "enabled" plus an unchecked toggle, self-contradictory.
  let status: ReactNode;
  if (!operational) {
    const text =
      channel.reason === 'in_app_disabled'
        ? formatMessage('profile.channel.off', '已关闭')
        : formatMessage('profile.channel.notConnected', '未接入');
    status = (
      <Tooltip title={reason}>
        <span>
          <Tag color="warning" data-testid={`channel-status-${channel.key}`}>
            {text}
          </Tag>
          {switchNode}
        </span>
      </Tooltip>
    );
  } else if (channel.userEnabled) {
    status = (
      <Space>
        <Tag color="success" data-testid={`channel-status-${channel.key}`}>
          {formatMessage('profile.channel.on', '已开启')}
        </Tag>
        {switchNode}
      </Space>
    );
  } else {
    status = (
      <Space>
        <Tag data-testid={`channel-status-${channel.key}`}>
          {formatMessage('profile.channel.off', '已关闭')}
        </Tag>
        {switchNode}
      </Space>
    );
  }

  return (
    <div className="security-item" data-testid={`channel-row-${channel.key}`}>
      <Space>
        {channel.key === 'sms' ? <PhoneOutlined /> : <HistoryOutlined />}
        <div>
          <Text strong>{label}</Text>
          <br />
          <Text type="secondary">
            {reason ?? formatMessage('profile.channel.ready', '已接入，可正常接收通知')}
          </Text>
        </div>
      </Space>
      {status}
    </div>
  );
}

/**
 * The channel block. With showCard=false only the row list renders (for the message-notification
 * page to embed in its own Card).
 */
export default function NotificationChannels({
  channels,
  showCard = true,
}: {
  /** The channels from backend GET /api/v1/profile/notification-channels; an empty array when not loaded */
  channels: NotificationChannelState[];
  showCard?: boolean;
}) {
  const intl = useIntl();
  const formatMessage = useCallback(
    (id: string, fallback: string) => intl.formatMessage({ id, defaultMessage: fallback }),
    [intl],
  );

  const body =
    channels.length === 0 ? (
      <Alert
        type="info"
        showIcon
        data-testid="channels-loading"
        title={formatMessage('profile.channel.loading', '正在读取通知通道状态…')}
      />
    ) : (
      <div data-testid="channel-list">
        <Text strong>{formatMessage('profile.channel.section', '通知通道')}</Text>
        {channels.map((ch) => (
          <ChannelRow key={ch.key} channel={ch} formatMessage={formatMessage} />
        ))}
      </div>
    );

  if (!showCard) return body;
  return (
    <Card
      title={formatMessage('profile.channel.cardTitle', '通知渠道偏好')}
      extra={
        <Text type="secondary" style={{ fontSize: 12 }}>
          {formatMessage('profile.channel.readonly.hint', '当前为平台级设置，暂不支持按个人修改')}
        </Text>
      }
    >
      {body}
    </Card>
  );
}
