import { request } from '@umijs/max';

// LB monitoring (docs/operations/load-balancing.md, the "LB monitoring" section)
// Data source: ops.prometheusUrl / CROUPIER_LB_PROMETHEUS_URL; when unconfigured the cluster
// response carries no lbStats and this page hides itself.

export type ClusterLbStatsInfo = {
  enabled: boolean;
  queryUrl: string;
};

export type LbStatsQueryRequest = {
  query: string;
};

// The trimmed Prometheus /api/v1/query result
export type LbStatsQueryResult = {
  status: string;
  data: {
    resultType: string;
    result: {
      metric: Record<string, string>;
      value: [number, string];
    }[];
  };
};

export async function queryLbStats(data: LbStatsQueryRequest) {
  return request<LbStatsQueryResult>('/api/v1/ops/cluster/lb-stats', {
    method: 'POST',
    data,
  });
}
