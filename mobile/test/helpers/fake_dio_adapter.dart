/// Test fake dio adapter: returns preset responses per request callback and captures requests for assertions.
library;

import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';

class FakeDioAdapter implements HttpClientAdapter {
  FakeDioAdapter(this.handler);

  /// Swappable mid-test (e.g. a session-expiry scenario returning 200 then 401); returning FutureOr
  /// supports suspended responses (Completer-gated, to test loading-state race branches).
  FutureOr<ResponseBody> Function(RequestOptions options, List<int>? rawBody)
  handler;

  /// The most recent request (for simple-scenario assertions).
  RequestOptions? lastRequest;
  String? lastBody;

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    lastRequest = options;
    final chunks = requestStream == null
        ? const <Uint8List>[]
        : await requestStream.toList();
    final raw = chunks.expand((c) => c).toList();
    // dio's outbound body is a UTF-8 byte stream; decoding via CharCodes would shred multibyte text.
    lastBody = raw.isEmpty ? null : utf8.decode(raw);
    return await handler(options, raw);
  }

  @override
  void close({bool force = false}) {}
}

/// JSON response body shortcut constructor.
ResponseBody jsonResponse(int status, Map<String, Object?> body) {
  return ResponseBody.fromString(
    jsonEncode(body),
    status,
    headers: {
      Headers.contentTypeHeader: <String>[Headers.jsonContentType],
    },
  );
}
