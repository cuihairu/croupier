/// Server address validation and normalization: format legality + explicit error copy (a rejected address throws back to the UI).
library;

/// The validation result: a non-empty [url] = valid (normalized); otherwise [error] carries user-readable copy.
class ServerUrlValidation {
  const ServerUrlValidation.ok(this.url) : error = null, assert(url != null);

  const ServerUrlValidation.fail(this.error) : url = null;

  final String? url;
  final String? error;

  bool get isValid => url != null;
}

/// Validates and normalizes a server address:
/// - empty -> "the server address must not be empty";
/// - unparseable / no host -> format error;
/// - a scheme other than http(s) -> an explicit unsupported error;
/// - normalization: trims surrounding whitespace and redundant trailing `/` (port and path-prefix semantics kept).
ServerUrlValidation validateServerUrl(String raw) {
  final text = raw.trim();
  if (text.isEmpty) {
    return const ServerUrlValidation.fail('服务器地址不能为空');
  }
  final uri = Uri.tryParse(text);
  if (uri == null || uri.host.isEmpty) {
    return const ServerUrlValidation.fail('地址格式不正确，示例：https://gm.example.com');
  }
  if (uri.scheme != 'http' && uri.scheme != 'https') {
    return const ServerUrlValidation.fail('仅支持 http / https 地址');
  }
  return ServerUrlValidation.ok(text.replaceFirst(RegExp(r'/+$'), ''));
}
