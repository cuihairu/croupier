/// Scope controller (design doc §3.3): lastGameId/lastEnv pre-selection →
/// list selection → PUT /profile/scope persistence → local session update.
/// Takes effect globally (top bar switcher).
library;

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../app/providers.dart';
import '../../core/api/api_error.dart';
import '../../core/storage/session_store.dart';
import 'scope_service.dart';

class ScopeSelection {
  const ScopeSelection({required this.gameId, required this.env});

  final String gameId;
  final String env;

  @override
  bool operator ==(Object other) =>
      other is ScopeSelection && other.gameId == gameId && other.env == env;

  @override
  int get hashCode => Object.hash(gameId, env);
}

class ScopeState {
  const ScopeState({
    this.games = const [],
    this.selected,
    this.loading = false,
    this.error,
  });

  final List<ScopeGame> games;
  final ScopeSelection? selected;
  final bool loading;
  final String? error;

  ScopeState copyWith({
    List<ScopeGame>? games,
    ScopeSelection? selected,
    bool clearSelected = false,
    bool? loading,
    String? error,
    bool clearError = false,
  }) {
    return ScopeState(
      games: games ?? this.games,
      selected: clearSelected ? null : (selected ?? this.selected),
      loading: loading ?? this.loading,
      error: clearError ? null : (error ?? this.error),
    );
  }
}

final scopeControllerProvider = NotifierProvider<ScopeController, ScopeState>(
  ScopeController.new,
);

class ScopeController extends Notifier<ScopeState> {
  /// Switch generation counter (AUD-066): the select entry point bumps the
  /// generation; after the PUT returns, the generation is verified before
  /// writing back — an out-of-order old switch must not override the final
  /// write order of a newer switch.
  int _selectGen = 0;

  @override
  ScopeState build() => const ScopeState();

  ScopeService _service(String serverUrl) {
    final store = ref.read(sessionStoreProvider);
    return ScopeService(
      client: ref.read(apiClientFactoryProvider)(serverUrl),
      sessionStore: store,
    );
  }

  /// Fetches the game list and determines the pre-selection: if
  /// lastGameId/lastEnv is still selectable → use it; otherwise fall back to
  /// the first available (game, env). Idempotent (repeated triggers are
  /// ignored while loading).
  Future<void> load() async {
    if (state.loading) return;
    state = state.copyWith(loading: true, clearError: true);
    try {
      final session = await ref.read(sessionStoreProvider).load();
      final serverUrl = session?.serverUrl ?? '';
      if (serverUrl.isEmpty) {
        state = state.copyWith(loading: false, error: '未登录或缺少服务器地址');
        return;
      }
      final games = await _service(serverUrl).fetchGames();
      final selected = _resolveInitial(session, games);
      // When the pre-selection differs from the persisted session (old scope
      // no longer valid / first-time default), sync the local session so that
      // the UI pre-selection, subsequent request headers (X-Game-ID/X-Env are
      // taken from the session) and the persisted selection stay consistent
      // (AUD-062).
      if (selected != null &&
          session != null &&
          (selected.gameId != session.gameId || selected.env != session.env)) {
        await ref
            .read(sessionStoreProvider)
            .save(session.copyWith(gameId: selected.gameId, env: selected.env));
        // The scope in the session changed: have the App root re-query (UI that
        // reads the session refreshes in sync).
        ref.invalidate(sessionFutureProvider);
      }
      state = state.copyWith(games: games, selected: selected, loading: false);
    } on ApiError catch (e) {
      state = state.copyWith(loading: false, error: e.message);
    } on StateError catch (e) {
      state = state.copyWith(loading: false, error: e.message);
    }
  }

  ScopeSelection? _resolveInitial(SessionData? session, List<ScopeGame> games) {
    final gameId = session?.gameId ?? '';
    final env = session?.env ?? '';
    final keep = games.any((g) => g.gameId == gameId && g.envs.contains(env));
    if (keep) {
      return ScopeSelection(gameId: gameId, env: env);
    }
    for (final g in games) {
      if (g.envs.isNotEmpty) {
        return ScopeSelection(gameId: g.gameId, env: g.envs.first);
      }
    }
    return null;
  }

  /// Switches the scope: PUT to the server for persistence first (local state
  /// is untouched on failure); on success the session and state are updated.
  /// Re-validated before writing back (AUD-066): only the same session that
  /// initiated the switch (same serverUrl+token) and a switch not superseded
  /// by a newer one may be written — a logout clearing the session / a new
  /// session after switching servers / the late completion of an out-of-order
  /// old switch must never overwrite the current session with the pre-request
  /// snapshot; the write-back is based on the freshly loaded session so that
  /// concurrent changes made during the switch are preserved.
  Future<void> select(String gameId, String env) async {
    final gen = ++_selectGen;
    final session = await ref.read(sessionStoreProvider).load();
    if (gen != _selectGen) return;
    final serverUrl = session?.serverUrl ?? '';
    if (serverUrl.isEmpty) {
      state = state.copyWith(error: '未登录或缺少服务器地址');
      return;
    }
    try {
      await _service(serverUrl).saveScope(gameId, env);
    } on ApiError catch (e) {
      if (gen != _selectGen) return;
      state = state.copyWith(error: e.message);
      return;
    }
    final current = await ref.read(sessionStoreProvider).load();
    final sameSession =
        current != null &&
        current.serverUrl == session!.serverUrl &&
        current.token == session.token;
    if (gen != _selectGen || !sameSession) return;
    await ref
        .read(sessionStoreProvider)
        .save(current.copyWith(gameId: gameId, env: env));
    // The scope in the session changed: have the App root re-query (UI that
    // reads the session, e.g. the placeholder shell body, refreshes in sync).
    ref.invalidate(sessionFutureProvider);
    state = state.copyWith(
      selected: ScopeSelection(gameId: gameId, env: env),
      clearError: true,
    );
  }
}
