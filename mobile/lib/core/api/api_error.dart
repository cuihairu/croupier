/// The unified error object (aligned with the backend response contract and design §3.4).
///
/// The backend error body `{error, message, details?}` + a standard HTTP status; client logic
/// branches on [code] (machine-readable), UI copy on [message], and form backfill on [details].
class ApiError implements Exception {
  const ApiError({
    required this.status,
    required this.code,
    required this.message,
    this.details,
  });

  /// The HTTP status; a network-layer failure (never reached the server) is 0.
  final int status;

  /// The stable machine code (the backend's `error` field); a network-layer failure is `network_error`.
  final String code;

  /// User-readable copy (localized by the backend).
  final String message;

  /// Structured extra info (field-level validation: field -> copy; the raw JSON object).
  final Object? details;

  bool get isNetworkError => status == 0;

  factory ApiError.network([String message = '网络错误，请检查连接']) {
    return ApiError(status: 0, code: 'network_error', message: message);
  }

  /// Normalized from DioException. Response-body parse failures for non-4xx/5xx do not swallow the status code.
  static ApiError fromDio(Object error) {
    final dioException = error as dynamic;
    final response = dioException.response as dynamic;
    if (response == null) {
      return ApiError.network();
    }
    final status = (response.statusCode as int?) ?? 0;
    final body = response.data;
    if (body is Map) {
      return ApiError(
        status: status,
        code: (body['error'] as String?) ?? 'http_$status',
        message: (body['message'] as String?) ?? '请求失败（$status）',
        details: body['details'],
      );
    }
    // Non-contract shapes (HTML fallback page / empty body etc.): keep the HTTP semantics; the code degrades to http_<status>
    return ApiError(
      status: status,
      code: 'http_$status',
      message: '请求失败（$status）',
    );
  }

  @override
  String toString() => 'ApiError($status, $code, $message)';
}
