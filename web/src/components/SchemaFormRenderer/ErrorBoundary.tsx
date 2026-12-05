/**
 * The SchemaFormRenderer rendering error boundary (2.2).
 *
 * The existing degradation chain only covers "missing schema" (formState.status:'unavailable');
 * with "schema present but malformed" ($ref pointing at missing definitions, items not an object, and so on),
 * an error thrown inside rjsf would break through to a whole-page blank screen. This boundary degrades thrown errors into structured alerts and offers a retry;
 * it resets automatically when the spec content changes (the caller distinguishes by key).
 */
import React from 'react';
import { Alert, Button } from 'antd';
import { getIntl } from '@umijs/max';

interface SchemaFormErrorBoundaryProps {
  children: React.ReactNode;
}

interface SchemaFormErrorBoundaryState {
  error: Error | null;
}

function text(id: string, defaultMessage: string, values?: Record<string, string>): string {
  try {
    return getIntl().formatMessage({ id, defaultMessage }, values);
  } catch {
    return defaultMessage;
  }
}

export default class SchemaFormErrorBoundary extends React.Component<
  SchemaFormErrorBoundaryProps,
  SchemaFormErrorBoundaryState
> {
  state: SchemaFormErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): SchemaFormErrorBoundaryState {
    return { error };
  }

  componentDidCatch(error: Error): void {
    // eslint-disable-next-line no-console
    console.error('[SchemaFormRenderer] form render crashed', error);
  }

  private handleRetry = (): void => {
    this.setState({ error: null });
  };

  render(): React.ReactNode {
    const { error } = this.state;
    if (!error) return this.props.children;
    return (
      <Alert
        type="error"
        showIcon
        title={text('component.schemaFormRenderer.renderCrash.title', '表单渲染失败')}
        description={
          <div>
            {text(
              'component.schemaFormRenderer.renderCrash.detail',
              '表单 schema 或展示配置存在异常（{message}）。请修正 schema，或改用 JSON 模式提交参数。',
              { message: error.message || String(error) },
            )}
            <div style={{ marginTop: 8 }}>
              <Button size="small" onClick={this.handleRetry}>
                {text('component.schemaFormRenderer.renderCrash.retry', '重试渲染')}
              </Button>
            </div>
          </div>
        }
      />
    );
  }
}
