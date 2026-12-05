/// PublishedPageSpec renderer — the mobile half of the web PageRenderer:
/// minimal renderers for the four page types (resource / operation / task /
/// report) driven entirely by the published spec, executing through the
/// console bindings/execute chain. Unsupported blocks / widgets / features
/// degrade EXPLICITLY via the visible ledger — never silently.
///
/// Protocol notes (mirror web PageRenderer semantics):
/// - binding resolution: resource list `usage=query`, detail `usage=detail`,
///   operation `usage=action`, task `usage=task`, report `usage=report`,
///   create/update/delete by literal binding id;
/// - the server builds the payload from the published selectors — the client
///   sends only the projected context (see pagespec_runtime.dart);
/// - output assignments land in page state (items/total/detail/dataset/...),
///   read back through the binding's declared state keys.
library;

import 'dart:async';

import 'package:flutter/material.dart';

import '../../core/api/api_error.dart';
import '../functions/schema_form.dart';
import 'pagespec_form.dart';
import 'pagespec_model.dart';
import 'pagespec_runtime.dart';
import 'pagespec_service.dart';

/// Renders one published page. [service] is construction-injected (entry page
/// / tests) like every other feature module.
class PublishedPageView extends StatefulWidget {
  const PublishedPageView({
    required this.spec,
    required this.service,
    super.key,
  });

  final PageSpecModel spec;
  final PagespecService service;

  @override
  State<PublishedPageView> createState() => _PublishedPageViewState();
}

class _PublishedPageViewState extends State<PublishedPageView> {
  /// Named result buckets written by output assignments (web `pageState`).
  final PageState _pageState = {};

  bool _busy = false;
  String? _error;

  // Resource-page interaction state.
  int _current = 1;
  int _pageSize = 10;
  bool _pageSizeInitialized = false;
  final Map<String, Object?> _filterValues = {};
  final Map<String, TextEditingController> _filterControllers = {};
  final Set<String> _selectedIds = {};
  bool _autoLoadQueued = false;

  // Task-page polling.
  Timer? _poll;
  String _taskId = '';
  Object? _taskStatus;
  bool _taskTerminal = false;

  // Lazily-built form layers (rebuilt when the page spec changes).
  PagespecFormBuild? _operationBuild;
  SchemaFormController? _operationCtrl;
  PagespecFormBuild? _taskBuild;
  SchemaFormController? _taskCtrl;
  PagespecFormBuild? _reportBuild;
  SchemaFormController? _reportCtrl;

  bool get _isResource => widget.spec.type == 'resource';

  PageBindingModel? get _listBinding => widget.spec.byUsage('query');
  PageBindingModel? get _detailBinding => widget.spec.byUsage('detail');

  String get _identityKey {
    final key = widget.spec.resource?.listView?.identityKey;
    return (key == null || key.isEmpty) ? 'id' : key;
  }

  /// Resolves the state key of the given binding for a named result bucket
  /// (items/total/detail/dataset/result...): prefers the assignment that
  /// declares the expected name, falls back to the first assignment, and only
  /// then to the caller's default — the same resolution order the web
  /// renderers use to read results back.
  String _stateKeyOf(PageBindingModel? binding, String fallback) {
    if (binding == null || binding.outputAssignments.isEmpty) return fallback;
    final names = binding.outputAssignments.map((a) => a.stateKey).toList();
    return names.contains(fallback) ? fallback : names.first;
  }

  @override
  void initState() {
    super.initState();
    _queueAutoLoad();
  }

  @override
  void didUpdateWidget(PublishedPageView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.spec.pageKey != widget.spec.pageKey) {
      _pageState.clear();
      _error = null;
      _current = 1;
      _pageSizeInitialized = false;
      _selectedIds.clear();
      _taskId = '';
      _taskStatus = null;
      _taskTerminal = false;
      _poll?.cancel();
      _operationBuild = null;
      _taskBuild = null;
      _reportBuild = null;
      _queueAutoLoad();
    }
  }

  void _queueAutoLoad() {
    if (_autoLoadQueued || !_isResource || _listBinding == null) return;
    _autoLoadQueued = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && _pageState[_itemsKey] == null) {
        _loadList();
      }
    });
  }

  String get _itemsKey => _stateKeyOf(_listBinding, 'items');
  String get _totalKey => _stateKeyOf(_listBinding, 'total');

  @override
  void dispose() {
    _poll?.cancel();
    _operationCtrl?.dispose();
    _taskCtrl?.dispose();
    _reportCtrl?.dispose();
    for (final c in _filterControllers.values) {
      c.dispose();
    }
    super.dispose();
  }

  List<String> get _unsupported {
    final notes = [...widget.spec.unsupported];
    final report = widget.spec.report;
    if (report != null && report.chartTypes.isNotEmpty) {
      notes.add('图表（${report.chartTypes.join('/')}）移动端未支持，仅渲染数据表');
    }
    return notes;
  }

  /// Filters the renderer actually offers (date / daterange degrade into the
  /// ledger instead of the filter bar).
  List<FilterSpecModel> get _usableFilters =>
      (widget.spec.resource?.listView?.filters ?? const [])
          .where((f) => f.type != 'date' && f.type != 'daterange')
          .toList();

  List<String> get _filterLedgerNotes =>
      (widget.spec.resource?.listView?.filters ?? const [])
          .where((f) => f.type == 'date' || f.type == 'daterange')
          .map((f) => '筛选 ${f.titleText}（${f.type}）移动端未支持，未加入本次查询')
          .toList();

  /// Executes one binding, applies its output patch to page state, and
  /// returns the result (null on failure — error state is set).
  Future<PageExecutionResultModel?> _run(
    String bindingId,
    Map<String, Object?> context, {
    bool patch = true,
    bool setBusy = true,
  }) async {
    final binding = widget.spec.binding(bindingId);
    if (binding == null) {
      setState(() {
        _error = '绑定 $bindingId 不存在于已发布 spec（spec 与绑定引用不一致）';
      });
      return null;
    }
    if (setBusy) setState(() => _busy = true);
    try {
      final result = await widget.service.executeBinding(
        pageKey: widget.spec.pageKey,
        bindingId: bindingId,
        binding: binding,
        context: context,
      );
      if (mounted) {
        setState(() {
          _error = null;
          if (patch) {
            _pageState.addAll(outputPatchFromResult(binding, result.data));
          }
        });
      }
      return result;
    } on ApiError catch (e) {
      if (mounted) setState(() => _error = e.message);
      return null;
    } on StateError catch (e) {
      if (mounted) setState(() => _error = e.message);
      return null;
    } finally {
      if (mounted && setBusy) setState(() => _busy = false);
    }
  }

  void _showNotice(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(
      context,
    ).showSnackBar(SnackBar(content: Text(message)));
  }

  /// Confirm dialog honoring a ConfirmActionModel (title + description).
  Future<bool> _confirmBox(String title, String description) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: Text(title),
        content: description.isEmpty ? null : Text(description),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(dialogContext).pop(false),
            child: const Text('取消'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(dialogContext).pop(true),
            child: const Text('确认'),
          ),
        ],
      ),
    );
    return ok == true;
  }

  /// Pops the schema form dialog; returns collected values (null = cancelled
  /// or validation failed). The form's own degradation ledger is rendered
  /// inside the dialog above the fields.
  Future<Map<String, Object?>?> _openFormDialog(
    FormPresentationModel presentation, {
    String title = '',
  }) async {
    final build = buildPagespecForm(presentation);
    final controller = SchemaFormController(build.merged);
    final ok = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        title: Text(title.isEmpty ? '填写参数' : title),
        content: SingleChildScrollView(
          child: ListBody(
            children: [
              for (final note in build.unsupported)
                Padding(
                  padding: const EdgeInsets.only(bottom: 6),
                  child: Text(
                    '⚠ $note',
                    style: const TextStyle(color: Colors.orange, fontSize: 12),
                  ),
                ),
              for (final section in build.sections) ...[
                if (section.title.isNotEmpty)
                  Padding(
                    padding: const EdgeInsets.only(top: 8, bottom: 4),
                    child: Text(
                      section.title,
                      style: Theme.of(dialogContext).textTheme.titleSmall,
                    ),
                  ),
                SchemaForm(spec: section.spec, controller: controller),
              ],
            ],
          ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(dialogContext).pop(false),
            child: const Text('取消'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(dialogContext).pop(true),
            child: Text(presentation.submitText),
          ),
        ],
      ),
    );
    Map<String, Object?>? values;
    if (ok == true) {
      final error = controller.validate(build.merged);
      if (error != null) {
        _showNotice(error);
      } else {
        values = controller.payload(build.merged);
      }
    }
    // The dialog's exit animation keeps the form subtree mounted for ~200ms;
    // disposing the controller while its fields are still animating out
    // crashes the frame (dirty-widget / deactivated-inherited assertions).
    // Release it only after the route is fully gone.
    unawaited(
      Future<void>.delayed(
        const Duration(milliseconds: 500),
      ).whenComplete(controller.dispose),
    );
    return values;
  }

  String _cellText(ColumnSpecModel column, Object? item) {
    final value = (item as Map?)?[column.key];
    if (column.render == 'tag' || column.dataType == 'enum') {
      return column.displayTextOf(value);
    }
    if (value is bool) return value ? '是' : '否';
    return value?.toString() ?? '';
  }

  Widget _cellChip(ColumnSpecModel column, Object? item) {
    final value = (item as Map?)?[column.key]?.toString() ?? '';
    final colorName = column.colorOf(value);
    final color = colorName.isEmpty ? Colors.blueGrey : _presetColor(colorName);
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.14),
        borderRadius: BorderRadius.circular(10),
      ),
      child: Text(
        column.displayTextOf(value),
        style: TextStyle(color: color, fontSize: 12),
      ),
    );
  }

  Widget _ledger(List<String> notes) {
    if (notes.isEmpty) return const SizedBox.shrink();
    return Container(
      margin: const EdgeInsets.only(bottom: 8),
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: Colors.orange.withValues(alpha: 0.10),
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: Colors.orange.withValues(alpha: 0.5)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
            '移动端未支持项（显式降级）',
            style: TextStyle(fontWeight: FontWeight.bold, fontSize: 13),
          ),
          const SizedBox(height: 4),
          for (final note in notes)
            Padding(
              padding: const EdgeInsets.only(top: 2),
              child: Text('· $note', style: const TextStyle(fontSize: 12)),
            ),
        ],
      ),
    );
  }

  Widget _missingBlock(String note) {
    return Container(
      margin: const EdgeInsets.only(bottom: 8),
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: Colors.orange.withValues(alpha: 0.10),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Text('⚠ $note', style: const TextStyle(color: Colors.orange)),
    );
  }

  Widget _formSections(
    List<PagespecFormSection> sections,
    SchemaFormController controller,
  ) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final section in sections) ...[
          if (section.title.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 8, bottom: 4),
              child: Text(
                section.title,
                style: Theme.of(context).textTheme.titleSmall,
              ),
            ),
          SchemaForm(spec: section.spec, controller: controller),
        ],
      ],
    );
  }

  // ------------------------------------------------------------------
  // build
  // ------------------------------------------------------------------

  @override
  Widget build(BuildContext context) {
    final spec = widget.spec;
    final body = switch (spec.type) {
      'resource' => _buildResource(),
      'operation' => _buildOperation(),
      'task' => _buildTask(),
      'report' => _buildReport(),
      _ => _buildUnsupportedType(spec.type),
    };
    return Scaffold(
      appBar: AppBar(title: Text(spec.titleText)),
      body: Stack(
        children: [
          ListView(
            padding: const EdgeInsets.all(12),
            children: [
              if (spec.descriptionText.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(bottom: 8),
                  child: Text(
                    spec.descriptionText,
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                ),
              _ledger(_unsupported),
              if (_error != null)
                Container(
                  margin: const EdgeInsets.only(bottom: 8),
                  padding: const EdgeInsets.all(10),
                  decoration: BoxDecoration(
                    color: Colors.red.withValues(alpha: 0.10),
                    borderRadius: BorderRadius.circular(6),
                  ),
                  child: Text(
                    _error!,
                    style: const TextStyle(color: Colors.red),
                  ),
                ),
              ...body,
            ],
          ),
          if (_busy)
            const Positioned.fill(
              child: IgnorePointer(
                child: Center(child: CircularProgressIndicator()),
              ),
            ),
        ],
      ),
    );
  }

  List<Widget> _buildUnsupportedType(String type) {
    return [
      Container(
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(
          color: Colors.orange.withValues(alpha: 0.10),
          borderRadius: BorderRadius.circular(6),
        ),
        child: Text('页面类型 $type 移动端未支持，请回 Web 查看（此页未渲染任何块，不做静默降级）'),
      ),
    ];
  }

  // ------------------------------------------------------------------
  // resource page
  // ------------------------------------------------------------------

  ListViewSpecModel? get _listView => widget.spec.resource?.listView;

  List<Widget> _buildResource() {
    final lv = _listView;
    final children = <Widget>[];
    if (_listBinding == null) {
      children.add(_missingBlock('list 绑定（usage=query）未配置，列表无法加载'));
    }
    if (_filterLedgerNotes.isNotEmpty) {
      children.add(_ledger(_filterLedgerNotes));
    }
    if (lv != null && _usableFilters.isNotEmpty) {
      children.add(_filterBar());
    }
    final hasToolbar =
        (widget.spec.binding('create') != null &&
            widget.spec.resource?.createForm != null) ||
        (lv != null && lv.toolbarActions.isNotEmpty);
    if (hasToolbar) {
      children.add(_toolBar());
    }
    final items = _pageState[_itemsKey];
    if (items is List) {
      if (items.isEmpty) {
        children.add(
          const Padding(
            padding: EdgeInsets.symmetric(vertical: 24),
            child: Center(child: Text('暂无数据')),
          ),
        );
      } else {
        if (_detailBinding == null) {
          children.add(_ledger(['detail 绑定（usage=detail）未配置，点按不打开详情（显式降级）']));
        }
        children.addAll([for (final item in items) _resourceCard(item)]);
      }
      if (lv != null && lv.paginationEnabled) {
        children.add(_paginationBar());
      }
      if (lv != null && lv.batchActions.isNotEmpty && _selectedIds.isNotEmpty) {
        children.add(_batchBar(lv.batchActions));
      }
    } else if (_listBinding != null && _error == null && !_busy) {
      children.add(
        const Padding(
          padding: EdgeInsets.symmetric(vertical: 16),
          child: Center(child: Text('列表尚未加载')),
        ),
      );
    }
    return children;
  }

  Widget _filterBar() {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [for (final f in _usableFilters) _filterField(f)],
        ),
        const SizedBox(height: 8),
        Row(
          children: [
            FilledButton.icon(
              onPressed: _busy ? null : () => _loadList(reset: true),
              icon: const Icon(Icons.search),
              label: const Text('查询'),
            ),
            const SizedBox(width: 8),
            TextButton(
              onPressed: _busy ? null : _resetFilters,
              child: const Text('重置'),
            ),
          ],
        ),
        const SizedBox(height: 8),
      ],
    );
  }

  void _resetFilters() {
    setState(() {
      for (final f in _usableFilters) {
        _filterValues[f.key] = '';
        _filterControllers[f.key]?.text = '';
      }
      _current = 1;
    });
  }

  Widget _filterField(FilterSpecModel filter) {
    if (filter.type == 'select') {
      final current = _filterValues[filter.key]?.toString();
      return SizedBox(
        width: 200,
        child: DropdownButtonFormField<String>(
          initialValue: (current == null || current.isEmpty) ? null : current,
          decoration: InputDecoration(
            labelText: filter.titleText,
            isDense: true,
            border: const OutlineInputBorder(),
          ),
          items: [
            const DropdownMenuItem<String>(value: '', child: Text('全部')),
            for (final option in filter.options)
              DropdownMenuItem<String>(
                value: option.value,
                child: Text(option.labelText),
              ),
          ],
          onChanged: (v) => setState(() => _filterValues[filter.key] = v ?? ''),
        ),
      );
    }
    final numeric = filter.type == 'number';
    final controller = _filterControllers.putIfAbsent(
      filter.key,
      () => TextEditingController(
        text: _filterValues[filter.key]?.toString() ?? '',
      ),
    );
    return SizedBox(
      width: 200,
      child: TextField(
        controller: controller,
        keyboardType: numeric ? TextInputType.number : TextInputType.text,
        decoration: InputDecoration(
          labelText: filter.titleText,
          isDense: true,
          border: const OutlineInputBorder(),
        ),
        onChanged: (text) => _filterValues[filter.key] = text,
      ),
    );
  }

  Widget _toolBar() {
    final lv = _listView;
    final createBinding = widget.spec.binding('create');
    final createForm = widget.spec.resource?.createForm;
    return Row(
      children: [
        if (createBinding != null && createForm != null)
          FilledButton.tonalIcon(
            onPressed: _busy ? null : _onCreate,
            icon: const Icon(Icons.add),
            label: const Text('新建'),
          ),
        for (final action in lv?.toolbarActions ?? const <ActionSpecModel>[])
          Padding(
            padding: const EdgeInsets.only(left: 8),
            child: OutlinedButton(
              onPressed: _busy ? null : () => _onAction(action, null),
              child: Text(action.titleText),
            ),
          ),
      ],
    );
  }

  Widget _resourceCard(Object? rawItem) {
    if (rawItem is! Map) return const SizedBox.shrink();
    final item = Map<String, Object?>.from(rawItem);
    final lv = _listView;
    final id = item[_identityKey]?.toString() ?? '';
    final columns = (lv?.columns ?? const <ColumnSpecModel>[])
        .where((c) => c.visible)
        .toList();
    final primary = columns.take(4).toList();
    final rest = columns.skip(4).toList();
    final selected = _selectedIds.contains(id);
    return Card(
      margin: const EdgeInsets.only(bottom: 8),
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                if (lv != null && lv.batchActions.isNotEmpty)
                  Checkbox(
                    value: selected,
                    onChanged: (next) => setState(() {
                      if (next == true) {
                        _selectedIds.add(id);
                      } else {
                        _selectedIds.remove(id);
                      }
                    }),
                  ),
                Expanded(
                  child: Wrap(
                    spacing: 12,
                    runSpacing: 4,
                    children: [
                      for (final column in primary) _columnCell(column, item),
                    ],
                  ),
                ),
              ],
            ),
            if (rest.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(
                  rest
                      .map((c) => '${c.titleText}: ${_cellText(c, item)}')
                      .join('  '),
                  style: Theme.of(context).textTheme.bodySmall,
                ),
              ),
            const SizedBox(height: 8),
            Row(
              children: [
                if (_detailBinding != null)
                  TextButton(
                    onPressed: _busy ? null : () => _openDetail(item),
                    child: const Text('详情'),
                  ),
                for (final action
                    in lv?.rowActions ?? const <ActionSpecModel>[])
                  TextButton(
                    onPressed: _busy ? null : () => _onAction(action, item),
                    style: action.isDanger
                        ? const ButtonStyle(
                            foregroundColor: WidgetStatePropertyAll(Colors.red),
                          )
                        : null,
                    child: Text(action.titleText),
                  ),
              ],
            ),
          ],
        ),
      ),
    );
  }

  Widget _columnCell(ColumnSpecModel column, Map<String, Object?> item) {
    final asTag =
        column.render == 'tag' ||
        (column.dataType == 'enum' && column.enumOptions.isNotEmpty);
    final label = '${column.titleText}:';
    if (asTag) {
      return Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(label, style: Theme.of(context).textTheme.bodySmall),
          const SizedBox(width: 4),
          _cellChip(column, item),
        ],
      );
    }
    return Text('$label ${_cellText(column, item)}');
  }

  Widget _paginationBar() {
    final lv = _listView!;
    final totalRaw = _pageState[_totalKey];
    final total = totalRaw is int ? totalRaw : int.tryParse('$totalRaw') ?? 0;
    final sizes = lv.pageSizes.isEmpty ? const [10, 20, 50] : lv.pageSizes;
    final pages = (total / _pageSize).ceil();
    return Row(
      children: [
        TextButton(
          onPressed: _busy || _current <= 1
              ? null
              : () {
                  setState(() => _current -= 1);
                  _loadList();
                },
          child: const Text('上一页'),
        ),
        Expanded(
          child: Text('第 $_current / ${pages < 1 ? 1 : pages} 页 · 共 $total 条'),
        ),
        TextButton(
          onPressed: _busy || (total > 0 && _current >= pages)
              ? null
              : () {
                  setState(() => _current += 1);
                  _loadList();
                },
          child: const Text('下一页'),
        ),
        DropdownButton<int>(
          value: sizes.contains(_pageSize) ? _pageSize : sizes.first,
          items: [
            for (final size in sizes)
              DropdownMenuItem<int>(value: size, child: Text('$size 条/页')),
          ],
          onChanged: (size) {
            if (size == null) return;
            setState(() {
              _pageSize = size;
              _current = 1;
            });
            _loadList();
          },
        ),
      ],
    );
  }

  Widget _batchBar(List<ActionSpecModel> batchActions) {
    return Container(
      margin: const EdgeInsets.only(top: 4, bottom: 8),
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(
        color: Theme.of(
          context,
        ).colorScheme.surfaceContainerHighest.withValues(alpha: 0.5),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Row(
        children: [
          Text('已选 ${_selectedIds.length} 项'),
          const Spacer(),
          for (final action in batchActions)
            Padding(
              padding: const EdgeInsets.only(left: 8),
              child: OutlinedButton(
                onPressed: _busy ? null : () => _onBatchAction(action),
                child: Text(action.titleText),
              ),
            ),
        ],
      ),
    );
  }

  /// Selected rows in list order — the selection context the server projects
  /// per the binding's selection assignments.
  List<Map<String, Object?>> get _selectedRows {
    final items = _pageState[_itemsKey];
    if (items is! List) return const [];
    final out = <Map<String, Object?>>[];
    for (final item in items) {
      if (item is! Map) continue;
      final id = item[_identityKey]?.toString() ?? '';
      if (_selectedIds.contains(id)) out.add(Map<String, Object?>.from(item));
    }
    return out;
  }

  Future<void> _loadList({bool reset = false}) async {
    final binding = _listBinding;
    if (binding == null) return;
    final lv = _listView;
    if (!_pageSizeInitialized && lv != null && lv.defaultPageSize > 0) {
      _pageSizeInitialized = true;
      _pageSize = lv.defaultPageSize;
    }
    if (reset) _current = 1;
    final form = <String, Object?>{
      'current': _current,
      'pageSize': _pageSize,
      for (final f in _usableFilters)
        f.key: f.type == 'number'
            ? _numericOrText(_filterValues[f.key])
            : _filterValues[f.key] ?? '',
    };
    final result = await _run(binding.id, {'form': form});
    if (result != null && mounted) {
      setState(_selectedIds.clear);
    }
  }

  static Object _numericOrText(Object? raw) {
    if (raw is String && raw.isNotEmpty) {
      return num.tryParse(raw) ?? raw;
    }
    return raw ?? '';
  }

  Future<void> _onCreate() async {
    final form = widget.spec.resource?.createForm;
    final binding = widget.spec.binding('create');
    if (form == null || binding == null) return;
    final values = await _openFormDialog(form, title: '新建');
    if (values == null || !mounted) return;
    final result = await _run(binding.id, {'form': values});
    if (result != null) {
      _showNotice('创建成功');
      await _loadList();
    }
  }

  /// Row / toolbar action dispatch: form dialog (edit routes to the resource
  /// updateForm, same rule as web) → confirm → execute → refresh.
  Future<void> _onAction(
    ActionSpecModel action,
    Map<String, Object?>? row,
  ) async {
    final updateBindingId = widget.spec.binding('update')?.id;
    final isUpdate =
        updateBindingId != null && action.bindingId == updateBindingId;
    var form = action.form;
    if (isUpdate && form == null) form = widget.spec.resource?.updateForm;
    final execContext = <String, Object?>{};
    if (row != null) execContext['row'] = row;

    if (form != null) {
      final values = await _openFormDialog(form, title: action.titleText);
      if (values == null || !mounted) return;
      execContext['form'] = values;
    }
    if (action.confirm) {
      final ok = await _confirmBox(
        action.confirmTitleText.isEmpty
            ? action.titleText
            : action.confirmTitleText,
        action.confirmDescriptionText,
      );
      if (!ok || !mounted) return;
    }
    final result = await _run(action.bindingId, execContext);
    if (result == null || !mounted) return;
    _showNotice('${action.titleText} 完成');
    if (_isResource && _listBinding != null) {
      await _loadList();
    }
    if (isUpdate && mounted) {
      Navigator.of(context).maybePop();
    }
  }

  Future<void> _onBatchAction(ActionSpecModel action) async {
    final selection = _selectedRows;
    if (selection.isEmpty) return;
    final execContext = <String, Object?>{'selection': selection};
    if (action.form != null) {
      final values = await _openFormDialog(
        action.form!,
        title: action.titleText,
      );
      if (values == null || !mounted) return;
      execContext['form'] = values;
    }
    final result = await _run(action.bindingId, execContext);
    if (result == null || !mounted) return;
    _showNotice('${action.titleText} 完成（${selection.length} 项）');
    setState(_selectedIds.clear);
    await _loadList();
  }

  Future<void> _openDetail(Map<String, Object?> row) async {
    final binding = _detailBinding;
    if (binding == null) return;
    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      builder: (sheetContext) => _DetailSheet(
        row: row,
        binding: binding,
        detailView: widget.spec.resource?.detailView,
        onExecute: (contextMap) => _run(binding.id, contextMap),
        onAction: (action) => _onAction(action, row),
        onDelete: widget.spec.resource?.deleteAction == null
            ? null
            : () => _onDelete(row),
      ),
    );
  }

  Future<void> _onDelete(Map<String, Object?> row) async {
    final deleteAction = widget.spec.resource?.deleteAction;
    if (deleteAction == null) return;
    final ok = await _confirmBox(
      deleteAction.titleText,
      deleteAction.descriptionText,
    );
    if (!ok || !mounted) return;
    final result = await _run(deleteAction.bindingId, {'row': row});
    if (result == null || !mounted) return;
    _showNotice('已删除');
    Navigator.of(context).maybePop();
    await _loadList();
  }

  // ------------------------------------------------------------------
  // operation page
  // ------------------------------------------------------------------

  PagespecFormBuild get _operationForm =>
      _operationBuild ??= buildPagespecForm(widget.spec.operation?.form);

  SchemaFormController get _operationController =>
      _operationCtrl ??= SchemaFormController(_operationForm.merged);

  List<Widget> _buildOperation() {
    final operation = widget.spec.operation;
    final binding = widget.spec.byUsage('action');
    final children = <Widget>[];
    if (operation == null) {
      children.add(_missingBlock('operation 区块缺失（显式降级）'));
      return children;
    }
    if (binding == null) {
      children.add(_missingBlock('action 绑定（usage=action）未配置，无法提交'));
      return children;
    }
    final build = _operationForm;
    children.add(_formSections(build.sections, _operationController));
    children.add(const SizedBox(height: 12));
    children.add(
      FilledButton(
        onPressed: _busy
            ? null
            : () => _submitOperation(
                operation,
                binding,
                build,
                _operationController,
              ),
        child: Text(operation.form?.submitText ?? '提交'),
      ),
    );
    children.add(
      _resultView(
        operation.resultView,
        _pageState[_stateKeyOf(binding, 'result')],
      ),
    );
    return children;
  }

  Future<void> _submitOperation(
    OperationSpecModel operation,
    PageBindingModel binding,
    PagespecFormBuild build,
    SchemaFormController controller,
  ) async {
    final error = controller.validate(build.merged);
    if (error != null) {
      _showNotice(error);
      return;
    }
    final confirm = operation.confirm;
    if (confirm != null) {
      final ok = await _confirmBox(confirm.titleText, confirm.descriptionText);
      if (!ok || !mounted) return;
    }
    final result = await _run(binding.id, {
      'form': controller.payload(build.merged),
    });
    if (result == null || !mounted) return;
    if (result.isApproval) {
      _showNotice('审批已提交（${result.approvalId}），请在审批工作台跟进');
    } else if (result.isSync) {
      _showNotice(
        operation.resultView?.successText.isNotEmpty == true
            ? operation.resultView!.successText
            : '执行成功',
      );
    } else {
      _showNotice('任务已提交（${result.taskId}）');
    }
  }

  // ------------------------------------------------------------------
  // task page
  // ------------------------------------------------------------------

  PagespecFormBuild get _taskForm =>
      _taskBuild ??= buildPagespecForm(widget.spec.task?.form);

  SchemaFormController get _taskController =>
      _taskCtrl ??= SchemaFormController(_taskForm.merged);

  List<Widget> _buildTask() {
    final task = widget.spec.task;
    final binding = widget.spec.byUsage('task');
    final children = <Widget>[];
    if (task == null || binding == null) {
      children.add(_missingBlock('task 区块或 task 绑定（usage=task）未配置（显式降级）'));
      return children;
    }
    final build = _taskForm;
    children.add(_formSections(build.sections, _taskController));
    children.add(const SizedBox(height: 12));
    children.add(
      FilledButton(
        onPressed: _busy
            ? null
            : () => _submitTask(task, binding, build, _taskController),
        child: Text(task.form?.submitText ?? '提交任务'),
      ),
    );
    if (_taskId.isNotEmpty) {
      children.add(const SizedBox(height: 12));
      children.add(_taskStatusCard(task));
    }
    children.add(_resultView(task.resultView, _taskStatus));
    return children;
  }

  Future<void> _submitTask(
    TaskSpecModel task,
    PageBindingModel binding,
    PagespecFormBuild build,
    SchemaFormController controller,
  ) async {
    final error = controller.validate(build.merged);
    if (error != null) {
      _showNotice(error);
      return;
    }
    final result = await _run(binding.id, {
      'form': controller.payload(build.merged),
    });
    if (result == null || !mounted) return;
    if (!result.isTask) {
      _showNotice('未返回任务号（kind=${result.kind}），无法跟进任务状态');
      return;
    }
    setState(() {
      _taskId = result.taskId;
      _taskStatus = null;
      _taskTerminal = false;
    });
    _startPolling(task);
  }

  void _startPolling(TaskSpecModel task) {
    _poll?.cancel();
    _poll = Timer.periodic(const Duration(seconds: 3), (_) => _pollOnce(task));
    _pollOnce(task);
  }

  Future<void> _pollOnce(TaskSpecModel task) async {
    final view = task.taskView;
    if (view == null || _taskId.isEmpty || !mounted) return;
    var statusBinding = widget.spec.binding(view.statusBindingId);
    statusBinding ??= widget.spec.byUsage('task_status');
    if (statusBinding == null) {
      _poll?.cancel();
      setState(() {
        _error = 'taskView.statusBindingId 未配置且无 usage=task_status 绑定，无法查询任务状态';
      });
      return;
    }
    final stateKey = view.taskIdStateKey.isEmpty
        ? 'taskId'
        : view.taskIdStateKey;
    final result = await _run(
      statusBinding.id,
      {
        'pageState': {stateKey: _taskId},
      },
      patch: false,
      setBusy: false,
    );
    if (!mounted || result == null) return;
    setState(() => _taskStatus = result.data);
    if (!_taskTerminalOf(result.data)) return;
    _poll?.cancel();
    setState(() => _taskTerminal = true);
    var resultBinding = widget.spec.binding(view.resultBindingId);
    resultBinding ??= widget.spec.byUsage('task_result');
    if (resultBinding != null) {
      await _run(resultBinding.id, {
        'pageState': {stateKey: _taskId},
      }, setBusy: false);
    }
  }

  static bool _taskTerminalOf(Object? data) {
    final status = data is Map ? data['status']?.toString() : '';
    return status == 'success' || status == 'failed' || status == 'cancelled';
  }

  Widget _taskStatusCard(TaskSpecModel task) {
    final data = _taskStatus;
    final status = data is Map && data['status'] != null
        ? data['status'].toString()
        : '查询中';
    final progress = data is Map ? data['progress'] : null;
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('任务 $_taskId', style: Theme.of(context).textTheme.titleSmall),
            const SizedBox(height: 4),
            Text('状态：$status'),
            if (task.taskView?.showProgress == true && progress is int)
              Padding(
                padding: const EdgeInsets.only(top: 6),
                child: LinearProgressIndicator(value: progress / 100),
              ),
            if (task.taskView?.cancelable == true && !_taskTerminal)
              Padding(
                padding: const EdgeInsets.only(top: 6),
                child: TextButton(
                  onPressed: _busy ? null : () => _cancelTask(task),
                  child: const Text('取消任务'),
                ),
              ),
          ],
        ),
      ),
    );
  }

  Future<void> _cancelTask(TaskSpecModel task) async {
    final view = task.taskView;
    if (view == null || _taskId.isEmpty) return;
    var cancelBinding = widget.spec.binding(view.cancelBindingId);
    cancelBinding ??= widget.spec.byUsage('task_cancel');
    if (cancelBinding == null) {
      _showNotice('taskView.cancelBindingId 未配置且无 usage=task_cancel 绑定，无法取消');
      return;
    }
    final stateKey = view.taskIdStateKey.isEmpty
        ? 'taskId'
        : view.taskIdStateKey;
    final result = await _run(cancelBinding.id, {
      'pageState': {stateKey: _taskId},
    });
    if (result != null) _showNotice('取消请求已发送');
  }

  // ------------------------------------------------------------------
  // report page
  // ------------------------------------------------------------------

  PagespecFormBuild get _reportForm =>
      _reportBuild ??= buildPagespecForm(widget.spec.report?.queryForm);

  SchemaFormController get _reportController =>
      _reportCtrl ??= SchemaFormController(_reportForm.merged);

  String get _datasetKey =>
      _stateKeyOf(widget.spec.byUsage('report'), 'dataset');

  List<Widget> _buildReport() {
    final report = widget.spec.report;
    final binding = widget.spec.byUsage('report');
    final children = <Widget>[];
    if (report == null || binding == null) {
      children.add(
        _missingBlock('report 区块或 report 绑定（usage=report）未配置（显式降级）'),
      );
      return children;
    }
    final build = _reportForm;
    children.add(_formSections(build.sections, _reportController));
    children.add(const SizedBox(height: 8));
    children.add(
      FilledButton.icon(
        onPressed: _busy
            ? null
            : () => _runReport(report, binding, build, _reportController),
        icon: const Icon(Icons.search),
        label: const Text('查询'),
      ),
    );
    final dataset = _pageState[_datasetKey];
    if (dataset is! List) {
      children.add(
        const Padding(
          padding: EdgeInsets.symmetric(vertical: 16),
          child: Text('尚未查询（结果写入 dataset 状态键后在此渲染）'),
        ),
      );
      return children;
    }
    children.add(const SizedBox(height: 12));
    if (dataset.isEmpty) {
      children.add(const Text('查询结果为空'));
      return children;
    }
    children.add(_reportTable(report, dataset));
    return children;
  }

  Future<void> _runReport(
    ReportSpecModel report,
    PageBindingModel binding,
    PagespecFormBuild build,
    SchemaFormController controller,
  ) async {
    final error = controller.validate(build.merged);
    if (error != null) {
      _showNotice(error);
      return;
    }
    final result = await _run(binding.id, {
      'form': controller.payload(build.merged),
    });
    if (result == null || !mounted) return;
    if (_pageState[_datasetKey] is! List) {
      _showNotice(
        '报表查询结果未命中 dataset 映射（${report.dimensions.length} 维 × '
        '${report.metrics.length} 度）',
      );
    }
  }

  Widget _reportTable(ReportSpecModel report, List<Object?> rows) {
    final table = report.table;
    final inferred = <_ReportColumn>[
      for (final d in report.dimensions)
        _ReportColumn(key: d.key, title: d.titleText),
      for (final m in report.metrics)
        _ReportColumn(
          key: m.key,
          title: m.titleText,
          isMetric: true,
          format: m.format,
        ),
    ];
    final declared = (table?.columns ?? const <ColumnSpecModel>[])
        .where((c) => c.visible)
        .map((c) => _ReportColumn(key: c.key, title: c.titleText))
        .toList();
    final columns = declared.isNotEmpty ? declared : inferred;
    return Card(
      child: SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        child: DataTable(
          columns: [
            for (final column in columns) DataColumn(label: Text(column.title)),
          ],
          rows: [
            for (final row in rows)
              if (row is Map)
                DataRow(
                  cells: [
                    for (final column in columns)
                      DataCell(Text(_cellValue(column, row))),
                  ],
                ),
          ],
        ),
      ),
    );
  }

  String _cellValue(_ReportColumn column, Map row) {
    final value = row[column.key];
    if (column.isMetric && value is num) {
      return column.format == 'percent'
          ? '${(value * 100).toStringAsFixed(1)}%'
          : value.toString();
    }
    return value?.toString() ?? '';
  }

  Widget _resultView(ResultViewSpecModel? view, Object? result) {
    if (view == null || result is! Map || result.isEmpty) {
      return const SizedBox.shrink();
    }
    return Card(
      margin: const EdgeInsets.only(top: 12),
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            if (view.successText.isNotEmpty)
              Text(
                view.successText,
                style: const TextStyle(color: Colors.green),
              ),
            for (final field in view.fields)
              Padding(
                padding: const EdgeInsets.only(top: 4),
                child: Text(
                  '${field.titleText}: ${result[field.key]?.toString() ?? ''}',
                ),
              ),
            if (view.fields.isEmpty)
              Text('$result', style: const TextStyle(fontSize: 12)),
          ],
        ),
      ),
    );
  }
}

class _ReportColumn {
  const _ReportColumn({
    required this.key,
    required this.title,
    this.isMetric = false,
    this.format = '',
  });

  final String key;
  final String title;
  final bool isMetric;
  final String format;
}

/// Detail bottom sheet: fetches the detail binding with the row context and
/// renders DetailViewSpec fields + detail actions.
class _DetailSheet extends StatefulWidget {
  const _DetailSheet({
    required this.row,
    required this.binding,
    required this.detailView,
    required this.onExecute,
    required this.onAction,
    required this.onDelete,
  });

  final Map<String, Object?> row;
  final PageBindingModel binding;
  final DetailViewSpecModel? detailView;
  final Future<PageExecutionResultModel?> Function(Map<String, Object?>)
  onExecute;
  final Future<void> Function(ActionSpecModel) onAction;
  final Future<void> Function()? onDelete;

  @override
  State<_DetailSheet> createState() => _DetailSheetState();
}

class _DetailSheetState extends State<_DetailSheet> {
  Object? _detail;
  bool _busy = true;

  @override
  void initState() {
    super.initState();
    _fetch();
  }

  Future<void> _fetch() async {
    // Defer past the sheet's first build: onExecute funnels into the host
    // page's setState, which is illegal while the sheet subtree is mounting.
    await Future<void>.delayed(Duration.zero);
    final result = await widget.onExecute({'row': widget.row});
    if (!mounted) return;
    setState(() {
      _busy = false;
      if (result == null) return; // error already surfaced by the host page
      final patch = outputPatchFromResult(widget.binding, result.data);
      _detail = patch.values.isEmpty ? result.data : patch.values.first;
    });
  }

  @override
  Widget build(BuildContext context) {
    final fields = (widget.detailView?.fields ?? const <DetailFieldModel>[])
        .where((f) => f.visible)
        .toList();
    return DraggableScrollableSheet(
      initialChildSize: 0.6,
      maxChildSize: 0.95,
      expand: false,
      builder: (sheetContext, scrollController) => ListView(
        controller: scrollController,
        padding: const EdgeInsets.all(16),
        children: [
          Row(
            children: [
              Text('详情', style: Theme.of(sheetContext).textTheme.titleMedium),
              const Spacer(),
              IconButton(
                icon: const Icon(Icons.close),
                onPressed: () => Navigator.of(sheetContext).pop(),
              ),
            ],
          ),
          if (_busy)
            const Padding(
              padding: EdgeInsets.all(24),
              child: Center(child: CircularProgressIndicator()),
            ),
          if (!_busy && _detail == null)
            const Text('detail 输出未命中状态键（显式提示，不静默）'),
          if (_detail is Map)
            for (final field in fields)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 4),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    SizedBox(
                      width: 110,
                      child: Text(
                        field.titleText,
                        style: Theme.of(sheetContext).textTheme.bodySmall,
                      ),
                    ),
                    Expanded(
                      child: Text(
                        (_detail! as Map)[field.key]?.toString() ?? '',
                      ),
                    ),
                  ],
                ),
              ),
          if (!_busy && _detail != null && _detail is! Map) Text('$_detail'),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            children: [
              for (final action
                  in widget.detailView?.actions ?? const <ActionSpecModel>[])
                OutlinedButton(
                  onPressed: _busy ? null : () => widget.onAction(action),
                  child: Text(action.titleText),
                ),
              if (widget.onDelete != null)
                OutlinedButton(
                  style: const ButtonStyle(
                    foregroundColor: WidgetStatePropertyAll(Colors.red),
                  ),
                  onPressed: _busy ? null : () => widget.onDelete!(),
                  child: const Text('删除'),
                ),
            ],
          ),
        ],
      ),
    );
  }
}

/// Antd-style preset color names mapped to Material colors (subset the
/// platform emits); unknown names fall back to neutral.
Color _presetColor(String name) {
  switch (name) {
    case 'green':
      return Colors.green;
    case 'red':
      return Colors.red;
    case 'orange':
    case 'gold':
      return Colors.orange;
    case 'blue':
      return Colors.blue;
    case 'purple':
      return Colors.deepPurple;
    case 'cyan':
      return Colors.cyan;
    default:
      return Colors.blueGrey;
  }
}
