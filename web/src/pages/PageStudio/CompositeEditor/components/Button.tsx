import { Tag } from 'antd';
import { FormattedMessage, getIntl, useIntl } from '@umijs/max';
import type { ComponentDef } from '../registry';
import { EVENTS } from '../actions';
import { spanSchema } from './shared';

// Display name/propSchema titles are resolved via getIntl (module-level evaluation, precedent services/api/bugs.ts);
// the type/scaffold values are the stored payload (PageSpec contract); the Chinese defaults stay untouched.
const intl = getIntl();

export const button: ComponentDef = {
  type: 'button',
  name: intl.formatMessage({
    id: 'pages.pageStudio.editor.component.button.name',
    defaultMessage: '按钮',
  }),
  events: [EVENTS.onClick],
  icon: (
    <Tag>
      <FormattedMessage id="pages.pageStudio.editor.component.button.name" defaultMessage="按钮" />
    </Tag>
  ),
  category: 'basic',
  propSchema: () => ({
    type: 'object',
    properties: {
      title: {
        type: 'string',
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.component.button.prop.title',
          defaultMessage: '按钮文案',
        }),
        default: '按钮',
      },
      btnStyle: {
        type: 'string',
        title: intl.formatMessage({
          id: 'pages.pageStudio.editor.component.button.prop.btnStyle',
          defaultMessage: '样式',
        }),
        enum: ['default', 'primary', 'danger'],
        enumNames: [
          intl.formatMessage({
            id: 'pages.pageStudio.editor.component.button.style.default',
            defaultMessage: '默认',
          }),
          intl.formatMessage({
            id: 'pages.pageStudio.editor.component.button.style.primary',
            defaultMessage: '主要',
          }),
          intl.formatMessage({
            id: 'pages.pageStudio.editor.component.button.style.danger',
            defaultMessage: '危险',
          }),
        ],
        default: 'default',
      },
      span: spanSchema(),
    },
  }),
  scaffold: () => ({ title: '按钮', btnStyle: 'default', span: 6 }),
  Preview: ({ node }) => {
    const intlPreview = useIntl();
    return (
      <button
        className={`ant-btn ant-btn-sm${node.props.btnStyle === 'primary' ? ' ant-btn-primary' : ''}${
          node.props.btnStyle === 'danger' ? ' ant-btn-primary ant-btn-dangerous' : ''
        }`}
        type="button"
      >
        {String(
          node.props.title ??
            intlPreview.formatMessage({
              id: 'pages.pageStudio.editor.component.button.name',
              defaultMessage: '按钮',
            }),
        )}
      </button>
    );
  },
};
