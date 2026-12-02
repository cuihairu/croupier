/// Function catalog + invocation controller (design doc §2.5):
/// descriptors catalog loading / search filtering / invoke (synchronous result
/// or async task) / task polling (5s while page is visible) / cancellation.
library;

import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../app/providers.dart';
import '../../core/api/api_error.dart';
import '../../core/function/function_spec.dart';
import '../../core/function/function_spec_service.dart';
import '../scope/scope_controller.dart';
import 'function_invoke_service.dart';

class FunctionsState {
  const FunctionsState({
    this.specs = const [],
    this.loading = false,
    this.error,
    this.query = '',
    this.submitting = false,
    this.invokeError,
    this.invokeResult,
    this.task,
    this.lastFunctionId = '',
  });

  final List<FunctionSpec> specs;
  final bool loading;
  final String? error;
  final String query;

  /// Whether an invocation is being submitted (button disabled).
  final bool submitting;

  /// Invocation error (for the snackbar).
  final String? invokeError;

  /// Synchronous invocation result / approval submission notice.
  final InvokeResult? invokeResult;

  /// Current async task status (task follow-up page is active when non-null).
  final TaskStatus? task;

  final String lastFunctionId;

  bool get taskRunning => task != null && task!.isRunning;

  List<FunctionSpec> get filtered {
    final q = query.trim().toLowerCase();
    if (q.isEmpty) return specs;
    return specs
        .where(
          (s) =>
              s.id.toLowerCase().contains(q) ||
              s.displayName.toLowerCase().contains(q) ||
              s.displayDescription.toLowerCase().contains(q),
        )
        .toList(growable: false);
  }

  FunctionsState copyWith({
    List<FunctionSpec>? specs,
    bool? loading,
    String? error,
    bool clearError = false,
    String? query,
    bool? submitting,
    String? invokeError,
    bool clearInvokeError = false,
    InvokeResult? invokeResult,
    bool clearInvokeResult = false,
    TaskStatus? task,
    bool clearTask = false,
    String? lastFunctionId,
  }) {
    return FunctionsState(
      specs: specs ?? this.specs,
      loading: loading ?? this.loading,
      error: clearError ? null : (error ?? this.error),
      query: query ?? this.query,
      submitting: submitting ?? this.submitting,
      invokeError: clearInvokeError ? null : (invokeError ?? this.invokeError),
      invokeResult: clearInvokeResult
          ? null
          : (invokeResult ?? this.invokeResult),
      task: clearTask ? null : (task ?? this.task),
      lastFunctionId: lastFunctionId ?? this.lastFunctionId,
    );
  }
}

final functionsControllerProvider =
    NotifierProvider<FunctionsController, FunctionsState>(
      FunctionsController.new,
    );

class FunctionsController extends Notifier<FunctionsState> {
  Timer? _poll;

  /// Catalog request generation (AUD-063): a new refresh / scope switch invalidates
  /// in-flight old requests. Late old responses (including errors) are dropped by
  /// generation and never written to state -- the catalog, error, and loading are
  /// never polluted by old-scope requests; an in-flight old request also does not
  /// block a new request.
  int _loadGen = 0;

  /// Task polling generation (AUD-067): a new task / cleared result / scope switch
  /// all bump the generation; in-flight polling responses are checked against the
  /// generation before landing, so a stale task's terminal state must not overwrite
  /// the current task or stop the new task's timer. Within one generation, only one
  /// in-flight poll is kept at a time.
  int _taskGen = 0;
  int _pollInFlightGen = -1;

  @override
  FunctionsState build() {
    // Scope-switch linkage: descriptors is a scoped endpoint, so after a switch clear
    // the old catalog and re-query; tasks and polling belong to the old scope and are
    // invalidated along with it (AUD-067).
    ref.listen(scopeControllerProvider, (prev, next) {
      if (prev?.selected != next.selected && next.selected != null) {
        refresh(clearCatalog: true);
        invalidateTask();
      }
    });
    ref.onDispose(() => _poll?.cancel());
    return const FunctionsState();
  }

  Future<FunctionSpecService?> _specServiceAsync() async {
    final session = await ref.read(sessionStoreProvider).load();
    final serverUrl = session?.serverUrl ?? '';
    if (serverUrl.isEmpty) return null;
    return FunctionSpecService(
      client: ref.read(apiClientFactoryProvider)(serverUrl),
    );
  }

  Future<FunctionInvokeService?> _invokeServiceAsync() async {
    final session = await ref.read(sessionStoreProvider).load();
    final serverUrl = session?.serverUrl ?? '';
    if (serverUrl.isEmpty) return null;
    return FunctionInvokeService(
      client: ref.read(apiClientFactoryProvider)(serverUrl),
    );
  }

  /// Fetches the function catalog. Concurrency semantics (AUD-063): each call opens a
  /// new generation of requests, superseding in-flight old requests (no waiting, no
  /// blocking); responses/errors from superseded requests are dropped by generation
  /// when they arrive late. [clearCatalog] clears the old catalog before the new query
  /// is sent (used for scope switching, so old-scope data does not linger); manual
  /// refresh keeps the old list until the new data arrives.
  Future<void> refresh({bool clearCatalog = false}) async {
    final gen = ++_loadGen;
    state = state.copyWith(
      specs: clearCatalog ? const [] : null,
      loading: true,
      clearError: true,
    );
    final service = await _specServiceAsync();
    if (gen != _loadGen) return;
    if (service == null) {
      state = state.copyWith(loading: false, error: '未登录或缺少服务器地址');
      return;
    }
    try {
      final specs = await service.list();
      if (gen != _loadGen) return;
      state = state.copyWith(specs: specs, loading: false);
    } on ApiError catch (e) {
      if (gen != _loadGen) return;
      state = state.copyWith(loading: false, error: e.message);
    } on StateError catch (e) {
      if (gen != _loadGen) return;
      state = state.copyWith(loading: false, error: e.message);
    }
  }

  void setQuery(String query) => state = state.copyWith(query: query);

  /// Invokes a function. [payload] is assembled by the form. The result is exposed to
  /// the page via state.
  Future<void> invoke({
    required String functionId,
    required Map<String, Object?> payload,
    String mode = '',
    String route = '',
    String targetServiceId = '',
    String hashKey = '',
  }) async {
    if (state.submitting) return;
    state = state.copyWith(
      submitting: true,
      clearInvokeError: true,
      clearInvokeResult: true,
      lastFunctionId: functionId,
    );
    final service = await _invokeServiceAsync();
    if (service == null) {
      state = state.copyWith(submitting: false, invokeError: '未登录或缺少服务器地址');
      return;
    }
    try {
      final result = await service.invoke(
        functionId: functionId,
        payload: payload,
        mode: mode,
        route: route,
        targetServiceId: targetServiceId,
        hashKey: hashKey,
      );
      state = state.copyWith(submitting: false, invokeResult: result);
      if (result.isTask) {
        // Async task: bumping the generation invalidates the old task's in-flight polls
        // (AUD-067); poll once immediately and start the 5s polling (while the page is
        // visible; see page).
        _taskGen++;
        state = state.copyWith(
          task: TaskStatus(id: result.taskId, status: 'running'),
        );
        await _pollTaskOnce();
        if (state.taskRunning) _startPolling();
      }
    } on ApiError catch (e) {
      state = state.copyWith(submitting: false, invokeError: e.message);
    } on StateError catch (e) {
      state = state.copyWith(submitting: false, invokeError: e.message);
    }
  }

  /// Page visibility callback: resumed starts polling / inactive stops it
  /// (zero requests while in background).
  void onVisibility(bool visible) {
    if (visible) {
      if (state.taskRunning) _startPolling();
    } else {
      _poll?.cancel();
      _poll = null;
    }
  }

  void _startPolling() {
    _poll?.cancel();
    _poll = Timer.periodic(const Duration(seconds: 5), (_) => _pollTaskOnce());
  }

  Future<void> _pollTaskOnce() async {
    final current = state.task;
    if (current == null || !current.isRunning) {
      _poll?.cancel();
      _poll = null;
      return;
    }
    // Keep only one in-flight poll per generation (AUD-067): this tick skips while the
    // previous tick has not returned; an old in-flight poll whose generation has been
    // superseded (new task/clear) does not block the new poll.
    final gen = _taskGen;
    if (_pollInFlightGen == gen) return;
    _pollInFlightGen = gen;
    try {
      final service = await _invokeServiceAsync();
      if (gen != _taskGen) return;
      if (service == null) return;
      final task = await service.taskDetail(current.id);
      // Late responses (task switched/cleared/scope switched) are dropped by generation:
      // they must not overwrite the current task nor stop the new task's timer.
      if (gen != _taskGen) return;
      state = state.copyWith(task: task);
      if (task.isDone) {
        _poll?.cancel();
        _poll = null;
      }
    } on ApiError {
      // A single poll failure does not abort: retry on the next tick (the terminal state
      // is covered by manual user refresh).
    } on StateError {
      // Same as above.
    } finally {
      if (_pollInFlightGen == gen) _pollInFlightGen = -1;
    }
  }

  /// Clears the task and invalidates in-flight polling responses (shared by scope
  /// switch / clear result, AUD-067).
  void invalidateTask() {
    _taskGen++;
    _poll?.cancel();
    _poll = null;
    state = state.copyWith(clearTask: true);
  }

  /// Cancels the async task (the terminal state is confirmed by a later poll/refresh).
  Future<void> cancelTask() async {
    final task = state.task;
    if (task == null) return;
    final service = await _invokeServiceAsync();
    if (service == null) return;
    try {
      await service.cancelTask(task.id);
    } on ApiError catch (e) {
      state = state.copyWith(invokeError: e.message);
    }
    await _pollTaskOnce();
  }

  /// Manually refreshes the task status (fallback after polling failures).
  Future<void> refreshTask() => _pollTaskOnce();

  /// Clears the invocation result / task (before returning to the catalog or invoking again).
  void clearResult() {
    invalidateTask();
    state = state.copyWith(clearInvokeResult: true);
  }
}
