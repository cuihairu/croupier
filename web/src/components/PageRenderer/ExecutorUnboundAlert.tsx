/**
 * ExecutorUnboundAlert -- the T8/D2 execution-boundary empty state.
 *
 * When the contract a binding points at is unbound (uploaded material not bound to a runtime executor), the server
 * blocks with 409 executor_unbound (see console/service.go ensureExecutorBound); this component is the unified
 * frontend rendering of that error code: an explicit empty state + a go-to-bindings entry, with fake-data fallbacks
 * or silent failure forbidden. The entry currently jumps to the OpenAPI Sources page (once the T9 in-editor binding
 * drawer lands it can upgrade to in-place binding).
 */
import React from 'react';
import { FormattedMessage, getIntl, history } from '@umijs/max';
import { Alert, Button, Typography } from 'antd';
import { extractApiErrorCode } from '@/utils/apiError';

/** The server 409 stable code (aligned with internal/api/console/service.go ensureExecutorBound) */
export const EXECUTOR_UNBOUND_CODE = 'executor_unbound';

export interface ExecutorUnboundAlertProps {
  /** The function that triggered the block (optional, shown to guide localization) */
  functionId?: string;
  style?: React.CSSProperties;
}

const ExecutorUnboundAlert: React.FC<ExecutorUnboundAlertProps> = ({ functionId, style }) => (
  <Alert
    type="warning"
    showIcon
    style={style}
    title={
      <FormattedMessage
        id="component.pageRenderer.executorUnbound.title"
        defaultMessage="未绑定执行器"
      />
    }
    description={
      <>
        <div>
          <FormattedMessage
            id="component.pageRenderer.executorUnbound.description"
            defaultMessage="该页面的函数来自上传物料，尚未绑定运行时执行器，执行已被阻断；请先绑定后再执行。"
          />
        </div>
        {functionId ? (
          <div>
            <Typography.Text code>{functionId}</Typography.Text>
          </div>
        ) : null}
      </>
    }
    action={
      <Button
        size="small"
        type="primary"
        onClick={() => history.push('/functions/openapi-sources')}
      >
        <FormattedMessage
          id="component.pageRenderer.executorUnbound.goBind"
          defaultMessage="去绑定"
        />
      </Button>
    }
  />
);

export default ExecutorUnboundAlert;

/** The execution-failure toast copy: an unbound block gets its own guidance, everything else falls back to the caller's generic copy.
 * Reused by submit paths without an inline error slot (modal submits / row actions). */
export function executeErrorToastText(err: unknown, fallback: string): string {
  if (extractApiErrorCode(err) === EXECUTOR_UNBOUND_CODE) {
    return getIntl().formatMessage({
      id: 'component.pageRenderer.executorUnbound.toast',
      defaultMessage: '函数尚未绑定运行时执行器，请先完成绑定',
    });
  }
  return fallback;
}
