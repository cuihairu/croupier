/// The login service (design doc §3.2): JWT + TOTP, two steps.
///
/// 1. `POST /api/v1/auth/login` body `{username, password}`；
/// 2. a 401 with `error == 'mfa_required'` -> throws [MfaRequiredException],
///    the UI retries with `{username, password, totpCode}` after the user enters the OTP;
/// 3. on success `{token, user, lastGameId, lastEnv, mustChangePassword?,
///    mfaSetupRequired?}`: the token goes into SessionStore, lastGameId/lastEnv
///    preselect the scope; mustChangePassword / mfaSetupRequired -> throws
///    [LoginBlockedException] to stop the login and route back to Web (the mobile app does no password change / binding,
///    see §3.2 -- a cold start straight into the App with a token is wrong).
library;

import '../api/api_client.dart';
import '../api/api_error.dart';
import '../storage/session_store.dart';

class MfaRequiredException implements Exception {
  const MfaRequiredException(this.message);
  final String message;

  @override
  String toString() => message;
}

/// Login blocked by platform policy: password change / TOTP binding incomplete; must be handled back in Web.
class LoginBlockedException implements Exception {
  const LoginBlockedException(this.message);
  final String message;

  @override
  String toString() => message;
}

class LoginResult {
  const LoginResult({
    required this.token,
    this.user = const {},
    this.lastGameId = '',
    this.lastEnv = '',
    this.mustChangePassword = false,
    this.mfaSetupRequired = false,
  });

  final String token;
  final Map<String, Object?> user;
  final String lastGameId;
  final String lastEnv;
  final bool mustChangePassword;
  final bool mfaSetupRequired;
}

class LoginService {
  LoginService({required this.client, required this.sessionStore});

  static const loginPath = '/api/v1/auth/login';

  final ApiClient client;
  final SessionStore sessionStore;

  /// Two-step login. On success it writes the session (token + preselected scope) and returns the result;
  /// throws [MfaRequiredException] when TOTP is required, throws
  /// [LoginBlockedException] (no session written) when password change / binding is incomplete, and [ApiError] on other failures.
  Future<LoginResult> login({
    required String username,
    required String password,
    String? totpCode,
    String? serverUrl,
  }) async {
    final body = <String, Object?>{
      'username': username,
      'password': password,
      if (totpCode != null && totpCode.isNotEmpty) 'totpCode': totpCode,
    };

    final Map<String, Object?> data;
    try {
      data = await client.post<Map<String, Object?>>(loginPath, body: body);
    } on ApiError catch (e) {
      if (e.status == 401 && e.code == 'mfa_required') {
        throw MfaRequiredException(e.message);
      }
      rethrow;
    }

    final token = (data['token'] as String?) ?? '';
    if (token.isEmpty) {
      throw const ApiError(
        status: 500,
        code: 'invalid_login_response',
        message: '登录响应缺少 token',
      );
    }

    final result = LoginResult(
      token: token,
      user: data['user'] is Map<String, Object?>
          ? data['user'] as Map<String, Object?>
          : const {},
      lastGameId: (data['lastGameId'] as String?) ?? '',
      lastEnv: (data['lastEnv'] as String?) ?? '',
      mustChangePassword: data['mustChangePassword'] == true,
      mfaSetupRequired: data['mfaSetupRequired'] == true,
    );

    // flag=true stops the login (§3.2): no session is written, preventing a cold start straight into the App with a token.
    if (result.mustChangePassword || result.mfaSetupRequired) {
      throw LoginBlockedException(
        result.mustChangePassword
            ? '请回 Web 端完成改密后重新登录'
            : '请回 Web 端绑定 TOTP 后重新登录',
      );
    }

    await sessionStore.save(
      SessionData(
        token: result.token,
        user: result.user,
        gameId: result.lastGameId,
        env: result.lastEnv,
        serverUrl: serverUrl ?? '',
      ),
    );
    return result;
  }

  /// Logout: clears the whole session.
  Future<void> logout() => sessionStore.clear();
}
