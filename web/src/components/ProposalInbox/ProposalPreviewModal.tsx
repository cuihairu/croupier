import React from 'react';
import { Empty, Modal } from 'antd';
import type { PageProposal } from '@/types/dashboard';
import PageRenderer from '@/components/PageRenderer';
import { useIntl } from '@umijs/max';

/** The default page preview modal: renders the PageSpec read-only, with function execution explicitly refused. */
export default function ProposalPreviewModal({
  open,
  proposal,
  onClose,
}: {
  open: boolean;
  proposal: PageProposal | null;
  onClose: () => void;
}) {
  const intl = useIntl();
  return (
    <Modal
      title={intl.formatMessage({
        id: 'component.proposalInbox.preview.title',
        defaultMessage: '默认页面预览',
      })}
      open={open}
      onCancel={onClose}
      footer={null}
      width={1100}
    >
      {proposal?.pageSpec ? (
        <PageRenderer
          pageSpec={proposal.pageSpec}
          preview
          onExecute={async () => {
            throw new Error(
              intl.formatMessage({
                id: 'component.proposalInbox.preview.executionRejected',
                defaultMessage: 'Proposal 预览不执行函数；发布后请在运行控制台执行。',
              }),
            );
          }}
        />
      ) : (
        <Empty
          description={intl.formatMessage({
            id: 'component.proposalInbox.preview.empty',
            defaultMessage: '暂无可预览页面',
          })}
        />
      )}
    </Modal>
  );
}
