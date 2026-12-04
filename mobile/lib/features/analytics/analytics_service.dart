/// The analytics facade service (MOB-ANA-001 §4): GET summary pulls all domains' summary cards at once /
/// POST query is the unified per-domain query. Contract keys lowerCamelCase; parsing fails fast
/// (keeps a SPA HTML fallback from passing as an empty card set).
library;

import '../../core/api/api_client.dart';

/// The domain summary card (aligned with the backend's DomainCard).
class DomainCardData {
  const DomainCardData({
    required this.domain,
    required this.status,
    this.data,
    this.error = '',
  });

  static const statusOk = 'ok';
  static const statusUnavailable = 'unavailable';
  static const statusPending = 'pending_data_source';
  static const statusTimeout = 'timeout';

  final String domain;
  final String status;
  final Object? data;
  final String error;

  bool get isOk => status == statusOk;
  bool get isPending => status == statusPending;
  bool get isUnavailable => status == statusUnavailable;
  bool get isTimeout => status == statusTimeout;

  static DomainCardData? fromJson(Map<String, Object?> json) {
    final domain = json['domain'];
    final status = json['status'];
    if (domain is! String || domain.isEmpty) return null;
    if (status is! String || status.isEmpty) return null;
    return DomainCardData(
      domain: domain,
      status: status,
      data: json['data'],
      error: json['error'] is String ? json['error'] as String : '',
    );
  }
}

/// The summary aggregate response (aligned with the backend's FacadeSummaryResponse).
class AnalyticsSummary {
  const AnalyticsSummary({
    required this.gameId,
    required this.env,
    required this.generatedAt,
    required this.domains,
  });

  final String gameId;
  final String env;
  final String generatedAt;
  final List<DomainCardData> domains;
}

class AnalyticsService {
  AnalyticsService({required this.client});

  static const summaryPath = '/api/v1/analytics/facade/summary';
  static const queryPath = '/api/v1/analytics/facade/query';

  final ApiClient client;

  /// The full-domain summary card set. domains not a List -> StateError (never silently an empty card set);
  /// single cards with an illegal shape are skipped (same semantics as the approvals list).
  Future<AnalyticsSummary> summary({
    required String gameId,
    String env = '',
  }) async {
    final data = await client.get<Map<String, Object?>>(
      summaryPath,
      query: {'gameId': gameId, if (env.isNotEmpty) 'env': env},
    );
    final raw = data['domains'];
    if (raw is! List) {
      throw StateError('invalid analytics summary payload');
    }
    final cards = <DomainCardData>[];
    for (final item in raw) {
      if (item is! Map) continue;
      final parsed = DomainCardData.fromJson(Map<String, Object?>.from(item));
      if (parsed != null) cards.add(parsed);
    }
    return AnalyticsSummary(
      gameId: data['gameId'] is String ? data['gameId'] as String : gameId,
      env: data['env'] is String ? data['env'] as String : env,
      generatedAt: data['generatedAt'] is String
          ? data['generatedAt'] as String
          : '',
      domains: cards,
    );
  }

  /// The unified per-domain query: POST {domain, filter:{gameId,env,...}, timeRange}.
  /// Response {domain, data}; a missing data key counts as an illegal shape and fails fast.
  Future<Object?> query({
    required String domain,
    required String gameId,
    String env = '',
    Map<String, String> filter = const {},
    String startDate = '',
    String endDate = '',
  }) async {
    final data = await client.post<Map<String, Object?>>(
      queryPath,
      body: {
        'domain': domain,
        'filter': {'gameId': gameId, if (env.isNotEmpty) 'env': env, ...filter},
        'timeRange': {
          if (startDate.isNotEmpty) 'startDate': startDate,
          if (endDate.isNotEmpty) 'endDate': endDate,
        },
      },
    );
    if (!data.containsKey('data')) {
      throw StateError('invalid analytics query payload');
    }
    return data['data'];
  }
}
