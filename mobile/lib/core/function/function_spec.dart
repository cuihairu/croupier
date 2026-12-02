/// Function descriptor contract model (design doc §2.5 / §3.1).
///
/// Single source of truth: `GET /api/v1/functions/descriptors` -> `{functions:[FunctionSpec]}`.
/// One fetch covers list display (name/summary/tags), dynamic forms (inputSchema),
/// and risk governance markers (risk / approval.required), with no need to query
/// each function's detail separately.
///
/// wire output: internal/dashboard/spec/types.go `spec.FunctionSpec`
/// (risk is safe/warning/high/danger; approval is {required, policyKey};
/// execution is sync/task; executionState is bound/unbound).
library;

/// Localized text normalization (aligned with web `normalizeLocalizedText` / `localizedText`):
/// the key is always BCP47 (`zh-CN` / `en-US`); homemade short keys are forbidden; the
/// fallback is used when missing.
String localizedText(Map<String, Object?> value, String fallback) {
  final zh = value['zh-CN'];
  if (zh is String && zh.isNotEmpty) return zh;
  final en = value['en-US'];
  if (en is String && en.isNotEmpty) return en;
  return fallback;
}

/// Localized text normalization (bare-string shape fallback: legacy out-of-contract data /
/// programmatic payloads).
String localizedTextFrom(Object? raw, String fallback) {
  if (raw is String && raw.isNotEmpty) return raw;
  if (raw is Map) {
    return localizedText(Map<String, Object?>.from(raw), fallback);
  }
  return fallback;
}

class FunctionSpec {
  const FunctionSpec({
    required this.id,
    this.version = '',
    this.enabled = true,
    this.deprecated = false,
    this.executionState = '',
    this.execution = '',
    this.capability = '',
    this.resource = '',
    this.operation = '',
    this.risk = '',
    this.approvalRequired = false,
    this.approvalPolicyKey = '',
    this.permission = '',
    this.tags = const [],
    this.summary = const {},
    this.description = const {},
    this.inputSchema,
    this.outputSchema,
  });

  final String id;
  final String version;
  final bool enabled;
  final bool deprecated;

  /// bound = registered and executable at runtime; unbound = pure catalog material
  /// (execution boundary returns 409 executor_unbound).
  final String executionState;

  /// sync or task (task goes through the async task lifecycle, see §2.5).
  final String execution;
  final String capability;
  final String resource;
  final String operation;

  /// safe / warning / high / danger; empty = not declared in the contract
  /// (displayed as low risk).
  final String risk;
  final bool approvalRequired;
  final String approvalPolicyKey;
  final String permission;
  final List<String> tags;
  final Map<String, Object?> summary;
  final Map<String, Object?> description;

  /// Request JSON Schema (inline JSON, not base64 -- backend JSONSchema.MarshalJSON).
  final Map<String, Object?>? inputSchema;
  final Map<String, Object?>? outputSchema;

  /// Display name: falls back to the id when summary is missing (aligned with web
  /// normalizeFunctionDetail).
  String get displayName {
    final name = localizedText(summary, '');
    if (name.isNotEmpty) return name;
    final desc = localizedText(description, '');
    if (desc.isNotEmpty) return desc;
    return id;
  }

  /// List secondary line: uses description when the summary is missing.
  String get displayDescription =>
      localizedText(description, localizedText(summary, ''));

  /// High-risk marker (same criterion as the §2.6 approval badge).
  bool get isHighRisk => risk == 'high' || risk == 'danger';

  /// Whether the contract-declared inputSchema can become a form (widgets are rendered
  /// only when properties exist).
  bool get hasFormSchema {
    final props = inputSchema?['properties'];
    return props is Map && props.isNotEmpty;
  }

  /// Functions with execution=task default to async task mode.
  bool get defaultsToTask => execution == 'task';

  /// Executability: enabled in the contract and bound at runtime (an empty
  /// executionState is treated as bound, consistent with web NormalizeExecutionState).
  bool get executable => enabled && executionState != 'unbound';

  static FunctionSpec? fromJson(Map<String, Object?> json) {
    final id = json['id'];
    if (id is! String || id.isEmpty) return null;
    return FunctionSpec(
      id: id,
      version: json['version'] is String ? json['version'] as String : '',
      // enabled defaults to true: a missing field follows the Web contract (usable unless explicitly disabled).
      enabled: json['enabled'] is bool ? json['enabled'] as bool : true,
      deprecated: json['deprecated'] == true,
      executionState: json['executionState'] is String
          ? json['executionState'] as String
          : '',
      execution: json['execution'] is String ? json['execution'] as String : '',
      capability: json['capability'] is String
          ? json['capability'] as String
          : '',
      resource: json['resource'] is String ? json['resource'] as String : '',
      operation: json['operation'] is String ? json['operation'] as String : '',
      risk: json['risk'] is String ? json['risk'] as String : '',
      approvalRequired: _approvalRequired(json['approval']),
      approvalPolicyKey: _approvalPolicyKey(json['approval']),
      permission: json['permission'] is String
          ? json['permission'] as String
          : '',
      tags: _stringList(json['tags']),
      summary: _localizedMap(json['summary']),
      description: _localizedMap(json['description']),
      inputSchema: _jsonMap(json['inputSchema']),
      outputSchema: _jsonMap(json['outputSchema']),
    );
  }

  /// The approval.required nested object; the top-level approvalRequired boolean is a
  /// forward-compatibility path (early descriptors were projected with flat fields).
  static bool _approvalRequired(Object? raw) {
    if (raw is Map) {
      final required = raw['required'];
      if (required is bool) return required;
    }
    return false;
  }

  static String _approvalPolicyKey(Object? raw) {
    if (raw is Map) {
      final key = raw['policyKey'];
      if (key is String) return key;
    }
    return '';
  }

  static List<String> _stringList(Object? raw) {
    if (raw is! List) return const [];
    return raw.whereType<String>().toList(growable: false);
  }

  /// LocalizedText (BCP47 map); a bare string degrades to `{'zh-CN': text}`,
  /// guaranteeing the display layer has only a single lookup chain.
  static Map<String, Object?> _localizedMap(Object? raw) {
    if (raw is Map) return Map<String, Object?>.from(raw);
    if (raw is String && raw.isNotEmpty) return {'zh-CN': raw};
    return const {};
  }

  static Map<String, Object?>? _jsonMap(Object? raw) {
    if (raw is Map) return Map<String, Object?>.from(raw);
    return null;
  }
}
