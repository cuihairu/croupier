/// The alert service (design §2.2): list / silence / silence rules.
/// Note: the alerts domain is **not scoped** (no X-Game-ID header semantics; the routes hang off the protected group).
library;

import '../../core/api/api_client.dart';

class AlertItem {
  const AlertItem({
    required this.id,
    this.type = '',
    this.level = '',
    this.message = '',
    this.source = '',
    this.status = '',
    this.createdAt = '',
  });

  final String id;
  final String type;
  final String level;
  final String message;
  final String source;
  final String status;
  final String createdAt;

  static AlertItem? fromJson(Map<String, Object?> json) {
    final id = json['id'];
    if (id is! String || id.isEmpty) return null;
    String str(String key) => json[key] is String ? json[key] as String : '';
    return AlertItem(
      id: id,
      type: str('type'),
      level: str('level'),
      message: str('message'),
      source: str('source'),
      status: str('status'),
      createdAt: str('createdAt'),
    );
  }
}

class AlertPage {
  const AlertPage({required this.items, required this.total});

  final List<AlertItem> items;
  final int total;
}

class SilenceRule {
  const SilenceRule({
    required this.id,
    this.alertType = '',
    this.startAt = '',
    this.endAt = '',
    this.createdBy = '',
  });

  final String id;
  final String alertType;
  final String startAt;
  final String endAt;
  final String createdBy;

  static SilenceRule? fromJson(Map<String, Object?> json) {
    final id = json['id'];
    if (id is! String || id.isEmpty) return null;
    String str(String key) => json[key] is String ? json[key] as String : '';
    return SilenceRule(
      id: id,
      alertType: str('alertType'),
      startAt: str('startAt'),
      endAt: str('endAt'),
      createdBy: str('createdBy'),
    );
  }
}

class AlertService {
  AlertService({required this.client});

  static const basePath = '/api/v1/alerts';

  final ApiClient client;

  /// The alert list (server-side level/status filtering; page size defaults to 20, same as the Web).
  Future<AlertPage> list({
    int page = 1,
    int pageSize = 20,
    String level = '',
    String status = '',
  }) async {
    final data = await client.get<Map<String, Object?>>(
      basePath,
      query: {
        'page': page,
        'pageSize': pageSize,
        if (level.isNotEmpty) 'level': level,
        if (status.isNotEmpty) 'status': status,
      },
    );
    final raw = data['items'];
    if (raw is! List) {
      throw StateError('invalid alerts payload');
    }
    final items = <AlertItem>[];
    for (final item in raw) {
      if (item is! Map) continue;
      final parsed = AlertItem.fromJson(Map<String, Object?>.from(item));
      if (parsed != null) items.add(parsed);
    }
    return AlertPage(
      items: items,
      total: data['total'] is int ? data['total'] as int : items.length,
    );
  }

  /// Silence: duration in minutes and a required reason (a server-side 400 as the backstop).
  Future<void> silence(
    String id, {
    required int durationMinutes,
    required String reason,
  }) async {
    await client.post<Map<String, Object?>>(
      '$basePath/$id/silence',
      body: {'duration': durationMinutes, 'reason': reason},
    );
  }

  /// The silence-rule list (read-only display).
  Future<List<SilenceRule>> silences() async {
    final data = await client.get<Map<String, Object?>>('$basePath/silences');
    final raw = data['items'];
    if (raw is! List) {
      throw StateError('invalid silences payload');
    }
    final rules = <SilenceRule>[];
    for (final item in raw) {
      if (item is! Map) continue;
      final parsed = SilenceRule.fromJson(Map<String, Object?>.from(item));
      if (parsed != null) rules.add(parsed);
    }
    return rules;
  }
}
