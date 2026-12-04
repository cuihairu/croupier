/// The scope service (design §3.3): game/env lists + persisting the selected scope.
library;

import '../../core/api/api_client.dart';
import '../../core/storage/session_store.dart';

class ScopeGame {
  const ScopeGame({
    required this.gameId,
    required this.gameName,
    required this.envs,
  });

  final String gameId;
  final String gameName;
  final List<String> envs;
}

class ScopeService {
  ScopeService({required this.client, required this.sessionStore});

  static const gamesPath = '/api/v1/profile/games';
  static const scopePath = '/api/v1/profile/scope';

  final ApiClient client;
  final SessionStore sessionStore;

  /// The game list (a non-scoped endpoint). Fail-fast when the response shape is invalid,
  /// never silently treating it as an empty list (aligned with the Web-side mock-fallback lesson).
  Future<List<ScopeGame>> fetchGames() async {
    final data = await client.get<Map<String, Object?>>(gamesPath);
    final raw = data['games'];
    if (raw is! List) {
      throw StateError('invalid games payload');
    }
    final games = <ScopeGame>[];
    for (final item in raw) {
      if (item is! Map) continue;
      final gameId = item['gameId'];
      if (gameId is! String || gameId.isEmpty) continue;
      final envsRaw = item['envs'];
      final envs = envsRaw is List
          ? envsRaw.whereType<String>().toList()
          : const <String>[];
      games.add(
        ScopeGame(
          gameId: gameId,
          gameName: item['gameName'] is String
              ? item['gameName'] as String
              : gameId,
          envs: envs,
        ),
      );
    }
    return games;
  }

  /// Persists the selected scope (the server-side fallback). The response is just {ok: true}; failure throws ApiError.
  Future<void> saveScope(String gameId, String env) async {
    await client.put<Map<String, Object?>>(
      scopePath,
      body: {'gameId': gameId, 'env': env},
    );
  }
}
