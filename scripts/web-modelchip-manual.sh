#!/usr/bin/env bash
#
# web-modelchip-manual.sh — c_sbiect composer 模型 chip 的手测/无头验收入口。
#
# 卡面验收（沙盒半边）：点 chip → 菜单出 → 选一个 → chip 文本变 →
# 刷新后仍是它；服务端 `/rpc conv/model` 只改目标会话的 Binding.Model。
#
# 干什么：临时 SEEK_HOME + 桩 seek（PATH 前置劫持）+ 桩项目，起
# `seek serve --frontend=web`；先跑 curl 自检（服务端契约：菜单行来自
# pricing 的策展列表 / 写入落 bindings.json 且不动 session_id+yolo / 非法
# id 被 -32602 拒），再走浏览器验收：
#   - 本机有 Chrome + node≥22 → scripts/web-modelchip-headless.mjs 无头跑
#     （点 chip → 弹层出 → 选中 → chip 文本变 → reload 仍它 → 390px 仍在）；
#   - 缺任一 → 打印人工清单等人按 Enter。
# 全程不碰真实 ~/.seek 与生产 8790。
#
# 手测清单（无头不可用时脚本原样打印）：
#   1. 打开 URL → 点「选择工作区」绑定桩项目 → 右下角出现模型 chip。
#   2. 点 chip：上方弹出模型列表（当前项带 ✓）。
#   3. 选一个（比如 deepseek-v4-pro）：chip 立刻显示「deepseek-v4-pro · DeepSeek 直连」。
#   4. 刷新页面：chip 仍是它（/state 回读 binding.model）。
#   5. 拉窄到 390px：chip 仍在（省略号截断）。
#
# Env:
#   ADDR=127.0.0.1:18805  监听地址（避开生产 8790 与既有脚本 18790–18804）
#   CHROME=<路径>          无头浏览器可执行文件（默认 macOS 标准位）
#   DRY_RUN=1              只打印步骤不动手
#   KEEP=1                 结束后保留临时目录（serve 已停；自行清理）
#
# 退出码：0 自检+无头断言全绿（或人工清单走完）；1 失败；2 用法错误；
#         3 无头条件缺且 stdin 非 TTY（无人值守车道：报环境能力缺）。
# 依赖：go、curl；无头验收另需 Chrome 与 node≥22。
set -u

usage() {
  echo "用法：bash scripts/web-modelchip-manual.sh（不接受参数；env 见文件头）" >&2
  exit 2
}
[ "$#" -eq 0 ] || usage

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(dirname "$HERE")"
ADDR="${ADDR:-127.0.0.1:18805}"   # 避开生产 8790 与既有脚本 18790–18804

if [ "${DRY_RUN:-0}" = "1" ]; then
  echo "DRY_RUN: go build ./cmd/seek → \$TMP/seek"
  echo "DRY_RUN: \$TMP/bin/seek 桩（读 --model 回显 agent_start.model）+ \$TMP/proj 桩项目"
  echo "DRY_RUN: 写 \$TMP/config.json {\"serve\":{\"web_addr\":\"$ADDR\"}}，起 serve 抓 banner"
  echo "DRY_RUN: curl 自检：conv/models 菜单含 deepseek-flash/deepseek-v4.1-flash；conv/model 落 bindings.json 且 session_id/yolo 不变；空串 -32602"
  echo "DRY_RUN: 浏览器：Chrome+node 在 → 无头（点 chip→弹层→选→chip 变→reload 仍它→390px 仍在）；缺 → 人工清单"
  exit 0
fi

TMP="$(mktemp -d "${TMPDIR:-/tmp}/seek-modelchip.XXXXXX")" || exit 1
SERVE_PID=""
NODE_PID=""
cleanup() {
  [ -n "$NODE_PID" ] && kill "$NODE_PID" 2>/dev/null
  [ -n "$SERVE_PID" ] && kill "$SERVE_PID" 2>/dev/null && wait "$SERVE_PID" 2>/dev/null
  if [ "${KEEP:-0}" = "1" ]; then
    echo "KEEP=1：保留 ${TMP}（serve 已停；自行清理）"
  else
    rm -rf "$TMP"
  fi
}
trap cleanup EXIT

# ---- 1. 构建 ----
echo "== build =="
(cd "$REPO" && go build -o "$TMP/seek" ./cmd/seek) || exit 1

# ---- 2. 桩 seek + 桩项目 ----
# agent_start.model 回显 --model 的值（没有 flag 时用车道默认）——usage 帧
# 因此报出「本会话实际跑的模型」，正是 chip 乐观更新后的校正源。
echo "== stub =="
mkdir -p "$TMP/bin" "$TMP/proj"
cat > "$TMP/bin/seek" <<'STUB'
#!/usr/bin/env bash
set -u
MSG=""; MODEL=""; RESUME=""
while [ $# -gt 0 ]; do
  case "$1" in
    -p) MSG="${2:-}"; shift 2 ;;
    --model) MODEL="${2:-}"; shift 2 ;;
    -resume) RESUME="${2:-}"; shift 2 ;;
    *) shift ;;
  esac
done
[ -n "$MODEL" ] || MODEL="deepseek-flash"
em() { printf '%s\n' "$1"; }
SID="${RESUME:-SMODELCHIP1}"
em "{\"type\":\"agent_start\",\"model\":\"$MODEL\"}"
em '{"type":"turn_start","index":0}'
# ${MSG} / ${MODEL} 必须带花括号：`$MSG（` 在 bash 3.2 + set -u 下把全角
# 括号的首字节并进变量名，桩就地报 unbound 并退——agent_end 不落地，
# binding 的 session_id 永远是空，「换模型不动 session」那条断言于是
# 空 == 空地恒绿（docs/pitfalls/tooling/bash-3-2-set-u-把-var-紧跟多字节字符并入变量名报-unbound.md）。
em "{\"type\":\"text_delta\",\"delta\":\"桩应答：${MSG}（${MODEL}）\"}"
em '{"type":"turn_end","index":0,"prompt_tokens":120000,"completion_tokens":100}'
em "{\"type\":\"agent_end\",\"turns\":1,\"session_id\":\"$SID\"}"
STUB
chmod +x "$TMP/bin/seek"
PROJ="$TMP/proj"

# ---- 3. 临时 config + 起 serve ----
printf '{"serve":{"web_addr":"%s"}}\n' "$ADDR" > "$TMP/config.json"
echo "== serve up =="
: > "$TMP/serve.log"
PATH="$TMP/bin:$PATH" SEEK_HOME="$TMP" "$TMP/seek" serve --frontend=web 2> "$TMP/serve.log" &
SERVE_PID=$!
URL=""
for _ in $(seq 1 50); do
  URL=$(sed -n 's/^web: up: //p' "$TMP/serve.log" | head -1)
  [ -n "$URL" ] && break
  if ! kill -0 "$SERVE_PID" 2>/dev/null; then
    echo "FAIL: serve 提前退出："; cat "$TMP/serve.log"; exit 1
  fi
  sleep 0.2
done
[ -n "$URL" ] || { echo "FAIL: 10s 内未见 banner"; exit 1; }
echo "$URL"
BASE="${URL%%\?*}"; BASE="${BASE%/}"
TOK="${URL#*token=}"
CONV="modelchip-curl"

# ---- 4. curl 自检（服务端契约；UI 消费的同一条线）----
echo "== self-checks =="
fail=0
ck() { # ck <名字> <期望> <实际>
  if [ "$2" = "$3" ]; then echo "  ok  $1 = $3"
  else echo "  FAIL $1：want $2 got $3"; fail=1; fi
}
# has <haystack> <needle>：用 shell 内建 case 匹配，避免 printf|grep -q 的
# SIGPIPE（grep -q 提前退出时 printf 写坏管道，脚本刷一串 Broken pipe）。
has() { case "$1" in (*"$2"*) echo yes ;; (*) echo no ;; esac; }

# 绑定（/bind 由 Router 应答，不 exec）
curl -s -X POST "$BASE/msg?token=$TOK" -H "X-Seek-Conversation: $CONV" \
  -H 'Content-Type: application/json' -d "{\"text\":\"/bind $PROJ\"}" > /dev/null
sleep 0.4
# 先跑一轮，让 binding 有 session_id（再验「换模型不动 session」）
curl -s -X POST "$BASE/msg?token=$TOK" -H "X-Seek-Conversation: $CONV" \
  -H 'Content-Type: application/json' -d '{"text":"先跑一轮"}' > /dev/null
sleep 1.2
BEFORE=$(cat "$TMP/serve/bindings.json" 2>/dev/null)

menu=$(curl -s -X POST "$BASE/rpc?token=$TOK" -H 'Content-Type: application/json' \
  -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"conv/models\",\"params\":{\"conv\":\"$CONV\"}}")
ck "菜单含 deepseek-flash（直连默认）" "yes" "$(has "$menu" '"id":"deepseek-flash"')"
ck "菜单含 deepseek-v4.1-flash（网关）" "yes" "$(has "$menu" '"id":"deepseek-v4.1-flash"')"
ck "菜单行带车道标签" "yes" "$(has "$menu" '"lane":"OpenCode 网关"')"

write=$(curl -s -X POST "$BASE/rpc?token=$TOK" -H 'Content-Type: application/json' \
  -d "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"conv/model\",\"params\":{\"conv\":\"$CONV\",\"model\":\"deepseek-v4-pro\"}}")
ck "写入应答带新模型" "yes" "$(has "$write" '"model":"deepseek-v4-pro"')"
AFTER=$(cat "$TMP/serve/bindings.json" 2>/dev/null)
ck "bindings.json 落 model" "yes" "$(printf '%s' "$AFTER" | grep -qF '"model": "deepseek-v4-pro"' && echo yes || echo no)"
OLD_SID=$(printf '%s' "$BEFORE" | grep -o '"session_id": "[^"]*"' | head -1)
NEW_SID=$(printf '%s' "$AFTER" | grep -o '"session_id": "[^"]*"' | head -1)
# 先钉「切换前确实有 session_id」：桩若没跑到 agent_end（例如 bash 3.2 下
# 变量拼坏），两侧都是空串——空 == 空 会把这条断言变成恒绿，上一轮正是
# 这样放过了一个坏桩。有值才算数，然后再比新旧。
ck "切换前 binding 已有 session_id（非空）" "yes" "$([ -n "$OLD_SID" ] && echo yes || echo no)"
ck "session_id 未被模型切换抹掉" "$OLD_SID" "$NEW_SID"

bad=$(curl -s -X POST "$BASE/rpc?token=$TOK" -H 'Content-Type: application/json' \
  -d "{\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"conv/model\",\"params\":{\"conv\":\"$CONV\",\"model\":\"  \"}}")
ck "空白 model 被拒（-32602）" "yes" "$(has "$bad" '"code":-32602')"

page=$(curl -s "$BASE")
ck "页面模型 chip 是可点 button" "yes" "$(has "$page" '<button id="model-tag" type="button" aria-haspopup="listbox"')"
ck "点 chip 走 conv/models" "yes" "$(has "$page" "rpc('conv/models', { conv: CONV })")"
ck "写走 conv/model" "yes" "$(has "$page" "rpc('conv/model', { conv: CONV, model: id })")"
ck "模型层复用 #menu（不新增弹层）" "yes" "$(has "$page" "menuCtx = 'models';")"

[ "$fail" = 0 ] || { echo "自检未过——停在这里（浏览器演练不再起）"; exit 1; }

# ---- 5. 浏览器验收 ----
CHROME_BIN="${CHROME:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}"
if [ -x "$CHROME_BIN" ] && command -v node > /dev/null 2>&1 \
   && node -e 'process.exit(typeof WebSocket==="function"?0:1)' 2>/dev/null; then
  echo "== headless drill =="
  node "$HERE/web-modelchip-headless.mjs" "$URL" "$PROJ" ${CHROME:+--chrome "$CHROME"} &
  NODE_PID=$!
  wait "$NODE_PID"; rc=$?
  NODE_PID=""
  [ "$rc" = 0 ] || exit 1
  echo "全部断言通过（c_sbiect 无头验收）"
  exit 0
fi

echo "== 人工清单（Chrome/node 不可用）=="
cat <<'LIST'
  1. 打开上面打印的 URL → 点「选择工作区」绑定桩项目 → 右下角出现模型 chip
  2. 点 chip：上方弹出模型列表（当前项带 ✓）
  3. 选一个：chip 立刻显示「<id> · <车道>」
  4. 刷新页面：chip 仍是它（/state 回读 binding.model）
  5. 拉窄到 390px：chip 仍在（省略号截断）
LIST
if [ ! -t 0 ]; then
  echo "（无 TTY：不等人按 Enter，按环境能力缺退出 3）"
  exit 3
fi
read -r _?
exit 0
