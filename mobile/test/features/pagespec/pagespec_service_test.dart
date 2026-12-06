/// PagespecService tests over the FakeDioAdapter: console endpoint paths,
/// Idempotency-Key lifecycle (reuse on retry / release on sync), context
/// projection on the wire, scoped headers, and replay passthrough.
library;

import 'package:croupier_mobile/core/api/api_client.dart';
import 'package:croupier_mobile/core/api/api_error.dart';
import 'package:croupier_mobile/core/storage/session_store.dart';
import 'package:croupier_mobile/features/pagespec/pagespec_model.dart';
import 'package:croupier_mobile/features/pagespec/pagespec_service.dart';
import 'package:flutter_test/flutter_test.dart';

import '../../helpers/fake_dio_adapter.dart';

PageSpecModel resourceSpec() {
  return PageSpecModel.fromJson({
    'pageKey': 'p1',
    'type': 'resource',
    'bindings': [
      {
        'id': 'list',
        'functionId': 'player.list',
        'usage': 'query',
        'execution': {'mode': 'sync'},
        'selectors': {
          'input': {
            'assignments': [
              {
                'target': '/current',
                'source': {'kind': 'form', 'path': '/current'},
              },
              {
                'target': '/pageSize',
                'source': {'kind': 'form', 'path': '/pageSize'},
              },
              {
                'target': '/secret',
                'source': {'kind': 'form', 'path': '/unused'},
              },
            ],
          },
          'output': [
            {'stateKey': 'items', 'source': '/items', 'shape': 'collection'},
            {'stateKey': 'total', 'source': '/total', 'shape': 'scalar'},
          ],
        },
      },
      {
        'id': 'action.ban',
        'functionId': 'player.ban',
        'usage': 'action',
        'selectors': {
          'input': {
            'assignments': [
              {
                'target': '/playerId',
                'source': {'kind': 'row', 'path': '/id'},
              },
              {
                'target': '/reason',
                'source': {'kind': 'form', 'path': '/reason'},
              },
            ],
          },
        },
      },
      {
        'id': 'job.start',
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
    ],
  });
}

const _okSync = {
  'result': {
    'kind': 'sync',
    'requestId': 'r1',
    'data': {'items': [], 'total': 0},
  },
};

void main() {
  late InMemorySessionStore store;
  late FakeDioAdapter adapter;
  late ApiClient client;
  late PagespecService service;

  setUp(() {
    store = InMemorySessionStore();
    adapter = FakeDioAdapter((options, _) => jsonResponse(200, _okSync));
    client = ApiClient.create(baseUrl: 'http://gm.test', sessionStore: store);
    client.dio.httpClientAdapter = adapter;
    service = PagespecService(client: client);
  });

  test('listPages：路径/解析/按 order 排序/空 pageKey 跳过', () async {
    adapter.handler = (options, _) => jsonResponse(200, {
      'items': [
        {
          'pageKey': 'b',
          'type': 'report',
          'title': {'zh-CN': 'B'},
          'order': 2,
        },
        {
          'pageKey': 'a',
          'type': 'resource',
          'title': {'zh-CN': 'A'},
          'order': 1,
        },
        {
          'type': 'resource',
          'title': {'zh-CN': '无 key'},
          'order': 0,
        },
      ],
    });
    final pages = await service.listPages();
    expect(adapter.lastRequest?.method, 'GET');
    expect(adapter.lastRequest?.uri.path, '/api/v1/console/pages');
    expect(pages.map((p) => p.pageKey).toList(), ['a', 'b']);
  });

  test('fetchPage：路径与 {page} 解析；缺 page 报 StateError', () async {
    adapter.handler = (options, _) => jsonResponse(200, {
      'page': {'pageKey': 'p1', 'type': 'resource', 'bindings': []},
    });
    final spec = await service.fetchPage('p1');
    expect(adapter.lastRequest?.uri.path, '/api/v1/console/pages/p1');
    expect(spec.pageKey, 'p1');

    adapter.handler = (options, _) => jsonResponse(200, {'error': 'not_found'});
    expect(() => service.fetchPage('p1'), throwsStateError);
  });

  test('executeBinding：POST 路径 + body 只含投影后的 context', () async {
    await store.save(
      const SessionData(
        token: 'jwt',
        gameId: 'demo',
        env: 'prod',
        serverUrl: 'http://gm.test',
      ),
    );
    final spec = resourceSpec();
    await service.executeBinding(
      pageKey: spec.pageKey,
      bindingId: 'list',
      binding: spec.binding('list'),
      context: {
        'form': {'current': 1, 'pageSize': 10, 'secret': 'leak'},
      },
    );
    expect(adapter.lastRequest?.method, 'POST');
    expect(
      adapter.lastRequest?.uri.path,
      '/api/v1/console/pages/p1/bindings/list/execute',
    );
    // the scoped header is injected by the interceptor (the console prefix is in the scoped list).
    expect(adapter.lastRequest?.headers['X-Game-ID'], 'demo');
    expect(adapter.lastRequest?.headers['X-Env'], 'prod');
    final body = adapter.lastBody!;
    expect(body, contains('"current":1'));
    expect(body, contains('"pageSize":10'));
    // fields not referenced by the selector stay off the wire (secret is not in the payload).
    expect(body, isNot(contains('secret')));
    // the Idempotency-Key header rides on the request.
    expect(
      adapter.lastRequest?.headers['Idempotency-Key'],
      startsWith('page-exec-'),
    );
  });

  test('幂等键：sync 结果释放，重试拿新 key；task 结果保留复用', () async {
    final spec = resourceSpec();
    await service.executeBinding(
      pageKey: 'p1',
      bindingId: 'list',
      binding: spec.binding('list'),
      context: {
        'form': {'current': 1, 'pageSize': 10},
      },
    );
    final afterSync = adapter.lastRequest?.headers['Idempotency-Key'];
    expect(afterSync, startsWith('page-exec-'));

    // sync success = release; a repeat on the same scope = new intent = new key.
    await service.executeBinding(
      pageKey: 'p1',
      bindingId: 'list',
      binding: spec.binding('list'),
      context: {
        'form': {'current': 1, 'pageSize': 10},
      },
    );
    final afterSync2 = adapter.lastRequest?.headers['Idempotency-Key'];
    expect(afterSync2, isNot(afterSync));

    // task result = no release; a retry with identical content reuses the same key.
    adapter.handler = (options, _) => jsonResponse(200, {
      'result': {'kind': 'task', 'taskId': 't-1'},
    });
    await service.executeBinding(
      pageKey: 'p1',
      bindingId: 'job.start',
      binding: spec.binding('job.start'),
      context: {
        'form': {'count': 3},
      },
    );
    final taskKey1 = adapter.lastRequest?.headers['Idempotency-Key'];
    await service.executeBinding(
      pageKey: 'p1',
      bindingId: 'job.start',
      binding: spec.binding('job.start'),
      context: {
        'form': {'count': 3},
      },
    );
    expect(adapter.lastRequest?.headers['Idempotency-Key'], taskKey1);
    // different content = different intent = new key.
    await service.executeBinding(
      pageKey: 'p1',
      bindingId: 'job.start',
      binding: spec.binding('job.start'),
      context: {
        'form': {'count': 4},
      },
    );
    expect(adapter.lastRequest?.headers['Idempotency-Key'], isNot(taskKey1));
  });

  test('replayed 标记透传', () async {
    adapter.handler = (options, _) => jsonResponse(200, {
      'result': {'kind': 'sync', 'requestId': 'r2', 'data': {}},
      'replayed': true,
    });
    final spec = resourceSpec();
    final result = await service.executeBinding(
      pageKey: 'p1',
      bindingId: 'list',
      binding: spec.binding('list'),
    );
    expect(result.replayed, isTrue);
  });

  test('空 result 体：StateError（意图键保留给重试）', () async {
    adapter.handler = (options, _) => jsonResponse(200, <String, Object?>{});
    final spec = resourceSpec();
    expect(
      () => service.executeBinding(
        pageKey: 'p1',
        bindingId: 'list',
        binding: spec.binding('list'),
      ),
      throwsStateError,
    );
  });

  test('HTTP 500 归一为 ApiError 上抛', () async {
    adapter.handler = (options, _) =>
        jsonResponse(500, {'error': 'internal', 'message': '炸了'});
    final spec = resourceSpec();
    try {
      await service.executeBinding(
        pageKey: 'p1',
        bindingId: 'list',
        binding: spec.binding('list'),
      );
      fail('should throw');
    } on ApiError catch (e) {
      expect(e.status, 500);
      expect(e.code, 'internal');
      expect(e.message, '炸了');
    }
  });
}
