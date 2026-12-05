/// PublishedPageSpec wire model — the same protocol the web PageRenderer
/// consumes (`web/src/types/dashboard.ts`). The mobile side renders whatever
/// the server publishes, no codegen: parse defensively, keep what the minimal
/// renderers need, and record everything dropped into [PageSpecModel.unsupported]
/// so degradation stays explicit (never silent).
///
/// Wire sources:
/// - `GET /api/v1/console/pages` -> `{items: PublishedPageSpec[]}`;
/// - `GET /api/v1/console/pages/:key` -> `{page: PublishedPageSpec}`.
///
/// Localized text follows the platform contract (`zh-CN` / `en-US` keys) via
/// `localizedTextFrom` from the function-spec module — no second LocalizedText
/// definition lives here.
library;

import '../../core/function/function_spec.dart';

/// One published page: spec body plus the publish envelope fields the UI shows.
class PageSpecModel {
  const PageSpecModel({
    required this.pageKey,
    required this.type,
    required this.titleText,
    required this.descriptionText,
    required this.resourceKey,
    required this.order,
    required this.bindings,
    required this.bindingById,
    required this.unsupported,
    this.version,
    this.rendererSchemaVersion = '',
    this.resource,
    this.operation,
    this.task,
    this.report,
  });

  final String pageKey;
  final String type;
  final String titleText;
  final String descriptionText;
  final String resourceKey;
  final int order;
  final List<PageBindingModel> bindings;
  final Map<String, PageBindingModel> bindingById;

  /// Publish envelope (absent on draft bodies; informational on mobile).
  final int? version;
  final String rendererSchemaVersion;

  /// Typed block per page type; null = this page carries no such block.
  final ResourceSpecModel? resource;
  final OperationSpecModel? operation;
  final TaskSpecModel? task;
  final ReportSpecModel? report;

  /// Explicit degradation ledger: page types / blocks / features this minimal
  /// renderer does not support, phrased for display. Anything here MUST be
  /// surfaced by the UI — the renderer never drops a block silently.
  final List<String> unsupported;

  /// Returns the binding for [id], or null when the spec references an unknown
  /// binding (the caller must degrade explicitly rather than guess).
  PageBindingModel? binding(String id) => bindingById[id];

  /// First binding with [usage], mirroring the web renderers' resolution
  /// (operation -> 'action', task -> 'task', report -> 'report').
  PageBindingModel? byUsage(String usage) {
    for (final b in bindings) {
      if (b.usage == usage) return b;
    }
    return null;
  }

  /// Defensive parse: malformed members degrade to empty strings / empty
  /// lists rather than throwing — the result is never null.
  static PageSpecModel fromJson(Map<String, Object?> json) {
    final rawBindings = json['bindings'];
    final bindings = <PageBindingModel>[];
    final byId = <String, PageBindingModel>{};
    if (rawBindings is List) {
      for (final item in rawBindings) {
        if (item is! Map) continue;
        final binding = PageBindingModel.fromJson(
          Map<String, Object?>.from(item),
        );
        if (binding == null) continue;
        bindings.add(binding);
        byId[binding.id] = binding;
      }
    }

    final unsupported = <String>[];
    final type = _str(json['type']);
    final resource = _block(json['resource'], ResourceSpecModel.fromJson);
    final operation = _block(json['operation'], OperationSpecModel.fromJson);
    final task = _block(json['task'], TaskSpecModel.fromJson);
    final report = _block(json['report'], ReportSpecModel.fromJson);
    // Composite pages are a web-only block canvas; the mobile side has no
    // renderer for them — record that instead of rendering an empty shell.
    if (type == 'composite') {
      unsupported.add('composite 页面块画布（移动端未支持，请回 Web）');
    }

    return PageSpecModel(
      pageKey: _str(json['pageKey']),
      type: type,
      titleText: localizedTextFrom(json['title'], _str(json['pageKey'])),
      descriptionText: localizedTextFrom(json['description'], ''),
      resourceKey: _str(json['resourceKey']),
      order: _int(json['order']) ?? 0,
      bindings: bindings,
      bindingById: byId,
      unsupported: unsupported,
      version: json['version'] is int ? json['version'] as int : null,
      rendererSchemaVersion: _str(json['rendererSchemaVersion']),
      resource: resource,
      operation: operation,
      task: task,
      report: report,
    );
  }

  static T? _block<T>(Object? raw, T? Function(Map<String, Object?>) parse) {
    if (raw is! Map || raw.isEmpty) return null;
    return parse(Map<String, Object?>.from(raw));
  }
}

/// One page binding: which function, how it executes, and the typed selectors
/// that let the server build the payload from the context the client sends.
class PageBindingModel {
  const PageBindingModel({
    required this.id,
    required this.functionId,
    required this.usage,
    required this.executionMode,
    required this.inputAssignments,
    required this.outputAssignments,
  });

  final String id;
  final String functionId;

  /// query / detail / action / task / task_status / task_events / task_result /
  /// task_cancel / task_retry / report — the usage the renderers resolve by.
  final String usage;
  final String executionMode;
  final List<BindingInputAssignment> inputAssignments;
  final List<BindingOutputAssignment> outputAssignments;

  static PageBindingModel? fromJson(Map<String, Object?> json) {
    final id = _str(json['id']);
    if (id.isEmpty) return null;
    final selectors = _map(json['selectors']);
    final input = selectors == null ? null : _map(selectors['input']);
    final outputRaw = selectors?['output'];
    final outputs = <BindingOutputAssignment>[];
    if (outputRaw is List) {
      for (final item in outputRaw) {
        if (item is! Map) continue;
        outputs.add(
          BindingOutputAssignment(
            stateKey: _str(item['stateKey']),
            source: _str(item['source']),
            shape: _str(item['shape']),
          ),
        );
      }
    }
    final assignments = <BindingInputAssignment>[];
    final inputRaw = input?['assignments'];
    if (inputRaw is List) {
      for (final item in inputRaw) {
        if (item is! Map) continue;
        final source = _map(item['source']);
        if (source == null) continue;
        assignments.add(
          BindingInputAssignment(
            target: _str(item['target']),
            sourceKind: _str(source['kind']),
            sourcePath: _str(source['path']),
            sourceKey: _str(source['key']),
          ),
        );
      }
    }
    final execution = _map(json['execution']);
    return PageBindingModel(
      id: id,
      functionId: _str(json['functionId']),
      usage: _str(json['usage']),
      executionMode: execution == null ? '' : _str(execution['mode']),
      inputAssignments: assignments,
      outputAssignments: outputs,
    );
  }
}

/// Input assignment: `target` (payload pointer on the server) is filled from
/// `source` (kind + JSON Pointer path into the matching context member).
class BindingInputAssignment {
  const BindingInputAssignment({
    required this.target,
    required this.sourceKind,
    required this.sourcePath,
    required this.sourceKey,
  });

  final String target;
  final String sourceKind;
  final String sourcePath;
  final String sourceKey;
}

/// Output assignment: after execution, `source` (JSON Pointer into the result
/// data) lands in page state under `stateKey` with `shape`.
class BindingOutputAssignment {
  const BindingOutputAssignment({
    required this.stateKey,
    required this.source,
    required this.shape,
  });

  final String stateKey;
  final String source;
  final String shape;
}

/// Resource page block (list + detail + forms + delete).
class ResourceSpecModel {
  const ResourceSpecModel({
    required this.listView,
    required this.detailView,
    required this.createForm,
    required this.updateForm,
    required this.deleteAction,
  });

  final ListViewSpecModel? listView;
  final DetailViewSpecModel? detailView;
  final FormPresentationModel? createForm;
  final FormPresentationModel? updateForm;
  final ConfirmActionModel? deleteAction;

  static ResourceSpecModel fromJson(Map<String, Object?> json) {
    T? parse<T>(Object? raw, T? Function(Map<String, Object?>) f) {
      if (raw is! Map || raw.isEmpty) return null;
      return f(Map<String, Object?>.from(raw));
    }

    return ResourceSpecModel(
      listView: parse(json['listView'], ListViewSpecModel.fromJson),
      detailView: parse(json['detailView'], DetailViewSpecModel.fromJson),
      createForm: parse(json['createForm'], FormPresentationModel.fromJson),
      updateForm: parse(json['updateForm'], FormPresentationModel.fromJson),
      deleteAction: parse(json['deleteAction'], ConfirmActionModel.fromJson),
    );
  }
}

/// List view: columns / filters / pagination / three action slots.
class ListViewSpecModel {
  const ListViewSpecModel({
    required this.identityKey,
    required this.columns,
    required this.filters,
    required this.paginationEnabled,
    required this.defaultPageSize,
    required this.pageSizes,
    required this.rowActions,
    required this.toolbarActions,
    required this.batchActions,
  });

  final String identityKey;
  final List<ColumnSpecModel> columns;
  final List<FilterSpecModel> filters;
  final bool paginationEnabled;
  final int defaultPageSize;
  final List<int> pageSizes;
  final List<ActionSpecModel> rowActions;
  final List<ActionSpecModel> toolbarActions;
  final List<ActionSpecModel> batchActions;

  static ListViewSpecModel fromJson(Map<String, Object?> json) {
    final pagination = _map(json['pagination']);
    final sizesRaw = pagination?['pageSizes'];
    final sizes = <int>[];
    if (sizesRaw is List) {
      for (final s in sizesRaw) {
        if (s is int) sizes.add(s);
      }
    }
    return ListViewSpecModel(
      identityKey: _str(json['identityKey']),
      columns: _parseList(json['columns'], ColumnSpecModel.fromJson),
      filters: _parseList(json['filters'], FilterSpecModel.fromJson),
      paginationEnabled: pagination?['enabled'] == true,
      defaultPageSize: pagination == null
          ? 10
          : (_int(pagination['defaultSize']) ?? 10),
      pageSizes: sizes,
      rowActions: _parseList(json['rowActions'], ActionSpecModel.fromJson),
      toolbarActions: _parseList(
        json['toolbarActions'],
        ActionSpecModel.fromJson,
      ),
      batchActions: _parseList(json['batchActions'], ActionSpecModel.fromJson),
    );
  }
}

/// Column: key + localized title + dataType + render hint (tag/status only)
/// + enum display options (value -> localized label/color).
class ColumnSpecModel {
  const ColumnSpecModel({
    required this.key,
    required this.titleText,
    required this.dataType,
    required this.render,
    required this.visible,
    required this.enumOptions,
  });

  final String key;
  final String titleText;
  final String dataType;
  final String render;
  final bool visible;
  final List<EnumOptionModel> enumOptions;

  /// Display label for a cell value (enum label when declared, raw otherwise).
  String displayTextOf(Object? value) {
    final text = value?.toString() ?? '';
    for (final option in enumOptions) {
      if (option.value == text) return option.labelText;
    }
    return text;
  }

  /// Antd-style preset color name for a cell value (empty = none declared).
  String colorOf(Object? value) {
    final text = value?.toString() ?? '';
    for (final option in enumOptions) {
      if (option.value == text) return option.color;
    }
    return '';
  }

  static ColumnSpecModel fromJson(Map<String, Object?> json) {
    return ColumnSpecModel(
      key: _str(json['key']),
      titleText: localizedTextFrom(json['title'], _str(json['key'])),
      dataType: _str(json['dataType']),
      render: _str(json['render']),
      visible: json['visible'] != false,
      enumOptions: _parseList(json['enum'], EnumOptionModel.fromJson),
    );
  }
}

/// Enum display option (value + localized label + color hint).
class EnumOptionModel {
  const EnumOptionModel({
    required this.value,
    required this.labelText,
    required this.color,
  });

  final String value;
  final String labelText;
  final String color;

  static EnumOptionModel? fromJson(Map<String, Object?> json) {
    final value = json['value'];
    if (value == null) return null;
    return EnumOptionModel(
      value: '$value',
      labelText: localizedTextFrom(json['label'], '$value'),
      color: _str(json['color']),
    );
  }
}

/// Filter field above the list (text / select / date / daterange / number).
class FilterSpecModel {
  const FilterSpecModel({
    required this.key,
    required this.titleText,
    required this.type,
    required this.options,
  });

  final String key;
  final String titleText;
  final String type;
  final List<EnumOptionModel> options;

  static FilterSpecModel fromJson(Map<String, Object?> json) {
    return FilterSpecModel(
      key: _str(json['key']),
      titleText: localizedTextFrom(json['title'], _str(json['key'])),
      type: _str(json['type']),
      options: _parseList(json['options'], EnumOptionModel.fromJson),
    );
  }
}

/// Action button (row / toolbar / batch / detail): resolves to a binding and
/// optionally pops a form or a confirm dialog first.
class ActionSpecModel {
  const ActionSpecModel({
    required this.key,
    required this.titleText,
    required this.bindingId,
    required this.isDanger,
    required this.confirm,
    required this.confirmTitleText,
    required this.confirmDescriptionText,
    required this.form,
  });

  final String key;
  final String titleText;
  final String bindingId;
  final bool isDanger;
  final bool confirm;
  final String confirmTitleText;
  final String confirmDescriptionText;
  final FormPresentationModel? form;

  static ActionSpecModel fromJson(Map<String, Object?> json) {
    return ActionSpecModel(
      key: _str(json['key']),
      titleText: localizedTextFrom(json['title'], _str(json['key'])),
      bindingId: _str(json['bindingId']),
      isDanger: _str(json['type']) == 'danger',
      confirm: json['confirm'] == true,
      confirmTitleText: localizedTextFrom(json['confirmTitle'], ''),
      confirmDescriptionText: localizedTextFrom(json['confirmDescription'], ''),
      form: _map(json['form']) == null
          ? null
          : FormPresentationModel.fromJson(_map(json['form'])!),
    );
  }
}

/// Confirm-style action (delete etc.): fixed two-button dialog + binding.
class ConfirmActionModel {
  const ConfirmActionModel({
    required this.titleText,
    required this.descriptionText,
    required this.confirmText,
    required this.cancelText,
    required this.bindingId,
  });

  final String titleText;
  final String descriptionText;
  final String confirmText;
  final String cancelText;
  final String bindingId;

  static ConfirmActionModel fromJson(Map<String, Object?> json) {
    return ConfirmActionModel(
      titleText: localizedTextFrom(json['title'], ''),
      descriptionText: localizedTextFrom(json['description'], ''),
      confirmText: localizedTextFrom(json['confirmText'], '确认'),
      cancelText: localizedTextFrom(json['cancelText'], '取消'),
      bindingId: _str(json['bindingId']),
    );
  }
}

/// Detail view: fields + per-detail actions.
class DetailViewSpecModel {
  const DetailViewSpecModel({required this.fields, required this.actions});

  final List<DetailFieldModel> fields;
  final List<ActionSpecModel> actions;

  static DetailViewSpecModel fromJson(Map<String, Object?> json) {
    return DetailViewSpecModel(
      fields: _parseList(json['fields'], DetailFieldModel.fromJson),
      actions: _parseList(json['actions'], ActionSpecModel.fromJson),
    );
  }
}

class DetailFieldModel {
  const DetailFieldModel({
    required this.key,
    required this.titleText,
    required this.dataType,
    required this.visible,
  });

  final String key;
  final String titleText;
  final String dataType;
  final bool visible;

  static DetailFieldModel fromJson(Map<String, Object?> json) {
    return DetailFieldModel(
      key: _str(json['key']),
      titleText: localizedTextFrom(json['title'], _str(json['key'])),
      dataType: _str(json['dataType']),
      visible: json['visible'] != false,
    );
  }
}

/// Form presentation: the invocation jsonSchema plus pure presentation
/// overrides (labels / enums / defaults / order / groups / submit button).
class FormPresentationModel {
  const FormPresentationModel({
    required this.schema,
    required this.fields,
    required this.groups,
    required this.submitText,
  });

  final Map<String, Object?>? schema;
  final List<FormFieldModel> fields;
  final List<FormGroupModel> groups;
  final String submitText;

  static FormPresentationModel fromJson(Map<String, Object?> json) {
    final schemaRaw = json['jsonSchema'];
    final schema = schemaRaw is Map && schemaRaw.isNotEmpty
        ? Map<String, Object?>.from(schemaRaw)
        : null;
    return FormPresentationModel(
      schema: schema,
      fields: _parseList(json['fields'], FormFieldModel.fromJson),
      groups: _parseList(json['groups'], FormGroupModel.fromJson),
      submitText: localizedTextFrom(_map(json['submitButton'])?['text'], '提交'),
    );
  }
}

/// Per-field presentation override; `widget` values outside the mobile support
/// matrix degrade explicitly (see pagespec_form.dart).
class FormFieldModel {
  const FormFieldModel({
    required this.key,
    required this.widget,
    required this.labelText,
    required this.required,
    required this.visible,
    required this.defaultValue,
    required this.order,
    required this.enumOptions,
    required this.hasRemoteOptions,
    required this.hasVisibleWhen,
  });

  final String key;
  final String widget;
  final String labelText;
  final bool required;
  final bool visible;
  final Object? defaultValue;
  final int order;
  final List<EnumOptionModel> enumOptions;

  /// Remote option sources (F9) need a dropdown that re-invokes a function —
  /// unsupported on mobile, degraded with a note.
  final bool hasRemoteOptions;

  /// Conditional visibility declared on the field — the minimal renderer
  /// shows such fields unconditionally and says so in the ledger.
  final bool hasVisibleWhen;

  static FormFieldModel fromJson(Map<String, Object?> json) {
    return FormFieldModel(
      key: _str(json['key']),
      widget: _str(json['widget']),
      labelText: localizedTextFrom(json['label'], ''),
      required: json['required'] == true,
      visible: json['visible'] != false,
      defaultValue: json['defaultValue'],
      order: _int(json['order']) ?? 0,
      enumOptions: _parseList(json['enumOptions'], EnumOptionModel.fromJson),
      hasRemoteOptions: json['remoteOptions'] is Map,
      hasVisibleWhen: json['visibleWhen'] is Map,
    );
  }
}

class FormGroupModel {
  const FormGroupModel({
    required this.key,
    required this.titleText,
    required this.fields,
  });

  final String key;
  final String titleText;
  final List<String> fields;

  static FormGroupModel fromJson(Map<String, Object?> json) {
    final raw = json['fields'];
    final names = <String>[];
    if (raw is List) {
      for (final f in raw) {
        if (f is String) names.add(f);
      }
    }
    return FormGroupModel(
      key: _str(json['key']),
      titleText: localizedTextFrom(json['title'], _str(json['key'])),
      fields: names,
    );
  }
}

/// Operation page block: form + optional confirm + result view.
class OperationSpecModel {
  const OperationSpecModel({
    required this.form,
    required this.confirm,
    required this.resultView,
  });

  final FormPresentationModel? form;
  final ConfirmActionModel? confirm;
  final ResultViewSpecModel? resultView;

  static OperationSpecModel fromJson(Map<String, Object?> json) {
    return OperationSpecModel(
      form: _map(json['form']) == null
          ? null
          : FormPresentationModel.fromJson(_map(json['form'])!),
      confirm: _map(json['confirm']) == null
          ? null
          : ConfirmActionModel.fromJson(_map(json['confirm'])!),
      resultView: _map(json['resultView']) == null
          ? null
          : ResultViewSpecModel.fromJson(_map(json['resultView'])!),
    );
  }
}

/// Task page block: form + task view (poll/cancel wiring) + result view.
class TaskSpecModel {
  const TaskSpecModel({
    required this.form,
    required this.taskView,
    required this.resultView,
  });

  final FormPresentationModel? form;
  final TaskViewSpecModel? taskView;
  final ResultViewSpecModel? resultView;

  static TaskSpecModel fromJson(Map<String, Object?> json) {
    return TaskSpecModel(
      form: _map(json['form']) == null
          ? null
          : FormPresentationModel.fromJson(_map(json['form'])!),
      taskView: _map(json['taskView']) == null
          ? null
          : TaskViewSpecModel.fromJson(_map(json['taskView'])!),
      resultView: _map(json['resultView']) == null
          ? null
          : ResultViewSpecModel.fromJson(_map(json['resultView'])!),
    );
  }
}

/// Task follow-up wiring: which state key carries the taskId and which
/// bindings poll / cancel it (taskView binding ids first, usage fallbacks
/// resolved by the renderer, same as web).
class TaskViewSpecModel {
  const TaskViewSpecModel({
    required this.taskIdStateKey,
    required this.statusBindingId,
    required this.resultBindingId,
    required this.retryBindingId,
    required this.cancelBindingId,
    required this.showProgress,
    required this.cancelable,
  });

  final String taskIdStateKey;
  final String statusBindingId;
  final String resultBindingId;
  final String retryBindingId;
  final String cancelBindingId;
  final bool showProgress;
  final bool cancelable;

  static TaskViewSpecModel fromJson(Map<String, Object?> json) {
    return TaskViewSpecModel(
      taskIdStateKey: _str(json['taskIdStateKey']),
      statusBindingId: _str(json['statusBindingId']),
      resultBindingId: _str(json['resultBindingId']),
      retryBindingId: _str(json['retryBindingId']),
      cancelBindingId: _str(json['cancelBindingId']),
      showProgress: json['showProgress'] != false,
      cancelable: json['cancelable'] == true,
    );
  }
}

/// Result view: which fields of the execution result to show.
class ResultViewSpecModel {
  const ResultViewSpecModel({
    required this.fields,
    required this.successText,
    required this.errorText,
  });

  final List<ResultFieldModel> fields;
  final String successText;
  final String errorText;

  static ResultViewSpecModel fromJson(Map<String, Object?> json) {
    return ResultViewSpecModel(
      fields: _parseList(json['fields'], ResultFieldModel.fromJson),
      successText: localizedTextFrom(json['successMessage'], ''),
      errorText: localizedTextFrom(json['errorMessage'], ''),
    );
  }
}

class ResultFieldModel {
  const ResultFieldModel({
    required this.key,
    required this.titleText,
    required this.dataType,
  });

  final String key;
  final String titleText;
  final String dataType;

  static ResultFieldModel fromJson(Map<String, Object?> json) {
    return ResultFieldModel(
      key: _str(json['key']),
      titleText: localizedTextFrom(json['title'], _str(json['key'])),
      dataType: _str(json['dataType']),
    );
  }
}

/// Report page block: query form + dataset semantics + charts (charts are
/// web-only on mobile — the renderer shows the table and degrades charts
/// explicitly).
class ReportSpecModel {
  const ReportSpecModel({
    required this.queryForm,
    required this.dimensions,
    required this.metrics,
    required this.chartTypes,
    required this.table,
  });

  final FormPresentationModel? queryForm;
  final List<DimensionSpecModel> dimensions;
  final List<MetricSpecModel> metrics;
  final List<String> chartTypes;
  final ListViewSpecModel? table;

  static ReportSpecModel fromJson(Map<String, Object?> json) {
    final dataset = _map(json['dataset']);
    final chartsRaw = json['charts'];
    final chartTypes = <String>[];
    if (chartsRaw is List) {
      for (final c in chartsRaw) {
        if (c is Map && _str(c['type']).isNotEmpty) {
          chartTypes.add(_str(c['type']));
        }
      }
    }
    return ReportSpecModel(
      queryForm: _map(json['queryForm']) == null
          ? null
          : FormPresentationModel.fromJson(_map(json['queryForm'])!),
      dimensions: _parseList(
        dataset?['dimensions'],
        DimensionSpecModel.fromJson,
      ),
      metrics: _parseList(dataset?['metrics'], MetricSpecModel.fromJson),
      chartTypes: chartTypes,
      table: _map(json['table']) == null
          ? null
          : ListViewSpecModel.fromJson(_map(json['table'])!),
    );
  }
}

class DimensionSpecModel {
  const DimensionSpecModel({
    required this.key,
    required this.titleText,
    required this.dataType,
  });

  final String key;
  final String titleText;
  final String dataType;

  static DimensionSpecModel fromJson(Map<String, Object?> json) {
    return DimensionSpecModel(
      key: _str(json['key']),
      titleText: localizedTextFrom(json['title'], _str(json['key'])),
      dataType: _str(json['dataType']),
    );
  }
}

class MetricSpecModel {
  const MetricSpecModel({
    required this.key,
    required this.titleText,
    required this.aggType,
    required this.format,
  });

  final String key;
  final String titleText;
  final String aggType;
  final String format;

  static MetricSpecModel fromJson(Map<String, Object?> json) {
    return MetricSpecModel(
      key: _str(json['key']),
      titleText: localizedTextFrom(json['title'], _str(json['key'])),
      aggType: _str(json['aggType']),
      format: _str(json['format']),
    );
  }
}

// ---------------------------------------------------------------------------
// defensive wire helpers
// ---------------------------------------------------------------------------

Map<String, Object?>? _map(Object? raw) {
  if (raw is! Map || raw.isEmpty) return null;
  return Map<String, Object?>.from(raw);
}

List<T> _parseList<T>(Object? raw, T? Function(Map<String, Object?>) parse) {
  final out = <T>[];
  if (raw is! List) return out;
  for (final item in raw) {
    if (item is! Map) continue;
    final parsed = parse(Map<String, Object?>.from(item));
    if (parsed != null) out.add(parsed);
  }
  return out;
}

String _str(Object? raw) => raw is String ? raw : '';

int? _int(Object? raw) => raw is int ? raw : null;
