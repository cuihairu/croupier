/// Console pages API service — the mobile half of the run-console contract
/// (`web/src/services/console.ts` same endpoints):
///
/// - `GET  /api/v1/console/pages`            -> `{items: PublishedPageSpec[]}`
/// - `GET  /api/v1/console/pages/:pageKey`   -> `{page: PublishedPageSpec}`
/// - `POST /api/v1/console/pages/:key/bindings/:bindingId/execute`
///       body `{context}` + `Idempotency-Key` header -> `{result, replayed?}`
///
/// The browser/app sends no functionId / route / scope — the server resolves
/// them from the published binding; gameId/env ride the interceptor's
/// X-Game-ID/X-Env headers like every scoped call.
library;

import 'package:dio/dio.dart';

import '../../core/api/api_client.dart';
import 'pagespec_model.dart';
import 'pagespec_runtime.dart';

/// Execution result — the only structure the renderer consumes (never the raw
/// function response). [kind] is sync | task | approval.
class PageExecutionResultModel {
  const PageExecutionResultModel({
    required this.kind,
    required this.requestId,
    required this.traceId,
    required this.data,
    required this.taskId,
    required this.approvalId,
    required this.replayed,
  });

  final String kind;
  final String requestId;
  final String traceId;
  final Object? data;
  final String taskId;
  final String approvalId;
  final bool replayed;

  bool get isSync => kind == 'sync';
  bool get isTask => kind == 'task' && taskId.isNotEmpty;
  bool get isApproval => kind == 'approval';

  static PageExecutionResultModel fromJson(Map<String, Object?> json) {
    return PageExecutionResultModel(
      kind: json['kind'] is String ? json['kind'] as String : '',
      requestId: json['requestId'] is String ? json['requestId'] as String : '',
      traceId: json['traceId'] is String ? json['traceId'] as String : '',
      data: json['data'],
      taskId: json['taskId'] is String ? json['taskId'] as String : '',
      approvalId: json['approvalId'] is String
          ? json['approvalId'] as String
          : '',
      replayed: false,
    );
  }

  /// Marks a replayed read-back (client-side flag; the server result body has
  /// no such field — see web PageExecutionResult.replayed).
  PageExecutionResultModel asReplayed() {
    return PageExecutionResultModel(
      kind: kind,
      requestId: requestId,
      traceId: traceId,
      data: data,
      taskId: taskId,
      approvalId: approvalId,
      replayed: true,
    );
  }
}

/// Published-page summary for the entry list.
class PageSummaryModel {
  const PageSummaryModel({
    required this.pageKey,
    required this.type,
    required this.titleText,
    required this.order,
  });

  final String pageKey;
  final String type;
  final String titleText;
  final int order;
}

class PagespecService {
  PagespecService({required this.client, ExecuteIdempotency? idempotency})
    : idempotency = idempotency ?? ExecuteIdempotency();

  final ApiClient client;

  /// Intent-key cache shared across every execute call of this service.
  final ExecuteIdempotency idempotency;

  /// Lists published pages in the current scope (lightweight summaries).
  Future<List<PageSummaryModel>> listPages() async {
    final data = await client.get<Map<String, Object?>>(
      '/api/v1/console/pages',
    );
    final items = data['items'];
    final out = <PageSummaryModel>[];
    if (items is! List) return out;
    for (final item in items) {
      if (item is! Map) continue;
      final spec = PageSpecModel.fromJson(Map<String, Object?>.from(item));
      if (spec.pageKey.isEmpty) continue;
      out.add(
        PageSummaryModel(
          pageKey: spec.pageKey,
          type: spec.type,
          titleText: spec.titleText,
          order: spec.order,
        ),
      );
    }
    out.sort((a, b) => a.order.compareTo(b.order));
    return out;
  }

  /// Fetches one published page. A missing `page` member or empty pageKey
  /// fails fast (404 body shapes vary by deployment).
  Future<PageSpecModel> fetchPage(String pageKey) async {
    final data = await client.get<Map<String, Object?>>(
      '/api/v1/console/pages/$pageKey',
    );
    final pageRaw = data['page'];
    if (pageRaw is! Map) {
      throw StateError('published page not found: $pageKey');
    }
    final spec = PageSpecModel.fromJson(Map<String, Object?>.from(pageRaw));
    if (spec.pageKey.isEmpty) {
      throw StateError('published page payload missing pageKey: $pageKey');
    }
    return spec;
  }

  /// Controlled execution of a published binding. Same submit intent (same
  /// page/binding/context and the previous one not yet sync-successful)
  /// reuses the same Idempotency-Key: the server replays the landed result or
  /// judges result-unknown, never dispatching side effects twice.
  Future<PageExecutionResultModel> executeBinding({
    required String pageKey,
    required String bindingId,
    required PageBindingModel? binding,
    Map<String, Object?> context = const {},
  }) async {
    final projected = projectBindingContext(binding, context);
    final scopeKey = ExecuteIdempotency.scopeKey(pageKey, bindingId, projected);
    final key = idempotency.acquire(scopeKey);
    final data = await client.post<Map<String, Object?>>(
      '/api/v1/console/pages/$pageKey/bindings/$bindingId/execute',
      body: <String, Object?>{'context': projected},
      options: Options(headers: <String, Object?>{'Idempotency-Key': key}),
    );
    final resultRaw = data['result'];
    if (resultRaw is! Map) {
      // Empty result: the failed intent keeps its key — the next same-content
      // submit is a retry of the same intent (replay / result-unknown path).
      throw StateError(
        'page binding execution returned empty result: $bindingId',
      );
    }
    final result = PageExecutionResultModel.fromJson(
      Map<String, Object?>.from(resultRaw),
    );
    // Intent settled: only a synchronous result counts as finished —
    // approval / task intents keep the key so re-submits replay.
    if (result.isSync) idempotency.release(scopeKey);
    return data['replayed'] == true ? result.asReplayed() : result;
  }
}
