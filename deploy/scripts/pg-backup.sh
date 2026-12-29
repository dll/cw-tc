#!/usr/bin/env bash
# cw-tc 生产库（PG 15 @ 127.0.0.1:5433/cw_tc）定期备份。
#
# 为什么必须有：2026-12-29 取证发现 /opt/cw-tc/backups 里只有一份 12-26 的手工 dump
# （cw_tc-20261226-pre-cpp.dump），没有任何定时备份；库里已有 7256 个 asset、
# 1529 道题、100 个学生会话。真出事就是"最近 3 天数据全丢"。
#
# 做法：pg_dump -Fc（可选择性恢复）→ pg_restore -l 校验可读 → 只留最近 N 份。
# 凭据从 /opt/cw-tc/shared/.env 的 CWTC_DB_DSN 解析，只在进程环境里用，不写日志。
set -euo pipefail

ENV_FILE=${CWTC_ENV_FILE:-/opt/cw-tc/shared/.env}
KEEP=${CWTC_PG_BACKUP_KEEP:-10}
DEST=${CWTC_PG_BACKUP_DIR:-/opt/cw-tc/backups/pg}

[ -r "$ENV_FILE" ] || { echo "FAIL 读不到 $ENV_FILE" >&2; exit 2; }
DSN=$(grep -E '^CWTC_DB_DSN=' "$ENV_FILE" | head -1 | cut -d= -f2- | tr -d '"')
[ -n "$DSN" ] || { echo "FAIL CWTC_DB_DSN 为空" >&2; exit 2; }

CRED=$(printf '%s' "$DSN" | sed -E 's#^[a-z]+://([^@]+)@.*#\1#')
DBUSER=${CRED%%:*}
DBPASS=${CRED#*:}
HOSTP=$(printf '%s' "$DSN" | sed -E 's#^[a-z]+://[^@]+@([^/]+)/.*#\1#')
DBNAME=$(printf '%s' "$DSN" | sed -E 's#^[a-z]+://[^@]+@[^/]+/([^?]+).*#\1#')
DBHOST=${HOSTP%%:*}
DBPORT=${HOSTP##*:}

mkdir -p "$DEST"
TS=$(date +%Y%m%dT%H%M%S)
OUT="$DEST/$DBNAME-$TS.dump"
TMP="$OUT.part"

export PGPASSWORD="$DBPASS"
export PGCONNECT_TIMEOUT=10

echo "=== $(date -Is) 备份 $DBHOST:$DBPORT/$DBNAME → $OUT"
if ! pg_dump -Fc --no-owner --no-acl -h "$DBHOST" -p "$DBPORT" -U "$DBUSER" -d "$DBNAME" -f "$TMP"; then
  echo "FAIL pg_dump 失败（保留 .part 供排查：$TMP）" >&2
  exit 1
fi

SIZE=$(stat -c %s "$TMP")
if [ "$SIZE" -lt 10240 ]; then
  echo "FAIL dump 只有 $SIZE 字节，明显不完整" >&2
  exit 1
fi
# 可读性校验：清单能列出来才算可用备份（不是"文件存在"就算数）
if ! pg_restore -l "$TMP" > /tmp/pg_restore_list.$$ 2>/dev/null; then
  echo "FAIL pg_restore -l 读不了这个 dump" >&2
  rm -f "$TMP" /tmp/pg_restore_list.$$
  exit 1
fi
ENTRIES=$(grep -c '^[0-9]' /tmp/pg_restore_list.$$ || true)
rm -f /tmp/pg_restore_list.$$
mv "$TMP" "$OUT"
sha256sum "$OUT" | awk '{print $1}' > "$OUT.sha256"
echo "OK size=$SIZE shard_entries=$ENTRIES sha256=$(cat "$OUT.sha256")"

# 只留最近 KEEP 份（按修改时间），其余连同 sha256 一起删
ls -1t "$DEST"/*.dump 2>/dev/null | tail -n +$((KEEP + 1)) | while read -r old; do
  rm -f "$old" "$old.sha256"
  echo "pruned $(basename "$old")"
done
echo "=== 当前保留 $(ls -1 "$DEST"/*.dump 2>/dev/null | wc -l) 份"
