/// The descriptor index service: the single fetch surface for the function catalog + dynamic form schemas.
///
/// Contract: `GET /api/v1/functions/descriptors` (scoped, requires X-Game-ID/X-Env).
/// The response-shape fallback has three states (aligned with the web's `getFunctionSummary`): `{functions:[...]}` /
/// `{items:[...]}` / a bare array; everything else fails fast (keeps a SPA HTML fallback from passing as an empty catalog).
library;

import '../api/api_client.dart';
import 'function_spec.dart';

class FunctionSpecService {
  FunctionSpecService({required this.client});

  static const listPath = '/api/v1/functions/descriptors';

  final ApiClient client;

  Future<List<FunctionSpec>> list() async {
    // get<Object?> rather than get<Map<...>>: the bare-array shape throws a TypeError under a Map cast,
    // escaping loadDescriptors's ApiError/StateError silent net; dispatch by type here instead.
    final data = await client.get<Object?>(listPath);
    if (data is List) return parseList(data);
    if (data is Map) return parseSpecs(Map<String, Object?>.from(data));
    throw StateError('invalid descriptors payload');
  }

  /// Shape parsing (object state): the `{functions}` / `{items}` keys are the fallbacks; everything else fails fast
  /// (keeps a SPA HTML fallback from passing as an empty catalog).
  static List<FunctionSpec> parseSpecs(Map<String, Object?> data) {
    final functions = data['functions'];
    if (functions is List) return parseList(functions);
    final items = data['items'];
    if (items is List) return parseList(items);
    throw StateError('invalid descriptors payload');
  }

  /// List-state parsing: elements missing id / non-map elements are skipped; valid entries enter the index.
  static List<FunctionSpec> parseList(List<Object?> raw) {
    final specs = <FunctionSpec>[];
    for (final item in raw) {
      if (item is! Map) continue;
      final parsed = FunctionSpec.fromJson(Map<String, Object?>.from(item));
      if (parsed != null) specs.add(parsed);
    }
    return specs;
  }
}
