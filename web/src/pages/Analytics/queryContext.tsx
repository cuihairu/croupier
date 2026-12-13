import React from 'react';
import { Space, Tag, Tooltip } from 'antd';
import { useIntl } from '@umijs/max';
import type { CoreMetricSourceMeta } from '@/services/api/analytics';
import {
  freshnessLabel,
  metricStateDefaultMessage,
  metricStateKind,
  metricStateMessageId,
  metricStateTone,
} from './metricState';

// DATA-007: one strip that answers, for any analytics page, "what am I
// looking at?".
//
// Before this, each page disclosed a different subset in a different wording:
// the retention page had timezone/computedAt, the warehouse page had
// state/timezone/freshness, and overview/payments disclosed neither the
// business timezone nor where the numbers came from. The result was that one
// dashboard could show two numbers of equal visual weight while only one of
// them was comparable (different timezone, different source, a mixed-currency
// window, a window that has not matured).
//
// The bar renders ONLY what the page actually knows. A field the payload did
// not disclose stays absent instead of being defaulted to "UTC" or "ok":
// inventing a timezone is exactly the kind of fabrication this contract exists
// to prevent.
export type AnalyticsQueryContext = {
  /** Scope the response was produced for. */
  gameId?: string;
  env?: string;
  /** Business-day range the response covers. */
  from?: string;
  to?: string;
  /** Business timezone used for the day boundaries (D4). */
  timezone?: string;
  /** Unit of the displayed numbers, e.g. "users / cents / percent". */
  unit?: string;
  /** Core-metric state, when the backend discloses one. */
  state?: string;
  /** "as of" stamp for the newest included record. */
  freshness?: string;
  /** Retention recompute time (the retention page's freshness analogue). */
  computedAt?: string;
  /** True when any row only has the pre-migration computed-window data. */
  legacy?: boolean;
  /** Page-level disclosures, rendered in the meaning tooltip. */
  notes?: string[];
};

// contextFromMeta folds a core-metric source meta into a query context so
// pages that consume the unified envelope need no per-field mapping.
export function contextFromMeta(
  meta?: CoreMetricSourceMeta | null,
  extra?: Partial<AnalyticsQueryContext>,
): AnalyticsQueryContext {
  return {
    ...extra,
    timezone: extra?.timezone || meta?.timezone,
    state: extra?.state || meta?.state,
    freshness: extra?.freshness || meta?.freshness,
    notes: [...(extra?.notes || []), ...(meta?.note ? [meta.note] : [])],
  };
}

// provenanceLines renders a source meta as technical "where did this number
// come from" lines. The identifiers stay verbatim (they are the same strings
// an operator greps in the logs); the surrounding labels are localized.
export function provenanceLines(meta?: CoreMetricSourceMeta | null): string[] {
  if (!meta) return [];
  return [
    meta.source ? `source: ${meta.source}` : '',
    meta.authoritativeTable ? `table: ${meta.authoritativeTable}` : '',
    meta.approximation ? `approximation: ${meta.approximation}` : '',
    meta.scope ? `scope: ${meta.scope}` : '',
    meta.authoritative === false ? 'authoritative: false' : '',
  ].filter(Boolean);
}

function hasAnyValue(ctx?: AnalyticsQueryContext | null): boolean {
  if (!ctx) return false;
  const scalars: Array<string | undefined> = [
    ctx.gameId,
    ctx.env,
    ctx.from,
    ctx.to,
    ctx.timezone,
    ctx.unit,
    ctx.state,
    ctx.freshness,
    ctx.computedAt,
  ];
  if (scalars.some((value) => (value || '').trim() !== '')) return true;
  return Boolean(ctx.legacy) || (ctx.notes || []).length > 0;
}

export default function AnalyticsContextBar({
  ctx,
  provenance,
  extra,
}: {
  ctx?: AnalyticsQueryContext | null;
  /** Source metas backing the numbers (one or one per metric group). */
  provenance?: CoreMetricSourceMeta | Array<CoreMetricSourceMeta | null | undefined> | null;
  /** Page-specific trailing tags (already-rendered React nodes). */
  extra?: React.ReactNode;
}) {
  const intl = useIntl();
  const metas = (Array.isArray(provenance) ? provenance : [provenance]).filter(
    Boolean,
  ) as CoreMetricSourceMeta[];
  const notes = [...(ctx?.notes || []), ...metas.flatMap((m) => (m.note ? [m.note] : []))]
    .map((n) => (n || '').trim())
    .filter(Boolean);
  const lines = metas.flatMap((m) => provenanceLines(m));
  if (!hasAnyValue(ctx) && !extra && lines.length === 0 && notes.length === 0) return null;

  const c = ctx || {};
  const scope = [c.gameId, c.env].filter(Boolean).join(' / ');
  const range = c.from && c.to ? `${c.from} ~ ${c.to}` : c.from || c.to || '';
  const kind = c.state ? metricStateKind(c.state) : null;
  const fresh = freshnessLabel(c.freshness);
  const computedAt = freshnessLabel(c.computedAt);
  const meaning = [...lines, ...notes];

  return (
    <Space
      orientation="vertical"
      size={4}
      style={{ width: '100%' }}
      data-testid="analytics-context"
    >
      <Space wrap size={4}>
        {scope ? (
          <Tag>
            {intl.formatMessage({
              id: 'pages.analytics.context.scope',
              defaultMessage: '范围',
            })}
            : {scope}
          </Tag>
        ) : null}
        {range ? (
          <Tag>
            {intl.formatMessage({
              id: 'pages.analytics.context.range',
              defaultMessage: '日期',
            })}
            : {range}
          </Tag>
        ) : null}
        {c.timezone ? (
          <Tag>
            {intl.formatMessage({
              id: 'pages.analytics.context.timezone',
              defaultMessage: '业务时区',
            })}
            : {c.timezone}
          </Tag>
        ) : null}
        {c.unit ? (
          <Tag>
            {intl.formatMessage({
              id: 'pages.analytics.context.unit',
              defaultMessage: '单位',
            })}
            : {c.unit}
          </Tag>
        ) : null}
        {kind ? (
          <Tag color={metricStateTone(kind)}>
            {intl.formatMessage({
              id: metricStateMessageId(kind),
              defaultMessage: metricStateDefaultMessage(kind),
            })}
          </Tag>
        ) : null}
        {fresh ? (
          <Tag>
            {intl.formatMessage({
              id: 'pages.analytics.context.freshness',
              defaultMessage: '数据截至',
            })}
            : {fresh}
          </Tag>
        ) : null}
        {computedAt ? (
          <Tag>
            {intl.formatMessage({
              id: 'pages.analytics.context.computedAt',
              defaultMessage: '最近回算',
            })}
            : {computedAt}
          </Tag>
        ) : null}
        {c.legacy ? (
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.analytics.context.legacyHint',
              defaultMessage:
                '部分 cohort 为升级前数据：仅持久化了已算出的窗口，未成熟/不可用窗口无法区分',
            })}
          >
            <Tag color="orange">
              {intl.formatMessage({
                id: 'pages.analytics.context.legacy',
                defaultMessage: '旧版数据',
              })}
            </Tag>
          </Tooltip>
        ) : null}
        {meaning.length > 0 ? (
          <Tooltip title={meaning.join(' · ')}>
            <Tag>
              {intl.formatMessage({
                id: 'pages.analytics.context.notes',
                defaultMessage: '口径说明',
              })}
            </Tag>
          </Tooltip>
        ) : null}
        {extra}
      </Space>
    </Space>
  );
}
