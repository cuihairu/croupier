/**
 * F7: FormGroupSpec group rendering (a custom root-level ObjectFieldTemplate).
 *
 * Only root-level objects enable grouping (nested objects go through the antd default template); groups
 * render as an antd Card (title takes LocalizedText, collapsible collapse); the field grid width
 * priority is: FormFieldSpec.width (x-width / __fieldWidths) > formContext.colSpan > the antd default.
 * Group and width metadata are injected into formContext by deriveRuntimeSchema
 * (__groups/__fieldGroups/__fieldWidths).
 */

import { Card, Col, Collapse, Row } from 'antd';
import { Templates as AntdTemplates } from '@rjsf/antd';
import type {
  ObjectFieldTemplateProps,
  ObjectFieldTemplatePropertyType,
  RJSFSchema,
} from '@rjsf/utils';
import type { FormGroupSpec } from '@/types/dashboard';
import { localizedText } from '@/utils/localizedText';
import { currentUiLocale } from '@/utils/uiLocale';
import { primarySchemaType } from '@/utils/schemaDialect';

type TemplateProps = ObjectFieldTemplateProps;

interface GroupedFormContext {
  colSpan?: number;
  rowGutter?: number;
  __groups?: FormGroupSpec[];
  __fieldGroups?: Record<string, string>;
  __fieldWidths?: Record<string, number>;
}

function fieldSchemaType(element: ObjectFieldTemplatePropertyType): string | undefined {
  const schema = (element.content as { props?: { schema?: RJSFSchema } }).props?.schema;
  // SUI-009: a type array (3.1 union/nullable) takes the first non-null primary type, consistent
  // with primarySchemaType ("null" is always last after normalization).
  return primarySchemaType(schema);
}

function isTextarea(element: ObjectFieldTemplatePropertyType): boolean {
  const uiSchema = (element.content as { props?: { uiSchema?: Record<string, unknown> } }).props
    ?.uiSchema;
  const uiWidget = uiSchema?.['ui:widget'];
  const uiOptions = uiSchema?.['ui:options'] as { widget?: unknown } | undefined;
  return uiWidget === 'textarea' || uiOptions?.widget === 'textarea';
}

function defaultSpan(element: ObjectFieldTemplatePropertyType, count: number): number {
  const type = fieldSchemaType(element);
  if (count < 2 || type === 'object' || type === 'array' || isTextarea(element)) return 24;
  return 12;
}

/** SUI-028: the protocol width is in 12-column grid units; the antd Col uses 24 columns. An explicit width
 * is converted by multiplying by 2 (`width: 6` -> `.ant-col-12`); `0` (unset) and out-of-range values are
 * treated as unset; formContext.colSpan is already an antd column count and is kept as-is. */
function spanFor(
  element: ObjectFieldTemplatePropertyType,
  count: number,
  ctx: GroupedFormContext,
): number {
  const width = ctx.__fieldWidths?.[element.name];
  if (typeof width === 'number' && width >= 1 && width <= 12) return width * 2;
  if (typeof ctx.colSpan === 'number') return ctx.colSpan;
  return defaultSpan(element, count);
}

export interface ResponsiveSpan {
  xs?: number;
  md?: number;
  lg?: number;
}

/** SUI-028: wide screens get multiple columns, narrow screens take the full row. On narrow screens
 * (xs < 768px) every field takes a full row (span=24); on medium screens (md >= 768px) half the grid
 * span rounded up (at least 12); on large screens (lg >= 992px) the full span; a full-row span (24) is
 * identical across all three tiers to prevent scaling overflow. */
export function responsiveSpanFor(span: number): ResponsiveSpan {
  const full = span >= 24;
  return {
    xs: 24,
    md: full ? 24 : Math.max(12, Math.ceil(span / 2)),
    lg: span,
  };
}

function renderRow(
  elements: ObjectFieldTemplatePropertyType[],
  ctx: GroupedFormContext,
  keyPrefix: string,
) {
  const gutter = ctx.rowGutter ?? 24;
  return (
    <Row gutter={gutter}>
      {elements
        .filter((element) => !element.hidden)
        .map((element) => {
          const span = spanFor(element, elements.length, ctx);
          const responsive = responsiveSpanFor(span);
          return (
            <Col key={`${keyPrefix}-${element.name}`} span={span} {...responsive}>
              {element.content}
            </Col>
          );
        })}
    </Row>
  );
}

/** The root-level group template; delegates to the antd default template when non-root / ungrouped and without width overrides. */
export function GroupedObjectFieldTemplate(props: TemplateProps) {
  const { fieldPathId, registry } = props;
  const ctx = (registry.formContext ?? {}) as GroupedFormContext;
  const groups = ctx.__groups;
  const hasWidths = !!ctx.__fieldWidths && Object.keys(ctx.__fieldWidths).length > 0;
  const isRoot = fieldPathId.path.length === 0;
  if (!isRoot || (!groups?.length && !hasWidths)) {
    const Default = AntdTemplates.ObjectFieldTemplate;
    if (Default) return <Default {...props} />;
    return null;
  }

  const fieldGroups = ctx.__fieldGroups ?? {};
  const ungrouped: ObjectFieldTemplatePropertyType[] = [];
  const byGroup = new Map<string, ObjectFieldTemplatePropertyType[]>();
  for (const element of props.properties) {
    const groupKey = fieldGroups[element.name];
    if (!groupKey) {
      ungrouped.push(element);
      continue;
    }
    const bucket = byGroup.get(groupKey);
    if (bucket) bucket.push(element);
    else byGroup.set(groupKey, [element]);
  }

  return (
    <fieldset id={fieldPathId.$id}>
      {ungrouped.length ? renderRow(ungrouped, ctx, 'ungrouped') : null}
      {groups
        ?.filter((group) => (byGroup.get(group.key) ?? []).length > 0)
        .map((group) => {
          const elements = byGroup.get(group.key) ?? [];
          const body = renderRow(elements, ctx, group.key);
          // SUI-024: group titles follow the current language (the unified fallback chain lives in localizedText)
          const title = localizedText(group.title, currentUiLocale(), group.key);
          if (group.collapsible) {
            // antd v6 Card has no collapsible; use Collapse for collapsible groups
            return (
              <Collapse
                key={group.key}
                size="small"
                defaultActiveKey={group.collapsed ? [] : [group.key]}
                style={{ marginBottom: 16 }}
                items={[{ key: group.key, label: title, children: body }]}
                data-testid={`group-${group.key}`}
              />
            );
          }
          return (
            <Card
              key={group.key}
              size="small"
              title={title}
              style={{ marginBottom: 16 }}
              data-testid={`group-${group.key}`}
            >
              {body}
            </Card>
          );
        })}
    </fieldset>
  );
}

/** The form-templates registry set. */
export const customTemplates = {
  ObjectFieldTemplate: GroupedObjectFieldTemplate,
} as const;
