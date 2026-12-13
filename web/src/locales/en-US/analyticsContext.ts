// pages.analytics.context.* / pages.analytics.metricState.* -- shared analytics
// disclosure vocabulary (DATA-007)
export default {
  'pages.analytics.context.scope': 'Scope',
  'pages.analytics.context.range': 'Range',
  'pages.analytics.context.timezone': 'Business timezone',
  'pages.analytics.context.unit': 'Unit',
  'pages.analytics.context.freshness': 'Data as of',
  'pages.analytics.context.computedAt': 'Last recompute',
  'pages.analytics.context.legacy': 'Legacy data',
  'pages.analytics.context.legacyHint':
    'Some cohorts predate the upgrade: only computed windows were persisted, so immature and unavailable windows cannot be told apart',
  'pages.analytics.context.notes': 'Definitions',
  'pages.analytics.metricState.ok': 'Ready',
  'pages.analytics.metricState.no_data': 'No data in window',
  'pages.analytics.metricState.unavailable': 'Query failed',
  'pages.analytics.metricState.disabled': 'Not enabled',
  'pages.analytics.metricState.unknown': 'Unknown',
  'pages.analytics.warehouse.noData': 'No usable data for this metric (not 0)',
  'pages.analytics.warehouse.freshness': 'Data as of',
  'pages.analyticsOverview.unit.mixed': 'people · % · amount (multi-currency)',
  'pages.analyticsOverview.unit.single': 'people · % · amount ({currency})',
  'pages.analyticsOverview.note.mixedCurrency':
    'Mixed currencies: no combined revenue total; revenue is split per currency',
  'pages.analyticsPayments.unit.mixed': 'amount (multi-currency) · transactions',
  'pages.analyticsPayments.unit.single': 'amount ({currency}) · transactions',
  'pages.analyticsPayments.note.mixedCurrency':
    'Mixed currencies: no combined revenue total; revenue is split per currency',
  'pages.analyticsRealtime.unit': 'people · CNY · %',
  'pages.analyticsRealtime.note.window':
    'Rolling window {seconds}s; a window with no business events reports a real 0',
  'pages.analyticsRetention.cell.immature': 'Not mature',
  'pages.analyticsRetention.cell.unavailable': 'Unavailable',
  'pages.analyticsRetention.tooltip.immature':
    'Window not mature yet (cohort + window + T+3 not reached) — this is not 0%',
  'pages.analyticsRetention.tooltip.unavailable':
    'Window is mature but the source does not cover that observation day — this is not 0%',
};
