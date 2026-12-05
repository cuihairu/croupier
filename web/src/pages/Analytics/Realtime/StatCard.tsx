import React from 'react';
import { StatisticCard } from '@ant-design/pro-components';
import Spark, { SPARK_HEIGHT } from './Spark';

/** The realtime metric card: StatisticCard + a chart slot sparkline. Snapshot-only metrics (with no trend
 * series source) render an equal-height blank placeholder when spark is absent (instead of a dead sparkline),
 * keeping all cards in the grid equal-height. The card itself uses height:100% to fill the grid cell. */
export default function StatCard({
  loading,
  title,
  value,
  precision,
  prefix,
  suffix,
  contentStyle,
  style,
  spark,
}: {
  loading?: boolean;
  title: string;
  value: number | string;
  precision?: number;
  prefix?: string;
  suffix?: string;
  /** The value content style (maps to antd 6 Statistic styles.content; valueStyle is deprecated). */
  contentStyle?: React.CSSProperties;
  /** The card root style (grid equal-height is achieved by callers together with the grid layout). */
  style?: React.CSSProperties;
  spark?: [number, number][];
}) {
  return (
    <StatisticCard
      loading={loading}
      style={{ height: '100%', ...style }}
      statistic={{
        title,
        value,
        precision,
        prefix,
        suffix,
        styles: contentStyle ? { content: contentStyle } : undefined,
      }}
      chart={spark ? <Spark data={spark} /> : <div style={{ height: SPARK_HEIGHT }} aria-hidden />}
    />
  );
}
