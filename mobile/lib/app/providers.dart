/// Global provider assembly (M1).
library;

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/api/api_client.dart';
import '../core/auth/login_service.dart';
import '../core/storage/session_store.dart';

/// Session storage: production uses secure storage; tests override with an in-memory implementation.
final sessionStoreProvider = Provider<SessionStore>(
  (ref) => SecureSessionStore(),
);

/// Cold-start session probe: null = not logged in (go to the login page).
/// Invalidated and rebuilt on login success / logout / 401; the App switches pages accordingly.
final sessionFutureProvider = FutureProvider<SessionData?>(
  (ref) => ref.watch(sessionStoreProvider).load(),
);

/// Prefill value after changing the server address (in-memory, valid within the process): written by the settings page,
/// read once by the login page initialization as the default address.
final pendingServerUrlProvider = StateProvider<String?>((ref) => null);

typedef ApiClientFactory = ApiClient Function(String baseUrl);

/// Assembles the API client on demand (serverUrl comes from the session after login; before login the user types it).
/// On 401, invalidates the session probe; the App root switches back to the login page.
final apiClientFactoryProvider = Provider<ApiClientFactory>((ref) {
  final store = ref.watch(sessionStoreProvider);
  return (baseUrl) => ApiClient.create(
    baseUrl: baseUrl,
    sessionStore: store,
    onUnauthorized: () => ref.invalidate(sessionFutureProvider),
  );
});

typedef LoginServiceFactory = LoginService Function(String baseUrl);

/// Assembles the login service for the serverUrl on the spot -- the server address is typed by the user before login,
/// so a factory is used instead of a constant provider.
final loginServiceFactoryProvider = Provider<LoginServiceFactory>((ref) {
  final store = ref.watch(sessionStoreProvider);
  return (baseUrl) {
    final client = ApiClient.create(
      baseUrl: baseUrl,
      sessionStore: store,
      onUnauthorized: () => ref.invalidate(sessionFutureProvider),
    );
    return LoginService(client: client, sessionStore: store);
  };
});
