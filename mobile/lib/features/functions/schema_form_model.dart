/// JSON Schema -> Flutter widget mapping model (design doc §2.6).
///
/// Converging principle: **simple parameters become form fields, complex structures
/// become read-only**. When any top-level parameter is a complex shape (nested
/// object / array of objects), that parameter is displayed read-only and does not
/// enter the form editing area.
///
/// This file contains only pure logic (classification / defaults / value coercion /
/// validation) and does not depend on Flutter, making it easy to cover the mapping
/// matrix with unit tests; widget rendering lives in `schema_form.dart`.
library;

import '../../core/function/function_spec.dart';

/// Widget shape of a single parameter (§2.6 mapping table).
enum FieldKind {
  /// string without enum -> TextFormField
  text,

  /// string + enum (<=4) -> SegmentedButton
  enumSegmented,

  /// string + enum (>4) -> DropdownButtonFormField
  enumDropdown,

  /// number -> numeric TextFormField
  number,

  /// integer -> numeric TextFormField + integral-value validation
  integer,

  /// boolean -> SwitchListTile
  boolean,

  /// array of string/number -> custom TagInput
  scalarArray,

  /// object with all simple properties -> ExpansionTile recursing one level of simple widgets
  simpleObject,

  /// array of object / nested object / untyped -> read-only JSON view
  readOnlyJson,

  /// no schema / schema without properties -> raw JSON editor fallback
  rawJson,
}

/// Classification result for a top-level parameter (with the metadata needed for rendering).
class SchemaField {
  const SchemaField({
    required this.name,
    required this.kind,
    required this.propertySchema,
    this.required = false,
  });

  final String name;
  final FieldKind kind;
  final Map<String, Object?> propertySchema;
  final bool required;

  /// Default value declared by the schema (null when absent).
  Object? get defaultValue => propertySchema['default'];

  String get title {
    final t = localizedTextFrom(propertySchema['title'], '');
    if (t.isNotEmpty) return t;
    final d = localizedTextFrom(propertySchema['description'], '');
    return d.isNotEmpty ? d : name;
  }

  String get description =>
      localizedTextFrom(propertySchema['description'], '');

  String get type => _typeOf(propertySchema) ?? '';

  List<String> get enumValues {
    final raw = propertySchema['enum'];
    if (raw is! List) return const [];
    return raw.map((e) => e?.toString() ?? '').toList(growable: false);
  }

  /// Display label for an enum value: the pagespec form layer merges
  /// localized labels under `x-enum-labels` (value -> label); absent map or
  /// missing entry falls back to the raw value (plain schema-driven forms).
  String enumLabelOf(String value) {
    final raw = propertySchema['x-enum-labels'];
    if (raw is Map) {
      final label = raw[value];
      if (label is String && label.isNotEmpty) return label;
    }
    return value;
  }

  /// Sub-properties of a simpleObject (simple types, one level of recursion).
  Map<String, Object?> get properties {
    final raw = propertySchema['properties'];
    if (raw is Map) return Map<String, Object?>.from(raw);
    return const {};
  }
}

/// Top-level form spec for one descriptor.
class SchemaFormSpec {
  const SchemaFormSpec({
    required this.fields,
    required this.readOnly,
    this.rawEditor = false,
  });

  /// Form fields (in schema properties order).
  final List<SchemaField> fields;

  /// Read-only parameters (shown as raw JSON; the original default is submitted, not editable).
  final List<SchemaField> readOnly;

  /// No usable properties (or no schema) -> the top level degrades to a raw JSON editor.
  final bool rawEditor;

  bool get isEmpty => fields.isEmpty && readOnly.isEmpty && !rawEditor;

  static SchemaFormSpec fromSchema(Map<String, Object?>? schema) {
    if (schema == null || schema.isEmpty) {
      return const SchemaFormSpec(fields: [], readOnly: [], rawEditor: true);
    }
    final propsRaw = schema['properties'];
    if (propsRaw is! Map || propsRaw.isEmpty) {
      return const SchemaFormSpec(fields: [], readOnly: [], rawEditor: true);
    }
    final requiredRaw = schema['required'];
    final required = <String>{};
    if (requiredRaw is List) {
      for (final r in requiredRaw) {
        if (r is String) required.add(r);
      }
    }
    final fields = <SchemaField>[];
    final readOnly = <SchemaField>[];
    propsRaw.forEach((key, value) {
      if (key is! String || value is! Map) return;
      final prop = Map<String, Object?>.from(value);
      final kind = classify(prop);
      final field = SchemaField(
        name: key,
        kind: kind,
        propertySchema: prop,
        required: required.contains(key),
      );
      if (kind == FieldKind.readOnlyJson) {
        readOnly.add(field);
      } else {
        fields.add(field);
      }
    });
    return SchemaFormSpec(fields: fields, readOnly: readOnly);
  }

  /// Classifies a single property (§2.6 mapping table). Independently coverable by unit tests.
  static FieldKind classify(Map<String, Object?> prop) {
    final type = _typeOf(prop);
    switch (type) {
      case 'string':
        final enumRaw = prop['enum'];
        if (enumRaw is List && enumRaw.isNotEmpty) {
          return enumRaw.length <= 4
              ? FieldKind.enumSegmented
              : FieldKind.enumDropdown;
        }
        return FieldKind.text;
      case 'number':
        return FieldKind.number;
      case 'integer':
        return FieldKind.integer;
      case 'boolean':
        return FieldKind.boolean;
      case 'array':
        final items = prop['items'];
        if (items is Map) {
          final itemType = _typeOf(Map<String, Object?>.from(items));
          if (itemType == 'string' ||
              itemType == 'number' ||
              itemType == 'integer') {
            return FieldKind.scalarArray;
          }
        }
        return FieldKind.readOnlyJson;
      case 'object':
        final nested = prop['properties'];
        if (nested is Map && nested.isNotEmpty && _allSimple(nested)) {
          return FieldKind.simpleObject;
        }
        return FieldKind.readOnlyJson;
      default:
        // No type (anyOf/oneOf/declaration missing) -> read-only fallback; do not guess a widget.
        return FieldKind.readOnlyJson;
    }
  }

  /// Whether every property of an object is a simple type (string/number/integer/boolean
  /// including enum); any nested object/array makes it complex.
  static bool _allSimple(Map nested) {
    for (final value in nested.values) {
      if (value is! Map) return false;
      final type = _typeOf(Map<String, Object?>.from(value));
      if (type != 'string' &&
          type != 'number' &&
          type != 'integer' &&
          type != 'boolean') {
        return false;
      }
    }
    return true;
  }

  /// Initial form values: schema defaults take priority; boolean defaults to false,
  /// scalar arrays default to [], simple objects default to {} (aligned with web
  /// buildSchemaDefaults).
  Map<String, Object?> defaults() {
    final values = <String, Object?>{};
    for (final f in fields) {
      values[f.name] = _defaultFor(f);
    }
    return values;
  }

  static Object? _defaultFor(SchemaField f) {
    final declared = f.defaultValue;
    if (declared != null) return declared;
    switch (f.kind) {
      case FieldKind.boolean:
        return false;
      case FieldKind.scalarArray:
        return <Object?>[];
      case FieldKind.simpleObject:
        final obj = <String, Object?>{};
        f.properties.forEach((key, value) {
          if (value is! Map) return;
          final prop = Map<String, Object?>.from(value);
          final subKind = classify(prop);
          obj[key] =
              prop['default'] ?? (subKind == FieldKind.boolean ? false : '');
        });
        return obj;
      default:
        return '';
    }
  }
}

String? _typeOf(Map<String, Object?> prop) {
  final t = prop['type'];
  if (t is String) return t;
  return null;
}

/// Coerces string input into the target type (aligned with web normalizeConfigBySchema).
/// When parsing fails, returns the original string other than [sentinelError] and lets the
/// validation layer intercept it.
Object? coerceScalar(FieldKind kind, String raw) {
  final text = raw.trim();
  switch (kind) {
    case FieldKind.integer:
      return int.tryParse(text) ?? text;
    case FieldKind.number:
      return num.tryParse(text) ?? text;
    default:
      return raw;
  }
}

/// Required + numeric bounds + string length/pattern validation (§2.6 validator mapping).
/// Returns null = passes; non-null = error message text.
String? validateField(SchemaField field, Object? value) {
  if (field.required) {
    if (value == null) return '必填';
    if (value is String && value.trim().isEmpty) return '必填';
    if (value is List && value.isEmpty) return '必填';
  }
  if (value is String && value.isNotEmpty) {
    final minLength = field.propertySchema['minLength'];
    if (minLength is int && value.length < minLength) {
      return '至少 $minLength 个字符';
    }
    final maxLength = field.propertySchema['maxLength'];
    if (maxLength is int && value.length > maxLength) {
      return '最多 $maxLength 个字符';
    }
    final pattern = field.propertySchema['pattern'];
    if (pattern is String && pattern.isNotEmpty) {
      try {
        if (!RegExp(pattern).hasMatch(value)) return '格式不匹配';
      } on FormatException {
        // Degrade gracefully on a bad regex: ignore it, do not block the form.
      }
    }
  }
  if (value is num) {
    final minimum = field.propertySchema['minimum'];
    if (minimum is num && value < minimum) return '不得小于 $minimum';
    final maximum = field.propertySchema['maximum'];
    if (maximum is num && value > maximum) return '不得大于 $maximum';
  }
  return null;
}
