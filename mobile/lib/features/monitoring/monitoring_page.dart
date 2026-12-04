/// The monitoring dashboard page (design §2.2): three performance snapshot cards (runtime/host/overload red marks)
/// + all read-only. LB stats (the PromQL proxy) and the devices/alerts/audit entries land as placeholders per slice.
library;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../devices/devices_page.dart';
import '../alerts/alerts_page.dart';
import '../analytics/analytics_dashboard_page.dart';
import '../audit/audit_page.dart';
import '../functions/functions_page.dart';
import 'monitoring_controller.dart';
import 'monitoring_format.dart';
import 'performance_service.dart';

class MonitoringPage extends ConsumerStatefulWidget {
  const MonitoringPage({super.key});

  @override
  ConsumerState<MonitoringPage> createState() => _MonitoringPageState();
}

class _MonitoringPageState extends ConsumerState<MonitoringPage> {
  @override
  void initState() {
    super.initState();
    Future.microtask(
      () => ref.read(monitoringControllerProvider.notifier).refresh(),
    );
  }

  @override
  Widget build(BuildContext context) {
    final state = ref.watch(monitoringControllerProvider);
    final snapshot = state.snapshot;
    if (state.loading && snapshot == null) {
      return const Center(child: CircularProgressIndicator());
    }
    if (state.error != null && snapshot == null) {
      return Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(state.error!),
            const SizedBox(height: 12),
            FilledButton(
              key: const ValueKey('monitor-retry'),
              onPressed: () =>
                  ref.read(monitoringControllerProvider.notifier).refresh(),
              child: const Text('重试'),
            ),
          ],
        ),
      );
    }
    if (snapshot == null) {
      return const SizedBox.shrink();
    }
    return RefreshIndicator(
      onRefresh: () =>
          ref.read(monitoringControllerProvider.notifier).refresh(),
      child: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          _RuntimeCard(runtime: snapshot.runtime),
          const SizedBox(height: 12),
          _HostCard(host: snapshot.host, overload: snapshot.overload),
          const SizedBox(height: 12),
          const _EntriesCard(),
        ],
      ),
    );
  }
}

class _RuntimeCard extends StatelessWidget {
  const _RuntimeCard({required this.runtime});

  final PerformanceRuntime runtime;

  @override
  Widget build(BuildContext context) {
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('服务运行时', style: Theme.of(context).textTheme.titleMedium),
            const SizedBox(height: 8),
            _metric('Goroutines', runtime.goroutines.toString()),
            _metric('堆内存', formatBytes(runtime.heapAllocBytes)),
            _metric('GC 次数', runtime.numGC.toString()),
            _metric('GC 累计暂停', '${formatPercent(runtime.gcPauseMs)}ms'),
            _metric('在线时长', formatUptime(runtime.uptimeSeconds)),
          ],
        ),
      ),
    );
  }
}

class _HostCard extends StatelessWidget {
  const _HostCard({required this.host, required this.overload});

  final PerformanceHost host;
  final PerformanceOverload overload;

  @override
  Widget build(BuildContext context) {
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('宿主机资源', style: Theme.of(context).textTheme.titleMedium),
            const SizedBox(height: 8),
            _metric(
              'CPU',
              '${formatPercent(host.cpuPercent)}%',
              overloaded: overload.cpu,
            ),
            _metric(
              '内存',
              '${formatPercent(host.memoryUsedPct)}%（${formatBytes(host.memoryUsedBytes)} / ${formatBytes(host.memoryTotalBytes)}）',
              overloaded: overload.memory,
            ),
            _metric(
              '磁盘',
              '${formatPercent(host.diskUsedPct)}%（${formatBytes(host.diskUsedBytes)} / ${formatBytes(host.diskTotalBytes)}）',
              overloaded: overload.disk,
            ),
          ],
        ),
      ),
    );
  }
}

/// Red-marks overloaded rows + an "overloaded" badge (overload.*=true, design §2.2).
Widget _metric(String label, String value, {bool overloaded = false}) {
  final valueStyle = overloaded
      ? const TextStyle(color: Colors.red, fontWeight: FontWeight.bold)
      : null;
  return Padding(
    padding: const EdgeInsets.symmetric(vertical: 2),
    child: Row(
      children: [
        SizedBox(
          width: 96,
          child: Text(label, style: const TextStyle(color: Colors.grey)),
        ),
        Expanded(child: Text(value, style: valueStyle)),
        if (overloaded)
          Container(
            key: ValueKey('overload-$label'),
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
            decoration: BoxDecoration(
              color: Colors.red.withValues(alpha: 0.12),
              borderRadius: BorderRadius.circular(4),
            ),
            child: const Text(
              '过载',
              style: TextStyle(color: Colors.red, fontSize: 12),
            ),
          ),
      ],
    ),
  );
}

/// Second-level page entries: devices (delivered); alerts/audit enable as their M2 slices ship;
/// LB stats stay a PromQL proxy (depends on the server-side Prometheus) and do not enter the mobile client.
class _EntriesCard extends StatelessWidget {
  const _EntriesCard();

  @override
  Widget build(BuildContext context) {
    return Card(
      child: Column(
        children: [
          ListTile(
            key: const ValueKey('monitor-entry-functions'),
            leading: const Icon(Icons.functions),
            title: const Text('函数调用'),
            subtitle: const Text('描述符目录 / 动态表单 / 同步异步执行'),
            enabled: true,
            onTap: () => Navigator.of(context).push(
              MaterialPageRoute<void>(
                builder: (context) => const FunctionsPage(),
              ),
            ),
          ),
          ListTile(
            key: const ValueKey('monitor-entry-devices'),
            leading: const Icon(Icons.dns_outlined),
            title: const Text('设备（Agent）'),
            subtitle: const Text('在线状态 / 资源 / 已注册函数'),
            enabled: true,
            onTap: () => Navigator.of(context).push(
              MaterialPageRoute<void>(
                builder: (context) => const DevicesPage(),
              ),
            ),
          ),
          ListTile(
            key: const ValueKey('monitor-entry-alerts'),
            leading: const Icon(Icons.notifications_outlined),
            title: const Text('告警'),
            subtitle: const Text('列表 / 静默 / 静默规则'),
            enabled: true,
            onTap: () => Navigator.of(context).push(
              MaterialPageRoute<void>(builder: (context) => const AlertsPage()),
            ),
          ),
          ListTile(
            key: const ValueKey('monitor-entry-audit'),
            leading: const Icon(Icons.receipt_long_outlined),
            title: const Text('审计查询'),
            subtitle: const Text('只读检索 / metadata 展开'),
            enabled: true,
            onTap: () => Navigator.of(context).push(
              MaterialPageRoute<void>(builder: (context) => const AuditPage()),
            ),
          ),
          ListTile(
            key: const ValueKey('monitor-entry-analytics'),
            leading: const Icon(Icons.insights_outlined),
            title: const Text('数据分析'),
            subtitle: const Text('八域摘要 / 分域明细 / 待建域占位'),
            enabled: true,
            onTap: () => Navigator.of(context).push(
              MaterialPageRoute<void>(
                builder: (context) => const AnalyticsDashboardPage(),
              ),
            ),
          ),
          const ListTile(
            key: ValueKey('monitor-entry-lbstats'),
            leading: Icon(Icons.device_hub_outlined),
            title: Text('LB 统计'),
            subtitle: Text('依赖服务端 Prometheus（PromQL 代理），移动端不接入'),
            enabled: false,
          ),
        ],
      ),
    );
  }
}
