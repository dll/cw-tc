import 'package:flutter/material.dart';
import 'dart:typed_data';

import '../api/api_client.dart';

/// 未设置封面时使用应用自身占位图；每次页面重建重新取稳定 URL。
class CourseCover extends StatefulWidget {
  const CourseCover(
      {super.key,
      required this.url,
      this.api,
      this.width = 76,
      this.height = 76});

  final String? url;
  final ApiClient? api;
  final double width;
  final double height;

  @override
  State<CourseCover> createState() => _CourseCoverState();
}

class _CourseCoverState extends State<CourseCover> {
  Future<List<int>>? _bytes;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void didUpdateWidget(CourseCover oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.url != widget.url || oldWidget.api != widget.api) _load();
  }

  void _load() {
    _bytes = widget.url == null || widget.url!.isEmpty
        ? null
        : widget.api?.loadCover(widget.url!);
  }

  @override
  Widget build(BuildContext context) {
    final placeholder = Container(
      width: widget.width,
      height: widget.height,
      color: Theme.of(context).colorScheme.surfaceContainerHighest,
      alignment: Alignment.center,
      child: const Icon(Icons.menu_book_outlined),
    );
    if (widget.api == null || _bytes == null) return placeholder;
    return FutureBuilder<List<int>>(
      future: _bytes,
      builder: (context, snapshot) =>
          snapshot.hasData && snapshot.data!.isNotEmpty
              ? Image.memory(Uint8List.fromList(snapshot.data!),
                  width: widget.width,
                  height: widget.height,
                  fit: BoxFit.cover,
                  errorBuilder: (_, __, ___) => placeholder)
              : placeholder,
    );
  }
}
