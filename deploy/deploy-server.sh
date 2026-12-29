#!/usr/bin/env bash
# cw-tc 服务器端构建+部署：后端(Go) + 管理端(Vue) + 学生端(Flutter Web) + 门户静态站
set -euo pipefail
export PATH=/usr/local/go/bin:$PATH GOPROXY=https://goproxy.cn,direct
export FLUTTER_STORAGE_BASE_URL=https://storage.flutter-io.cn PUB_HOSTED_URL=https://pub.flutter-io.cn
REPO=/opt/cw-tc-build/repo; ROOT=/opt/cw-tc
cd "$REPO"
# 腾讯云到 github.com 的 443 经常超时（22 端口通），拉不到远端时不能假装同步成功：
# 明确降级为"用已检出 HEAD 构建"，并在输出与 manifest 里写清 stale，方便事后核对发布来源。
if timeout 120 git fetch --quiet origin 2>/dev/null; then
  git checkout --quiet main
  git reset --hard --quiet origin/main
  SYNC="synced:origin/main"
else
  SYNC="stale:local-head"
  echo "WARN GitHub 不可达，改用已检出 HEAD 构建（$SYNC）——本次发布不自证为最新 main" >&2
fi
SHA=$(git rev-parse --short=12 HEAD)
echo "build source=$SYNC sha=$SHA"

# --- 后端 ---
( cd packages/server && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
    -ldflags "-s -w -X github.com/cw-tc/server/internal/api.Version=$SHA" -o /tmp/cw-tc-server ./cmd/server )
RID="$(date -u +%Y%m%dT%H%M%SZ)-$SHA"; RD="$ROOT/releases/$RID"
mkdir -p "$RD/bin" "$RD/migrations"
install -m 0755 /tmp/cw-tc-server "$RD/bin/cw-tc-server"
cp -R "$REPO/packages/server/migrations/postgres" "$RD/migrations/"
printf 'release_id=%s\ncommit=%s\nenvironment=production\ndatabase_driver=postgres\nsource=%s\n' "$RID" "$SHA" "$SYNC" > "$RD/RELEASE-MANIFEST.txt"
ln -sfn "$RD" "$ROOT/current"
sudo systemctl restart cw-tc-server

# --- 管理端 SPA ---
if command -v npm >/dev/null 2>&1 && [ -d "$REPO/packages/admin" ]; then
  ( cd "$REPO/packages/admin" && npm install --no-audit --no-fund --silent && npx vite build --base=/admin/ )
  sudo mkdir -p /var/www/cw-tc/admin && sudo rm -rf /var/www/cw-tc/admin/*
  tar -C "$REPO/packages/admin/dist" -cf - . | sudo tar -C /var/www/cw-tc/admin -xf -
  sudo chown -R ubuntu:ubuntu /var/www/cw-tc/admin
  echo "管理端已更新"
fi

# --- 学生端 Web（服务器有 flutter 时构建）---
if [ -x /opt/flutter/bin/flutter ]; then
  export PATH=/opt/flutter/bin:$PATH
  # 清理旧的 Flutter Web 构建缓存，强制重生成 federated plugin registrant。
  # 否则增量构建可能漏注册 video_player_web/audioplayers_web，导致学生端资源页播放器初始化失败。
  # 必须固定 --web-renderer html：CanvasKit 会从 fonts.gstatic.com 下载中文字体回退，
  # 国内网络访问不到时中文会乱码/白屏；HTML 渲染器直接用系统字体，不依赖境外 CDN。
  ( cd "$REPO/packages/app" && flutter pub get >/dev/null && rm -rf .dart_tool/flutter_build build/web && flutter build web --release --base-href=/student/ --web-renderer html )

  # 门禁：必须是 HTML 渲染器，且产物不得再依赖 fonts.gstatic.com（否则国内乱码/白屏）。
  if ! grep -q '"renderer":"html"' "$REPO/packages/app/build/web/flutter_bootstrap.js"; then
    echo "学员端构建产物不是 HTML 渲染器（检查 --web-renderer html）" >&2; exit 1
  fi
  if grep -q 'fonts.gstatic.com' "$REPO/packages/app/build/web/main.dart.js"; then
    echo "学员端产物仍依赖 fonts.gstatic.com，国内网络会乱码" >&2; exit 1
  fi

  sudo mkdir -p /var/www/cw-tc/student && sudo rm -rf /var/www/cw-tc/student/*
  tar -C "$REPO/packages/app/build/web" -cf - . | sudo tar -C /var/www/cw-tc/student -xf -
  # Flutter 产物文件名固定（main.dart.js / flutter_bootstrap.js），浏览器会按启发式缓存长期沿用旧包，
  # 表现为"发布成功但用户仍是旧前端"。这里把发布 SHA 打进入口 URL，换版即换 URL，强制重新下载。
  sudo sed -i "s#main\.dart\.js#main.dart.js?v=$SHA#g" /var/www/cw-tc/student/flutter_bootstrap.js
  sudo sed -i "s#flutter_bootstrap\.js#flutter_bootstrap.js?v=$SHA#g" /var/www/cw-tc/student/index.html
  sudo chown -R ubuntu:ubuntu /var/www/cw-tc/student
  echo "学生端已更新（入口戳 $SHA）"
fi

# --- 门户静态站 ---
if [ -d "$REPO/deploy/static" ]; then
  sudo mkdir -p /var/www/cw-tc/portal; sudo rm -rf /var/www/cw-tc/portal/*
  sudo cp -r "$REPO/deploy/static/." /var/www/cw-tc/portal/
  sudo chown -R ubuntu:ubuntu /var/www/cw-tc/portal
  echo "门户已更新"
fi

# --- 健康检查 ---
ok=0; for _ in $(seq 1 20); do curl -fsS --max-time 3 http://127.0.0.1:8071/api/v1/health >/dev/null && ok=1 && break; sleep 2; done
[ "$ok" = 1 ] && echo "部署成功 RID=$RID" || { echo "健康检查失败 $RID" >&2; sudo journalctl -u cw-tc-server -n 20 --no-pager >&2; exit 1; }
