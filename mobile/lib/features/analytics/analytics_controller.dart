/// Analytics dashboard controller (MOB-ANA-001): summary fetch / refresh /
/// scope-switch linked re-query. gameId comes from the session scope (analytics is a scoped endpoint).
library;

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../app/providers.dart';
import '../../core/api/api_error.dart';
import '../scope/scope_controller.dart';
import 'analytics_service.dart';

class AnalyticsState {
  const AnalyticsState({this.summary, this.loading = false, this.error});

  final AnalyticsSummary? summary;
  final bool loading;
  final String? error;

  AnalyticsState copyWith({
    AnalyticsSummary? summary,
    bool clearSummary = false,
    bool? loading,
    String? error,
    bool clearError = false,
  }) {
    return AnalyticsState(
      summary: clearSummary ? null : (summary ?? this.summary),
      loading: loading ?? this.loading,
      error: clearError ? null : (error ?? this.error),
    );
  }
}

final analyticsControllerProvider =
    NotifierProvider<AnalyticsController, AnalyticsState>(
      AnalyticsController.new,
    );

class AnalyticsController extends Notifier<AnalyticsState> {
  /// Request sequence number (AUD-003): incremented on every refresh; only a response whose sequence is still the current value may write
  /// state. A scope switch increments it, expiring all in-flight requests -- out-of-order responses cannot write an old scope's
  /// summary as the current result.
  int _requestSeq = 0;

  @override
  AnalyticsState build() {
    // scope-switch linkage: analytics is a scoped endpoint; after switching, clear the old summary first (do not leave the
    // previous scope's cards as the current result), then re-query. Clearing uses clearSummary rather than passing null --
    // copyWith's `summary ?? this.summary` cannot set it to null explicitly.
    ref.listen(scopeControllerProvider, (prev, next) {
      if (prev?.selected != next.selected) {
        _requestSeq++; // expire in-flight requests
        state = state.copyWith(
          clearSummary: true,
          loading: false,
          clearError: true,
        );
        if (next.selected != null) {
          refresh();
        }
      }
    });
    return const AnalyticsState();
  }

  Future<void> refresh() async {
    final seq = ++_requestSeq;
    final session = await ref.read(sessionStoreProvider).load();
    if (seq != _requestSeq) {
      return; // scope changed while the session was loading: discard
    }
    final serverUrl = session?.serverUrl ?? '';
    if (serverUrl.isEmpty) {
      state = state.copyWith(loading: false, error: '未登录或缺少服务器地址');
      return;
    }
    final gameId = session?.gameId.trim() ?? '';
    if (gameId.isEmpty) {
      state = state.copyWith(loading: false, error: '缺少游戏作用域');
      return;
    }
    final service = AnalyticsService(
      client: ref.read(apiClientFactoryProvider)(serverUrl),
    );
    state = state.copyWith(loading: true, clearError: true);
    try {
      final summary = await service.summary(
        gameId: gameId,
        env: session?.env.trim() ?? '',
      );
      if (seq != _requestSeq) {
        return; // discard stale responses (out of order / scope already switched)
      }
      state = state.copyWith(summary: summary, loading: false);
    } on ApiError catch (e) {
      if (seq != _requestSeq) return;
      state = state.copyWith(loading: false, error: e.message);
    } on StateError catch (e) {
      if (seq != _requestSeq) return;
      state = state.copyWith(loading: false, error: e.message);
    }
  }
}
