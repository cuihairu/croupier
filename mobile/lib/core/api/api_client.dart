/// dio client assembly (design doc §3.3 / §3.4 / §5.1):
/// interceptor chain = token injection → scope headers (inject + strip
/// externally supplied same-name headers to prevent injection) → error
/// normalization to ApiError; 401 (except the login endpoint) verifies the
/// session identity at request time — only a rejected token matching the
/// current session (genuine expiry) clears the session and invokes the
/// back-to-login callback; a late 401 from an old request only ends that
/// request (AUD-061).
library;

import 'package:dio/dio.dart';

import 'api_error.dart';
import '../auth/login_service.dart';
import '../scope/scoped_prefixes.dart';
import '../storage/session_store.dart';

class ApiClient {
  ApiClient._(this.dio);

  final Dio dio;

  /// Login endpoint path: its 401 (mfa_required) must pass through to the
  /// login flow and must not trigger session clearing / redirect to login
  /// (otherwise the second hop of the two-step login would be intercepted).
  static const _loginPath = LoginService.loginPath;

  /// [onUnauthorized] callback invoked on 401 (after the session is cleared
  /// the UI navigates to the login page).
  factory ApiClient.create({
    required String baseUrl,
    required SessionStore sessionStore,
    void Function()? onUnauthorized,
  }) {
    final dio = Dio(
      BaseOptions(
        baseUrl: baseUrl,
        connectTimeout: const Duration(seconds: 10),
        receiveTimeout: const Duration(seconds: 30),
        // 4xx/5xx always throw DioException, normalized by the unified error
        // layer; the two-step login needs to read mfa_required from the 401
        // body, which also goes through the exception channel.
        validateStatus: (code) => code != null && code < 400,
      ),
    );

    dio.interceptors.addAll([
      InterceptorsWrapper(
        onRequest: (options, handler) async {
          // 1) token injection
          final session = await sessionStore.load();
          if (session != null && session.token.isNotEmpty) {
            options.headers['Authorization'] = 'Bearer ${session.token}';
          }

          // 2) scope headers: inject only when the path hits a scoped prefix
          //    and the local scope is complete (paired); strip externally
          //    passed same-name headers first (aligned with the web
          //    interceptor's anti-injection semantics)
          final path = options.uri.path;
          options.headers.remove('X-Game-ID');
          options.headers.remove('X-Env');
          if (isScopedApiPath(path) &&
              session != null &&
              session.hasCompleteScope) {
            options.headers['X-Game-ID'] = session.gameId.trim();
            options.headers['X-Env'] = session.env.trim();
          }
          handler.next(options);
        },
        onError: (e, handler) async {
          // 3) 401 → clear the session and go back to login (except the 401
          // branch of the login endpoint itself). Before clearing, verify the
          // session identity at request time (AUD-061): only when the rejected
          // token matches the currently stored session (the same session has
          // genuinely expired) is the session cleared and the login page shown;
          // a late 401 from an old token / anonymous old request only ends
          // that request and does not clear the newer session.
          final status = e.response?.statusCode;
          final isLogin = e.requestOptions.uri.path == _loginPath;
          if (status == 401 && !isLogin) {
            final requestAuth =
                e.requestOptions.headers['Authorization'] as String?;
            final current = await sessionStore.load();
            final currentAuth = (current != null && current.token.isNotEmpty)
                ? 'Bearer ${current.token}'
                : null;
            if (currentAuth == null || currentAuth == requestAuth) {
              await sessionStore.clear();
              onUnauthorized?.call();
            }
          }
          handler.next(e);
        },
      ),
    ]);
    return ApiClient._(dio);
  }

  /// GET with response/error normalization. The generic type is specified by
  /// the caller according to the endpoint contract.
  Future<T> get<T>(
    String path, {
    Map<String, Object?>? query,
    Options? options,
  }) async {
    try {
      final res = await dio.get<T>(
        path,
        queryParameters: query,
        options: options,
      );
      return res.data as T;
    } on DioException catch (e) {
      throw ApiError.fromDio(e);
    }
  }

  /// POST with response/error normalization.
  Future<T> post<T>(String path, {Object? body, Options? options}) async {
    try {
      final res = await dio.post<T>(path, data: body, options: options);
      return res.data as T;
    } on DioException catch (e) {
      throw ApiError.fromDio(e);
    }
  }

  /// PUT with response/error normalization.
  Future<T> put<T>(String path, {Object? body, Options? options}) async {
    try {
      final res = await dio.put<T>(path, data: body, options: options);
      return res.data as T;
    } on DioException catch (e) {
      throw ApiError.fromDio(e);
    }
  }
}
