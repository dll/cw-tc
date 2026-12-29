import 'dart:async';

import 'package:cw_tc_app/src/pages/video_player_page.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:video_player/video_player.dart';
// video_player 2.8.7 未导出平台桩类型，测试使用其既有传递依赖。
// ignore: depend_on_referenced_packages
import 'package:video_player_platform_interface/video_player_platform_interface.dart';

/// 模拟播放器平台，记录调用顺序且不请求真实视频。
class _FakeVideoPlatform extends VideoPlayerPlatform {
  final calls = <String>[];
  final sources = <String>[];
  final streams = <int, StreamController<VideoEvent>>{};
  int nextId = 1;
  bool failPlay = false;
  bool rejectPlayViaEvent = false;
  bool rejectPlayLater = false;
  bool failInitialize = false;

  @override
  Future<void> init() async {}

  @override
  Future<int?> create(DataSource source) async {
    final id = nextId++;
    sources.add(source.uri!);
    final stream = StreamController<VideoEvent>();
    streams[id] = stream;
    if (failInitialize) {
      stream.addError(PlatformException(code: 'expired', message: '媒体地址已过期'));
    } else {
      stream.add(VideoEvent(
        eventType: VideoEventType.initialized,
        size: const Size(640, 360),
        duration: const Duration(minutes: 2),
      ));
    }
    return id;
  }

  @override
  Stream<VideoEvent> videoEventsFor(int playerId) => streams[playerId]!.stream;

  @override
  Future<void> dispose(int playerId) async {
    await streams.remove(playerId)?.close();
  }

  @override
  Future<void> setLooping(int playerId, bool looping) async {}

  @override
  Future<void> setVolume(int playerId, double volume) async {
    calls.add('volume:$volume');
  }

  @override
  Future<void> play(int playerId) async {
    calls.add('play');
    if (failPlay) throw Exception('自动播放被拦截');
    if (rejectPlayViaEvent && !rejectPlayLater) {
      // Web 插件将 DOMException 放入事件流，play() Future 仍正常结束。
      streams[playerId]!.addError(
          PlatformException(code: 'VideoError', message: '自动播放被拦截'));
    }
  }

  @override
  Future<void> pause(int playerId) async {
    calls.add('pause');
  }

  @override
  Future<void> setPlaybackSpeed(int playerId, double speed) async {}

  @override
  Future<Duration> getPosition(int playerId) async => Duration.zero;

  @override
  Widget buildView(int playerId) => const SizedBox.expand();

  void sendError(int playerId) {
    streams[playerId]!.addError(
        PlatformException(code: 'VideoError', message: '播放事件错误'));
  }
}

void main() {
  late _FakeVideoPlatform platform;
  late VideoPlayerPlatform original;

  setUp(() {
    original = VideoPlayerPlatform.instance;
    platform = _FakeVideoPlatform();
    VideoPlayerPlatform.instance = platform;
  });
  tearDown(() => VideoPlayerPlatform.instance = original);

  Future<void> open(WidgetTester tester,
      {Future<String> Function()? loader}) async {
    await tester.pumpWidget(MaterialApp(
      home: VideoPlayerPage(
        title: '测试视频',
        url: 'https://example.com/old.mp4',
        urlLoader: loader,
      ),
    ));
    await tester.pump();
    await tester.pump();
  }

  testWidgets('初始化后先静音再自动播放，点击画面开声', (tester) async {
    await open(tester);
    expect(platform.calls, containsAllInOrder(['volume:0.0', 'play']));
    expect(platform.calls.where((call) => call == 'volume:1.0'), isEmpty);
    expect(find.text('静音'), findsOneWidget);

    await tester.tapAt(const Offset(400, 180));
    await tester.pump();
    expect(platform.calls,
        containsAllInOrder(['volume:0.0', 'play', 'volume:1.0']));
    expect(find.text('音量'), findsOneWidget);
  });

  testWidgets('点击音量控件可开声', (tester) async {
    await open(tester);
    await tester.tap(find.text('静音'));
    await tester.pump();
    expect(platform.calls.last, 'volume:1.0');
    expect(find.text('音量'), findsOneWidget);
  });

  testWidgets('首次点击播放控件开声且不暂停', (tester) async {
    await open(tester);
    final pausesBefore = platform.calls.where((call) => call == 'pause').length;
    await tester.tap(find.byIcon(Icons.pause_circle_filled));
    await tester.pump();
    expect(platform.calls, containsAllInOrder(['play', 'volume:1.0']));
    expect(platform.calls.where((call) => call == 'pause'),
        hasLength(pausesBefore));
    expect(find.text('音量'), findsOneWidget);
  });

  testWidgets('静音自动播放被拦截时保持首帧、提示及可点击控件', (tester) async {
    platform.failPlay = true;
    await open(tester);
    expect(platform.calls, containsAllInOrder(['volume:0.0', 'play', 'pause']));
    expect(find.text('浏览器已拦截自动播放，点击播放即可有声播放'), findsOneWidget);
    expect(find.byIcon(Icons.play_circle_fill), findsWidgets);
    expect(find.text('静音'), findsOneWidget);

    platform.failPlay = false;
    await tester.tap(find.byIcon(Icons.play_circle_fill).first);
    await tester.pump();
    expect(platform.calls, containsAllInOrder(['volume:1.0', 'play']));
    expect(find.text('音量'), findsOneWidget);
    expect(find.text('浏览器已拦截自动播放，点击播放即可有声播放'), findsNothing);
  });

  testWidgets('Web 播放事件流报错但 play 正常返回时显示手动播放提示', (tester) async {
    platform.rejectPlayViaEvent = true;
    await open(tester);
    expect(platform.calls, containsAllInOrder(['volume:0.0', 'play']));
    expect(find.text('浏览器已拦截自动播放，点击播放即可有声播放'), findsOneWidget);
    expect(find.byIcon(Icons.play_circle_fill), findsWidgets);
    expect(find.text('静音'), findsOneWidget);

    await tester.pump(const Duration(seconds: 4));
    expect(find.text('静音'), findsOneWidget);
    expect(find.text('浏览器已拦截自动播放，点击播放即可有声播放'), findsOneWidget);

    platform.rejectPlayViaEvent = false;
    await tester.tap(find.byIcon(Icons.play_circle_fill).first);
    // 等待旧控制器释放及新控制器初始化完成。
    for (var i = 0;
        i < 30 && platform.calls.where((call) => call == 'play').length < 2;
        i++) {
      await tester.pump(const Duration(milliseconds: 10));
    }
    await tester.pump(const Duration(milliseconds: 10));
    expect(platform.sources, [
      'https://example.com/old.mp4',
      'https://example.com/old.mp4',
    ]);
    expect(platform.calls, containsAllInOrder(['play', 'volume:1.0', 'play']));
    expect(find.text('音量'), findsOneWidget);
    expect(find.text('浏览器已拦截自动播放，点击播放即可有声播放'), findsNothing);
  });

  testWidgets('起播后延迟到达的事件流错误显示提示', (tester) async {
    platform.rejectPlayViaEvent = true;
    platform.rejectPlayLater = true;
    await open(tester);
    platform.sendError(1);
    for (var i = 0; i < 5; i++) {
      await tester.pump(const Duration(milliseconds: 10));
    }
    expect(find.text('浏览器已拦截自动播放，点击播放即可有声播放'), findsOneWidget);
    expect(find.byIcon(Icons.play_circle_fill), findsWidgets);
  });

  testWidgets('起播成功后静音播放中的媒体错误不误报拦截提示', (tester) async {
    await open(tester);
    final controller = tester.widget<VideoPlayer>(find.byType(VideoPlayer)).controller;
    controller.value = controller.value.copyWith(
      isPlaying: true,
      position: const Duration(seconds: 1),
    );
    await tester.pump();
    platform.sendError(1);
    await tester.pump();
    expect(find.text('浏览器已拦截自动播放，点击播放即可有声播放'), findsNothing);
  });

  testWidgets('初始化失败可重取签名地址后静音起播', (tester) async {
    platform.failInitialize = true;
    var requests = 0;
    await open(tester, loader: () async {
      requests++;
      platform.failInitialize = false;
      return 'https://example.com/fresh.mp4';
    });
    for (var i = 0; i < 12 && platform.sources.length < 2; i++) {
      await tester.pump(const Duration(milliseconds: 10));
    }
    await tester.pump();
    expect(requests, 1);
    expect(platform.sources, [
      'https://example.com/old.mp4',
      'https://example.com/fresh.mp4',
    ]);
    // 重取 URL 的调用路径须保留；首次起播顺序由上面的用例覆盖。
    expect(platform.calls.where((call) => call == 'volume:1.0'), isEmpty);
  });
}
