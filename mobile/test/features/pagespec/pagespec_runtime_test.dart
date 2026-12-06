/// Page-binding runtime tests: JSON Pointer select/project, context
/// projection (web-parity cases from web runtime.test.ts), output patches,
/// and the execution idempotency intent cache.
library;

import 'package:croupier_mobile/features/pagespec/pagespec_model.dart';
import 'package:croupier_mobile/features/pagespec/pagespec_runtime.dart';
import 'package:flutter_test/flutter_test.dart';

PageBindingModel bindingWith(Map<String, Object?> json) =>
    PageBindingModel.fromJson(json)!;

void main() {
  group('selectByPointer', () {
    test('空指针 = 根；嵌套 map / 数组下标', () {
      final root = <String, Object?>{
        'a': {
          'b': [
            10,
            {'c': 'x'},
          ],
        },
      };
      expect(selectByPointer(root, '').found, isTrue);
      expect(selectByPointer(root, '').value, same(root));
      expect(selectByPointer(root, '/a').value, isMap);
      expect(selectByPointer(root, '/a/b/0').value, 10);
      expect(selectByPointer(root, '/a/b/1/c').value, 'x');
    });

    test('~0 / ~1 转义与缺失路径', () {
      final root = <String, Object?>{
        'a/b': {'c~d': 1},
      };
      expect(selectByPointer(root, '/a~1b/c~0d').value, 1);
      expect(selectByPointer(root, '/missing').found, isFalse);
      expect(selectByPointer(root, '/a/b/9').found, isFalse);
      expect(selectByPointer(root, 'no-slash').found, isFalse);
    });
  });

  group('projectValueAtPointer', () {
    test('沿指针路径回包（服务器 selector 按源路径读取）', () {
      expect(projectValueAtPointer({'v': 1}, '/v'), {'v': 1});
      expect(
        projectValueAtPointer({
          'a': {
            'b': {'c': 7},
          },
        }, '/a/b/c'),
        {
          'a': {
            'b': {'c': 7},
          },
        },
      );
      // a missing path = null (the caller skips that assignment).
      expect(projectValueAtPointer({'a': 1}, '/missing'), isNull);
      // falsy values must be kept (web parity: 0 / false / '' is not missing).
      expect(projectValueAtPointer({'n': 0}, '/n'), {'n': 0});
      expect(projectValueAtPointer({'f': false}, '/f'), {'f': false});
    });
  });

  group('projectBindingContext', () {
    test('assignments 缺失（Go nil-slice 序列化）→ 空 context', () {
      final binding = bindingWith({
        'id': 'b',
        'functionId': 'f',
        'selectors': {'input': <String, Object?>{}},
      });
      expect(
        projectBindingContext(binding, {
          'form': {'a': 1},
        }),
        isEmpty,
      );
      expect(
        projectBindingContext(null, {
          'form': {'a': 1},
        }),
        isEmpty,
      );
    });

    test('form/row 投影：只保留 selector 引用字段，按源路径回包', () {
      final binding = bindingWith({
        'id': 'b',
        'functionId': 'f',
        'selectors': {
          'input': {
            'assignments': [
              {
                'target': '/current',
                'source': {'kind': 'form', 'path': '/current'},
              },
              {
                'target': '/nickname',
                'source': {'kind': 'form', 'path': '/nickname'},
              },
              {
                'target': '/id',
                'source': {'kind': 'row', 'path': '/id'},
              },
            ],
          },
        },
      });
      final projected = projectBindingContext(binding, {
        'form': {'current': 1, 'pageSize': 20, 'nickname': 'x', 'hidden': 'y'},
        'row': {'id': 'p1', 'nickname': 'masked'},
      });
      expect(projected, {
        'form': {'current': 1, 'nickname': 'x'},
        'row': {'id': 'p1'},
      });
    });

    test('page_state 投影：按 sourceKey 取桶；空路径 assignment 客户端跳过（web parity）', () {
      final binding = bindingWith({
        'id': 'b',
        'functionId': 'f',
        'selectors': {
          'input': {
            'assignments': [
              // generator default shape (no path): the web client !source.path skips it directly,
              // no pageState goes out - mobile matches web behavior.
              {
                'target': '/taskId',
                'source': {'kind': 'page_state', 'key': 'taskId', 'path': ''},
              },
              // the editor explicit link form (page_state + full path).
              {
                'target': '/since',
                'source': {
                  'kind': 'page_state',
                  'key': 'window',
                  'path': '/since',
                },
              },
            ],
          },
        },
      });
      final projected = projectBindingContext(binding, {
        'pageState': {
          'taskId': 't-9',
          'window': {'since': 'd1', 'until': 'd2'},
        },
      });
      expect(projected, {
        'pageState': {
          'window': {'since': 'd1'},
        },
      });
    });

    test('selection 投影：每行沿源路径回包', () {
      final binding = bindingWith({
        'id': 'b',
        'functionId': 'f',
        'selectors': {
          'input': {
            'assignments': [
              {
                'target': '/playerIds',
                'source': {'kind': 'selection', 'path': '/id'},
              },
            ],
          },
        },
      });
      final projected = projectBindingContext(binding, {
        'selection': [
          {'id': 'a', 'x': 1},
          {'id': 'b', 'x': 2},
        ],
      });
      expect(projected, {
        'selection': [
          {'id': 'a'},
          {'id': 'b'},
        ],
      });
    });

    test('literal 与未知 source kind 跳过；显式 null 命中即保留（web parity）', () {
      final binding = bindingWith({
        'id': 'b',
        'functionId': 'f',
        'selectors': {
          'input': {
            'assignments': [
              {
                'target': '/k',
                'source': {'kind': 'literal', 'value': 'v', 'path': '/k'},
              },
              {
                'target': '/x',
                'source': {'kind': 'mystery', 'path': '/x'},
              },
              {
                'target': '/y',
                'source': {'kind': 'form', 'path': '/y'},
              },
            ],
          },
        },
      });
      final projected = projectBindingContext(binding, {
        'form': <String, Object?>{'y': null, 'z': 1},
      });
      // /y hits (value explicitly null): null is not missing, per web `value !== undefined`
      // kept after the semantic wrapper; literal / unknown kinds are skipped.
      expect(projected, {
        'form': {'y': null},
      });
    });

    test('selection 非数组脏值：整体赋值不逐行映射（web parity）', () {
      final binding = bindingWith({
        'id': 'b',
        'functionId': 'f',
        'selectors': {
          'input': {
            'assignments': [
              {
                'target': '/id',
                'source': {'kind': 'selection', 'path': '/id'},
              },
            ],
          },
        },
      });
      final projected = projectBindingContext(binding, {
        'selection': {'id': 's-1'},
      });
      expect(projected, {
        'selection': {'id': 's-1'},
      });
    });
  });

  group('outputPatchFromResult', () {
    test('items/total 形态', () {
      final binding = bindingWith({
        'id': 'list',
        'functionId': 'f',
        'selectors': {
          'output': [
            {'stateKey': 'items', 'source': '/items', 'shape': 'collection'},
            {'stateKey': 'total', 'source': '/total', 'shape': 'scalar'},
          ],
        },
      });
      final patch = outputPatchFromResult(binding, {
        'items': [1, 2],
        'total': 2,
      });
      expect(patch, {
        'items': [1, 2],
        'total': 2,
      });
    });

    test('空 source 指针 = 整个结果；缺失 source 跳过', () {
      final binding = bindingWith({
        'id': 'd',
        'functionId': 'f',
        'selectors': {
          'output': [
            {'stateKey': 'detail', 'source': '', 'shape': 'object'},
            {'stateKey': 'ghost', 'source': '/nope', 'shape': 'scalar'},
          ],
        },
      });
      final data = {'id': 'p1', 'nickname': 'n'};
      expect(outputPatchFromResult(binding, data), {'detail': data});
    });

    test('无 assignments 或 null 数据 → 空补丁', () {
      final binding = bindingWith({'id': 'x', 'functionId': 'f'});
      expect(outputPatchFromResult(binding, {'a': 1}), isEmpty);
      expect(outputPatchFromResult(null, {'a': 1}), isEmpty);
    });
  });

  group('ExecuteIdempotency', () {
    test('同 scope 重复 acquire 复用同 key；release 后换新 key', () {
      final cache = ExecuteIdempotency();
      final k1 = cache.acquire('scope-a');
      expect(cache.acquire('scope-a'), k1);
      cache.release('scope-a');
      expect(cache.acquire('scope-a'), isNot(k1));
    });

    test('不同 scope 不同 key；scopeKey 区分 page/binding/context', () {
      expect(
        ExecuteIdempotency.scopeKey('p1', 'b1', {
          'form': {'a': 1},
        }),
        isNot(
          ExecuteIdempotency.scopeKey('p1', 'b2', {
            'form': {'a': 1},
          }),
        ),
      );
      expect(
        ExecuteIdempotency.scopeKey('p1', 'b1', {
          'form': {'a': 1},
        }),
        isNot(
          ExecuteIdempotency.scopeKey('p1', 'b1', {
            'form': {'a': 2},
          }),
        ),
      );
      expect(
        ExecuteIdempotency.scopeKey('p1', 'b1', {
          'form': {'a': 1},
        }),
        isNot(
          ExecuteIdempotency.scopeKey('p2', 'b1', {
            'form': {'a': 1},
          }),
        ),
      );
      // same content = same scope (byte-identical intent).
      expect(
        ExecuteIdempotency.scopeKey('p1', 'b1', {
          'form': {'a': 1},
        }),
        ExecuteIdempotency.scopeKey('p1', 'b1', {
          'form': {'a': 1},
        }),
      );
    });

    test('TTL 过期换新 key', () {
      var now = DateTime(2026, 12, 5, 12);
      final cache = ExecuteIdempotency(now: () => now);
      final k1 = cache.acquire('scope');
      now = now.add(ExecuteIdempotency.ttl + const Duration(seconds: 1));
      expect(cache.acquire('scope'), isNot(k1));
    });

    test('TTL 内复用（含边界前 1 秒）', () {
      var now = DateTime(2026, 12, 5, 12);
      final cache = ExecuteIdempotency(now: () => now);
      final k1 = cache.acquire('scope');
      now = now.add(ExecuteIdempotency.ttl - const Duration(seconds: 1));
      expect(cache.acquire('scope'), k1);
    });

    test('容量上限：插入序最旧被逐出', () {
      final cache = ExecuteIdempotency();
      final s0Key = cache.acquire('s0');
      final s1Key = cache.acquire('s1');
      for (var i = 2; i < ExecuteIdempotency.cacheLimit; i++) {
        cache.acquire('s$i');
      }
      // the cacheLimit+1 entry: the oldest s0 is evicted (insertion order).
      final extra = cache.acquire('extra');
      // scopes not evicted keep reusing the same key.
      expect(cache.acquire('extra'), extra);
      expect(cache.acquire('s1'), s1Key);
      // an evicted s0 acquires a fresh key on re-acquire.
      expect(cache.acquire('s0'), isNot(s0Key));
    });
  });
}
