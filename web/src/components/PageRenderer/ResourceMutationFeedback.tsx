/** D1 write-operation feedback for the resource-template face: results stay readable, flow progress in one place.
 *
 * Shared by ResourcePageRenderer for create/edit/delete/row ops/batch ops:
 * - the result face uses Alert + Result, so operation results stay traceable instead of vanishing with a toast;
 * - the flow face uses Steps + Progress, showing the current stage of "submit changes -> sync the list";
 * - the component only consumes the lightweight state passed in by the renderer; it sends no requests and changes no refresh behavior.
 */

import React from 'react';
import { Alert, Descriptions, Progress, Result, Steps } from 'antd';
import { CheckCircleOutlined, CloseCircleOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';

export type ResourceMutationFeedbackState = 'running' | 'success' | 'error';

/** GUX-013 execution receipt: traceable identifiers genuinely returned by the API (extracted via the renderer's allowlist, no field guessing). */
export interface ResourceMutationReceiptEntry {
  label: string;
  value: string;
}

export interface ResourceMutationFeedbackProps {
  state: ResourceMutationFeedbackState;
  onClose: () => void;
  receipt?: ResourceMutationReceiptEntry[];
  /** Business error text (data.error): stays visible in the failed state, not only via a vanishing toast */
  errorText?: string;
}

const ResourceMutationFeedback: React.FC<ResourceMutationFeedbackProps> = ({
  state,
  onClose,
  receipt,
  errorText,
}) => {
  const intl = useIntl();
  if (state === 'running') {
    return (
      <section data-testid="resource-mutation-feedback" aria-live="polite">
        <Steps
          size="small"
          items={[
            {
              title: intl.formatMessage({
                id: 'component.resourceRenderer.feedback.step.submit',
                defaultMessage: '提交变更',
              }),
              status: 'process',
            },
            {
              title: intl.formatMessage({
                id: 'component.resourceRenderer.feedback.step.sync',
                defaultMessage: '同步列表',
              }),
              status: 'wait',
            },
          ]}
        />
        <Progress
          data-testid="resource-mutation-progress"
          percent={40}
          status="active"
          showInfo={false}
          style={{ margin: '12px 0' }}
        />
        <Alert
          type="info"
          showIcon
          title={intl.formatMessage({
            id: 'component.resourceRenderer.feedback.running',
            defaultMessage: '资源操作正在执行，请勿重复提交',
          })}
        />
      </section>
    );
  }

  const succeeded = state === 'success';
  return (
    <section data-testid="resource-mutation-feedback" aria-live="polite">
      <Steps
        size="small"
        items={[
          {
            title: intl.formatMessage({
              id: 'component.resourceRenderer.feedback.step.submit',
              defaultMessage: '提交变更',
            }),
            status: succeeded ? 'finish' : 'error',
          },
          {
            title: intl.formatMessage({
              id: 'component.resourceRenderer.feedback.step.sync',
              defaultMessage: '同步列表',
            }),
            status: succeeded ? 'finish' : 'wait',
          },
        ]}
      />
      <Progress
        data-testid="resource-mutation-progress"
        percent={100}
        status={succeeded ? 'success' : 'exception'}
        style={{ margin: '12px 0' }}
      />
      <Result
        status={succeeded ? 'success' : 'error'}
        title={intl.formatMessage(
          succeeded
            ? {
                id: 'component.resourceRenderer.feedback.successTitle',
                defaultMessage: '资源操作已完成',
              }
            : {
                id: 'component.resourceRenderer.feedback.errorTitle',
                defaultMessage: '资源操作未完成',
              },
        )}
        subTitle={intl.formatMessage(
          succeeded
            ? {
                id: 'component.resourceRenderer.feedback.successDescription',
                defaultMessage: '列表刷新已由本次操作触发；如需核对最新数据，可再执行查询。',
              }
            : {
                id: 'component.resourceRenderer.feedback.errorDescription',
                defaultMessage: '本次变更未写入，详细原因见右上提示；修正后可重新提交。',
              },
        )}
        icon={succeeded ? <CheckCircleOutlined /> : <CloseCircleOutlined />}
        extra={
          <Alert
            type={succeeded ? 'success' : 'warning'}
            showIcon
            closable={{ onClose }}
            title={intl.formatMessage({
              id: 'component.resourceRenderer.feedback.keep',
              defaultMessage: '反馈会保留到下一次操作，可关闭',
            })}
          />
        }
      />
      {/* Business errors passed through with a 200 (data.error) keep the error text visible, not only via toast (GUX-017) */}
      {!succeeded && errorText ? (
        <Alert type="warning" showIcon title={errorText} style={{ marginTop: 8 }} />
      ) : null}
      {/* GUX-013 execution receipt: shows only traceable identifiers genuinely returned by the API; an empty array renders nothing */}
      {receipt && receipt.length > 0 && (
        <Descriptions
          size="small"
          column={1}
          bordered
          data-testid="resource-mutation-receipt"
          style={{ marginTop: 8 }}
        >
          {receipt.map((entry) => (
            <Descriptions.Item key={entry.label} label={entry.label}>
              {entry.value}
            </Descriptions.Item>
          ))}
        </Descriptions>
      )}
    </section>
  );
};

export default ResourceMutationFeedback;
