import React from 'react';
import { Space, Tag } from 'antd';
import { FormattedMessage } from '@umijs/max';
import type {
  DiagnosticInfo,
  PageProposal,
  PageType,
  ProposalInbox as ProposalInboxData,
  ProposalQuality,
  ProposalStatus,
} from '@/types/dashboard';
import { localizedText } from '@/utils/localizedText';
import { formatDateTime } from '@/utils/format';

/** Shared constants and pure functions of ProposalInbox. */

/** Label Map display copy is carried as the id + defaultMessage pair, resolved via intl at the render site */
export type IntlMessage = { id: string; defaultMessage: string };

/** The minimal intl structure the pure functions accept (@umijs/max does not export the IntlShape type) */
export type IntlFormatter = {
  formatMessage: (
    descriptor: { id: string; defaultMessage: string },
    values?: Record<string, string | number>,
  ) => string;
};

export const emptyInbox: ProposalInboxData = {
  publishable: [],
  needsReview: [],
  blockedIssues: [],
  contractChanges: [],
  summary: {
    publishable: 0,
    needsReview: 0,
    blockedIssues: 0,
    contractChanges: 0,
  },
};

export const statusColors: Record<ProposalStatus, string> = {
  pending: 'processing',
  accepted: 'success',
  rejected: 'error',
  expired: 'default',
};

export const statusLabels: Record<ProposalStatus, IntlMessage> = {
  pending: { id: 'component.proposalInbox.status.pending', defaultMessage: '待处理' },
  accepted: { id: 'component.proposalInbox.status.accepted', defaultMessage: '已接受' },
  rejected: { id: 'component.proposalInbox.status.rejected', defaultMessage: '已拒绝' },
  expired: { id: 'component.proposalInbox.status.expired', defaultMessage: '已过期' },
};

export const qualityColors: Record<ProposalQuality, string> = {
  ready: 'success',
  basic: 'processing',
  needs_review: 'warning',
};

export const qualityLabels: Record<ProposalQuality, IntlMessage> = {
  ready: { id: 'component.proposalInbox.quality.ready', defaultMessage: '可直接发布' },
  basic: { id: 'component.proposalInbox.quality.basic', defaultMessage: '基础可发布' },
  needs_review: { id: 'component.proposalInbox.quality.needsReview', defaultMessage: '需要处理' },
};

export const pageTypeLabels: Record<PageType, IntlMessage> = {
  resource: { id: 'component.proposalInbox.pageType.resource', defaultMessage: '资源' },
  operation: { id: 'component.proposalInbox.pageType.operation', defaultMessage: '操作' },
  task: { id: 'component.proposalInbox.pageType.task', defaultMessage: '任务' },
  report: { id: 'component.proposalInbox.pageType.report', defaultMessage: '报表' },
  composite: { id: 'component.proposalInbox.pageType.composite', defaultMessage: '组合' },
};

export const pageTypeColors: Record<PageType, string> = {
  resource: 'blue',
  operation: 'green',
  task: 'orange',
  report: 'purple',
  composite: 'cyan',
};

export function formatDate(value?: string): string {
  if (!value) return '-';
  return Number.isNaN(new Date(value).getTime()) ? value : formatDateTime(value);
}

/**
 * Diagnostic count labels (OPEN-ISSUES #29): when onJump is passed, the error/warning/info labels become clickable and
 * jump straight to the matching handling spot (proposal detail / editor / resource catalog / sync report, with the caller
 * deciding the destination); without it they stay pure display counts.
 */
export function diagnosticSummary(
  intl: IntlFormatter,
  diagnostics?: DiagnosticInfo[],
  onJump?: (severity: DiagnosticInfo['severity']) => void,
): React.ReactNode {
  if (!diagnostics || diagnostics.length === 0) {
    return (
      <Tag color="success">
        <FormattedMessage id="component.proposalInbox.diagnostics.none" defaultMessage="无" />
      </Tag>
    );
  }
  const countOf = (severity: DiagnosticInfo['severity']) =>
    diagnostics.filter((item) => item.severity === severity).length;
  const entries: {
    severity: DiagnosticInfo['severity'];
    color: string;
    count: number;
    message: { id: string; defaultMessage: string };
  }[] = [
    {
      severity: 'error',
      color: 'error',
      count: countOf('error'),
      message: {
        id: 'component.proposalInbox.diagnostics.errorCount',
        defaultMessage: `${countOf('error')} 错误`,
      },
    },
    {
      severity: 'warning',
      color: 'warning',
      count: countOf('warning'),
      message: {
        id: 'component.proposalInbox.diagnostics.warningCount',
        defaultMessage: `${countOf('warning')} 警告`,
      },
    },
    {
      severity: 'info',
      color: 'blue',
      count: countOf('info'),
      message: {
        id: 'component.proposalInbox.diagnostics.infoCount',
        defaultMessage: `${countOf('info')} 信息`,
      },
    },
  ];
  const jumpTip = intl.formatMessage({
    id: 'component.proposalInbox.diagnostics.jumpTip',
    defaultMessage: '点击直达处理位置',
  });
  return (
    <Space>
      {entries
        .filter((entry) => entry.count > 0)
        .map((entry) =>
          onJump ? (
            <Tag
              key={entry.severity}
              color={entry.color}
              role="button"
              tabIndex={0}
              title={jumpTip}
              style={{ cursor: 'pointer' }}
              onClick={() => onJump(entry.severity)}
              onKeyDown={(event) => {
                if (event.key === 'Enter' || event.key === ' ') {
                  event.preventDefault();
                  onJump(entry.severity);
                }
              }}
            >
              {intl.formatMessage(entry.message, { count: entry.count })}
            </Tag>
          ) : (
            <Tag key={entry.severity} color={entry.color}>
              {intl.formatMessage(entry.message, { count: entry.count })}
            </Tag>
          ),
        )}
    </Space>
  );
}

export function matchesQuery(proposal: PageProposal, query: string): boolean {
  const keyword = query.trim().toLowerCase();
  if (!keyword) return true;
  return [
    proposal.proposalKey,
    proposal.pageKey,
    proposal.resourceKey || '',
    localizedText(proposal.title, 'zh-CN', ''),
  ]
    .join(' ')
    .toLowerCase()
    .includes(keyword);
}
