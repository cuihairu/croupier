/// The function-invocation service (design doc §2.5): sync/async invoke + async task follow-up.
///
/// Contract endpoints:
/// - `POST /api/v1/functions/:id/invoke`（scoped）body
///   `{payload, mode?, route?, targetServiceId?, hashKey?}`；
///   gameId/env are injected by the interceptor via X-Game-ID/X-Env; the server ignores scope
///   fields inside the body (preventing redirection to another agent's scope).
/// - `GET /api/v1/tasks/:id` (scoped) task details;
/// - `POST /api/v1/tasks/:id/cancel` (scoped) cancellation.
library;

import '../../core/api/api_client.dart';

/// Invocation result: [result] directly for sync; [taskId] for async;
/// when approvalRequired is true it also carries [approvalId] (approval submitted, waiting for the second approver).
class InvokeResult {
  const InvokeResult({
    this.taskId = '',
    this.result,
    this.approvalId = '',
    this.approvalRequired = false,
    this.traceId = '',
  });

  final String taskId;
  final Object? result;
  final String approvalId;
  final bool approvalRequired;
  final String traceId;

  bool get isTask => taskId.isNotEmpty;

  static InvokeResult fromJson(Map<String, Object?> json) {
    return InvokeResult(
      taskId: json['taskId'] is String ? json['taskId'] as String : '',
      result: json['result'],
      approvalId: json['approvalId'] is String
          ? json['approvalId'] as String
          : '',
      approvalRequired: json['approvalRequired'] == true,
      traceId: json['traceId'] is String ? json['traceId'] as String : '',
    );
  }
}

/// Async task status (GET /tasks/:id).
class TaskStatus {
  const TaskStatus({
    required this.id,
    this.functionId = '',
    this.status = '',
    this.progress = 0,
    this.message = '',
    this.result,
    this.error = '',
  });

  final String id;
  final String functionId;
  final String status;
  final int progress;
  final String message;
  final Object? result;
  final String error;

  /// Terminal states: success/failed/canceled all stop the polling.
  bool get isDone =>
      status == 'success' || status == 'failed' || status == 'canceled';
  bool get isSuccess => status == 'success';
  bool get isFailed => status == 'failed';
  bool get isCanceled => status == 'canceled';
  bool get isRunning => !isDone;

  static TaskStatus? fromJson(Map<String, Object?> json) {
    final id = json['id'];
    if (id is! String || id.isEmpty) return null;
    return TaskStatus(
      id: id,
      functionId: json['functionId'] is String
          ? json['functionId'] as String
          : '',
      status: json['status'] is String ? json['status'] as String : '',
      progress: json['progress'] is int ? json['progress'] as int : 0,
      message: json['message'] is String ? json['message'] as String : '',
      result: json['result'],
      error: json['error'] is String ? json['error'] as String : '',
    );
  }
}

class FunctionInvokeService {
  FunctionInvokeService({required this.client});

  final ApiClient client;

  /// Invokes a function. With an empty [mode] string the backend defaults by the function's execution type (sync/task).
  /// route is omitted by default (server lb); targetServiceId/hashKey are advanced routing.
  Future<InvokeResult> invoke({
    required String functionId,
    Map<String, Object?> payload = const {},
    String mode = '',
    String route = '',
    String targetServiceId = '',
    String hashKey = '',
  }) async {
    final body = <String, Object?>{
      'payload': payload,
      if (mode.isNotEmpty) 'mode': mode,
      if (route.isNotEmpty) 'route': route,
      if (targetServiceId.isNotEmpty) 'targetServiceId': targetServiceId,
      if (hashKey.isNotEmpty) 'hashKey': hashKey,
    };
    final data = await client.post<Map<String, Object?>>(
      '/api/v1/functions/$functionId/invoke',
      body: body,
    );
    return InvokeResult.fromJson(data);
  }

  /// Task details (a 404 miss -> ApiError; a missing id fails fast).
  Future<TaskStatus> taskDetail(String taskId) async {
    final data = await client.get<Map<String, Object?>>(
      '/api/v1/tasks/$taskId',
    );
    final parsed = TaskStatus.fromJson(data);
    if (parsed == null) throw StateError('invalid task payload');
    return parsed;
  }

  /// Cancels the task (the backend returns 200 `{message}`).
  Future<void> cancelTask(String taskId) async {
    await client.post<Map<String, Object?>>('/api/v1/tasks/$taskId/cancel');
  }
}
