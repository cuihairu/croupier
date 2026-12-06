/// PublishedPageSpec wire-model tests: the demo-game playerManage fixture
/// (copied verbatim from scripts/e2e/fixtures/demo-game — keep in sync) plus
/// synthetic operation / task / report / composite specs.
library;

import 'dart:convert';
import 'dart:io';

import 'package:croupier_mobile/features/pagespec/pagespec_model.dart';
import 'package:flutter_test/flutter_test.dart';

Map<String, Object?> loadFixture() {
  final raw =
      jsonDecode(
            File(
              'test/fixtures/demo-game/player-manage.pagespec.json',
            ).readAsStringSync(),
          )
          as Map<String, dynamic>;
  // pageKey is stamped at publish time; the draft fixture omits it.
  return <String, Object?>{...raw, 'pageKey': 'player-manage'};
}

void main() {
  test('playerManage fixture：顶层 + 列视图解析', () {
    final spec = PageSpecModel.fromJson(loadFixture());
    expect(spec.pageKey, 'player-manage');
    expect(spec.type, 'resource');
    expect(spec.resourceKey, 'players');
    expect(spec.titleText, '玩家管理');
    expect(spec.descriptionText, contains('封禁'));
    expect(spec.order, 0);
    expect(spec.unsupported, isEmpty);

    final lv = spec.resource!.listView!;
    expect(lv.identityKey, 'id');
    expect(lv.columns, hasLength(7));
    expect(lv.filters, hasLength(2));
    expect(lv.filters[0].key, 'nickname');
    expect(lv.filters[0].type, 'text');
    expect(lv.filters[1].type, 'select');
    expect(lv.filters[1].options.first.value, 'active');
    expect(lv.paginationEnabled, isTrue);
    expect(lv.defaultPageSize, 10);
    expect(lv.pageSizes, [10, 20, 50]);
  });

  test('status 列 enum 选项：标签 + 颜色解析', () {
    final spec = PageSpecModel.fromJson(loadFixture());
    final status = spec.resource!.listView!.columns.firstWhere(
      (c) => c.key == 'status',
    );
    expect(status.dataType, 'enum');
    expect(status.render, 'tag');
    expect(status.displayTextOf('active'), '正常');
    expect(status.displayTextOf('banned'), '已封禁');
    expect(status.colorOf('banned'), 'red');
    // an undeclared value falls back to the raw text.
    expect(status.displayTextOf('frozen'), 'frozen');
    expect(status.colorOf('frozen'), isEmpty);
  });

  test('bindings：11 条，id/usage 解析 + 输入输出 assignments', () {
    final spec = PageSpecModel.fromJson(loadFixture());
    expect(spec.bindings, hasLength(11));
    expect(
      spec.bindingById.keys,
      containsAll(['list', 'update', 'action.ban']),
    );

    final list = spec.byUsage('query');
    expect(list, isNotNull);
    expect(list!.id, 'list');
    expect(list.executionMode, 'sync');
    expect(
      list.inputAssignments.map(
        (a) => '${a.target}<-${a.sourceKind}${a.sourcePath}',
      ),
      [
        '/current<-form/current',
        '/pageSize<-form/pageSize',
        '/nickname<-form/nickname',
        '/status<-form/status',
      ],
    );
    expect(list.outputAssignments, hasLength(2));
    expect(list.outputAssignments[0].stateKey, 'items');
    expect(list.outputAssignments[0].source, '/items');
    expect(list.outputAssignments[0].shape, 'collection');
    expect(list.outputAssignments[1].stateKey, 'total');
    expect(list.outputAssignments[1].shape, 'scalar');

    final detail = spec.byUsage('detail')!;
    expect(detail.inputAssignments.single.sourceKind, 'row');
    expect(detail.inputAssignments.single.sourcePath, '/id');
    // an empty source pointer = the whole result lands in the detail state key.
    expect(detail.outputAssignments.single.source, '');

    final batchBan = spec.binding('action.batchBan')!;
    expect(batchBan.inputAssignments.single.sourceKind, 'selection');
    expect(batchBan.inputAssignments.single.sourcePath, '/id');
  });

  test('资源块：动作槽位 / 详情 / 表单 / 删除', () {
    final spec = PageSpecModel.fromJson(loadFixture());
    final resource = spec.resource!;
    expect(resource.listView!.rowActions.map((a) => a.key).toList(), [
      'recharge',
      'mail',
      'edit',
      'ban',
    ]);
    final ban = resource.listView!.rowActions.last;
    expect(ban.bindingId, 'action.ban');
    expect(ban.isDanger, isTrue);
    expect(ban.form, isNotNull);
    final edit = resource.listView!.rowActions[2];
    expect(edit.bindingId, 'update');
    expect(edit.form, isNull); // edit has no inline form, routed to updateForm
    expect(resource.listView!.toolbarActions, isEmpty);
    expect(resource.listView!.batchActions, hasLength(3));
    expect(resource.listView!.batchActions[1].form, isNotNull);

    expect(resource.detailView!.fields.map((f) => f.key).toList(), [
      'id',
      'nickname',
      'level',
      'vip',
      'status',
      'balanceGold',
      'lastLoginAt',
      'createdAt',
    ]);
    expect(resource.deleteAction!.titleText, '删除玩家');
    expect(resource.deleteAction!.bindingId, 'delete');
    expect(resource.deleteAction!.confirmText, '确认删除');

    // createForm/updateForm are pure jsonSchema (no field-presentation metadata).
    expect(resource.createForm!.schema, isNotNull);
    expect(resource.createForm!.fields, isEmpty);
    expect(resource.createForm!.schema!['properties'], isNotNull);
    expect((resource.createForm!.schema!['properties'] as Map).keys.toList(), [
      'nickname',
      'level',
      'vip',
    ]);
    expect(resource.createForm!.submitText, '提交');
    expect(resource.updateForm!.schema, isNotNull);
  });

  test('缺失本地化回落：en-US 优先级与 key 兜底', () {
    final spec = PageSpecModel.fromJson({
      'pageKey': 'p1',
      'type': 'resource',
      'title': {'en-US': 'Only English'},
      'bindings': [],
    });
    expect(spec.titleText, 'Only English');
    final fallback = PageSpecModel.fromJson({
      'type': 'resource',
      'bindings': [],
    });
    expect(
      fallback.pageKey,
      '',
    ); // a missing pageKey yields empty (rejected at the service layer)
  });

  test('composite 页型进入显式降级 ledger', () {
    final spec = PageSpecModel.fromJson({
      'pageKey': 'canvas',
      'type': 'composite',
      'bindings': [],
    });
    expect(spec.unsupported, isNotEmpty);
    expect(spec.unsupported.single, contains('composite'));
    expect(spec.unsupported.single, contains('移动端未支持'));
  });

  test('operation 页块解析：form/confirm/resultView', () {
    final spec = PageSpecModel.fromJson({
      'pageKey': 'op',
      'type': 'operation',
      'bindings': [
        {
          'id': 'run',
          'functionId': 'ops.run',
          'usage': 'action',
          'execution': {'mode': 'sync'},
          'selectors': {
            'input': {
              'assignments': [
                {
                  'target': '/channel',
                  'source': {'kind': 'form', 'path': '/channel'},
                },
              ],
            },
            'output': [
              {'stateKey': 'result', 'source': '/data', 'shape': 'object'},
            ],
          },
        },
      ],
      'operation': {
        'form': {
          'jsonSchema': {
            'type': 'object',
            'properties': {
              'channel': {
                'type': 'string',
                'title': '渠道',
                'enum': ['a', 'b'],
              },
            },
            'required': ['channel'],
          },
          'submitButton': {
            'text': {'zh-CN': '立即执行'},
          },
        },
        'confirm': {
          'title': {'zh-CN': '确认执行？'},
          'description': {'zh-CN': '该操作立即生效'},
        },
        'resultView': {
          'fields': [
            {
              'key': 'affected',
              'title': {'zh-CN': '影响行数'},
              'dataType': 'number',
            },
          ],
          'successMessage': {'zh-CN': '执行成功'},
        },
      },
    });
    final operation = spec.operation!;
    expect(operation.form!.submitText, '立即执行');
    expect(operation.confirm!.descriptionText, '该操作立即生效');
    expect(operation.resultView!.fields.single.key, 'affected');
    expect(operation.resultView!.successText, '执行成功');
    expect(spec.byUsage('action')!.id, 'run');
  });

  test('task 页块解析：taskView 状态键与绑定接线', () {
    final spec = PageSpecModel.fromJson({
      'pageKey': 'tk',
      'type': 'task',
      'bindings': [
        {'id': 'submit', 'functionId': 'job.start', 'usage': 'task'},
        {'id': 'status', 'functionId': 'job.status', 'usage': 'task_status'},
        {'id': 'cancel', 'functionId': 'job.cancel', 'usage': 'task_cancel'},
        {'id': 'result', 'functionId': 'job.result', 'usage': 'task_result'},
      ],
      'task': {
        'form': {
          'jsonSchema': {
            'type': 'object',
            'properties': {
              'count': {'type': 'integer', 'title': '数量'},
            },
          },
        },
        'taskView': {
          'taskIdStateKey': 'taskId',
          'statusBindingId': 'status',
          'cancelBindingId': 'cancel',
          'resultBindingId': 'result',
          'showProgress': true,
          'cancelable': true,
        },
        'resultView': {
          'fields': [
            {
              'key': 'summary',
              'title': {'zh-CN': '结果'},
              'dataType': 'string',
            },
          ],
        },
      },
    });
    final view = spec.task!.taskView!;
    expect(view.taskIdStateKey, 'taskId');
    expect(view.statusBindingId, 'status');
    expect(view.resultBindingId, 'result');
    expect(view.cancelBindingId, 'cancel');
    expect(view.showProgress, isTrue);
    expect(view.cancelable, isTrue);
    expect(spec.task!.resultView!.fields.single.key, 'summary');
    // the usage fallback surface exists (task_status/task_cancel/task_result).
    expect(spec.byUsage('task_status'), isNotNull);
    expect(spec.byUsage('task_cancel'), isNotNull);
    expect(spec.byUsage('task_result'), isNotNull);
  });

  test('report 页块解析：dataset 维度/度量 + charts 类型 + 表格', () {
    final spec = PageSpecModel.fromJson({
      'pageKey': 'rp',
      'type': 'report',
      'bindings': [
        {'id': 'query', 'functionId': 'stats.query', 'usage': 'report'},
      ],
      'report': {
        'queryForm': {
          'jsonSchema': {
            'type': 'object',
            'properties': {
              'days': {'type': 'integer', 'title': '近几天'},
            },
          },
        },
        'dataset': {
          'dimensions': [
            {
              'key': 'date',
              'title': {'zh-CN': '日期'},
              'dataType': 'date',
            },
          ],
          'metrics': [
            {
              'key': 'dau',
              'title': {'zh-CN': '活跃'},
              'aggType': 'count',
              'format': 'number',
            },
            {
              'key': 'payRate',
              'title': {'zh-CN': '付费率'},
              'aggType': 'avg',
              'format': 'percent',
            },
          ],
        },
        'charts': [
          {
            'type': 'line',
            'title': {'zh-CN': '趋势'},
          },
          {
            'type': 'bar',
            'title': {'zh-CN': '对比'},
          },
        ],
        'table': {
          'columns': [
            {
              'key': 'date',
              'title': {'zh-CN': '日期'},
            },
            {
              'key': 'dau',
              'title': {'zh-CN': '活跃'},
            },
          ],
        },
      },
    });
    final report = spec.report!;
    expect(report.dimensions.single.key, 'date');
    expect(report.metrics, hasLength(2));
    expect(report.metrics[1].format, 'percent');
    expect(report.chartTypes, ['line', 'bar']);
    expect(report.table!.columns, hasLength(2));
    expect(report.queryForm!.schema, isNotNull);
  });

  test('字段表现层元数据：visibleWhen / remoteOptions / widget 解析', () {
    final spec = PageSpecModel.fromJson({
      'pageKey': 'fx',
      'type': 'resource',
      'bindings': [],
      'resource': {
        'createForm': {
          'jsonSchema': {
            'type': 'object',
            'properties': {
              'channel': {'type': 'string', 'title': '渠道'},
              'sub': {'type': 'string', 'title': '子渠道'},
            },
          },
          'fields': [
            {
              'key': 'channel',
              'widget': 'Select',
              'remoteOptions': {'functionId': 'chan.list'},
              'enumOptions': [
                {
                  'value': 'a',
                  'label': {'zh-CN': '甲'},
                },
              ],
              'order': 2,
            },
            {
              'key': 'sub',
              'visibleWhen': {
                'field': 'channel',
                'in': ['a'],
              },
              'required': true,
              'defaultValue': 's1',
            },
            {
              'key': 'ghost',
              'label': {'zh-CN': '幽灵'},
            },
          ],
        },
      },
    });
    final fields = spec.resource!.createForm!.fields;
    expect(fields[0].hasRemoteOptions, isTrue);
    expect(fields[0].enumOptions.single.labelText, '甲');
    expect(fields[0].order, 2);
    expect(fields[1].hasVisibleWhen, isTrue);
    expect(fields[1].required, isTrue);
    expect(fields[1].defaultValue, 's1');
    // a ghost field not in schema properties: still parsed, accounted explicitly by the form layer.
    expect(fields[2].key, 'ghost');
  });
}
