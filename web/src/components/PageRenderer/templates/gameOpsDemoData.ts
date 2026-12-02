/**
 * gameOpsDemoData - Shared demo data for the game ops business templates
 * (in-memory, demo only)
 *
 * Interrelated sample data for the five default game business templates
 * (player workbench / mail & compensation / ban management / order audit /
 * activity config): players/servers/characters, mail tasks, compensation
 * tasks, ban records, orders, activity configs and operation records
 * reference each other, with enough volume to exercise pagination, filtering
 * and batch selection.
 *
 * Boundaries (aligned with todo E1):
 * - The data is a sample for template preview/integration; it never writes a
 *   real scope and never poses as real game data;
 * - Covers edge cases such as empty-result filtering, long nicknames,
 *   multiple statuses, timezone annotation (ISO UTC storage + column header
 *   annotation), and quantity/amount fields carrying units;
 * - When wiring up a real environment the demo executor is replaced
 *   wholesale by executePageBinding and this file takes no part.
 *
 * @module components/PageRenderer/templates/gameOpsDemoData
 */

import type { JSONValue } from '@/types/dashboard';

/** Standalone demo game environment (browser in-memory demo only; does not map to a real tenant scope) */
export interface GameOpsDemoEnvironment {
  gameId: string;
  environment: string;
  accountId: string;
  roleName: string;
  permissions: string[];
  persistence: 'memory-only';
}

/** Unified demo scope and account; the seed always serves only this standalone demo environment */
export const gameOpsDemoEnvironment: GameOpsDemoEnvironment = {
  gameId: 'croupier-demo',
  environment: 'local-demo',
  accountId: 'gm-demo',
  roleName: 'Demo GameOps Operator',
  permissions: ['console.read', 'gameops.demo.read', 'gameops.demo.write'],
  persistence: 'memory-only',
};

/** Game server (region) */
export interface GameOpsServer {
  [key: string]: JSONValue;
  id: string;
  name: string;
  status: 'healthy' | 'busy' | 'maintenance';
}

/** Player (with character and server membership) */
export interface GameOpsPlayer {
  [key: string]: JSONValue;
  id: string;
  nickname: string;
  character: string;
  serverId: string;
  level: number;
  vip: number;
  status: 'active' | 'banned';
  /** Gold balance (unit: gold) */
  balanceGold: number;
  lastLoginAt: string;
  createdAt: string;
}

/** Mail/compensation ops task (both kinds share one task list, distinguished by type) */
export interface GameOpsTask {
  [key: string]: JSONValue;
  id: string;
  type: 'mail' | 'compensation';
  title: string;
  /** Mail body or compensation reason */
  detail: string;
  receiverRange: 'all' | 'server' | 'players';
  /** Real server reference for server-level tasks */
  targetServerId: string | null;
  /** Real player reference for player-level tasks (single-target compat, kept) */
  targetPlayerId: string | null;
  /** Snapshot of real player references for player-level tasks (D2 batch compensation with multiple targets; an empty array means not player-level) */
  targetPlayerIds: string[];
  /** Real order number a top-up compensation points to */
  targetOrderNo: string | null;
  /** Snapshot of the target player count */
  targetCount: number;
  /** Compensation amount per target (unit follows currency; null for mail tasks) */
  perAmount: number | null;
  /** Total compensation = perAmount * targetCount (null for mail tasks) */
  totalAmount: number | null;
  currency: string | null;
  status:
    | 'pending_approval'
    | 'sending'
    | 'sent'
    | 'partial_failed'
    | 'executing'
    | 'completed'
    | 'failed'
    | 'cancelled';
  sentCount: number;
  failedCount: number;
  operator: string;
  approvalId: string | null;
  createdAt: string;
}

/** Ban record */
export interface GameOpsBanRecord {
  [key: string]: JSONValue;
  id: string;
  playerId: string;
  nickname: string;
  serverId: string;
  approvalId: string;
  reason: 'cheating' | 'fraud' | 'abuse' | 'risk';
  durationHours: number;
  bannedAt: string;
  expiresAt: string;
  status: 'active' | 'expired' | 'lifted';
  operator: string;
  approver: string;
}

/** Order (payment credential and game delivery credential kept in separate columns) */
export interface GameOpsOrder {
  [key: string]: JSONValue;
  orderNo: string;
  playerId: string;
  nickname: string;
  /** Payment amount (unit follows currency) */
  amount: number;
  currency: 'CNY' | 'USD';
  channel: 'official' | 'ios' | 'android' | 'wechat' | 'alipay';
  status: 'paid' | 'credited' | 'failed' | 'refunded';
  /** Game-side delivery status */
  gameCredit: 'credited' | 'pending' | 'missing' | 'not_needed';
  /** Reconciliation conclusion */
  reconciliation: 'match' | 'missing_credit' | 'missing_order';
  payTransactionId: string;
  gameCreditRef: string | null;
  paidAt: string;
  creditedAt: string | null;
}

/** Activity config version */
export interface GameOpsActivityVersion {
  [key: string]: JSONValue;
  version: number;
  note: string;
  publishedAt: string;
  operator: string;
}

/** Activity config */
export interface GameOpsActivity {
  [key: string]: JSONValue;
  id: string;
  name: string;
  type: 'login_gift' | 'rank_reward' | 'shop_discount' | 'holiday_event';
  /** Activity timezone (explicitly declared, never guessed from field names) */
  timezone: 'Asia/Shanghai' | 'UTC' | 'America/Los_Angeles';
  startAt: string;
  endAt: string;
  status: 'draft' | 'configured' | 'published' | 'active' | 'ended' | 'rolled_back';
  currentVersion: number;
  versions: GameOpsActivityVersion[];
}

/** Operation record (operationId/approvalId run through it) */
export interface GameOpsOpRecord {
  [key: string]: JSONValue;
  id: string;
  at: string;
  operator: string;
  action: string;
  target: string;
  result: 'success' | 'pending_approval' | 'failed';
  operationId: string;
  approvalId: string | null;
}

/** Shared sample data store (mutable; each template's demo executor builds its business loop on top) */
export interface GameOpsDemoStore {
  servers: GameOpsServer[];
  players: GameOpsPlayer[];
  tasks: GameOpsTask[];
  bans: GameOpsBanRecord[];
  orders: GameOpsOrder[];
  activities: GameOpsActivity[];
  opRecords: GameOpsOpRecord[];
  /** Restore to the initial seed; called by the template page's reset entry */
  reset: () => void;
  /** Append one operation record and return the operationId */
  pushOpRecord(entry: {
    operator: string;
    action: string;
    target: string;
    result: GameOpsOpRecord['result'];
    approvalId?: string | null;
  }): string;
}

/** Long-nickname boundary case (>40 chars, verifies column width/truncation/no detail overflow) */
const LONG_NICKNAME = '风起云涌一区无敌战神丶樱花漫天飞舞的超级无敌可爱小龙女本尊在此';

/** Build the interrelated sample data (a fresh instance per call, tests do not pollute each other) */
export function createGameOpsDemoStore(): GameOpsDemoStore {
  const now = Date.now();
  const iso = (msAgo: number) => new Date(now - msAgo).toISOString();

  const servers: GameOpsServer[] = [
    { id: 's1', name: '电信一区', status: 'healthy' },
    { id: 's2', name: '电信二区', status: 'busy' },
    { id: 's3', name: '联通一区', status: 'maintenance' },
  ];

  // 26 players: enough for multiple pages; #7 is banned; #13 is the
  // long-nickname boundary case
  const players: GameOpsPlayer[] = Array.from({ length: 26 }, (_, index) => {
    const seq = index + 1;
    return {
      id: `200${String(seq).padStart(2, '0')}`,
      nickname: seq === 13 ? LONG_NICKNAME : `玩家${seq}号`,
      character: `角色${seq}`,
      serverId: servers[seq % servers.length].id,
      level: 5 + ((seq * 7) % 55),
      vip: seq % 7,
      status: seq % 7 === 0 ? 'banned' : 'active',
      balanceGold: (seq * 977) % 9000,
      lastLoginAt: iso(seq * 3600_000),
      createdAt: iso(seq * 86_400_000 * 3),
    };
  });

  const tasks: GameOpsTask[] = [
    {
      id: 'task-mail-1001',
      type: 'mail',
      title: 'S3 赛季结算奖励',
      detail: '恭喜完成 S3 赛季，奖励已随信发放。',
      receiverRange: 'all',
      targetServerId: null,
      targetPlayerId: null,
      targetPlayerIds: [],
      targetOrderNo: null,
      targetCount: 26,
      perAmount: null,
      totalAmount: null,
      currency: null,
      status: 'sent',
      sentCount: 26,
      failedCount: 0,
      operator: 'gm01',
      approvalId: null,
      createdAt: iso(49 * 3600_000),
    },
    {
      id: 'task-mail-1002',
      type: 'mail',
      title: '停机维护补偿',
      detail: '感谢理解，维护补偿见附件。',
      receiverRange: 'server',
      targetServerId: 's1',
      targetPlayerId: null,
      targetPlayerIds: [],
      targetOrderNo: null,
      targetCount: 9,
      perAmount: null,
      totalAmount: null,
      currency: null,
      status: 'partial_failed',
      sentCount: 7,
      failedCount: 2,
      operator: 'operator',
      approvalId: null,
      createdAt: iso(20 * 3600_000),
    },
    {
      id: 'task-comp-2001',
      type: 'compensation',
      title: '回档补偿',
      detail: '10-21 回档事故全员补偿',
      receiverRange: 'all',
      targetServerId: null,
      targetPlayerId: null,
      targetPlayerIds: [],
      targetOrderNo: null,
      targetCount: 26,
      perAmount: 500,
      totalAmount: 13000,
      currency: '金',
      status: 'pending_approval',
      sentCount: 0,
      failedCount: 0,
      operator: 'operator',
      approvalId: 'approval-comp-2001',
      createdAt: iso(2 * 3600_000),
    },
    {
      id: 'task-comp-2002',
      type: 'compensation',
      title: '充值未到账补偿',
      detail: '订单 20261023001 补发',
      receiverRange: 'players',
      targetServerId: null,
      targetPlayerId: '20008',
      targetPlayerIds: ['20008'],
      targetOrderNo: '2026102308',
      targetCount: 1,
      perAmount: 648,
      totalAmount: 648,
      currency: '金',
      status: 'completed',
      sentCount: 1,
      failedCount: 0,
      operator: 'gm01',
      approvalId: 'approval-comp-2002',
      createdAt: iso(30 * 3600_000),
    },
  ];

  // 12 bans: all three statuses present, player references actually exist
  const banReasons: GameOpsBanRecord['reason'][] = ['cheating', 'fraud', 'abuse', 'risk'];
  const bans: GameOpsBanRecord[] = Array.from({ length: 12 }, (_, index) => {
    const seq = index + 1;
    const player = players[(seq * 3) % players.length];
    const durationHours = [24, 72, 168, 720][seq % 4];
    return {
      id: `ban-300${String(seq).padStart(2, '0')}`,
      playerId: player.id,
      nickname: player.nickname,
      serverId: player.serverId,
      approvalId: `approval-ban-${String(seq).padStart(4, '0')}`,
      reason: banReasons[seq % banReasons.length],
      durationHours,
      bannedAt: iso((seq + 2) * 86_400_000),
      expiresAt: iso((seq + 2) * 86_400_000 - durationHours * 3600_000),
      status: seq % 3 === 0 ? 'expired' : seq % 5 === 0 ? 'lifted' : 'active',
      operator: seq % 2 === 0 ? 'operator' : 'gm01',
      approver: 'admin',
    };
  });

  // 30 orders: all three reconciliation kinds + four delivery states present;
  // #8 misses delivery (demonstrates re-delivery)
  const channels: GameOpsOrder['channel'][] = ['official', 'ios', 'android', 'wechat', 'alipay'];
  const orders: GameOpsOrder[] = Array.from({ length: 30 }, (_, index) => {
    const seq = index + 1;
    const player = players[(seq * 5) % players.length];
    const missingCredit = seq === 8 || seq === 17;
    const missingOrder = seq === 24;
    const failed = seq % 11 === 0;
    const gameCredit: GameOpsOrder['gameCredit'] = failed
      ? 'not_needed'
      : missingCredit
        ? 'missing'
        : seq === 26
          ? 'pending'
          : 'credited';
    const orderNo = `2026102${String(300 + seq)}`;
    return {
      orderNo,
      playerId: player.id,
      nickname: player.nickname,
      amount: [6, 30, 98, 328, 648][seq % 5],
      currency: seq % 9 === 0 ? 'USD' : 'CNY',
      channel: channels[seq % channels.length],
      status: failed ? 'failed' : missingCredit || seq === 26 ? 'paid' : 'credited',
      gameCredit,
      reconciliation: missingCredit ? 'missing_credit' : missingOrder ? 'missing_order' : 'match',
      payTransactionId: `pay-${9000 + seq}`,
      gameCreditRef: gameCredit === 'credited' ? `credit-${7000 + seq}` : null,
      paidAt: iso(seq * 5 * 3600_000),
      creditedAt: gameCredit === 'credited' ? iso(seq * 5 * 3600_000 - 60_000) : null,
    };
  });

  const activityTypes: GameOpsActivity['type'][] = [
    'login_gift',
    'rank_reward',
    'shop_discount',
    'holiday_event',
  ];
  const timezones: GameOpsActivity['timezone'][] = ['Asia/Shanghai', 'UTC', 'America/Los_Angeles'];
  const activities: GameOpsActivity[] = Array.from({ length: 8 }, (_, index) => {
    const seq = index + 1;
    const versionCount = (seq % 3) + 1;
    return {
      id: `act-400${seq}`,
      name: `${['每日登录礼', '巅峰排行榜', '限时折扣商店', '节日庆典'][seq % 4]}·第${seq}期`,
      type: activityTypes[seq % activityTypes.length],
      timezone: timezones[seq % timezones.length],
      startAt: iso(-seq * 7 * 86_400_000),
      endAt: iso(seq * 86_400_000),
      status:
        seq % 4 === 0
          ? 'active'
          : seq % 4 === 1
            ? 'configured'
            : seq % 4 === 2
              ? 'published'
              : 'ended',
      currentVersion: versionCount,
      versions: Array.from({ length: versionCount }, (_, v) => ({
        version: v + 1,
        note: v === 0 ? '初版配置' : `调整奖励数值（v${v + 1}）`,
        publishedAt: iso((versionCount - v) * 86_400_000),
        operator: v % 2 === 0 ? 'gm01' : 'operator',
      })),
    };
  });

  const opRecords: GameOpsOpRecord[] = [
    {
      id: 'op-5001',
      at: iso(26 * 3600_000),
      operator: 'operator',
      action: 'player.ban',
      target: 'ban-30003',
      result: 'success',
      operationId: 'op-5001',
      approvalId: 'approval-ban-0003',
    },
    {
      id: 'op-5002',
      at: iso(2 * 3600_000),
      operator: 'operator',
      action: 'compensation.grant',
      target: 'task-comp-2001',
      result: 'pending_approval',
      operationId: 'op-5002',
      approvalId: 'approval-comp-2001',
    },
    {
      id: 'op-5003',
      at: iso(8 * 3600_000),
      operator: 'gm01',
      action: 'activity.publish',
      target: 'act-4003',
      result: 'success',
      operationId: 'op-5003',
      approvalId: null,
    },
  ];

  let opRecordSeq = 0;
  const store: GameOpsDemoStore = {
    servers,
    players,
    tasks,
    bans,
    orders,
    activities,
    opRecords,
    reset() {
      // Replace the whole interrelated seed in place; callers sharing the
      // store need no re-binding.
      const fresh = createGameOpsDemoStore();
      store.servers = fresh.servers;
      store.players = fresh.players;
      store.tasks = fresh.tasks;
      store.bans = fresh.bans;
      store.orders = fresh.orders;
      store.activities = fresh.activities;
      store.opRecords = fresh.opRecords;
      opRecordSeq = 0;
    },
    pushOpRecord(entry) {
      opRecordSeq += 1;
      const operationId = `op-demo-${opRecordSeq}`;
      store.opRecords.unshift({
        id: operationId,
        at: new Date().toISOString(),
        operator: entry.operator,
        action: entry.action,
        target: entry.target,
        result: entry.result,
        operationId,
        approvalId: entry.approvalId ?? null,
      });
      return operationId;
    },
  };
  return store;
}

/** Read an object record from an unknown source (demo executor defense) */
export function asRecord(value: JSONValue | undefined): Record<string, JSONValue> {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, JSONValue>)
    : {};
}

/** Auto-incrementing requestId factory (aligned with the PageExecutionResult contract) */
export function createRequestIdFactory(): () => string {
  let seq = 0;
  return () => `gameops-demo-${++seq}`;
}
