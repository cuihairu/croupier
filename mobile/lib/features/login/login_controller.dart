/// The login page state machine (the design §3.2 two-step flow).
library;

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../app/providers.dart';
import '../../core/api/api_error.dart';
import '../../core/auth/login_service.dart';

sealed class LoginUiState {
  const LoginUiState();
}

class LoginIdle extends LoginUiState {
  const LoginIdle();
}

class LoginSubmitting extends LoginUiState {
  const LoginSubmitting();
}

/// Step one rejected with 401 mfa_required: shows the one-time-code input
/// (credentials stay in the form's in-memory state; never persisted to disk).
class LoginNeedTotp extends LoginUiState {
  const LoginNeedTotp({required this.message});
  final String message;
}

/// Blocked by platform policy (password change / TOTP binding incomplete): a dialog guides the user back to the Web.
class LoginBlocked extends LoginUiState {
  const LoginBlocked({required this.message});
  final String message;
}

class LoginFailure extends LoginUiState {
  const LoginFailure({required this.message});
  final String message;
}

class LoginSuccess extends LoginUiState {
  const LoginSuccess();
}

final loginControllerProvider = NotifierProvider<LoginController, LoginUiState>(
  LoginController.new,
);

class LoginController extends Notifier<LoginUiState> {
  @override
  LoginUiState build() => const LoginIdle();

  Future<void> submit({
    required String serverUrl,
    required String username,
    required String password,
    String? totpCode,
  }) async {
    state = const LoginSubmitting();
    final service = ref.read(loginServiceFactoryProvider)(serverUrl);
    try {
      await service.login(
        username: username,
        password: password,
        totpCode: totpCode,
        serverUrl: serverUrl,
      );
      // The session is written: invalidate makes the app root rebuild into the logged-in shell.
      ref.invalidate(sessionFutureProvider);
      state = const LoginSuccess();
    } on MfaRequiredException catch (e) {
      state = LoginNeedTotp(message: e.message);
    } on LoginBlockedException catch (e) {
      state = LoginBlocked(message: e.message);
    } on ApiError catch (e) {
      state = LoginFailure(message: e.message);
    }
  }
}
