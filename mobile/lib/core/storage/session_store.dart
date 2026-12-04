/// Session storage (design doc §4.2): secure storage holds
/// `{token, user, scope(gameId/env), serverUrl}`; logout / 401 clears the
/// session (**the configured serverUrl is kept** — the address is
/// configuration, not a credential, and the login page pre-fills from it).
/// Passwords, TOTP seeds and biometric data are never persisted.
library;

import 'dart:convert';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';

class SessionData {
  const SessionData({
    required this.token,
    this.user = const {},
    this.gameId = '',
    this.env = '',
    this.serverUrl = '',
  });

  final String token;
  final Map<String, Object?> user;
  final String gameId;
  final String env;
  final String serverUrl;

  /// scope must be paired to be valid — a partial scope is not permitted
  /// (the server rejects it atomically).
  bool get hasCompleteScope =>
      gameId.trim().isNotEmpty && env.trim().isNotEmpty;

  SessionData copyWith({
    String? token,
    Map<String, Object?>? user,
    String? gameId,
    String? env,
    String? serverUrl,
  }) {
    return SessionData(
      token: token ?? this.token,
      user: user ?? this.user,
      gameId: gameId ?? this.gameId,
      env: env ?? this.env,
      serverUrl: serverUrl ?? this.serverUrl,
    );
  }

  Map<String, Object?> toJson() => {
    'token': token,
    'user': user,
    'gameId': gameId,
    'env': env,
    'serverUrl': serverUrl,
  };

  static SessionData fromJson(Map<String, Object?> json) {
    final user = json['user'];
    return SessionData(
      token: (json['token'] as String?) ?? '',
      user: user is Map<String, Object?> ? user : const {},
      gameId: (json['gameId'] as String?) ?? '',
      env: (json['env'] as String?) ?? '',
      serverUrl: (json['serverUrl'] as String?) ?? '',
    );
  }
}

abstract class SessionStore {
  Future<void> save(SessionData data);

  /// Returns an object whenever a storage block exists (token may be empty —
  /// the "address configured but not logged in" shape); returns null when
  /// never configured (no storage block).
  Future<SessionData?> load();

  /// Clears the session (token/user/scope); the configured serverUrl is kept
  /// and written back.
  Future<void> clear();

  /// Reads the server address unconditionally: readable even when not logged
  /// in / without a token (the data source for the first-launch wizard).
  Future<String> loadServerUrl() async =>
      (await load())?.serverUrl.trim() ?? '';

  /// Persists the server address (writes only the address, leaving the
  /// existing session untouched).
  Future<void> saveServerUrl(String url) async {
    final current = await load();
    await save(
      (current ?? const SessionData(token: '')).copyWith(serverUrl: url),
    );
  }
}

/// In-memory implementation for tests and previews.
class InMemorySessionStore extends SessionStore {
  SessionData? _data;

  @override
  Future<void> save(SessionData data) async {
    _data = data;
  }

  @override
  Future<SessionData?> load() async => _data;

  @override
  Future<void> clear() async {
    final url = (_data?.serverUrl ?? '').trim();
    _data = url.isEmpty ? null : SessionData(token: '', serverUrl: url);
  }
}

/// Production implementation: the whole JSON blob is stored under a single
/// secure storage key (iOS Keychain / Android EncryptedSharedPreferences).
class SecureSessionStore extends SessionStore {
  SecureSessionStore({FlutterSecureStorage? storage})
    : _storage =
          storage ??
          const FlutterSecureStorage(
            aOptions: AndroidOptions(encryptedSharedPreferences: true),
          );

  static const _key = 'croupier.session';

  final FlutterSecureStorage _storage;

  @override
  Future<void> save(SessionData data) async {
    await _storage.write(key: _key, value: jsonEncode(data.toJson()));
  }

  @override
  Future<SessionData?> load() async {
    final raw = await _storage.read(key: _key);
    if (raw == null || raw.isEmpty) return null;
    try {
      final decoded = jsonDecode(raw);
      if (decoded is Map<String, Object?>) {
        // Return an object whenever a block exists: a block whose token is
        // empty means "address configured but not logged in" (first-launch
        // wizard / address kept after logout); the caller decides the
        // not-logged-in state by inspecting the token.
        return SessionData.fromJson(decoded);
      }
    } on FormatException {
      // Corrupt data is treated as no session, equivalent to logout
    }
    return null;
  }

  @override
  Future<void> clear() async {
    // The session is cleared entirely while the configured address is kept
    // (configuration and credentials are layered separately).
    final raw = await _storage.read(key: _key);
    var url = '';
    if (raw != null && raw.isNotEmpty) {
      try {
        final decoded = jsonDecode(raw);
        if (decoded is Map<String, Object?>) {
          url = ((decoded['serverUrl'] as String?) ?? '').trim();
        }
      } on FormatException {
        // A corrupt block is deleted outright
      }
    }
    if (url.isEmpty) {
      await _storage.delete(key: _key);
    } else {
      await _storage.write(
        key: _key,
        value: jsonEncode(SessionData(token: '', serverUrl: url).toJson()),
      );
    }
  }
}
