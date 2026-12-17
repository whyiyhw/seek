#!/usr/bin/env sh
# IndexNow 提交：把 sitemap.xml 里的 URL 推给 Bing / Yandex / Seznam。
# 站点根目录已有 key 文件 61871522ecdbd238cace8d308cc6b0e0.txt，但此前没有任何代码去 ping
# —— 等于给别人看了钥匙却从没开过门。部署后手动跑一次即可。
#
# 用法：./indexnow.sh [origin]
set -e
cd "$(dirname "$0")"

KEY=61871522ecdbd238cace8d308cc6b0e0
ORIGIN="${1:-https://seek.whyiyhw.com}"
SM=sitemap.xml

[ -f "$SM" ] || { echo "indexnow: missing $SM" >&2; exit 1; }

# 逐条摘（sitemap 可能被压成一行，sed 按行匹配会漏）
urls=$(grep -o '<loc>[^<]*</loc>' "$SM" | sed 's/<loc>//;s/<\/loc>//')
[ -n "$urls" ] || { echo "indexnow: no urls in $SM" >&2; exit 1; }

json_urls=""
for u in ${urls}; do
  json_urls="${json_urls}${json_urls:+,}\"${u}\""
done
host=$(printf '%s' "$ORIGIN" | sed 's|^[^/]*//||')
count=$(printf '%s\n' ${urls} | wc -l | tr -d ' ')

body="{\"host\":\"${host}\",\"key\":\"${KEY}\",\"keyLocation\":\"${ORIGIN}/${KEY}.txt\",\"urlList\":[${json_urls}]}"

code=$(curl -s -o /tmp/seek-indexnow.out -w '%{http_code}' \
  -X POST "https://api.indexnow.org/indexnow" \
  -H 'content-type: application/json; charset=utf-8' \
  -d "${body}" || true)

echo "indexnow: ${ORIGIN} · ${count} urls → HTTP ${code}"
[ "${code}" = "200" ] || [ "${code}" = "202" ] || {
  echo "  (non-fatal) 响应: $(head -c 200 /tmp/seek-indexnow.out 2>/dev/null)" >&2
}
