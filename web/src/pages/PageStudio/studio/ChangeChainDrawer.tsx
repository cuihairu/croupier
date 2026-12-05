import { Drawer, Empty, Space, Tag, Timeline, Typography } from 'antd';
import { FormattedMessage, useIntl } from '@umijs/max';
import type { ChangeChain } from '@/services/api/versioning';
import { formatDate } from './shared';

const { Paragraph, Text } = Typography;

/** Change-chain drawer: the function/semantic/proposal/draft/release timeline. */
export default function ChangeChainDrawer({
  open,
  chain,
  loading,
  onClose,
}: {
  open: boolean;
  chain: ChangeChain | null;
  loading: boolean;
  onClose: () => void;
}) {
  const intl = useIntl();
  return (
    <Drawer
      title={intl.formatMessage({
        id: 'pages.pageStudio.studio.changeChain.title',
        defaultMessage: '变更链',
      })}
      size={640}
      open={open}
      onClose={onClose}
      loading={loading}
    >
      {chain ? (
        <Space orientation="vertical" style={{ width: '100%' }}>
          <Paragraph>
            <Text strong>
              <FormattedMessage
                id="pages.pageStudio.studio.changeChain.page"
                defaultMessage="页面："
              />
            </Text>{' '}
            {chain.pageKey}
          </Paragraph>
          <Paragraph>
            <Text strong>
              <FormattedMessage
                id="pages.pageStudio.studio.changeChain.resource"
                defaultMessage="资源："
              />
            </Text>{' '}
            {chain.resourceKey}
          </Paragraph>
          <Paragraph>
            <Text strong>
              <FormattedMessage
                id="pages.pageStudio.studio.changeChain.currentStatus"
                defaultMessage="当前状态："
              />
            </Text>
            {intl.formatMessage(
              {
                id: 'pages.pageStudio.studio.changeChain.statusDetail',
                defaultMessage:
                  '函数版本: {functionVersion}, 语义版本: {semanticVersion}, 提案版本: {proposalVersion}, 草稿版本: {draftRevision}, 发布版本: {publishedVersion}',
              },
              {
                functionVersion: chain.current.functionVersion || '-',
                semanticVersion: chain.current.semanticVersion || '-',
                proposalVersion: chain.current.proposalVersion || '-',
                draftRevision: chain.current.draftRevision || '-',
                publishedVersion: chain.current.publishedVersion || '-',
              },
            )}
          </Paragraph>
          <Timeline
            items={chain.items.map((item) => ({
              children: (
                <Space orientation="vertical" size={0}>
                  <Space>
                    <Tag color="blue">{item.type}</Tag>
                    <Text>{item.summary}</Text>
                  </Space>
                  <Text type="secondary">
                    {formatDate(item.timestamp)}
                    {item.actor ? ` - ${item.actor}` : ''}
                  </Text>
                </Space>
              ),
            }))}
          />
        </Space>
      ) : (
        <Empty
          description={intl.formatMessage({
            id: 'pages.pageStudio.studio.changeChain.empty',
            defaultMessage: '暂无变更记录',
          })}
        />
      )}
    </Drawer>
  );
}
