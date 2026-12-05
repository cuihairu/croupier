import { getIntl } from '@umijs/max';
import type { FormPresentationSpec } from '@/types/dashboard';
import { TARGET_ENV_OPTIONS } from './constants';

// The jsonSchema title is UI copy resolved via getIntl at module load (SelectLang language switches reload the whole page and re-evaluate);
// placeholder / enumOptions label are spec.LocalizedText spec data and are not migrated
const intl = getIntl();

export const CLONE_FORM_SPEC: FormPresentationSpec = {
  jsonSchema: {
    type: 'object',
    required: ['targetEnv'],
    properties: {
      targetEnv: {
        type: 'string',
        title: intl.formatMessage({
          id: 'pages.assignments.schema.form.clone.targetEnv',
          defaultMessage: '目标环境',
        }),
        enum: TARGET_ENV_OPTIONS.map((option) => option.value),
      },
    },
  },
  fields: [
    {
      key: 'targetEnv',
      widget: 'Select',
      enumOptions: TARGET_ENV_OPTIONS.map((option) => ({
        value: option.value,
        label: { 'zh-CN': option.label },
      })),
    },
  ],
};
