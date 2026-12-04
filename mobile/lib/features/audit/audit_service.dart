/// The audit service (design doc §2.4): GET /audit read-only retrieval.
/// Note: the audit domain is **not scoped** -- game filtering goes through the gameId query parameter (§2.4).
/// start/end must be RFC3339 (with a timezone offset), or the server's time.Parse silently ignores them.
library;

import '../../core/api/api_client.dart';

class AuditItem {
  const AuditItem({
    required this.id,
    this.action = '',
    this.userId = '',
    this.gameId = '',
    this.env = '',
    this.target = '',
    this.result = '',
    this.traceId = '',
    this.createdAt = '',
    this.metadata,
  });

  final String id;
  final String action;
  final String userId;
  final String gameId;
  final String env;
  final String target;
  final String result;
  final String traceId;
  final String createdAt;

  /// The raw metadata object (for the expanded row's collapsed JSON view).
  final Map<String, Object?>? metadata;

  static AuditItem? fromJson(Map<String, Object?> json) {
    final id = json['id'];
    if (id is! String || id.isEmpty) return null;
    String str(String key) => json[key] is String ? json[key] as String : '';
    final metadata = json['metadata'];
    return AuditItem(
      id: id,
      action: str('action'),
      userId: str('userId'),
      gameId: str('gameId'),
      env: str('env'),
      target: str('target'),
      result: str('result'),
      traceId: str('traceId'),
      createdAt: str('createdAt'),
      metadata: metadata is Map ? Map<String, Object?>.from(metadata) : null,
    );
  }
}

class AuditPage {
  const AuditPage({required this.items, required this.total});

  final List<AuditItem> items;
  final int total;
}

/// RFC3339 (with a timezone offset): the backend's time.Parse(time.RFC3339) accepts only this shape,
/// a local DateTime.toIso8601String() without an offset is silently ignored.
String toRfc3339(DateTime t) {
  final off = t.timeZoneOffset;
  final sign = off.isNegative ? '-' : '+';
  final abs = off.abs();
  String two(int n) => n.toString().padLeft(2, '0');
  final base =
      '${t.year}-${two(t.month)}-${two(t.day)}'
      'T${two(t.hour)}:${two(t.minute)}:${two(t.second)}';
  return '$base$sign${two(abs.inHours)}:${two(abs.inMinutes.remainder(60))}';
}

class AuditService {
  AuditService({required this.client});

  static const basePath = '/api/v1/audit';

  final ApiClient client;

  /// Retrieves. filters carries already-normalized parameters (empty values are omitted).
  Future<AuditPage> list({
    int page = 1,
    int pageSize = 20,
    String actor = '',
    List<String> kinds = const [],
    String env = '',
    String ip = '',
    String gameId = '',
    DateTime? start,
    DateTime? end,
  }) async {
    final data = await client.get<Map<String, Object?>>(
      basePath,
      query: {
        'page': page,
        'pageSize': pageSize,
        if (actor.isNotEmpty) 'actor': actor,
        if (kinds.isNotEmpty) 'kinds': kinds.join(','),
        if (env.isNotEmpty) 'env': env,
        if (ip.isNotEmpty) 'ip': ip,
        if (gameId.isNotEmpty) 'gameId': gameId,
        if (start != null) 'start': toRfc3339(start),
        if (end != null) 'end': toRfc3339(end),
      },
    );
    final raw = data['items'];
    if (raw is! List) {
      throw StateError('invalid audit payload');
    }
    final items = <AuditItem>[];
    for (final item in raw) {
      if (item is! Map) continue;
      final parsed = AuditItem.fromJson(Map<String, Object?>.from(item));
      if (parsed != null) items.add(parsed);
    }
    return AuditPage(
      items: items,
      total: data['total'] is int ? data['total'] as int : items.length,
    );
  }
}
