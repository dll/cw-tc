{{flutter_js}}
{{flutter_build_config}}

// CanvasKit 默认从 www.gstatic.com 加载，国内网络不可达会导致整页白屏。
// 这里的 config.canvasKitBaseUrl 只在 renderer=canvaskit 时被 loader 读取；
// renderer=auto（默认）时引擎读的是 window.flutterConfiguration.canvasKitBaseUrl，
// 已由 web/index.html 在引擎初始化前注入同源 canvaskit/。两处都指向同源目录，双保险。
//
// 不在本地注册 service worker（2026-12-29）：
// Flutter 的 SW 会把上一版 main.dart.js 长期缓存；换渲染器/换包后，老用户与
// 自动化浏览器仍加载旧产物，表现为"怎么刷新都白屏"（本次排查即卡在这里）。
// 去掉后每次拿最新 HTML + 产物版本号，白屏这一类问题不再复现。
_flutter.loader.load({
  config: {
    canvasKitBaseUrl: "canvaskit/",
  },
});
