/// Pagespec form layer: merges a published `FormPresentationSpec` onto its
/// jsonSchema and feeds the result to the existing schema-form widget stack
/// (`features/functions/schema_form*.dart`) — the "reuse + enhance" contract:
/// schema classification / defaults / validation / widgets all stay in
/// schema_form; this layer only folds presentation metadata in (labels, enum
/// options, defaults, order, groups) and keeps an explicit ledger of every
/// presentation feature the mobile minimal renderer does NOT support, so
/// degradation is never silent.
library;

import '../../core/function/function_spec.dart';
import '../functions/schema_form_model.dart';
import 'pagespec_model.dart';

export '../functions/schema_form_model.dart' show SchemaFormSpec;

/// One renderable form section (a group, or the whole form when ungrouped).
class PagespecFormSection {
  const PagespecFormSection({required this.title, required this.spec});

  final String title;
  final SchemaFormSpec spec;
}

/// Build outcome: sections to render + the explicit unsupported ledger.
class PagespecFormBuild {
  const PagespecFormBuild({
    required this.sections,
    required this.merged,
    required this.unsupported,
  });

  final List<PagespecFormSection> sections;

  /// The full form across every section — controllers (defaults/validate/
  /// payload) are built from this one spec while the page renders the
  /// sections with it.
  final SchemaFormSpec merged;

  /// Human-readable degradation notes. The host page MUST render these —
  /// silently dropping a note is exactly the failure mode this ledger exists
  /// to prevent.
  final List<String> unsupported;

  bool get isEmpty => sections.isEmpty;
}

/// Widgets whose schema_form equivalent preserves the input semantics.
const _supportedWidgets = {
  'Input',
  'Select',
  'Radio',
  'Checkbox',
  'Switch',
  'InputNumber',
};

/// Widgets that degrade to a plain text input with changed semantics.
const _textFallbackWidgets = {
  'TextArea': '多行输入降级为单行文本',
  'Password': '密码掩码降级为明文文本',
  'DatePicker': '日期选择降级为文本输入',
  'TimePicker': '时间选择降级为文本输入',
  'DateRange': '区间选择降级为文本输入',
};

/// Widgets with no mobile equivalent — the field is dropped from the editable
/// form and named in the ledger.
const _unsupportedWidgets = {
  'Upload',
  'ImageUpload',
  'FileUpload',
  'RichText',
  'Code',
  'Cascader',
  'TreeSelect',
  'Color',
  'Slider',
  'Rate',
  'JSON',
  'KeyValue',
  'Array',
  'Object',
};

/// Builds the renderable form from [presentation]. Null presentation (no
/// form block) yields an empty build; a null/empty schema yields the
/// schema_form raw-JSON editor fallback (its built-in visible degradation).
PagespecFormBuild buildPagespecForm(FormPresentationModel? presentation) {
  if (presentation == null) {
    return const PagespecFormBuild(
      sections: [],
      merged: SchemaFormSpec(fields: [], readOnly: []),
      unsupported: [],
    );
  }
  final unsupported = <String>[];

  final schema = _deepCopyMap(presentation.schema);
  if (schema == null) {
    // No schema: schema_form degrades to a visible raw-JSON editor —
    // that fallback is supported and explicit; nothing extra to note.
    final rawSpec = SchemaFormSpec.fromSchema(null);
    return PagespecFormBuild(
      sections: [PagespecFormSection(title: '', spec: rawSpec)],
      merged: rawSpec,
      unsupported: unsupported,
    );
  }

  final properties = _propertiesOf(schema);
  final required = _requiredOf(schema);

  // Fold schema-level enum labels (`x-enum-options`: value -> localized
  // label) into `x-enum-labels` — the same hint the web SchemaFormRenderer
  // consumes; schema enums then render labels instead of raw values.
  for (final prop in properties.values) {
    _foldSchemaEnumLabels(prop);
  }

  // Fold per-field presentation overrides onto schema properties.
  final orderOf = <String, int>{};
  final enumLabels = <String, Map<String, String>>{};
  for (final field in presentation.fields) {
    final name = _propertyName(field.key);
    if (name == null || !properties.containsKey(name)) {
      if (field.visible) {
        unsupported.add('字段 ${field.key} 声明了表现层元数据但 schema 无此属性（已忽略）');
      }
      continue;
    }
    final prop = properties[name]!;
    if (!field.visible) {
      properties.remove(name);
      required.remove(name);
      continue;
    }
    if (field.labelText.isNotEmpty) {
      prop['title'] = field.labelText;
    }
    if (field.enumOptions.isNotEmpty) {
      final values = field.enumOptions.map((o) => o.value).toList();
      prop['enum'] = values;
      final labels = <String, String>{
        for (final o in field.enumOptions) o.value: o.labelText,
      };
      prop['x-enum-labels'] = labels;
      enumLabels[name] = labels;
    }
    if (field.defaultValue != null) {
      prop['default'] = field.defaultValue;
    }
    if (field.required) required.add(name);
    if (field.order != 0) orderOf[name] = field.order;
    if (field.hasRemoteOptions) {
      unsupported.add('字段 $name 的远程选项源（函数联动下拉）移动端未支持，按普通输入框呈现');
    }
    final widget = field.widget;
    if (widget == 'MultiSelect') {
      unsupported.add('字段 $name 的多选小部件移动端未支持，按普通输入框呈现');
    } else if (_textFallbackWidgets.containsKey(widget)) {
      unsupported.add('字段 $name：${_textFallbackWidgets[widget]}');
    } else if (_unsupportedWidgets.contains(widget)) {
      properties.remove(name);
      required.remove(name);
      unsupported.add('字段 $name 的小部件 $widget 移动端未支持，该字段不进入本表单（请回 Web 操作）');
    } else if (widget.isNotEmpty && !_supportedWidgets.contains(widget)) {
      unsupported.add('字段 $name 的小部件 $widget 移动端未识别，按 schema 默认形态呈现');
    }
    if (field.hasVisibleWhen) {
      unsupported.add('字段 $name 的条件显隐（visibleWhen）移动端未支持，字段恒显示');
    }
  }

  if (required.isNotEmpty) {
    schema['required'] = required.toList();
  } else {
    schema.remove('required');
  }

  _reorderProperties(schema, properties, orderOf);
  final fullSpec = SchemaFormSpec.fromSchema(schema);

  // Split into group sections (when declared); fields referenced by no group
  // trail in the final ungrouped section.
  final sections = <PagespecFormSection>[];
  final grouped = <String>{};
  for (final group in presentation.groups) {
    final groupSchema = _schemaWithNames(schema, group.fields);
    if (groupSchema == null) continue;
    grouped.addAll(
      group.fields.where(
        (f) =>
            _propertyName(f) != null &&
            properties.containsKey(_propertyName(f)),
      ),
    );
    sections.add(
      PagespecFormSection(
        title: group.titleText,
        spec: SchemaFormSpec.fromSchema(groupSchema),
      ),
    );
  }
  final rest = properties.keys
      .where((name) => !grouped.contains(name))
      .toList();
  if (rest.isNotEmpty || sections.isEmpty) {
    final restSchema = rest.isEmpty && sections.isEmpty
        ? schema
        : _schemaWithNames(schema, rest);
    if (restSchema != null) {
      sections.add(
        PagespecFormSection(
          title: '',
          spec: SchemaFormSpec.fromSchema(restSchema),
        ),
      );
    }
  }

  return PagespecFormBuild(
    sections: sections,
    merged: fullSpec,
    unsupported: unsupported,
  );
}

/// Merges a property's `x-enum-options` (value -> localized label) into its
/// `x-enum-labels`. Non-string values / empty labels are skipped (web
/// schemaHints parity); absent or all-invalid entries leave the property
/// untouched.
void _foldSchemaEnumLabels(Map<String, Object?> prop) {
  final optionsRaw = prop['x-enum-options'];
  if (optionsRaw is! List) return;
  final labels = <String, String>{};
  for (final option in optionsRaw) {
    if (option is! Map) continue;
    final value = option['value'];
    if (value is! String) continue;
    final label = localizedTextFrom(option['label'], '');
    if (label.isEmpty) continue;
    labels[value] = label;
  }
  if (labels.isEmpty) return;
  final existing = prop['x-enum-labels'];
  prop['x-enum-labels'] = <String, String>{
    if (existing is Map)
      for (final entry in existing.entries)
        if (entry.key is String) entry.key as String: '${entry.value}',
    ...labels,
  };
}

/// Strips a JSON Pointer form-field key to its top-level property name
/// (`/nickname` -> `nickname`); deeper pointers are not supported by the
/// schema-form stack and return null.
String? _propertyName(String key) {
  if (!key.contains('/')) return key;
  if (key.startsWith('/')) {
    final rest = key.substring(1);
    if (!rest.contains('/')) return rest;
  }
  return null;
}

Map<String, Object?>? _deepCopyMap(Map<String, Object?>? source) {
  if (source == null) return null;
  Object? copy(Object? node) {
    if (node is Map) {
      return node.map((k, v) => MapEntry('$k', copy(v)));
    }
    if (node is List) {
      return node.map(copy).toList();
    }
    return node;
  }

  return source.map((k, v) => MapEntry(k, copy(v)));
}

Map<String, Map<String, Object?>> _propertiesOf(Map<String, Object?> schema) {
  final raw = schema['properties'];
  final out = <String, Map<String, Object?>>{};
  if (raw is Map) {
    raw.forEach((key, value) {
      if (value is Map) out['$key'] = Map<String, Object?>.from(value);
    });
  }
  return out;
}

Set<String> _requiredOf(Map<String, Object?> schema) {
  final raw = schema['required'];
  final out = <String>{};
  if (raw is List) {
    for (final r in raw) {
      if (r is String) out.add(r);
    }
  }
  return out;
}

/// Writes the (possibly reordered/reduced) property set back into [schema].
void _reorderProperties(
  Map<String, Object?> schema,
  Map<String, Map<String, Object?>> properties,
  Map<String, int> orderOf,
) {
  final names = properties.keys.toList()
    ..sort((a, b) {
      final ao = orderOf[a];
      final bo = orderOf[b];
      if (ao != null && bo != null) return ao.compareTo(bo);
      if (ao != null) return -1;
      if (bo != null) return 1;
      return 0;
    });
  final ordered = <String, Object?>{
    for (final name in names) name: properties[name]!,
  };
  schema['properties'] = ordered;
}

/// Builds a sub-schema keeping only [names] (existing properties only),
/// preserving the full schema's other members.
Map<String, Object?>? _schemaWithNames(
  Map<String, Object?> schema,
  List<String> names,
) {
  final properties = _propertiesOf(schema);
  final keep = <String, Object?>{
    for (final raw in names)
      if (properties.containsKey(_propertyName(raw)))
        _propertyName(raw)!: properties[_propertyName(raw)]!,
  };
  if (keep.isEmpty) return null;
  final out = Map<String, Object?>.from(schema);
  out['properties'] = keep;
  return out;
}

/// Resolves the display label for an enum value using the merged
/// `x-enum-labels` (falling back to the raw value).
String enumLabelFor(Map<String, Object?> propertySchema, String value) {
  final raw = propertySchema['x-enum-labels'];
  if (raw is Map) {
    final label = raw[value];
    if (label is String && label.isNotEmpty) return label;
  }
  return value;
}
