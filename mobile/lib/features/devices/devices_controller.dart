/// The device list controller (design §2.3): full-list loading / refresh / client-side label filtering.
library;

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../app/providers.dart';
import '../../core/api/api_error.dart';
import 'node_service.dart';

class DevicesState {
  const DevicesState({
    this.nodes = const [],
    this.loading = false,
    this.error,
    this.selectedLabels = const {},
  });

  final List<NodeDevice> nodes;
  final bool loading;
  final String? error;

  /// The selected label chips ('k=v' form), client-side filtering.
  final Set<String> selectedLabels;

  DevicesState copyWith({
    List<NodeDevice>? nodes,
    bool? loading,
    String? error,
    bool clearError = false,
    Set<String>? selectedLabels,
  }) {
    return DevicesState(
      nodes: nodes ?? this.nodes,
      loading: loading ?? this.loading,
      error: clearError ? null : (error ?? this.error),
      selectedLabels: selectedLabels ?? this.selectedLabels,
    );
  }

  /// Every label chip ever seen (deduped and sorted).
  List<String> get allLabels {
    final chips = <String>{};
    for (final node in nodes) {
      for (final entry in node.labels.entries) {
        chips.add('${entry.key}=${entry.value}');
      }
    }
    return chips.toList()..sort();
  }

  /// The label-filtered device list (a device is kept only when it matches every selected chip).
  List<NodeDevice> get filteredNodes {
    if (selectedLabels.isEmpty) return nodes;
    bool matches(NodeDevice node) {
      for (final chip in selectedLabels) {
        final idx = chip.indexOf('=');
        if (idx <= 0) return false;
        if (node.labels[chip.substring(0, idx)] != chip.substring(idx + 1)) {
          return false;
        }
      }
      return true;
    }

    return nodes.where(matches).toList();
  }
}

final devicesControllerProvider =
    NotifierProvider<DevicesController, DevicesState>(DevicesController.new);

class DevicesController extends Notifier<DevicesState> {
  @override
  DevicesState build() => const DevicesState();

  Future<NodeService?> _serviceAsync() async {
    final session = await ref.read(sessionStoreProvider).load();
    final serverUrl = session?.serverUrl ?? '';
    if (serverUrl.isEmpty) return null;
    return NodeService(client: ref.read(apiClientFactoryProvider)(serverUrl));
  }

  Future<void> refresh() async {
    if (state.loading) return;
    final service = await _serviceAsync();
    if (service == null) {
      state = state.copyWith(loading: false, error: '未登录或缺少服务器地址');
      return;
    }
    state = state.copyWith(loading: true, clearError: true);
    try {
      final nodes = await service.list();
      state = state.copyWith(nodes: nodes, loading: false);
    } on ApiError catch (e) {
      state = state.copyWith(loading: false, error: e.message);
    } on StateError catch (e) {
      state = state.copyWith(loading: false, error: e.message);
    }
  }

  /// Toggles a label chip's selected state (client-side filtering; no re-query).
  void toggleLabel(String chip) {
    final next = {...state.selectedLabels};
    if (!next.remove(chip)) next.add(chip);
    state = state.copyWith(selectedLabels: next);
  }
}
