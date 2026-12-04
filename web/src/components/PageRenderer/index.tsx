import { localizedText } from '@/utils/localizedText';
/**
 * PageRenderer - the unified entry for page rendering
 *
 * Picks the right renderer automatically from the PageSpec type:
 * - CompositeRenderer: composite pages (see ./CompositeRenderer.tsx)
 * - ResourcePageRenderer: resource CRUD pages
 * - OperationPageRenderer: standalone operation pages
 * - TaskPageRenderer: async task pages
 * - ReportPageRenderer: report pages
 *
 * @module components/PageRenderer
 */

import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Result } from 'antd';
import { useIntl } from '@umijs/max';
import { WarningOutlined } from '@ant-design/icons';
import { CompositeRenderer } from './CompositeRenderer';
import ResourcePageRenderer from './ResourcePageRenderer';
import OperationPageRenderer from './OperationPageRenderer';
import TaskPageRenderer from './TaskPageRenderer';
import ReportPageRenderer from './ReportPageRenderer';
import {
  contextWithPageState,
  mergePageState,
  outputPatchFromResult,
  projectBindingContext,
} from './runtime';
import type { PageState, PageStatePatch } from './runtime';
import type { JSONValue } from '@/types/dashboard';
import type {
  PageSpec,
  PageExecuteFn,
  TaskStatusResult,
  BindingExecutionContext,
  PageExecutionResult,
  ApprovalStatusResult,
} from '@/types/dashboard';

// ---------------------------------------------------------------------------
// Props
// ---------------------------------------------------------------------------

export interface PageRendererProps {
  /** The page spec */
  pageSpec: PageSpec;
  /** The execute-bound function */
  onExecute: PageExecuteFn;
  /** Preview mode only shows the page structure and forbids triggering real function execution */
  preview?: boolean;
  /** Queries task status (only TaskPage needs it) */
  onQueryStatus?: (taskId: string) => Promise<TaskStatusResult>;
  /** Cancels a task (only TaskPage needs it) */
  onCancelTask?: (taskId: string) => Promise<void>;
  /** Queries approval status (needed when Operation/Task awaits approval) */
  onQueryApprovalStatus?: (approvalId: string) => Promise<ApprovalStatusResult>;
  /** Exports data (only ReportPage needs it) */
  onExport?: (format: 'csv' | 'excel') => Promise<void>;
}

// ---------------------------------------------------------------------------
// the PageRenderer component (a type router)
// ---------------------------------------------------------------------------

const PageRenderer: React.FC<PageRendererProps> = ({
  pageSpec,
  onExecute,
  preview = false,
  onQueryStatus,
  onCancelTask,
  onQueryApprovalStatus,
  onExport,
}) => {
  const { type, bindings } = pageSpec;
  const intl = useIntl();
  const [pageState, setPageState] = useState<PageState>({});
  const pageStateRef = useRef<PageState>({});

  useEffect(() => {
    pageStateRef.current = {};
    setPageState({});
  }, [pageSpec.pageKey]);

  useEffect(() => {
    pageStateRef.current = pageState;
  }, [pageState]);

  const executeWithPageState = useCallback<PageExecuteFn>(
    async (bindingId: string, context: BindingExecutionContext): Promise<PageExecutionResult> => {
      const binding = bindings.find((item) => item.id === bindingId);
      const result = await onExecute(
        bindingId,
        projectBindingContext(binding, contextWithPageState(context, pageStateRef.current)),
      );
      const patch = outputPatchFromResult(binding, result);
      setPageState((current) => {
        const next = mergePageState(current, patch);
        pageStateRef.current = next;
        return next;
      });
      return result;
    },
    [bindings, onExecute],
  );

  // pick the renderer from the page type
  switch (type) {
    case 'composite': {
      if (!pageSpec.composite || pageSpec.composite.sections.length === 0) {
        return (
          <Result
            status="warning"
            title={intl.formatMessage({
              id: 'component.pageRenderer.shell.configErrorTitle',
              defaultMessage: '配置错误',
            })}
            subTitle={intl.formatMessage({
              id: 'component.pageRenderer.shell.missingComposite',
              defaultMessage: '组合页面缺少 composite 配置',
            })}
            icon={<WarningOutlined />}
          />
        );
      }
      return (
        <CompositeRenderer
          sections={pageSpec.composite.sections}
          bindings={bindings}
          onExecute={executeWithPageState}
          preview={preview}
          onPageStateMerge={(key, values, mode) => {
            setPageState((current) => {
              const prev = current[key];
              const nextValue =
                mode === 'merge' && prev && typeof prev === 'object' && !Array.isArray(prev)
                  ? ({ ...(prev as Record<string, JSONValue>), ...values } as never)
                  : (values as never);
              const patch: PageStatePatch = { [key]: nextValue };
              const next = mergePageState(current, patch);
              pageStateRef.current = next;
              return next;
            });
          }}
        />
      );
    }

    case 'resource':
      if (!pageSpec.resource) {
        return (
          <Result
            status="warning"
            title={intl.formatMessage({
              id: 'component.pageRenderer.shell.configErrorTitle',
              defaultMessage: '配置错误',
            })}
            subTitle={intl.formatMessage({
              id: 'component.pageRenderer.shell.missingResource',
              defaultMessage: '资源页面缺少 resource 配置',
            })}
            icon={<WarningOutlined />}
          />
        );
      }
      return (
        <ResourcePageRenderer
          spec={pageSpec.resource}
          bindings={bindings}
          onExecute={executeWithPageState}
          preview={preview}
          title={localizedText(pageSpec.title, 'zh-CN', '')}
        />
      );

    case 'operation':
      if (!pageSpec.operation) {
        return (
          <Result
            status="warning"
            title={intl.formatMessage({
              id: 'component.pageRenderer.shell.configErrorTitle',
              defaultMessage: '配置错误',
            })}
            subTitle={intl.formatMessage({
              id: 'component.pageRenderer.shell.missingOperation',
              defaultMessage: '操作页面缺少 operation 配置',
            })}
            icon={<WarningOutlined />}
          />
        );
      }
      return (
        <OperationPageRenderer
          spec={pageSpec.operation}
          bindings={bindings}
          onExecute={executeWithPageState}
          preview={preview}
          onQueryApprovalStatus={onQueryApprovalStatus}
          onQueryTaskStatus={onQueryStatus}
          title={localizedText(pageSpec.title, 'zh-CN', '')}
        />
      );

    case 'task':
      if (!pageSpec.task) {
        return (
          <Result
            status="warning"
            title={intl.formatMessage({
              id: 'component.pageRenderer.shell.configErrorTitle',
              defaultMessage: '配置错误',
            })}
            subTitle={intl.formatMessage({
              id: 'component.pageRenderer.shell.missingTask',
              defaultMessage: '任务页面缺少 task 配置',
            })}
            icon={<WarningOutlined />}
          />
        );
      }
      return (
        <TaskPageRenderer
          spec={pageSpec.task}
          bindings={bindings}
          onExecute={executeWithPageState}
          preview={preview}
          onQueryStatus={onQueryStatus}
          onCancelTask={onCancelTask}
          onQueryApprovalStatus={onQueryApprovalStatus}
          title={localizedText(pageSpec.title, 'zh-CN', '')}
        />
      );

    case 'report':
      if (!pageSpec.report) {
        return (
          <Result
            status="warning"
            title={intl.formatMessage({
              id: 'component.pageRenderer.shell.configErrorTitle',
              defaultMessage: '配置错误',
            })}
            subTitle={intl.formatMessage({
              id: 'component.pageRenderer.shell.missingReport',
              defaultMessage: '报表页面缺少 report 配置',
            })}
            icon={<WarningOutlined />}
          />
        );
      }
      return (
        <ReportPageRenderer
          spec={pageSpec.report}
          bindings={bindings}
          onExecute={executeWithPageState}
          preview={preview}
          onExport={onExport}
          title={localizedText(pageSpec.title, 'zh-CN', '')}
        />
      );

    default:
      return (
        <Result
          status="error"
          title={intl.formatMessage({
            id: 'component.pageRenderer.shell.unknownType',
            defaultMessage: '未知页面类型',
          })}
          subTitle={intl.formatMessage(
            {
              id: 'component.pageRenderer.shell.unsupportedType',
              defaultMessage: `不支持的页面类型: ${String(type)}`,
            },
            { type: String(type) },
          )}
          icon={<WarningOutlined />}
        />
      );
  }
};

export default PageRenderer;

// ---------------------------------------------------------------------------
// compatibility re-export (zero changes to caller and test import paths)
// ---------------------------------------------------------------------------

export { CompositeRenderer } from './CompositeRenderer';
export { resolveStepParams, RUNTIME_STATE_KEYS } from './runtime';
