/// Page-binding execution runtime — a faithful port of the web PageRenderer
/// runtime (`web/src/components/PageRenderer/runtime.ts`) plus the execution
/// idempotency-key cache (`web/src/services/executeIdempotency.ts`).
///
/// The server builds the function payload from the published selectors; the
/// client sends only the execution context (form/row/selection/detail/
/// pageState) — projected through the binding's input assignments so
/// selector-unreferenced fields never leave the device.
library;

import 'dart:convert';

import 'pagespec_model.dart';

/// Page state: the named result buckets output assignments write into.
typedef PageState = Map<String, Object?>;

class PointerSelection {
  const PointerSelection(this.found, this.value);

  final bool found;
  final Object? value;
}

/// RFC 6901 JSON Pointer lookup with `~0`/`~1` unescaping and array indices.
PointerSelection selectByPointer(Object? root, String pointer) {
  if (pointer.isEmpty) {
    return PointerSelection(true, root);
  }
  if (!pointer.startsWith('/')) {
    return const PointerSelection(false, null);
  }
  final tokens = pointer
      .substring(1)
      .split('/')
      .map((token) => token.replaceAll('~1', '/').replaceAll('~0', '~'))
      .toList(growable: false);
  Object? current = root;
  for (final token in tokens) {
    if (current is List<Object?>) {
      final index = int.tryParse(token);
      if (index == null || index < 0 || index >= current.length) {
        return const PointerSelection(false, null);
      }
      current = current[index];
      continue;
    }
    if (current is Map<Object?, Object?>) {
      final map = Map<String, Object?>.from(current);
      if (!map.containsKey(token)) {
        return const PointerSelection(false, null);
      }
      current = map[token];
      continue;
    }
    return const PointerSelection(false, null);
  }
  return PointerSelection(true, current);
}

/// Selects [pointer] out of [value] and wraps the result back into nested
/// objects along the pointer path — the projection shape the server's
/// selector builder expects (`{a: {b: v}}` for pointer `/a/b`).
Object? projectValueAtPointer(Object? value, String pointer) {
  final selected = selectByPointer(value, pointer);
  if (!selected.found) return null;
  if (pointer.isEmpty) return selected.value;
  final tokens = pointer
      .substring(1)
      .split('/')
      .map((token) => token.replaceAll('~1', '/').replaceAll('~0', '~'))
      .toList(growable: false);
  Object? projected = selected.value;
  for (var i = tokens.length - 1; i >= 0; i--) {
    projected = <String, Object?>{tokens[i]: projected};
  }
  return projected;
}

bool _isRecord(Object? value) =>
    value != null && value is Map && value is! List;

Object? _mergeProjectedValue(Object? current, Object? next) {
  if (!_isRecord(current) || !_isRecord(next)) return next;
  final merged = Map<String, Object?>.from(current as Map);
  (next as Map).forEach((key, value) {
    merged['$key'] = _mergeProjectedValue(merged['$key'], value);
  });
  return merged;
}

/// Restricts the outgoing context to the fields the published selector
/// references (port of web `projectBindingContext`). Assignments may be empty
/// (Go nil-slice serialization) — that projects to an empty context instead
/// of throwing.
Map<String, Object?> projectBindingContext(
  PageBindingModel? binding,
  Map<String, Object?> context,
) {
  final assignments = binding?.inputAssignments ?? const [];
  if (assignments.isEmpty) return const {};
  final projected = <String, Object?>{};
  void assign(String kind, Object? value) {
    final existing = projected[kind];
    projected[kind] = existing == null
        ? value
        : _mergeProjectedValue(existing, value);
  }

  for (final assignment in assignments) {
    final source = assignment.sourceKind;
    if (source == 'literal' || assignment.sourcePath.isEmpty) continue;
    if (source == 'page_state') {
      final key = assignment.sourceKey;
      final stateValue = (context['pageState'] as Map?)?[key];
      if (stateValue == null) continue;
      final value = projectValueAtPointer(stateValue, assignment.sourcePath);
      if (value != null) {
        final bucket = projected['pageState'];
        projected['pageState'] = _mergeProjectedValue(
          bucket ?? <String, Object?>{},
          <String, Object?>{key: value},
        );
      }
      continue;
    }
    if (source == 'selection') {
      final rows = context['selection'];
      if (rows is List) {
        final values = <Object?>[];
        for (final row in rows) {
          final value = projectValueAtPointer(row, assignment.sourcePath);
          if (value != null) values.add(value);
        }
        final existing = projected['selection'];
        projected['selection'] = existing is List
            ? [
                for (var i = 0; i < values.length; i++)
                  i < existing.length
                      ? _mergeProjectedValue(existing[i], values[i])
                      : values[i],
              ]
            : values;
        continue;
      }
      // Non-array selection (dirty shape): fall through to the generic
      // assignment branch — web parity (runtime.test.ts): the whole value is
      // assigned instead of row-mapped.
    }
    if (source != 'form' &&
        source != 'row' &&
        source != 'detail' &&
        source != 'selection') {
      continue;
    }
    final sourceValue = context[source];
    if (sourceValue == null) continue;
    final value = projectValueAtPointer(sourceValue, assignment.sourcePath);
    if (value != null) assign(source, value);
  }
  return projected;
}

/// Applies the binding's output assignments to an execution result's data,
/// producing a page-state patch (port of web `outputPatchFromResult`).
PageState outputPatchFromResult(PageBindingModel? binding, Object? resultData) {
  final assignments = binding?.outputAssignments ?? const [];
  if (assignments.isEmpty || resultData == null) return const {};
  final patch = <String, Object?>{};
  for (final assignment in assignments) {
    final selected = selectByPointer(resultData, assignment.source);
    if (!selected.found) continue;
    patch[assignment.stateKey] = selected.value;
  }
  return patch;
}

// ---------------------------------------------------------------------------
// execution idempotency (D4 safe retry)
// ---------------------------------------------------------------------------

/// One "execution intent" (one submit click) corresponds to one
/// Idempotency-Key; the server guarantees the same key executes only once.
/// While the previous same-content submit has not succeeded, a retry reuses
/// the key (hits replay / result-unknown, side effects never run twice);
/// after a sync success the scope is released — the next submit is a new
/// intent with a new key. Task/approval intents stay cached until settled
/// because their result is not yet known.
class ExecuteIdempotency {
  ExecuteIdempotency({DateTime Function()? now}) : _now = now ?? DateTime.now;

  final DateTime Function() _now;

  /// Retention deliberately shorter than the server's placeholder window.
  static const ttl = Duration(minutes: 10);

  /// Capacity cap: beyond it the oldest scopes are evicted in insertion order.
  static const cacheLimit = 50;

  final Map<String, _CacheEntry> _cache = {};

  /// Scope fingerprint: page + binding + serialized context; repeated submits
  /// of the same intent are byte-identical (LinkedHashMap iterates in
  /// insertion order and jsonEncode preserves it).
  static String scopeKey(
    String pageKey,
    String bindingId,
    Map<String, Object?> context,
  ) {
    return '$pageKey\u0000$bindingId\u0000${jsonEncode(context)}';
  }

  /// Takes the key for this intent: an unexpired same scope reuses it.
  String acquire(String scopeKey) {
    final now = _now();
    final existing = _cache[scopeKey];
    if (existing != null && existing.expiresAt.isAfter(now)) {
      return existing.key;
    }
    _pruneExpired(now);
    final key = _generate(now);
    _cache[scopeKey] = _CacheEntry(key, now.add(ttl));
    _evictOverLimit();
    return key;
  }

  /// The intent settled (sync success): the scope is cleared.
  void release(String scopeKey) {
    _cache.remove(scopeKey);
  }

  void _pruneExpired(DateTime now) {
    _cache.removeWhere((_, entry) => !entry.expiresAt.isAfter(now));
  }

  void _evictOverLimit() {
    while (_cache.length > cacheLimit) {
      _cache.remove(_cache.keys.first);
    }
  }

  /// `page-exec-` prefix + timestamp + random segment, charset-compatible
  /// with the server's normalized key space.
  String _generate(DateTime now) {
    final millis = now.millisecondsSinceEpoch.toRadixString(36);
    final random = DateTime.now().microsecondsSinceEpoch
        .toRadixString(36)
        .padLeft(8, '0')
        .substring(0, 8);
    return 'page-exec-$millis-$random';
  }
}

class _CacheEntry {
  const _CacheEntry(this.key, this.expiresAt);

  final String key;
  final DateTime expiresAt;
}
