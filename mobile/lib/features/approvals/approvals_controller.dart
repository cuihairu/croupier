/// Approval list controller (design spec §2.1): pagination / refresh / status filter /
/// scope-switch-linked requery / descMap labels.
library;

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../app/providers.dart';
import '../../core/api/api_error.dart';
import '../../core/function/function_spec.dart';
import '../../core/function/function_spec_service.dart';
import '../scope/scope_controller.dart';
import 'approval_service.dart';

class ApprovalsState {
  const ApprovalsState({
    this.items = const [],
    this.total = 0,
    this.page = 0,
    this.status = 'pending',
    this.loading = false,
    this.loadingMore = false,
    this.error,
    this.descs = const {},
  });

  final List<ApprovalItem> items;
  final int total;
  final int page;
  final String status;
  final bool loading;
  final bool loadingMore;
  final String? error;

  /// functionId → descriptor (high-risk / two-person-review labels).
  final Map<String, FunctionSpec> descs;

  bool get hasMore => items.length < total;

  ApprovalsState copyWith({
    List<ApprovalItem>? items,
    int? total,
    int? page,
    String? status,
    bool? loading,
    bool? loadingMore,
    String? error,
    bool clearError = false,
    Map<String, FunctionSpec>? descs,
  }) {
    return ApprovalsState(
      items: items ?? this.items,
      total: total ?? this.total,
      page: page ?? this.page,
      status: status ?? this.status,
      loading: loading ?? this.loading,
      loadingMore: loadingMore ?? this.loadingMore,
      error: clearError ? null : (error ?? this.error),
      descs: descs ?? this.descs,
    );
  }
}

final approvalsControllerProvider =
    NotifierProvider<ApprovalsController, ApprovalsState>(
      ApprovalsController.new,
    );

class ApprovalsController extends Notifier<ApprovalsState> {
  static const pageSize = 20;

  /// List request generation (AUD-064): tracked alongside the scope and the status filter.
  /// reset (first query / filter change / scope change / pull-to-refresh) opens a new
  /// generation and invalidates in-flight older requests (including stale page appends)
  /// immediately; loadMore appends within the current generation without bumping it.
  /// Responses/errors from superseded requests are dropped by generation and never written
  /// to state — a stale group's list is not merged into the new filter.
  int _listGen = 0;

  /// Descriptor request generation (AUD-064): a scope switch invalidates the in-flight
  /// old-scope descriptors; late responses are not fed back into the label index.
  int _descGen = 0;

  @override
  ApprovalsState build() {
    // Scope-switch linkage: approvals is a scoped endpoint, so the list is requeried after
    // a switch (§2.1); descriptors (also scoped) are cleared and rebuilt.
    ref.listen(scopeControllerProvider, (prev, next) {
      if (prev?.selected != next.selected && next.selected != null) {
        refresh();
        reloadDescriptors();
      }
    });
    return const ApprovalsState();
  }

  Future<ApprovalService?> _serviceAsync() async {
    final session = await ref.read(sessionStoreProvider).load();
    final serverUrl = session?.serverUrl ?? '';
    if (serverUrl.isEmpty) return null;
    return ApprovalService(
      client: ref.read(apiClientFactoryProvider)(serverUrl),
    );
  }

  Future<void> refresh() => _fetch(reset: true);

  Future<void> loadMore() {
    if (state.loading || state.loadingMore || !state.hasMore) {
      return Future.value();
    }
    return _fetch(reset: false);
  }

  /// Switch the status filter (pending/approved/rejected) and requery the first page.
  Future<void> switchStatus(String status) async {
    if (status == state.status) return;
    state = state.copyWith(status: status);
    await _fetch(reset: true);
  }

  /// Descriptor index (data source for the high-risk / two-person-review labels).
  /// A missing scope or a failed request never blocks the list — there are simply no
  /// labels. The generation is checked before the response lands (AUD-064): a stale
  /// response superseded by a newer query/scope switch writes no labels.
  Future<void> loadDescriptors() async {
    final gen = ++_descGen;
    final service = await _specServiceAsync();
    if (gen != _descGen) return;
    if (service == null) return;
    try {
      final list = await service.list();
      if (gen != _descGen) return;
      state = state.copyWith(descs: {for (final d in list) d.id: d});
    } on ApiError {
      // Missing label data does not block the list.
    } on StateError {
      // Same as above.
    }
  }

  /// Scope-switch linkage: clear the old scope's labels and rebuild for the new scope
  /// (in-flight stale requests are dropped by generation, AUD-064).
  Future<void> reloadDescriptors() async {
    ++_descGen;
    state = state.copyWith(descs: const {});
    await loadDescriptors();
  }

  Future<FunctionSpecService?> _specServiceAsync() async {
    final session = await ref.read(sessionStoreProvider).load();
    final serverUrl = session?.serverUrl ?? '';
    if (serverUrl.isEmpty) return null;
    return FunctionSpecService(
      client: ref.read(apiClientFactoryProvider)(serverUrl),
    );
  }

  Future<void> _fetch({required bool reset}) async {
    // reset opens a new generation: in-flight older requests (including stale page
    // appends) are invalidated immediately (AUD-064); request parameters are snapshotted
    // at the entry point and do not drift with later filter changes.
    final gen = reset ? ++_listGen : _listGen;
    final status = state.status;
    final page = reset ? 1 : state.page + 1;
    final service = await _serviceAsync();
    if (gen != _listGen) return;
    if (service == null) {
      state = state.copyWith(loading: false, error: '未登录或缺少服务器地址');
      return;
    }
    state = state.copyWith(
      loading: reset,
      loadingMore: !reset,
      clearError: true,
    );
    try {
      final result = await service.list(
        page: page,
        pageSize: pageSize,
        status: status,
      );
      if (gen != _listGen) return;
      state = state.copyWith(
        items: reset ? result.items : [...state.items, ...result.items],
        total: result.total,
        page: page,
        loading: false,
        loadingMore: false,
      );
    } on ApiError catch (e) {
      if (gen != _listGen) return;
      state = state.copyWith(
        loading: false,
        loadingMore: false,
        error: e.message,
      );
    } on StateError catch (e) {
      if (gen != _listGen) return;
      state = state.copyWith(
        loading: false,
        loadingMore: false,
        error: e.message,
      );
    }
  }
}
