/** The D1 multi-stage status feedback stage bar: a shared display component with read-only derivation and localized titles.
 *
 * Extracted from OperationPageRenderer's inline Steps so the operation pages / composite orchestration / task pages
 * share one stage sequence and title set (describeOperationStages + localized copy).
 * Renders null for an empty input sequence (no placeholder, no empty bar).
 *
 * The stage bar is additive display; it changes no submit flow and no result verdict, hence no PageSpec field changes.
 */

import React from 'react';
import { Steps } from 'antd';
import { useIntl } from '@umijs/max';
import { describeOperationStages } from './operationStages';
import type { OperationStageInput, OperationStageKey } from './operationStages';

/** Stage title copy for multi-stage feedback (the D1 status-feedback Steps): stage id -> localized message descriptor. */
const STAGE_TITLE_MESSAGE: Record<OperationStageKey, { id: string; defaultMessage: string }> = {
  submit: {
    id: 'component.pageRenderer.operationPage.stage.submit',
    defaultMessage: '提交操作',
  },
  approval: {
    id: 'component.pageRenderer.operationPage.stage.approval',
    defaultMessage: '审批',
  },
  execute: {
    id: 'component.pageRenderer.operationPage.stage.execute',
    defaultMessage: '执行',
  },
};

export interface OperationStageBarProps {
  /** The read-only input, same source as describeOperationStages */
  input: OperationStageInput;
}

const OperationStageBar: React.FC<OperationStageBarProps> = ({ input }) => {
  const intl = useIntl();
  const stages = describeOperationStages(input);
  if (stages.length === 0) return null;
  return (
    <Steps
      size="small"
      style={{ marginBottom: 16 }}
      items={stages.map((stage) => ({
        title: intl.formatMessage(STAGE_TITLE_MESSAGE[stage.key]),
        status: stage.status,
      }))}
    />
  );
};

export default OperationStageBar;
