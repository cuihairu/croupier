/// PublishedPageView widget tests: the mobile rendering chain over the
/// demo-game playerManage fixture (same wire the web PageRenderer consumes) —
/// resource list / detail / create / edit / batch flows, spec-driven dynamic
/// columns (the PageStudio-edit-visible proof), the explicit degradation
/// ledger, and synthetic operation / task / report pages (poll + result chain
/// included).
library;

import 'dart:convert';
import 'dart:io';

import 'package:croupier_mobile/core/api/api_client.dart';
import 'package:croupier_mobile/core/storage/session_store.dart';
import 'package:croupier_mobile/features/pagespec/pagespec_model.dart';
import 'package:croupier_mobile/features/pagespec/pagespec_page.dart';
import 'package:croupier_mobile/features/pagespec/pagespec_service.dart';
import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import '../../helpers/fake_dio_adapter.dart';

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

ResponseBody syncResult(Object? data) => jsonResponse(200, <String, Object?>{
  'result': <String, Object?>{'kind': 'sync', 'requestId': 'r1', 'data': data},
});

Map<String, Object?> playerRow({String guild = ''}) => <String, Object?>{
  'id': 'p1',
  'nickname': '阿柴',
  'level': 5,
  'vip': 1,
  'status': 'active',
  'balanceGold': 100,
  'lastLoginAt': '2026-12-01 10:00:00',
  if (guild.isNotEmpty) 'guildName': guild,
};

/// ScaffoldMessenger snackbars hold a 4s dismiss Timer — pumpAndSettle would
/// either hang on it or leave it pending at test end. Fixed pumps flush it.
Future<void> flushSnackbars(WidgetTester tester) async {
  for (var i = 0; i < 3; i++) {
    await tester.pump(const Duration(seconds: 5));
    await tester.pump(const Duration(seconds: 1));
  }
}

void main() {
  late InMemorySessionStore store;
  late FakeDioAdapter adapter;
  late PagespecService service;

  setUp(() async {
    store = InMemorySessionStore();
    adapter = FakeDioAdapter((options, _) => syncResult(<String, Object?>{}));
    final client = ApiClient.create(
      baseUrl: 'http://gm.test',
      sessionStore: store,
    );
    client.dio.httpClientAdapter = adapter;
    service = PagespecService(client: client);
    await store.save(
      const SessionData(
        token: 'jwt',
        gameId: 'demo',
        env: 'prod',
        serverUrl: 'http://gm.test',
      ),
    );
  });

  Future<void> pumpPage(WidgetTester tester, PageSpecModel spec) async {
    await tester.pumpWidget(
      MaterialApp(
        home: PublishedPageView(spec: spec, service: service),
      ),
    );
  }

  /// Installs a routing handler that captures each request body by path and
  /// serves per-binding results. Route values are factories (`() => response`)
  /// — a ResponseBody's body stream is single-subscription, so a shared
  /// instance across two requests (auto-load + refresh) stalls the second
  /// one forever and leaves dio's receive-timeout timer pending.
  Map<String, String> captureBodies(Map<String, Object? Function()> routes) {
    final bodies = <String, String>{};
    adapter.handler = (options, raw) {
      bodies[options.uri.path] = utf8.decode(raw ?? const <int>[]);
      final route = routes[options.uri.path];
      if (route == null) {
        return jsonResponse(404, <String, Object?>{'error': 'not_found'});
      }
      return route() as ResponseBody;
    };
    return bodies;
  }

  Map<String, Object?> decodedBody(Map<String, String> bodies, String path) {
    final body = bodies[path];
    if (body == null || body.isEmpty) fail('no request captured for $path');
    return jsonDecode(body) as Map<String, Object?>;
  }

  String bindingPath(String pageKey, String bindingId) =>
      '/api/v1/console/pages/$pageKey/bindings/$bindingId/execute';

  final listPath = bindingPath('player-manage', 'list');
  final detailPath = bindingPath('player-manage', 'detail');

  testWidgets('resource 页：加载列表 → 卡片/分页/请求体渲染', (tester) async {
    final bodies = captureBodies(<String, Object? Function()>{
      listPath: () => syncResult(<String, Object?>{
        'items': [playerRow()],
        'total': 2,
      }),
    });
    await pumpPage(tester, PageSpecModel.fromJson(loadFixture()));
    await tester.pumpAndSettle();

    // title + card main columns (the first 4).
    expect(find.text('玩家管理'), findsOneWidget);
    expect(find.textContaining('玩家 ID: p1'), findsOneWidget);
    expect(find.textContaining('昵称: 阿柴'), findsOneWidget);
    expect(find.textContaining('等级: 5'), findsOneWidget);
    // the remaining columns wrap to a second row (status enum maps to displayText).
    expect(find.textContaining('状态: 正常'), findsOneWidget);
    // action buttons + toolbar + filter area.
    expect(find.text('新建'), findsOneWidget);
    expect(find.text('详情'), findsOneWidget);
    expect(find.text('充值'), findsOneWidget);
    expect(find.text('邮件'), findsOneWidget);
    expect(find.text('编辑'), findsOneWidget);
    expect(find.text('封禁'), findsOneWidget);
    // pager (total=2, pageSize=10 = 1 page).
    expect(find.textContaining('第 1 / 1 页 · 共 2 条'), findsOneWidget);
    // wire: the auto-load query body carries only filter fields (default empty string) and pagination.
    final context =
        decodedBody(bodies, listPath)['context'] as Map<String, Object?>;
    expect(context['form'], <String, Object?>{
      'current': 1,
      'pageSize': 10, // pagination.defaultSize
      'nickname': '',
      'status': '',
    });
  });

  testWidgets('resource 页：改 spec 加列即渲染（PageStudio 改字段移动端可见）', (tester) async {
    final raw = loadFixture();
    final resource = Map<String, Object?>.from(raw['resource'] as Map);
    final listView = Map<String, Object?>.from(resource['listView'] as Map);
    final columns = [...listView['columns'] as List];
    columns.insert(0, <String, Object?>{
      'key': 'guildName',
      'title': {'zh-CN': '公会'},
      'dataType': 'string',
    });
    listView['columns'] = columns;
    resource['listView'] = listView;
    raw['resource'] = resource;
    raw['pageKey'] = 'player-manage-v2';

    captureBodies(<String, Object? Function()>{
      bindingPath('player-manage-v2', 'list'): () =>
          syncResult(<String, Object?>{
            'items': [playerRow(guild: '苍穹')],
            'total': 1,
          }),
    });
    await pumpPage(tester, PageSpecModel.fromJson(raw));
    await tester.pumpAndSettle();

    // rendering is fully driven by the published spec: new columns appear without touching mobile code.
    expect(find.textContaining('公会: 苍穹'), findsOneWidget);
  });

  testWidgets('未知页面类型与显式降级记账，不静默', (tester) async {
    // unknown type: explicit hint, zero rendered blocks.
    await pumpPage(
      tester,
      PageSpecModel.fromJson(<String, Object?>{
        'pageKey': 'm1',
        'type': 'mystery',
        'title': {'zh-CN': '神秘页'},
      }),
    );
    await tester.pump();
    expect(find.textContaining('页面类型 mystery 移动端未支持'), findsOneWidget);

    // composite (web-only canvas): the model layer synthesizes degradation accounting and renders the ledger.
    await tester.pumpWidget(const SizedBox.shrink());
    await pumpPage(
      tester,
      PageSpecModel.fromJson(<String, Object?>{
        'pageKey': 'c1',
        'type': 'composite',
        'title': {'zh-CN': '组合页'},
      }),
    );
    await tester.pump();
    expect(find.text('移动端未支持项（显式降级）'), findsOneWidget);
    expect(find.textContaining('composite 页面块画布'), findsOneWidget);
  });

  testWidgets('resource 页：详情底板取数 + 字段渲染 + 关闭', (tester) async {
    final bodies = captureBodies(<String, Object? Function()>{
      listPath: () => syncResult(<String, Object?>{
        'items': [playerRow()],
        'total': 1,
      }),
      detailPath: () => syncResult(<String, Object?>{
        'id': 'p1',
        'nickname': '阿柴',
        'level': 5,
        'vip': 1,
        'status': 'active',
        'balanceGold': 100,
        'lastLoginAt': '2026-12-01 10:00:00',
        'createdAt': '2026-01-01 09:00:00',
      }),
    });
    await pumpPage(tester, PageSpecModel.fromJson(loadFixture()));
    await tester.pumpAndSettle();

    await tester.tap(find.text('详情'));
    await tester.pumpAndSettle();

    // wire: the detail binding carries row context (only id survives selector projection).
    final context =
        decodedBody(bodies, detailPath)['context'] as Map<String, Object?>;
    expect(context['row'], <String, Object?>{'id': 'p1'});
    // detailView renders 8 fields (detailView.title on screen with the card value).
    expect(find.text('金币余额（金）'), findsOneWidget);
    expect(find.text('2026-01-01 09:00:00'), findsOneWidget);
    // deleteAction present = delete button visible.
    expect(find.text('删除'), findsOneWidget);

    await tester.tap(find.byIcon(Icons.close));
    await tester.pumpAndSettle();
    expect(find.text('金币余额（金）'), findsNothing);
  });

  testWidgets('resource 页：新建对话框 → create 绑定投影提交', (tester) async {
    final bodies = captureBodies(<String, Object? Function()>{
      listPath: () =>
          syncResult(<String, Object?>{'items': <Object?>[], 'total': 0}),
      bindingPath('player-manage', 'create'): () =>
          syncResult(<String, Object?>{'id': 'p2'}),
    });
    await pumpPage(tester, PageSpecModel.fromJson(loadFixture()));
    await tester.pumpAndSettle();

    await tester.tap(find.text('新建'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byKey(const ValueKey('field-nickname')), '新玩家');
    await tester.enterText(find.byKey(const ValueKey('field-level')), '3');
    await tester.enterText(find.byKey(const ValueKey('field-vip')), '1');
    await tester.tap(
      find.descendant(of: find.byType(AlertDialog), matching: find.text('提交')),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    // wire: createForm values go out through selector projection.
    final context =
        decodedBody(bodies, bindingPath('player-manage', 'create'))['context']
            as Map<String, Object?>;
    expect(context['form'], <String, Object?>{
      'nickname': '新玩家',
      'level': 3,
      'vip': 1,
    });
    expect(find.textContaining('创建成功'), findsOneWidget);
    // after success the list is refreshed (second list POST).
    expect(decodedBody(bodies, listPath)['context'], isNotNull);

    await flushSnackbars(tester);
  });

  testWidgets('resource 页：编辑行动作路由到 updateForm（row + form 同发）', (tester) async {
    final bodies = captureBodies(<String, Object? Function()>{
      listPath: () => syncResult(<String, Object?>{
        'items': [playerRow()],
        'total': 1,
      }),
      bindingPath('player-manage', 'update'): () =>
          syncResult(<String, Object?>{'ok': true}),
    });
    await pumpPage(tester, PageSpecModel.fromJson(loadFixture()));
    await tester.pumpAndSettle();

    await tester.tap(find.text('编辑'));
    await tester.pumpAndSettle();
    // edit has no own form, routed to resource.updateForm (same rule as web).
    await tester.enterText(find.byKey(const ValueKey('field-nickname')), '改名');
    await tester.tap(
      find.descendant(of: find.byType(AlertDialog), matching: find.text('提交')),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    final context =
        decodedBody(bodies, bindingPath('player-manage', 'update'))['context']
            as Map<String, Object?>;
    expect(context['row'], <String, Object?>{'id': 'p1'});
    expect(context['form'], containsPair('nickname', '改名'));
    expect(find.textContaining('编辑 完成'), findsOneWidget);

    await flushSnackbars(tester);
  });

  testWidgets('resource 页：勾选 → 批量解封按 selection 投影出网', (tester) async {
    final bodies = captureBodies(<String, Object? Function()>{
      listPath: () => syncResult(<String, Object?>{
        'items': [playerRow()],
        'total': 1,
      }),
      bindingPath('player-manage', 'action.batchUnban'): () =>
          syncResult(<String, Object?>{'ok': true}),
    });
    await pumpPage(tester, PageSpecModel.fromJson(loadFixture()));
    await tester.pumpAndSettle();

    await tester.tap(find.byType(Checkbox).first);
    await tester.pump();
    expect(find.textContaining('已选 1 项'), findsOneWidget);

    await tester.tap(find.text('批量解封'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    final context =
        decodedBody(
              bodies,
              bindingPath('player-manage', 'action.batchUnban'),
            )['context']
            as Map<String, Object?>;
    // selection projects by /id (row-by-row response).
    expect(context['selection'], <Object?>[
      <String, Object?>{'id': 'p1'},
    ]);
    expect(find.textContaining('批量解封 完成（1 项）'), findsOneWidget);

    await flushSnackbars(tester);
  });

  testWidgets('task 页：提交 → 轮询状态 → 取消 → 终态 → 结果绑定', (tester) async {
    const pageKey = 'job-page';
    final statusData = <Map<String, Object?>>[
      <String, Object?>{'status': 'running', 'progress': 40},
      <String, Object?>{'status': 'success', 'progress': 100},
    ];
    final bodies = captureBodies(<String, Object? Function()>{
      bindingPath(pageKey, 'submit'): () => jsonResponse(200, <String, Object?>{
        'result': <String, Object?>{'kind': 'task', 'taskId': 't-9'},
      }),
      bindingPath(pageKey, 'status'): () => syncResult(statusData.removeAt(0)),
      bindingPath(pageKey, 'result'): () =>
          syncResult(<String, Object?>{'files': 3}),
      bindingPath(pageKey, 'cancel'): () =>
          syncResult(<String, Object?>{'ok': true}),
    });
    final spec = PageSpecModel.fromJson(<String, Object?>{
      'pageKey': pageKey,
      'type': 'task',
      'title': {'zh-CN': '补发任务'},
      'task': {
        'form': {
          'jsonSchema': {
            'type': 'object',
            'properties': {
              'count': {'type': 'integer', 'title': '数量'},
            },
            'required': ['count'],
          },
        },
        'taskView': {
          'taskIdStateKey': 'jobId',
          'statusBindingId': 'status',
          'resultBindingId': 'result',
          'cancelBindingId': 'cancel',
          'showProgress': true,
          'cancelable': true,
        },
        'resultView': {
          'fields': [
            {
              'key': 'files',
              'title': {'zh-CN': '产出文件数'},
            },
          ],
        },
      },
      'bindings': [
        {
          'id': 'submit',
          'functionId': 'job.start',
          'usage': 'task',
          'selectors': {
            'input': {
              'assignments': [
                {
                  'target': '/count',
                  'source': {'kind': 'form', 'path': '/count'},
                },
              ],
            },
          },
        },
        // generator default shape (page_state without path): same as generator_task.go.
        // the client projection skips page_state entries without path per web parity (taskId stays off the wire,
        // the server resolves state from its own task ledger) - see the projection cases in pagespec_runtime_test.
        {
          'id': 'status',
          'functionId': 'job.status',
          'usage': 'task_status',
          'selectors': {
            'input': {
              'assignments': [
                {
                  'target': '/jobId',
                  'source': {'kind': 'page_state', 'key': 'jobId', 'path': ''},
                },
              ],
            },
          },
        },
        {
          'id': 'result',
          'functionId': 'job.result',
          'usage': 'task_result',
          'selectors': {
            'input': {
              'assignments': [
                {
                  'target': '/jobId',
                  'source': {'kind': 'page_state', 'key': 'jobId', 'path': ''},
                },
              ],
            },
          },
        },
        {
          'id': 'cancel',
          'functionId': 'job.cancel',
          'usage': 'task_cancel',
          'selectors': {
            'input': {
              'assignments': [
                {
                  'target': '/jobId',
                  'source': {'kind': 'page_state', 'key': 'jobId', 'path': ''},
                },
              ],
            },
          },
        },
      ],
    });
    await pumpPage(tester, spec);
    await tester.pump();
    expect(find.text('补发任务'), findsOneWidget);

    await tester.enterText(find.byKey(const ValueKey('field-count')), '5');
    // when task.form exists the button text comes from presentation.submitText (default "Submit").
    await tester.tap(find.text('提交'));
    // a task result shows no snackbar, but the polling Timer starts at once - avoid pumpAndSettle.
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 100));
    await tester.pump(const Duration(milliseconds: 100));

    // task card + progress bar (first poll running/40).
    expect(find.text('任务 t-9'), findsOneWidget);
    expect(find.textContaining('状态：running'), findsOneWidget);
    expect(find.byType(LinearProgressIndicator), findsOneWidget);
    // wire: the pageState bucket carries taskId in the request, but page_state assignments without path
    // are skipped by client projection (web parity) = the out-going context is empty.
    final pollContext =
        decodedBody(bodies, bindingPath(pageKey, 'status'))['context']
            as Map<String, Object?>;
    expect(pollContext, <String, Object?>{});

    // cancellable while polling.
    await tester.tap(find.text('取消任务'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    final cancelContext =
        decodedBody(bodies, bindingPath(pageKey, 'cancel'))['context']
            as Map<String, Object?>;
    expect(cancelContext, <String, Object?>{});

    // the 3s poll hits success = terminal state, and the result binding follows up.
    await tester.pump(const Duration(seconds: 3));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 100));

    expect(find.textContaining('状态：success'), findsOneWidget);
    expect(find.textContaining('产出文件数'), findsOneWidget);
    final resultContext =
        decodedBody(bodies, bindingPath(pageKey, 'result'))['context']
            as Map<String, Object?>;
    expect(resultContext, <String, Object?>{});

    await flushSnackbars(tester);
  });

  testWidgets('report 页：图表降级记账 + 查询 → dataset 数据表（percent 格式）', (tester) async {
    const pageKey = 'report-page';
    final bodies = captureBodies(<String, Object? Function()>{
      bindingPath(pageKey, 'query'): () => syncResult(<String, Object?>{
        'rows': [
          <String, Object?>{'day': '12-01', 'rate': 0.35},
          <String, Object?>{'day': '12-02', 'rate': 0.5},
        ],
      }),
    });
    final spec = PageSpecModel.fromJson(<String, Object?>{
      'pageKey': pageKey,
      'type': 'report',
      'title': {'zh-CN': '充值日报'},
      'report': {
        'queryForm': {
          'jsonSchema': {
            'type': 'object',
            'properties': {
              'days': {'type': 'integer', 'title': '最近天数'},
            },
          },
        },
        'dataset': {
          'dimensions': [
            {
              'key': 'day',
              'title': {'zh-CN': '日期'},
            },
          ],
          'metrics': [
            {
              'key': 'rate',
              'title': {'zh-CN': '充值率'},
              'format': 'percent',
            },
          ],
        },
        'charts': [
          {'type': 'line'},
          {'type': 'bar'},
        ],
      },
      'bindings': [
        {
          'id': 'query',
          'functionId': 'report.daily',
          'usage': 'report',
          'execution': {'mode': 'sync'},
          'selectors': {
            'input': {
              'assignments': [
                {
                  'target': '/days',
                  'source': {'kind': 'form', 'path': '/days'},
                },
              ],
            },
            'output': [
              {'stateKey': 'dataset', 'source': '/rows', 'shape': 'collection'},
            ],
          },
        },
      ],
    });
    await pumpPage(tester, spec);
    await tester.pump();

    // chart type explicitly degraded (not silently).
    expect(find.textContaining('图表（line/bar）移动端未支持'), findsOneWidget);

    await tester.enterText(find.byKey(const ValueKey('field-days')), '7');
    await tester.tap(find.text('查询'));
    await tester.pumpAndSettle();

    final context =
        decodedBody(bodies, bindingPath(pageKey, 'query'))['context']
            as Map<String, Object?>;
    expect(context['form'], <String, Object?>{'days': 7});
    // data table: dimension x metric columns, percent formatted with x100.
    expect(find.text('日期'), findsOneWidget);
    expect(find.text('充值率'), findsOneWidget);
    expect(find.text('12-01'), findsOneWidget);
    expect(find.text('35.0%'), findsOneWidget);
    expect(find.text('50.0%'), findsOneWidget);
  });

  testWidgets('operation 页：表单 → 确认框 → 提交 → 结果视图', (tester) async {
    const pageKey = 'op-page';
    final bodies = captureBodies(<String, Object? Function()>{
      bindingPath(pageKey, 'publish'): () =>
          syncResult(<String, Object?>{'reach': 4200}),
    });
    final spec = PageSpecModel.fromJson(<String, Object?>{
      'pageKey': pageKey,
      'type': 'operation',
      'title': {'zh-CN': '全服公告'},
      'operation': {
        'form': {
          'jsonSchema': {
            'type': 'object',
            'properties': {
              'content': {'type': 'string', 'title': '公告内容'},
            },
            'required': ['content'],
          },
        },
        'confirm': {
          'title': {'zh-CN': '确认发布'},
          'description': {'zh-CN': '将向全服玩家推送'},
        },
        'resultView': {
          'successMessage': {'zh-CN': '公告已发布'},
          'fields': [
            {
              'key': 'reach',
              'title': {'zh-CN': '触达人数'},
            },
          ],
        },
      },
      'bindings': [
        {
          'id': 'publish',
          'functionId': 'notice.publish',
          'usage': 'action',
          'execution': {'mode': 'sync'},
          'selectors': {
            'input': {
              'assignments': [
                {
                  'target': '/content',
                  'source': {'kind': 'form', 'path': '/content'},
                },
              ],
            },
            'output': [
              {'stateKey': 'result', 'source': '', 'shape': 'object'},
            ],
          },
        },
      ],
    });
    await pumpPage(tester, spec);
    await tester.pump();

    await tester.enterText(find.byKey(const ValueKey('field-content')), '维护公告');
    // the page submit button and the dialog submit button share one copy - take the one inside the dialog.
    await tester.tap(find.text('提交').first);
    await tester.pumpAndSettle();

    // confirm dialog (operation.confirm).
    expect(find.text('确认发布'), findsOneWidget);
    expect(find.text('将向全服玩家推送'), findsOneWidget);
    await tester.tap(find.text('确认'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    final context =
        decodedBody(bodies, bindingPath(pageKey, 'publish'))['context']
            as Map<String, Object?>;
    expect(context['form'], <String, Object?>{'content': '维护公告'});
    // success copy in two places: snackbar + the green successMessage in resultView.
    expect(find.textContaining('公告已发布'), findsNWidgets(2));
    // resultView renders into the state key (result <- the whole data).
    expect(find.textContaining('触达人数: 4200'), findsOneWidget);

    await flushSnackbars(tester);
  });
}
