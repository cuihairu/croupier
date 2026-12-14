import React, { useEffect, useState } from 'react';
import {
  Alert,
  Card,
  Space,
  DatePicker,
  Input,
  Button,
  Table,
  Select,
  Switch,
  InputNumber,
  Checkbox,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { PageContainer } from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { exportToXLSX } from '@/utils/export';
import { fetchAnalyticsEvents, fetchAnalyticsFunnel } from '@/services/api/analytics';
import type { AnalyticsFunnelEntity } from '@/services/api/analytics';
import type { EventRow, FunnelStep } from './types';
import PathControls from './PathControls';
import AdoptionControls from './AdoptionControls';

export default function AnalyticsBehaviorPage() {
  const intl = useIntl();
  const [loading, setLoading] = useState(false);
  const [eventName, setEventName] = useState<string>('');
  const [propKey, setPropKey] = useState<string>('');
  const [propVal, setPropVal] = useState<string>('');
  const [range, setRange] = useState<[Dayjs | null, Dayjs | null] | null>(null);
  const [rows, setRows] = useState<EventRow[]>([]);

  const load = async () => {
    setLoading(true);
    try {
      const params: Record<string, string | number> = {
        event: eventName,
        propKey: propKey,
        propVal: propVal,
      };
      if (range && range[0]) params.start = range[0].toISOString();
      if (range && range[1]) params.end = range[1].toISOString();
      const r = await fetchAnalyticsEvents(params);
      setRows(r?.events || []);
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => {
    void load();
    // The endpoint is part of the analytics contract; an empty event filter means all events.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const [steps, setSteps] = useState<string[]>([]);
  const [funnel, setFunnel] = useState<FunnelStep[]>([]);
  const [seq, setSeq] = useState<boolean>(false);
  const [sameSess, setSameSess] = useState<boolean>(false);
  const [gapSec, setGapSec] = useState<number>(0);
  // DATA-038: quest lifecycle funnel mode + per-quest reconciliation rows.
  const [questMode, setQuestMode] = useState<boolean>(false);
  const [entities, setEntities] = useState<AnalyticsFunnelEntity[] | null>(null);
  const [unattributed, setUnattributed] = useState<number>(0);
  const loadFunnel = async (opts?: {
    steps?: string[];
    sequential?: boolean;
    sameSession?: boolean;
    gapSec?: number;
    quest?: boolean;
  }) => {
    setLoading(true);
    try {
      const st = opts?.steps && opts.steps.length > 0 ? opts.steps : steps;
      const useSeq = opts?.sequential ?? seq;
      const useSameSess = opts?.sameSession ?? sameSess;
      const useGapSec = opts?.gapSec ?? gapSec;
      const useQuest = opts?.quest ?? questMode;
      const params: Record<string, string | number> = useQuest
        ? {
            preset: 'quest',
            windowMinutes: useGapSec > 0 ? Math.max(1, Math.ceil(useGapSec / 60)) : 30,
          }
        : {
            steps: st.join(','),
            sequential: useSeq ? 1 : 0,
          };
      if (useSameSess) params.sameSession = 1;
      if (useGapSec && useGapSec > 0) params.gapSec = useGapSec;
      if (range && range[0]) params.start = range[0].toISOString();
      if (range && range[1]) params.end = range[1].toISOString();
      const r = await fetchAnalyticsFunnel(params);
      setFunnel(r?.steps || []);
      setEntities(r?.entities ?? null);
      setUnattributed(r?.unattributedEvents || 0);
    } finally {
      setLoading(false);
    }
  };
  // Parse query to prefill funnel and auto compute
  useEffect(() => {
    try {
      const qs = new URLSearchParams(window.location.search);
      const st = (qs.get('steps') || '')
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      if (st.length > 0) setSteps(st);
      const oseq = qs.get('sequential');
      if (oseq === '1') setSeq(true);
      const oss = qs.get('same_session');
      if (oss === '1') setSameSess(true);
      const og = parseInt(qs.get('gap_sec') || '0', 10);
      if (!isNaN(og) && og > 0) setGapSec(og);
      const s = qs.get('start');
      const e = qs.get('end');
      if (s && e) {
        try {
          const startDate = dayjs(s);
          const endDate = dayjs(e);
          if (startDate.isValid() && endDate.isValid()) {
            setRange([startDate, endDate]);
          }
        } catch {}
      }
      if (st.length > 0) {
        setTimeout(
          () =>
            loadFunnel({
              steps: st,
              sequential: oseq === '1',
              sameSession: oss === '1',
              gapSec: og,
            }),
          0,
        );
      }
    } catch {}
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  return (
    <PageContainer>
      <Space orientation="vertical" style={{ width: '100%' }}>
        <Card
          title={intl.formatMessage({
            id: 'pages.analyticsBehavior.card.eventExplore',
            defaultMessage: '事件探索',
          })}
          extra={
            <Space>
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.analyticsBehavior.filter.placeholder.eventName',
                  defaultMessage: '事件名',
                })}
                value={eventName}
                onChange={(e) => setEventName(e.target.value)}
                style={{ width: 160 }}
              />
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.analyticsBehavior.filter.placeholder.propKey',
                  defaultMessage: '属性Key',
                })}
                value={propKey}
                onChange={(e) => setPropKey(e.target.value)}
                style={{ width: 140 }}
              />
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.analyticsBehavior.filter.placeholder.propVal',
                  defaultMessage: '属性值',
                })}
                value={propVal}
                onChange={(e) => setPropVal(e.target.value)}
                style={{ width: 140 }}
              />
              <DatePicker.RangePicker
                value={range as [Dayjs, Dayjs]}
                onChange={(dates) => setRange(dates as [Dayjs | null, Dayjs | null] | null)}
              />
              <Button type="primary" onClick={load}>
                <FormattedMessage id="pages.analyticsBehavior.button.query" defaultMessage="查询" />
              </Button>
            </Space>
          }
        >
          <Table<EventRow>
            size="small"
            loading={loading}
            rowKey={(r: EventRow) => r.id || `${r.event || ''}-${r.time || ''}`}
            dataSource={rows}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsBehavior.column.time',
                  defaultMessage: '时间',
                }),
                dataIndex: 'time',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsBehavior.column.event',
                  defaultMessage: '事件',
                }),
                dataIndex: 'event',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsBehavior.column.user',
                  defaultMessage: '用户',
                }),
                dataIndex: 'user_id',
              },
            ]}
          />
          <div style={{ marginTop: 8 }}>
            <Button
              onClick={async () => {
                const rowsOut = [['time', 'event', 'user_id']].concat(
                  (rows || []).map((r: EventRow) => [
                    r.time || '',
                    r.event || '',
                    (r.user_id || r.userId || '') as string,
                  ]),
                );
                await exportToXLSX('events.csv', [{ sheet: 'events', rows: rowsOut }]);
              }}
            >
              <FormattedMessage
                id="pages.analyticsBehavior.button.exportCsv"
                defaultMessage="导出 CSV"
              />
            </Button>
          </div>
        </Card>

        <div id="funnel-anchor" />
        <div id="funnel-anchor" />
        <Card
          title={intl.formatMessage({
            id: 'pages.analyticsBehavior.card.funnel',
            defaultMessage: '漏斗',
          })}
          extra={
            <Space>
              <Select
                mode="tags"
                placeholder={intl.formatMessage({
                  id: 'pages.analyticsBehavior.funnel.filter.placeholder.steps',
                  defaultMessage: '步骤（事件名）',
                })}
                value={steps}
                onChange={(v) => {
                  setSteps(v);
                  setQuestMode(false);
                }}
                style={{ minWidth: 360 }}
              />
              <Button
                type={questMode ? 'primary' : 'default'}
                onClick={() => {
                  setQuestMode(true);
                  setSteps(['quest_start', 'quest_progress', 'quest_complete']);
                  void loadFunnel({ quest: true });
                }}
              >
                <FormattedMessage
                  id="pages.analyticsBehavior.funnel.button.questPreset"
                  defaultMessage="任务漏斗"
                />
              </Button>
              <Switch
                checked={seq}
                onChange={setSeq}
                checkedChildren={intl.formatMessage({
                  id: 'pages.analyticsBehavior.funnel.option.sequential',
                  defaultMessage: '顺序',
                })}
                unCheckedChildren={intl.formatMessage({
                  id: 'pages.analyticsBehavior.funnel.option.anyOrder',
                  defaultMessage: '不强制顺序',
                })}
              />
              <Checkbox checked={sameSess} onChange={(e) => setSameSess(e.target.checked)}>
                <FormattedMessage
                  id="pages.analyticsBehavior.funnel.sameSession"
                  defaultMessage="同会话"
                />
              </Checkbox>
              <InputNumber
                placeholder={intl.formatMessage({
                  id: 'pages.analyticsBehavior.funnel.filter.placeholder.gapSec',
                  defaultMessage: '步间最大秒数',
                })}
                value={gapSec}
                onChange={(v) => setGapSec(Number(v || 0))}
                min={0}
                style={{ width: 140 }}
              />
              <Button type="primary" onClick={() => loadFunnel()}>
                <FormattedMessage
                  id="pages.analyticsBehavior.button.compute"
                  defaultMessage="计算"
                />
              </Button>
              <Button
                onClick={() => {
                  try {
                    const params = new URLSearchParams();
                    if (questMode) params.set('preset', 'quest');
                    if (steps && steps.length > 0) params.set('steps', steps.join(','));
                    if (seq) params.set('sequential', '1');
                    if (sameSess) params.set('same_session', '1');
                    if (gapSec > 0) params.set('gap_sec', String(gapSec));
                    if (range && range[0]) params.set('start', range[0].toISOString());
                    if (range && range[1]) params.set('end', range[1].toISOString());
                    const url = `${location.pathname}?${params.toString()}`;
                    navigator.clipboard.writeText(`${location.origin}${url}`);
                  } catch {}
                }}
              >
                <FormattedMessage
                  id="pages.analyticsBehavior.button.copyLink"
                  defaultMessage="复制链接"
                />
              </Button>
            </Space>
          }
        >
          {entities && unattributed > 0 ? (
            <Alert
              type="warning"
              showIcon
              style={{ marginBottom: 8 }}
              title={intl.formatMessage(
                {
                  id: 'pages.analyticsBehavior.funnel.unattributed',
                  defaultMessage: '{count} 条步骤事件缺少 quest_id，未计入任何任务漏斗',
                },
                { count: unattributed },
              )}
            />
          ) : null}
          <Table<FunnelStep>
            size="small"
            pagination={false}
            rowKey="step"
            dataSource={(funnel || []).map((s: FunnelStep) => ({ ...s }))}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsBehavior.funnel.column.step',
                  defaultMessage: '步骤',
                }),
                dataIndex: 'step',
                render: (v: string, row: FunnelStep) => (
                  <Space size={4}>
                    <span>{v}</span>
                    {row.state === 'missing' ? (
                      <Tooltip title={row.missingReason}>
                        <Tag color="warning">
                          {intl.formatMessage({
                            id: 'pages.analyticsBehavior.funnel.state.missing',
                            defaultMessage: '事件未埋点',
                          })}
                        </Tag>
                      </Tooltip>
                    ) : row.state === 'no_data' || row.state === 'unavailable' ? (
                      <Tooltip title={row.missingReason}>
                        <Tag>
                          {intl.formatMessage({
                            id: `pages.analyticsBehavior.funnel.state.${row.state}`,
                            defaultMessage: '转化率不可用',
                          })}
                        </Tag>
                      </Tooltip>
                    ) : null}
                  </Space>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsBehavior.funnel.column.users',
                  defaultMessage: '人数',
                }),
                dataIndex: 'users',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsBehavior.funnel.column.conversionRate',
                  defaultMessage: '转化率',
                }),
                dataIndex: 'rate',
                render: (v: number | null) => (v != null ? `${v}%` : '-'),
              },
            ]}
          />
          {entities ? (
            <>
              <Typography.Title level={5} style={{ marginTop: 12, marginBottom: 8 }}>
                <FormattedMessage
                  id="pages.analyticsBehavior.funnel.entities.title"
                  defaultMessage="按任务拆分"
                />
              </Typography.Title>
              <Table<AnalyticsFunnelEntity>
                size="small"
                pagination={false}
                rowKey="entity"
                dataSource={entities}
                columns={[
                  {
                    title: 'quest_id',
                    dataIndex: 'entity',
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.analyticsBehavior.funnel.entities.started',
                      defaultMessage: '领取人数',
                    }),
                    dataIndex: 'startedUsers',
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.analyticsBehavior.funnel.entities.completed',
                      defaultMessage: '完成人数',
                    }),
                    dataIndex: 'completedUsers',
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.analyticsBehavior.funnel.entities.conversion',
                      defaultMessage: '整体完成率',
                    }),
                    dataIndex: 'overallConversion',
                    render: (v: number | null) => (v != null ? `${v}%` : '-'),
                  },
                ]}
              />
            </>
          ) : null}
          <div style={{ marginTop: 8 }}>
            <Button
              onClick={async () => {
                const rowsOut = [['step', 'users', 'rate', 'state']].concat(
                  (funnel || []).map((s: FunnelStep) => [
                    String(s.step),
                    String(s.users),
                    s.rate == null ? '' : String(s.rate),
                    s.state || '',
                  ]),
                );
                await exportToXLSX('funnel.csv', [{ sheet: 'funnel', rows: rowsOut }]);
              }}
            >
              <FormattedMessage
                id="pages.analyticsBehavior.button.exportCsv"
                defaultMessage="导出 CSV"
              />
            </Button>
          </div>
        </Card>

        <Card
          title={intl.formatMessage({
            id: 'pages.analyticsBehavior.card.pathAnalysis',
            defaultMessage: '路径分析（TopN）',
          })}
        >
          <PathControls
            range={range}
            currentSteps={steps}
            onUsePath={(p) => {
              setSteps(p);
              setTimeout(() => loadFunnel({ steps: p }), 0);
              const el = document.getElementById('funnel-anchor');
              if (el) el.scrollIntoView({ behavior: 'smooth' });
            }}
          />
        </Card>

        <Card
          title={intl.formatMessage({
            id: 'pages.analyticsBehavior.card.adoption',
            defaultMessage: '功能采用率',
          })}
        >
          <AdoptionControls range={range} />
        </Card>
      </Space>
    </PageContainer>
  );
}
