/// Published pages entry list — mirrors the web console pages listing
/// (`GET /api/v1/console/pages`), sorted by the spec `order`; tapping a page
/// fetches its full spec (`GET /:pageKey`) and opens the dynamic renderer.
library;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../app/providers.dart';
import '../../core/api/api_error.dart';
import 'pagespec_page.dart';
import 'pagespec_service.dart';

class PublishedPagesPage extends ConsumerStatefulWidget {
  const PublishedPagesPage({super.key});

  @override
  ConsumerState<PublishedPagesPage> createState() => _PublishedPagesPageState();
}

class _PublishedPagesPageState extends ConsumerState<PublishedPagesPage> {
  PagespecService? _service;
  List<PageSummaryModel>? _pages;
  String? _error;
  bool _busy = true;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    final session = await ref.read(sessionStoreProvider).load();
    final serverUrl = session?.serverUrl ?? '';
    if (serverUrl.isEmpty) {
      setState(() {
        _busy = false;
        _error = '未配置服务器地址';
      });
      return;
    }
    final service =
        _service ??
        PagespecService(client: ref.read(apiClientFactoryProvider)(serverUrl));
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final pages = await service.listPages();
      if (!mounted) return;
      setState(() {
        _service = service;
        _pages = pages;
        _busy = false;
      });
    } on ApiError catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = e.message;
      });
    }
  }

  Future<void> _open(PageSummaryModel summary) async {
    final service = _service;
    if (service == null) return;
    setState(() => _busy = true);
    try {
      final spec = await service.fetchPage(summary.pageKey);
      if (!mounted) return;
      setState(() => _busy = false);
      await Navigator.of(context).push(
        MaterialPageRoute<void>(
          builder: (_) => PublishedPageView(spec: spec, service: service),
        ),
      );
    } on ApiError catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = e.message;
      });
    } on StateError catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = e.message;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final pages = _pages;
    return Scaffold(
      appBar: AppBar(title: const Text('动态页面')),
      body: Stack(
        children: [
          RefreshIndicator(
            onRefresh: _load,
            child: ListView(
              physics: const AlwaysScrollableScrollPhysics(),
              padding: const EdgeInsets.all(12),
              children: [
                if (_error != null)
                  Container(
                    margin: const EdgeInsets.only(bottom: 8),
                    padding: const EdgeInsets.all(10),
                    decoration: BoxDecoration(
                      color: Colors.red.withValues(alpha: 0.10),
                      borderRadius: BorderRadius.circular(6),
                    ),
                    child: Row(
                      children: [
                        Expanded(
                          child: Text(
                            _error!,
                            style: const TextStyle(color: Colors.red),
                          ),
                        ),
                        TextButton(onPressed: _load, child: const Text('重试')),
                      ],
                    ),
                  ),
                if (!_busy && pages != null && pages.isEmpty)
                  const Padding(
                    padding: EdgeInsets.symmetric(vertical: 32),
                    child: Center(child: Text('当前 scope 下没有已发布页面')),
                  ),
                for (final page in pages ?? const <PageSummaryModel>[])
                  Card(
                    margin: const EdgeInsets.only(bottom: 8),
                    child: ListTile(
                      title: Text(page.titleText),
                      subtitle: Text('${page.pageKey} · ${page.type}'),
                      trailing: const Icon(Icons.chevron_right),
                      onTap: _busy ? null : () => _open(page),
                    ),
                  ),
              ],
            ),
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
}
