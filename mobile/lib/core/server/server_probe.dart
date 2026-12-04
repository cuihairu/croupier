/// The server connectivity probe: GET /api/v1/public/site (a public endpoint, no login needed).
/// Only a 2xx with a JSON-object response counts as reachable -- keeps an SPA fallback page answering 200 HTML from counting as success.
library;

import '../api/api_client.dart';
import '../api/api_error.dart';

/// [client] is assembled by the caller via `apiClientFactoryProvider` (or a test fake) around
/// the address under probe; this function only probes and validates the shape; failure throws [ApiError].
Future<void> probeServer(ApiClient client) async {
  final data = await client.get<Object?>('/api/v1/public/site');
  if (data is! Map) {
    throw const ApiError(
      status: 200,
      code: 'server_probe_failed',
      message: '连接的不是 Croupier 服务（响应不是 JSON）',
    );
  }
}
