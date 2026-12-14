import { request } from '@umijs/max';
import { getScope } from '@/stores/scope';
import { createEventSource } from '../core/http';
import type { JSONValue } from '@/types/dashboard';

type AnalyticsParams = Record<string, JSONValue>;

function normalizeAnalyticsParams(params?: AnalyticsParams): AnalyticsParams {
  const source = { ...(params || {}) };
  if (source.startDate == null && source.start != null) source.startDate = source.start;
  if (source.endDate == null && source.end != null) source.endDate = source.end;
  delete source.start;
  delete source.end;
  return source;
}

function analyticsRequestParams(params?: AnalyticsParams) {
  return withAnalyticsScope(normalizeAnalyticsParams(params));
}

function withAnalyticsScope(params?: AnalyticsParams): AnalyticsParams {
  const scope = getScope();
  return {
    ...(params || {}),
    ...(params?.gameId ? {} : scope.gameId ? { gameId: scope.gameId } : {}),
    ...(params?.env ? {} : scope.env ? { env: scope.env } : {}),
  };
}

// Overview KPI

// DATA-004: how a money figure's currency dimension reads. "single" means the
// window recorded one currency so a combined total is valid; "mixed" means the
// combined total is withheld and revenueByCurrency is the only valid view;
// "none" means the window has no revenue rows at all.
export type AnalyticsCurrencyState = 'none' | 'single' | 'mixed';

// One currency's slice of a money aggregate (DATA-004). Amounts of different
// currencies are never added together, on the backend or in the UI.
export type AnalyticsCurrencyAmount = {
  currency: string;
  revenue: number;
  transactions: number;
  payers: number;
};

function currencyState(state?: string | null): AnalyticsCurrencyState {
  return state === 'single' || state === 'mixed' ? state : 'none';
}

// Revenue trend points arrive per (date, currency). Grouping them by currency
// keeps each currency its own time series: the amounts stay comparable and are
// never summed into one line. An empty currency is its own bucket (the record
// declared no currency code).
function groupRevenuePointsByCurrency(
  points: Array<{ date?: string; revenue?: number; value?: number; currency?: string }>,
): Array<{ currency: string; points: [string, number][] }> {
  const buckets = new Map<string, [string, number][]>();
  points.forEach((point) => {
    const currency = point.currency || '';
    const list = buckets.get(currency) || [];
    list.push([point.date || '', Number(point.revenue ?? point.value ?? 0)]);
    buckets.set(currency, list);
  });
  return Array.from(buckets.entries())
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([currency, pts]) => ({ currency, points: pts }));
}

// RetentionMetric mirrors the backend retention figure (DATA-027): value is
// only meaningful when status is "ok", and 0 is a real zero.
export type AnalyticsRetentionMetric = {
  value?: number | null;
  status?: string;
  cohorts?: number;
  sampled?: boolean;
};

// Only an "ok" status carries a number; pending/no_source stay null so the
// UI renders the unavailable placeholder instead of a fabricated value.
function retentionValue(metric?: AnalyticsRetentionMetric | null): number | null {
  if (!metric || metric.status !== 'ok' || metric.value == null) return null;
  return metric.value;
}

// PeakOnlineMeta mirrors the backend peak-online disclosure (DATA-028): the
// day-boundary timezone, the sampling granularity and the covered day range,
// so a day without observations is never drawn as a zero.
export type AnalyticsPeakOnlineMeta = {
  timezone?: string;
  granularitySeconds?: number;
  sampled?: boolean;
  totalDays?: number;
  coveredDays?: number;
  coveredFrom?: string;
  coveredTo?: string;
};

export async function fetchAnalyticsOverview(params?: AnalyticsParams) {
  const response = await request<{
    metrics?: {
      dau?: number;
      wau?: number;
      mau?: number;
      newUsers?: number;
      revenue?: number;
      arpu?: number;
      arppu?: number;
      payingRate?: number;
      // DATA-027: retention status distinguishes a real zero ("ok", value 0)
      // from an immature window ("pending") and an absent source ("no_source").
      retentionD1?: AnalyticsRetentionMetric;
      retentionD7?: AnalyticsRetentionMetric;
      retentionD30?: AnalyticsRetentionMetric;
      // DATA-027/DATA-004 shared disclosure family: revenue/arpu/arppu are
      // only valid on a single-currency window ("single"). On "mixed" they
      // arrive 0 and revenueByCurrency is the only valid revenue view.
      currencyState?: string;
      currency?: string;
      revenueByCurrency?: Array<{
        currency?: string;
        revenue?: number;
        transactions?: number;
        payers?: number;
      }>;
    };
    peakOnline?: {
      points?: Array<{ date?: string; value?: number }>;
      meta?: AnalyticsPeakOnlineMeta;
    };
    trends?: {
      newUsers?: Array<{ date?: string; value?: number }>;
      activeUsers?: Array<{ date?: string; value?: number }>;
      // DATA-004: revenue points are per (date, currency); a mixed window has
      // several points per date.
      revenue?: Array<{ date?: string; revenue?: number; value?: number; currency?: string }>;
    };
    // DATA-002/D9: the backend declares per metric group where the numbers
    // came from (authoritative table, scope, business timezone, approximation,
    // state, freshness). Dropping it on the client is what let the old
    // dashboard show a relational mirror and a warehouse aggregate with the
    // same visual weight.
    sources?: Record<string, CoreMetricSourceMeta>;
  }>('/api/v1/analytics/overview', { params: analyticsRequestParams(params) });
  const metrics = response.metrics || {};
  const trends = response.trends || {};
  const tuple = (items?: Array<{ date?: string; value?: number }>) =>
    (items || []).map((item) => [item.date || '', Number(item.value || 0)] as [string, number]);
  return {
    dau: metrics.dau ?? 0,
    mau: metrics.mau ?? 0,
    newUsers: metrics.newUsers ?? 0,
    revenue: metrics.revenue ?? 0,
    arpu: metrics.arpu ?? 0,
    arppu: metrics.arppu ?? 0,
    payRate: metrics.payingRate == null ? null : metrics.payingRate * 100,
    wau: metrics.wau ?? 0,
    registeredTotal: null,
    d1: retentionValue(metrics.retentionD1),
    d7: retentionValue(metrics.retentionD7),
    d30: retentionValue(metrics.retentionD30),
    currencyState: currencyState(metrics.currencyState),
    currency: metrics.currency || '',
    revenueByCurrency: (metrics.revenueByCurrency || []).map((row) => ({
      currency: row.currency || '',
      revenue: Number(row.revenue || 0),
      transactions: Number(row.transactions || 0),
      payers: Number(row.payers || 0),
    })),
    retention: {
      d1: metrics.retentionD1 ?? null,
      d7: metrics.retentionD7 ?? null,
      d30: metrics.retentionD30 ?? null,
    },
    series: {
      newUsers: tuple(trends.newUsers),
      // DATA-028: the real per-day peak of the online series. The old
      // mapping of trends.activeUsers (daily active users) was a different
      // metric wearing the peak-online label.
      peakOnline: (response.peakOnline?.points || []).map(
        (point) => [point.date || '', Number(point.value || 0)] as [string, number],
      ),
      // DATA-004: revenue points are per (date, currency). On a mixed window
      // the single-currency series is withheld from the UI and the
      // per-currency series below is the valid view.
      revenue:
        currencyState(metrics.currencyState) === 'mixed'
          ? []
          : (trends.revenue || []).map(
              (item) =>
                [item.date || '', Number(item.revenue ?? item.value ?? 0)] as [string, number],
            ),
      revenueSeriesByCurrency: groupRevenuePointsByCurrency(trends.revenue || []),
    },
    peakOnlineMeta: response.peakOnline?.meta ?? null,
    // D9: the source map travels with the numbers. Keys are metric groups
    // ("activity" / "newUsers" / "payments").
    sources: response.sources || {},
  };
}

// Unified core-metric contract (DATA-006).
//
// One envelope per metric: window, dimensions, denominator, source metadata
// (authoritative table / approximation / freshness / state) and an explicit
// unavailable reason. A missing warehouse, a failed query or an empty window
// arrives as state 'disabled' / 'unavailable' / 'no_data' with an empty point
// list — never as a numeric zero, so the UI can render the difference.
export type CoreMetricName = 'dau' | 'new_users' | 'revenue' | 'online' | 'retention';

export type CoreMetricState = 'ok' | 'no_data' | 'unavailable' | 'disabled';

export type CoreMetricSourceMeta = {
  source?: string;
  authoritativeTable?: string;
  authoritative?: boolean;
  scope?: string;
  timezone?: string;
  approximation?: string;
  state?: string;
  freshness?: string;
  note?: string;
};

export type CoreMetricWindow = {
  from?: string;
  to?: string;
  timezone?: string;
  granularity?: string;
};

export type CoreMetricDenominator = {
  kind?: string;
  description?: string;
};

export type CoreMetricPoint = {
  date?: string;
  bucket?: string;
  currency?: string;
  cohort?: string;
  window?: number;
  count?: number;
  revenue?: number;
  refunds?: number;
  net?: number;
  retained?: number;
  users?: number;
  rate?: number;
  state?: string;
  reason?: string;
};

export type CoreMetricResponse = {
  metric?: CoreMetricName;
  window?: CoreMetricWindow;
  dimensions?: string[];
  denominator?: CoreMetricDenominator;
  source?: CoreMetricSourceMeta;
  state?: CoreMetricState;
  reason?: string;
  points?: CoreMetricPoint[];
};

export async function fetchCoreMetric(metric: CoreMetricName, params?: AnalyticsParams) {
  return request<CoreMetricResponse>('/api/v1/analytics/core-metrics', {
    params: analyticsRequestParams({ ...(params || {}), metric }),
  });
}

// Retention cohorts with per-window states (DATA-005): windowStates is the
// authoritative record — an immature/unavailable window carries no rate, so a
// pending window is never rendered as 0%. The legacy `retention` array holds
// computed windows only and is kept as a fallback for pre-migration rows.
export type AnalyticsRetentionWindowState = {
  window: number;
  state: string;
  users?: number;
  retained?: number;
  rate?: number | null;
};

export type AnalyticsRetentionCohort = {
  cohort: string;
  users: number;
  retention?: number[];
  windowStates?: AnalyticsRetentionWindowState[] | null;
  timezone?: string;
  computedAt?: string;
};

export type AnalyticsRetentionResponse = {
  cohorts?: AnalyticsRetentionCohort[];
  // DATA-007/D9: page-level source declaration. Legacy rows (pre-migration
  // 0071) carry no timezone of their own, so this is the only timezone they
  // can be interpreted with; state no_data means the window is empty rather
  // than "everyone churned".
  sources?: Record<string, CoreMetricSourceMeta>;
};

// Retention (cohort)
export async function fetchAnalyticsRetention(params?: AnalyticsParams) {
  return request<AnalyticsRetentionResponse>('/api/v1/analytics/retention', {
    params: analyticsRequestParams(params),
  });
}

// Realtime screen
export async function fetchAnalyticsRealtime(params?: AnalyticsParams) {
  return request('/api/v1/analytics/realtime', { params: analyticsRequestParams(params) });
}

export function openAnalyticsRealtimeEventSource(params?: AnalyticsParams) {
  const scoped = withAnalyticsScope(params);
  return createEventSource('/api/v1/analytics/realtime', {
    params: Object.fromEntries(
      Object.entries(scoped)
        .filter(([, value]) => value !== undefined && value !== null)
        .map(([key, value]) => [
          key,
          typeof value === 'string' || typeof value === 'number' ? value : JSON.stringify(value),
        ]),
    ),
  });
}

export async function fetchRealtimeSeries(params: AnalyticsParams) {
  const source = analyticsRequestParams(params);
  if (
    source.duration == null &&
    typeof source.startDate === 'string' &&
    typeof source.endDate === 'string'
  ) {
    const start = Date.parse(source.startDate);
    const end = Date.parse(source.endDate);
    if (Number.isFinite(start) && Number.isFinite(end) && end > start) {
      source.duration = Math.max(1, Math.ceil((end - start) / 60000));
    }
  }
  delete source.startDate;
  delete source.endDate;
  const response = await request<{
    series?: {
      users?: Array<{ timestamp?: string; value?: number }>;
      events?: Array<{ timestamp?: string; value?: number }>;
    };
  }>('/api/v1/analytics/realtime/series', {
    params: source,
  });
  const toTuples = (items?: Array<{ timestamp?: string; value?: number }>) =>
    (items || []).map(
      (item) => [item.timestamp || '', Number(item.value || 0)] as [string, number],
    );
  return {
    online: toTuples(response.series?.users),
    active5MSum: toTuples(response.series?.events),
    active15MSum: [],
    revenueCents: [],
  };
}

// Behavior events and funnel
export async function fetchAnalyticsEvents(params?: AnalyticsParams) {
  const source = analyticsRequestParams(params);
  if (source.eventType == null && source.event != null) source.eventType = source.event;
  delete source.event;
  const response = await request<{
    items?: Array<{ eventType?: string; userId?: string; data?: JSONValue; timestamp?: string }>;
    total?: number;
  }>('/api/v1/analytics/behavior/events', { params: source });
  return {
    events: (response.items || []).map((item) => ({
      event: item.eventType || '',
      userId: item.userId || '',
      time: item.timestamp || '',
      data: item.data,
    })),
    total: response.total || 0,
  };
}
export type AnalyticsFunnelEntity = {
  entity: string;
  startedUsers: number;
  completedUsers: number;
  overallConversion: number | null;
};

export async function fetchAnalyticsFunnel(params?: AnalyticsParams) {
  const source = analyticsRequestParams(params);
  if (typeof source.steps === 'string') {
    source.steps = source.steps
      .split(',')
      .map((item) => item.trim())
      .filter(Boolean);
  }
  const response = await request<{
    steps?: Array<{
      step?: string;
      users?: number;
      conversionRate?: number | null;
      dropOffRate?: number | null;
      state?: string;
      observedEvents?: number;
      missingReason?: string;
    }>;
    entityProp?: string;
    missingSteps?: string[];
    unattributedEvents?: number;
    entities?: Array<{
      entity?: string;
      startedUsers?: number;
      completedUsers?: number;
      overallConversion?: number | null;
    }>;
  }>('/api/v1/analytics/behavior/funnel', { params: source });
  return {
    steps: (response.steps || []).map((item) => {
      // DATA-038: an explicit non-ok state (missing instrumentation / empty
      // upstream) means "no rate", never 0%. Legacy payloads without a state
      // keep their original numeric mapping.
      const gap = item.state != null && item.state !== 'ok';
      const conversion = gap ? null : (item.conversionRate ?? 0);
      return {
        step: item.step || '',
        users: item.users || 0,
        rate: conversion,
        conversionRate: conversion,
        dropOffRate: gap ? null : (item.dropOffRate ?? 0),
        state: item.state || '',
        observedEvents: item.observedEvents ?? 0,
        missingReason: item.missingReason || '',
      };
    }),
    ...(response.missingSteps ? { missingSteps: response.missingSteps } : {}),
    ...(response.entities
      ? {
          entityProp: response.entityProp || '',
          unattributedEvents: response.unattributedEvents || 0,
          entities: response.entities.map((e): AnalyticsFunnelEntity => ({
            entity: e.entity || '',
            startedUsers: e.startedUsers || 0,
            completedUsers: e.completedUsers || 0,
            overallConversion: e.overallConversion ?? null,
          })),
        }
      : {}),
  };
}

// Behavior paths (Top N)
export async function fetchAnalyticsPaths(params?: AnalyticsParams) {
  const source = analyticsRequestParams(params);
  if (source.depth == null && source.steps != null) source.depth = source.steps;
  delete source.steps;
  const response = await request<{
    paths?:
      | { items?: Array<{ path?: string | string[]; groups?: number; count?: number }> }
      | Array<{ path?: string | string[]; groups?: number; count?: number }>;
  }>('/api/v1/analytics/behavior/paths', { params: source });
  const paths = (Array.isArray(response.paths) ? response.paths : response.paths?.items || []).map(
    (item) => ({
      path: Array.isArray(item.path) ? item.path.join('>') : item.path || '',
      groups: item.groups ?? item.count ?? 0,
    }),
  );
  return { paths };
}

// Feature adoption
export async function fetchAnalyticsAdoption(params?: AnalyticsParams) {
  const source = analyticsRequestParams(params);
  if (source.feature == null && typeof source.features === 'string') {
    source.feature = source.features.split(',')[0] || '';
  }
  delete source.features;
  const response = await request<{
    features?: Array<{
      feature?: string;
      users?: number;
      adoptionRate?: number;
      frequency?: number;
    }>;
  }>('/api/v1/analytics/behavior/adoption', { params: source });
  return {
    features: (response.features || []).map((item) => ({
      feature: item.feature || '',
      groups: item.users || 0,
      rate: item.adoptionRate == null ? 0 : item.adoptionRate * 100,
      frequency: item.frequency || 0,
    })),
    baseline: 0,
  };
}

export async function fetchAnalyticsAdoptionBreakdown(params?: AnalyticsParams) {
  const source = analyticsRequestParams(params);
  if (source.feature == null && typeof source.features === 'string') {
    source.feature = source.features.split(',')[0] || '';
  }
  delete source.features;
  const response = await request<{
    bySegment?: {
      regions?: Record<string, number>;
      platforms?: Record<string, number>;
      roles?: Record<string, number>;
    };
  }>('/api/v1/analytics/behavior/adoption/breakdown', { params: source });
  const by = String(source.by || 'channel');
  const segmentKey = by === 'platform' ? 'platforms' : by === 'country' ? 'roles' : 'regions';
  const values = response.bySegment?.[segmentKey] || {};
  return {
    by,
    rows: Object.entries(values).map(([dim, groups]) => ({ dim, groups, baseline: 0, rate: 0 })),
  };
}

// Payments
export async function fetchAnalyticsPaymentsSummary(params?: AnalyticsParams) {
  const source = analyticsRequestParams(params);
  if (source.groupBy == null) source.groupBy = 'day';
  const response = await request<{
    // DATA-004: buckets are per (date, currency). currencyState discloses
    // whether a combined revenue total exists for the window ("single") or
    // the per-bucket rows are the only valid view ("mixed").
    items?: Array<{
      date?: string;
      revenue?: number;
      transactions?: number;
      users?: number;
      currency?: string;
    }>;
    currencyState?: string;
    currency?: string;
    revenueByCurrency?: Array<{
      currency?: string;
      revenue?: number;
      transactions?: number;
      payers?: number;
    }>;
    // DATA-007/D9: origin, scope, business timezone and availability of the
    // payments figures.
    sources?: Record<string, CoreMetricSourceMeta>;
  }>('/api/v1/analytics/payments/summary', { params: source });
  const items = (response.items || []).map((item) => ({
    date: item.date || '',
    revenue: Number(item.revenue || 0),
    transactions: Number(item.transactions || 0),
    users: Number(item.users || 0),
    currency: item.currency || '',
  }));
  const state = currencyState(response.currencyState);
  return {
    currencyState: state,
    currency: response.currency || '',
    // DATA-004: on a mixed window the backend sends no combined revenue total
    // — only this breakdown, so the UI shows the split instead of a sum.
    revenueByCurrency: (response.revenueByCurrency || []).map((row) => ({
      currency: row.currency || '',
      revenue: Number(row.revenue || 0),
      transactions: Number(row.transactions || 0),
      payers: Number(row.payers || 0),
    })),
    totals: {
      // A combined revenue total only exists on a single-currency window;
      // summing the per-currency rows would add amounts of different
      // currencies together, so the total is withheld on "mixed".
      revenue: state === 'mixed' ? 0 : items.reduce((sum, item) => sum + item.revenue, 0),
      transactions: items.reduce((sum, item) => sum + item.transactions, 0),
      users: items.reduce((sum, item) => sum + item.users, 0),
    },
    byChannel: [],
    byPlatform: [],
    byCountry: [],
    byRegion: [],
    byCity: [],
    byProduct: [],
    items,
    sources: response.sources || {},
  };
}
export async function fetchAnalyticsTransactions(params?: AnalyticsParams) {
  const source = analyticsRequestParams(params);
  if (source.pageSize == null && source.size != null) source.pageSize = source.size;
  delete source.size;
  const response = await request<{
    items?: Array<{
      id?: string;
      userId?: string;
      productId?: string;
      amount?: number;
      currency?: string;
      status?: string;
      paymentMethod?: string;
      createdAt?: string;
    }>;
    total?: number;
    page?: number;
    size?: number;
  }>('/api/v1/analytics/payments/transactions', { params: source });
  return {
    transactions: (response.items || []).map((item) => ({
      orderId: item.id || '',
      userId: item.userId || '',
      productId: item.productId || '',
      amount: item.amount || 0,
      status: item.status || '',
      time: item.createdAt || '',
      channel: item.paymentMethod || '',
      currency: item.currency || '',
    })),
    total: response.total || 0,
  };
}

export type AnalyticsLevelMetric = {
  levelId: string;
  attempts: number;
  completions: number;
  // DATA-058: null when the window cannot support a rate (completion-only
  // windows attribute cross-window; see completionRateStatus).
  completionRate: number | null;
  completionRateStatus?: 'ok' | 'cross_window';
  unmatchedCompletions?: number;
  avgDuration: number;
  avgRetries: number;
  difficulty?: number;
};

export type AnalyticsEpisodeMetric = {
  episodeId: string;
  players: number;
  completionRate: number;
  avgProgress: number;
};

export type AnalyticsMapMetric = {
  mapId: string;
  heatMap: Array<Record<string, number>>;
  deathSpots: Array<Record<string, number>>;
};

// Levels (funnel + winrate + time + retries)
export async function fetchAnalyticsLevels(params?: AnalyticsParams) {
  return request<{ levels?: AnalyticsLevelMetric[] }>('/api/v1/analytics/levels', {
    params: analyticsRequestParams(params),
  });
}
export async function fetchAnalyticsLevelsEpisodes(params?: AnalyticsParams) {
  return request<{ episodes?: AnalyticsEpisodeMetric[] }>('/api/v1/analytics/levels/episodes', {
    params: analyticsRequestParams(params),
  });
}
export async function fetchAnalyticsLevelsMaps(params?: AnalyticsParams) {
  return request<{ maps?: AnalyticsMapMetric[] }>('/api/v1/analytics/levels/maps', {
    params: analyticsRequestParams(params),
  });
}

// Payments product trend
export async function fetchProductTrend(params: AnalyticsParams) {
  const response = await request<{
    items?: Array<{
      productId?: string;
      productName?: string;
      revenue?: number;
      sales?: number;
      growth?: number;
    }>;
  }>('/api/v1/analytics/payments/product-trend', { params: analyticsRequestParams(params) });
  return {
    products: (response.items || []).map((item) => ({
      productId: item.productId || '',
      points: [
        {
          time: '',
          amount: Number(item.revenue || 0),
          count: Number(item.sales || 0),
        },
      ],
    })),
  };
}

// Source: croupier/internal/api/analytics/dto.go AnalyticsFilters
export type AnalyticsFilters = {
  gameId: string;
  env: string;
  events: string[];
  paymentsEnabled: boolean;
  sampleGlobal: number;
};

type RawAnalyticsFilters = {
  gameId?: string;
  env?: string;
  events?: string[];
  paymentsEnabled?: boolean;
  sampleGlobal?: number;
};

function normalizeAnalyticsFilters(raw?: RawAnalyticsFilters): AnalyticsFilters {
  return {
    gameId: raw?.gameId ?? '',
    env: raw?.env ?? '',
    events: Array.isArray(raw?.events) ? raw.events.map((item) => String(item)) : [],
    paymentsEnabled: raw?.paymentsEnabled ?? true,
    sampleGlobal: Number(raw?.sampleGlobal ?? 100),
  };
}

export async function fetchAnalyticsFilters(params: { gameId: string; env: string }) {
  const response = await request<RawAnalyticsFilters>('/api/v1/analytics/filters', {
    params: {
      gameId: params.gameId,
      env: params.env,
    },
  });
  return normalizeAnalyticsFilters(response);
}

export async function saveAnalyticsFilters(data: AnalyticsFilters) {
  return request<void>('/api/v1/analytics/filters', {
    method: 'PUT',
    data: {
      gameId: data.gameId,
      env: data.env,
      events: data.events,
      paymentsEnabled: data.paymentsEnabled,
      sampleGlobal: data.sampleGlobal,
    },
  });
}

// ---------------------------------------------------------------------------
// Invocation analytics (audit-based: function.invoke + page.execute)
// Source: croupier/internal/api/analytics/invocations.go
// ---------------------------------------------------------------------------

export type InvocationsTrendPoint = {
  bucket: string;
  total: number;
  failed: number;
};

export type InvocationFunctionStats = {
  functionId: string;
  total: number;
  failed: number;
  avgDurationMs: number;
};

export type InvocationsSummary = {
  total: number;
  failed: number;
  successRate: number;
  avgDurationMs: number;
  p95DurationMs: number;
  topFunctions: InvocationFunctionStats[];
};

export type InvocationItem = {
  timestamp: string;
  functionId: string;
  actor: string;
  outcome: string;
  error?: string;
  durationMs?: number;
  traceId?: string;
  gameId?: string;
  env?: string;
};

export type InvocationsList = {
  items: InvocationItem[];
  total: number;
  page: number;
  pageSize: number;
};

export async function fetchInvocationsSummary(params?: AnalyticsParams) {
  return request<InvocationsSummary>('/api/v1/analytics/invocations/summary', {
    params: analyticsRequestParams(params),
  });
}

export async function fetchInvocationsTrend(params?: AnalyticsParams) {
  return request<{ points?: InvocationsTrendPoint[] }>('/api/v1/analytics/invocations/trend', {
    params: analyticsRequestParams(params),
  });
}

export async function fetchInvocationsList(params?: AnalyticsParams) {
  return request<InvocationsList>('/api/v1/analytics/invocations', {
    params: analyticsRequestParams(params),
  });
}

// ---------------------------------------------------------------------------
// Warehouse (ClickHouse aggregates). 503 when the warehouse is not enabled.
// Source: croupier/internal/api/analytics/warehouse.go
// ---------------------------------------------------------------------------

export type WarehouseDAUPoint = {
  date: string;
  gameId?: string;
  env?: string;
  dau: number;
  newUsers: number;
};

export type WarehouseOnlinePoint = {
  minute: string;
  online: number;
};

export type WarehouseRevenuePoint = {
  date: string;
  gameId?: string;
  env?: string;
  revenueCents: number;
  refundsCents: number;
  failed: number;
  // DATA-004: the row's recorded currency; rows of different currencies are
  // never summed into one series by the chart (it splits by it).
  currency?: string;
};

export async function fetchWarehouseDAU(params?: AnalyticsParams) {
  return request<{ points?: WarehouseDAUPoint[]; meta?: CoreMetricSourceMeta }>(
    '/api/v1/analytics/warehouse/dau',
    {
      params: analyticsRequestParams(params),
    },
  );
}

export async function fetchWarehouseOnline(params?: AnalyticsParams) {
  return request<{ points?: WarehouseOnlinePoint[]; meta?: CoreMetricSourceMeta }>(
    '/api/v1/analytics/warehouse/online',
    { params: analyticsRequestParams(params) },
  );
}

export async function fetchWarehouseRevenue(params?: AnalyticsParams) {
  return request<{ points?: WarehouseRevenuePoint[]; meta?: CoreMetricSourceMeta }>(
    '/api/v1/analytics/warehouse/revenue',
    { params: analyticsRequestParams(params) },
  );
}

// Session-length distribution (DATA-037).
// Source: croupier/internal/api/analytics/warehouse_sessions.go
export type WarehouseSessionBucket = {
  label: string;
  count: number;
  share: number;
};

export type WarehouseSessionCause = {
  cause: string;
  count: number;
};

export type WarehouseSessionsResponse = {
  buckets?: WarehouseSessionBucket[];
  causes?: WarehouseSessionCause[];
  sessions?: number;
  endEvents?: number;
  duplicateEnds?: number;
  unresolved?: number;
  avgMs?: number;
  p50Ms?: number;
  p95Ms?: number;
  meta?: {
    windowDays?: number;
    scannedEnds?: number;
    scannedStarts?: number;
    sampled?: boolean;
    invalidDurations?: number;
  };
};

export async function fetchWarehouseSessions(params?: AnalyticsParams) {
  return request<WarehouseSessionsResponse>('/api/v1/analytics/warehouse/sessions', {
    params: analyticsRequestParams(params),
  });
}

// In-game economy ledger (DATA-034).
// Source: croupier/internal/api/analytics/economy.go
export type EconomyDayFlow = {
  date: string;
  sourceTotal: number;
  sinkTotal: number;
  transferIn: number;
  transferOut: number;
  netFlow: number;
  supplyDelta: number;
  sourceCount: number;
  sinkCount: number;
  transferCount: number;
};

export type EconomyReason = {
  reason: string;
  kind: string;
  total: number;
  count: number;
};

export type EconomyCurrencyRollup = {
  currency: string;
  days?: EconomyDayFlow[];
  reasons?: EconomyReason[];
  sourceTotal: number;
  sinkTotal: number;
  transferIn: number;
  transferOut: number;
  netFlow: number;
  supplyDelta: number;
};

export type EconomyInventoryPoint = {
  at: string;
  balance: number;
  snapshotId: string;
};

export type EconomyInventory = {
  currency: string;
  userId: string;
  balance: number;
  balanceAsOf: string;
  snapshotId: string;
  history?: EconomyInventoryPoint[];
};

export type EconomyReconciliation = {
  userId: string;
  currency: string;
  verdict: 'balanced' | 'no_flow_data' | 'ledger_discrepancy' | 'unverifiable';
  openingBalance?: number;
  closingBalance?: number;
  openingAt?: string;
  closingAt?: string;
  netFlow: number;
  expectedClosing?: number;
};

export type EconomyHealth = {
  windowDays: number;
  scannedFlows: number;
  scannedSnapshots: number;
  sampled: boolean;
  invalidRows: number;
  transportDuplicates: number;
  duplicateTxnIds: number;
  duplicateSnapshotIds: number;
  clientSourceExcluded: number;
  unregisteredCurrency: number;
  orphanReversals: number;
  ledgerDiscrepancies: number;
  registeredCurrencies: number;
  invalidDeclarations?: string[];
  inventoryTruncated: number;
  reconciliationTruncated: number;
};

export type EconomyResponse = {
  currencies?: EconomyCurrencyRollup[];
  inventory?: EconomyInventory[];
  reconciliation?: EconomyReconciliation[];
  health?: EconomyHealth;
};

export async function fetchEconomy(params?: AnalyticsParams) {
  return request<EconomyResponse>('/api/v1/analytics/warehouse/economy', {
    params: analyticsRequestParams(params),
  });
}

// ---------------------------------------------------------------------------
// Registration-cohort monetization (DATA-035 / DATA-036)
// Source: croupier/internal/api/analytics/cohort_revenue.go
// ---------------------------------------------------------------------------

export type CohortWindowState = 'computed' | 'immature' | 'unavailable' | 'no_data';

export type CohortRevenueMeta = {
  source?: string;
  authoritativeTable?: string;
  scope?: string;
  timezone?: string;
  coveredFrom?: string;
  coveredThrough?: string;
  maturitySlackDays?: number;
  sampled?: boolean;
  paymentsWithoutOrderID?: number;
  note?: string;
};

export type FirstPurchaseDetail = {
  userId: string;
  firstPaidAt: string;
  orderId: string;
  amountCents: number;
  currency: string;
  refunded: boolean;
};

export type FirstPurchaseCohortRow = {
  cohortDay: string;
  windowDays: number;
  state: CohortWindowState;
  users: number;
  convertedUsers: number;
  rate?: number | null;
  refundedAfterFirstPurchase: number;
  observationFrom: string;
  observationTo: string;
  conversions?: FirstPurchaseDetail[];
  conversionsTruncated?: boolean;
};

export type FirstPurchaseCohortsResponse = {
  cohorts?: FirstPurchaseCohortRow[];
  meta?: CohortRevenueMeta;
};

export type LTVCohortRow = {
  cohortDay: string;
  windowDays: number;
  currency: string;
  state: CohortWindowState;
  users: number;
  payers: number;
  grossCents: number;
  refundsCents: number;
  netCents: number;
  grossLtvCents?: number | null;
  refundLtvCents?: number | null;
  netLtvCents?: number | null;
  observationFrom: string;
  observationTo: string;
};

export type LTVCohortsResponse = {
  cohorts?: LTVCohortRow[];
  currencies?: string[];
  meta?: CohortRevenueMeta;
};

export async function fetchFirstPurchaseCohorts(params?: AnalyticsParams) {
  return request<FirstPurchaseCohortsResponse>(
    '/api/v1/analytics/payments/first-purchase-cohorts',
    { params: analyticsRequestParams(params) },
  );
}

export async function fetchLTVCohorts(params?: AnalyticsParams) {
  return request<LTVCohortsResponse>('/api/v1/analytics/payments/ltv-cohorts', {
    params: analyticsRequestParams(params),
  });
}
