#!/usr/bin/env bash
#
# web-settings-manual.sh — 设置面板「逐项可编辑」的专项验收（卡 c_o4v4h7，
# feature-web-frontend §13.1 c_ni7mzw 行的可写翻案）。形制照 web-theme-*：
# 临时 SEEK_HOME + 临时 config.json（serve 段全非默认，好让每行之值可断言）
# + 起 `seek serve --frontend=web`；先 curl 自检服务端半边（settings/get 全
# 字段、settings/models 按有凭据车道展开、settings/set 的 live/restart 分组
# 与非法值 -32602），再走无头浏览器验收（scripts/web-settings-headless.mjs）：
# 八行的控件在场、能改、写完 settings/get 真的变、非法值被拒且面板回滚、
# live/restart 两行提示出现、自动压缩二选一口径、候选项目增删。
#
# 为什么和 c_rek5gq 的 settings_write_test.go 不重复：那里钉的是 Go 侧白名单
# /校验/未知键保留（进程内）；这里钉的是「页面这条线」——HTTP 上的真 serve +
# 真 Chrome 点控件。两边都红才算一条链断。
#
# 手测清单（无头不可用时脚本原样打印）：
#   1. 打开 URL → 设置 → 「服务配置」tab
#   2. 默认 provider / 默认模型是下拉，列出的正是有凭据车道（deepseek、glm）；
#      默认模型行的说明文案写「新对话的默认值」——它不改变已粘住模型的旧对话
#      （那要靠 composer 的模型 chip），改完 model 的 live 行也带这句限定
#   3. 温度留空时占位写「留空 = 车道默认，不发行该键」；填 0.7 保存后
#      ~/.seek/config.json 出现 "temperature": 0.7，清空再保存该键消失
#   4. 并发上限改 5 → 末尾出现「已保存 · 重启 seek serve 生效：并发上限」与
#      「已保存 · 下一条消息生效：本次未改」两行
#   5. 并发上限填 99 → 「没保存：…out of range…（已恢复原值）」，控件退回 5
#   6. 自动压缩开关打开 + 选「按比例」填 0.35 → 保存后 at_fraction=0.35、
#      at_tokens 键被移除；再选「按 token 数」填 350000 反向切换
#   7. 候选项目：点某条的 ✕ 消失、添加框写一个存在的绝对路径点 ＋ 出现
#   8. 非法 web 监听（0.0.0.0:8790）被拒；非法项目路径（不存在）被拒
#
# Env:
#   ADDR=127.0.0.1:18831  监听地址（写进临时 config.json 的 serve.web_addr；
#                         避开生产 8790 与既有手测脚本的 1879x/1881x 段）
#   CHROME=<路径>          无头浏览器可执行文件（默认 macOS 标准位）
#   DRY_RUN=1              只打印步骤不动手
#   KEEP=1                 结束后保留临时目录与 serve 进程（人工续查）
#
# 退出码：0 自检+无头断言全绿（或人工清单走完）；1 失败；2 用法错误；
#         3 无头条件缺且 stdin 非 TTY（无人值守车道：报环境能力缺，不假装绿）。
# 依赖：go、curl；无头验收另需 Chrome 与 node≥22（缺则退人工清单）。
set -u

usage() {
  echo "用法：bash scripts/web-settings-manual.sh（不接受参数；env 见文件头）" >&2
  exit 2
}
[ "$#" -eq 0 ] || usage

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(dirname "${HERE}")"
ADDR="${ADDR:-127.0.0.1:18831}"   # 避开生产 8790 与 1879x/1881x 的既有脚本

if [ "${DRY_RUN:-0}" = "1" ]; then
  echo "DRY_RUN: go build ./cmd/seek → \$TMP/seek"
  echo "DRY_RUN: 写 \$TMP/config.json（providers: deepseek+glm 桩 key；serve: web_addr=$ADDR,"
  echo "DRY_RUN:   max_concurrency=6, yolo=true, projects=[桩项目]; auto_compact.at_tokens=350000）"
  echo "DRY_RUN: SEEK_HOME=\$TMP \$TMP/seek serve --frontend=web &（抓 banner）"
  echo "DRY_RUN: curl 自检：settings/get 全字段 / settings/models 车道展开 / settings/set live·restart 分组 / 非法值 -32602"
  echo "DRY_RUN: 浏览器：Chrome+node 在 → 无头八景断言；缺 → 人工清单等 Enter；清理"
  exit 0
fi

TMP="$(mktemp -d /tmp/seek-w-settings.XXXXXX)" || exit 1
SERVE_PID=""
NODE_PID=""
cleanup() {
  [ -n "$NODE_PID" ] && kill "$NODE_PID" 2>/dev/null
  [ -n "$SERVE_PID" ] && kill "$SERVE_PID" 2>/dev/null && wait "$SERVE_PID" 2>/dev/null
  if [ "${KEEP:-0}" = "1" ]; then
    # ${TMP} 花括号不可省：macOS bash 3.2 在 set -u 下把紧跟多字节字符的
    # $TMP 误读进变量名。
    echo "KEEP=1：保留 ${TMP}（serve 已停；自行清理）"
  else
    rm -rf "$TMP"
  fi
}
trap cleanup EXIT

# ---- 1. 构建 ----
echo "== build =="
(cd "$REPO" && go build -o "$TMP/seek" ./cmd/seek) || exit 1

# ---- 2. 夹具：候选项目 2 条（增删景要有一条可移除 + 一条可加）----
echo "== fixtures =="
PROJ="$TMP/proj"
PROJ2="$TMP/proj2"
mkdir -p "$PROJ" "$PROJ2"

# ---- 3. 临时 config：serve 段全非默认；providers 段两把桩 key 把
#         settings/models 的「按凭据展开」钉成常量（deepseek + glm）；
#         auto_compact 用 at_tokens 口径（另一口径的切换由无头景覆盖）。
cat > "$TMP/config.json" <<EOF
{
  "default_provider": "deepseek",
  "auto_compact": {"at_tokens": 350000},
  "providers": {"deepseek": {"api_key": "sk-test-ds"}, "glm": {"api_key": "sk-test-glm"}},
  "serve": {
    "web_addr": "$ADDR",
    "max_concurrency": 6,
    "yolo": true,
    "projects": ["$PROJ", "$PROJ2"]
  }
}
EOF

# ---- 4. 起 serve，抓 banner URL ----
echo "== serve up =="
: > "$TMP/serve.log"
SEEK_HOME="$TMP" "$TMP/seek" serve --frontend=web 2> "$TMP/serve.log" &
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
TOK_TAIL="${TOK: -6}"
cfgfile="$TMP/config.json"

# ---- 5. curl 自检（服务端半边）----
echo "== self-checks =="
fail=0
ck() { # ck <名字> <期望> <实际>
  if [ "$2" = "$3" ]; then echo "  ok  $1 = $3"
  else echo "  FAIL $1：want $2 got $3"; fail=1; fi
}
has() { # has <text> <needle> — 字面包含（here-string 避免大页管道提前关断）
  grep -qF -e "$2" <<< "$1" && echo yes || echo no
}
rpcc() { # rpcc <method> <params-json>
  curl -s -X POST "$BASE/rpc?token=$TOK" -H 'Content-Type: application/json' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"$1\",\"params\":$2}"
}
# 取数器：都从 stdin 读 JSON-RPC 信封，并自动剥掉 result 层——settings/*
# 的回包是 {"jsonrpc","id","result":{…}}，直接按顶层取会全空。
jget() { # jget <field> — 标量原样（数字十进制 / true·false / null → 空）
  python3 -c '
import json,sys
env=json.load(sys.stdin)
d=env.get("result", env)
v=d.get(sys.argv[1])
if isinstance(v,bool): print("true" if v else "false")
elif v is None: print("")
else: print(v)' "$1" 2>/dev/null || echo "?"
}
arrlen() { # arrlen <field> — 顶层数组元素数
  python3 -c '
import json,sys
env=json.load(sys.stdin)
d=env.get("result", env)
print(len(d.get(sys.argv[1]) or []))' "$1" 2>/dev/null || echo "?"
}
inarr() { # inarr <field> <value> — 顶层数组是否含该值（yes/no）
  python3 -c '
import json,sys
env=json.load(sys.stdin)
d=env.get("result", env)
print("yes" if sys.argv[2] in (d.get(sys.argv[1]) or []) else "no")' "$1" "$2" 2>/dev/null || echo "?"
}
topget() { # topget <file> <key> — 配置文件顶层键的 JSON 值（不存在 → 空）
  python3 -c '
import json,sys
obj=json.load(open(sys.argv[1]))
v=obj.get(sys.argv[2])
print("" if v is None else json.dumps(v,ensure_ascii=False,separators=(",",":")))' "$1" "$2" 2>/dev/null || echo "?"
}
errcode() { # errcode — JSON-RPC error.code（没有 error 块则空）
  python3 -c '
import json,sys
env=json.load(sys.stdin)
e=env.get("error") or {}
print(e.get("code",""))' 2>/dev/null || echo "?"
}

page=$(curl -s "$BASE/")
ck "GET / 带设置面板骨架" "yes" "$(has "$page" 'id="set-body"')"
ck "GET / 服务配置控件：模型下拉/温度数字框/自动压缩开关" "yes" \
  "$(has "$page" "id: 'set-model'")"
ck "GET / 温度占位写清留空语义" "yes" "$(has "$page" '留空 = 车道默认，不发行该键')"
ck "GET / 不再有只读口径文案" "no" "$(has "$page" '这些值只读')"
# 返工第 2 轮：默认模型 = 新对话的默认值（会话粘性的老对话不随它变），
# 页面上这一句必须真在——静态串是这条语义的唯一载体。
ck "GET / 默认模型 hint 落「新对话」口径" "yes" "$(has "$page" '新对话的默认值')"
ck "GET / live 行限定默认模型只影响新对话" "yes" "$(has "$page" '默认模型只影响新对话')"

cfg=$(rpcc settings/get '{}')
ck "settings/get 全字段在场" "yes" \
  "$(printf '%s' "$cfg" | grep -q '"default_provider":"deepseek"' && echo yes || echo no)"
ck "settings/get max_concurrency=6（配置值不是默认 4）" "6" "$(printf %s "$cfg" | jget max_concurrency)"
ck "settings/get yolo=true" "true" "$(printf %s "$cfg" | jget yolo)"
ck "settings/get web_addr=$ADDR" "$ADDR" "$(printf %s "$cfg" | jget web_addr)"
ck "settings/get auto_compact_tokens=350000" "350000" "$(printf %s "$cfg" | jget auto_compact_tokens)"
ck "settings/get 温度未设（键不出现）" "no" "$(has "$cfg" '"temperature"')"
ck "settings/get 候选项目 2 条" "2" "$(printf %s "$cfg" | arrlen projects)"

models=$(rpcc settings/models '{}')
ck "settings/models 仅两把有凭据车道（deepseek + glm）" "2" \
  "$(printf '%s' "$models" | grep -o '"lane":' | wc -l | tr -d ' ')"
ck "settings/models deepseek 行来自 curation 表" "yes" "$(has "$models" '"deepseek-flash"')"
ck "settings/models glm 行来自 curation 表" "yes" "$(has "$models" '"glm-5.3"')"

# 写口：live / restart 分组 + 真落盘 + 非法值不动文件。
before=$(cat "$cfgfile")
ws=$(rpcc settings/set '{"model":"deepseek-flash","temperature":0.7,"serve.max_concurrency":5}')
ck "settings/set applied 三项（model/temperature/serve.max_concurrency）" "3" \
  "$(printf %s "$ws" | arrlen applied)"
ck "live 组含 model" "yes" "$(printf %s "$ws" | inarr live model)"
ck "restart 组含 serve.max_concurrency" "yes" "$(printf %s "$ws" | inarr restart serve.max_concurrency)"
ck "写后 settings/get 回读 model=deepseek-flash" "deepseek-flash" "$(rpcc settings/get '{}' | jget model)"
ck "写后 settings/get 回读 temperature=0.7" "0.7" "$(rpcc settings/get '{}' | jget temperature)"
ck "写后 settings/get 回读 max_concurrency=5" "5" "$(rpcc settings/get '{}' | jget max_concurrency)"
ck "配置文件真出现 temperature=0.7" "0.7" "$(topget "$cfgfile" temperature)"

# 清空温度 = 删键（不是写 0：前缀缓存口径）。
rpcc settings/set '{"temperature":null}' >/dev/null
ck "temperature:null 后配置文件不再有该键" "" "$(topget "$cfgfile" temperature)"
ck "temperature:null 后 settings/get 不回 0" "no" "$(has "$(rpcc settings/get '{}')" '"temperature"')"

# 非法值：被拒且文件字节不变（写口校验在写之前）。
snap=$(cat "$cfgfile")
code=$(rpcc settings/set '{"serve.max_concurrency":99}' | errcode)
ck "非法并发 99 → -32602" "-32602" "$code"
code=$(rpcc settings/set '{"serve.web_addr":"0.0.0.0:8790"}' | errcode)
ck "非法 web 监听 → -32602" "-32602" "$code"
code=$(rpcc settings/set "{\"serve.projects\":[\"$TMP/nope\"]}" | errcode)
ck "不存在的项目路径 → -32602" "-32602" "$code"
code=$(rpcc settings/set '{"auto_compact.at_tokens":500}' | errcode)
ck "自动压缩低于 1000 → -32602" "-32602" "$code"
code=$(rpcc settings/set '{"auto_compact.at_fraction":1.5}' | errcode)
ck "比例越界 1.5 → -32602" "-32602" "$code"
code=$(rpcc settings/set '{"temperature":3}' | errcode)
ck "温度越界 3 → -32602" "-32602" "$code"
ck "非法调用后配置文件字节不变" "yes" \
  "$([ "$snap" = "$(cat "$cfgfile")" ] && echo yes || echo no)"

# 自动压缩二选一：切到比例口径时 at_tokens 键被移除，反之亦然。
rpcc settings/set '{"auto_compact.at_fraction":0.35,"auto_compact.at_tokens":null}' >/dev/null
ck "切比例后配置文件 at_fraction=0.35" '{"at_fraction":0.35}' "$(topget "$cfgfile" auto_compact)"
ck "切比例后 at_tokens 键消失" "no" "$(topget "$cfgfile" auto_compact | grep -q at_tokens && echo yes || echo no)"
rpcc settings/set '{"auto_compact.at_tokens":350000,"auto_compact.at_fraction":null}' >/dev/null
ck "切回 token 数后 at_tokens=350000" '{"at_tokens":350000}' "$(topget "$cfgfile" auto_compact)"
ck "切回后 at_fraction 键消失" "no" "$(topget "$cfgfile" auto_compact | grep -q at_fraction && echo yes || echo no)"

# 候选项目增删：移除一条只剩另一条；加回第三条合法路径。
rpcc settings/set "{\"serve.projects\":[\"$PROJ2\"]}" >/dev/null
ck "移除后候选项目 1 条" "1" "$(rpcc settings/get '{}' | arrlen projects)"
rpcc settings/set "{\"serve.projects\":[\"$PROJ\",\"$PROJ2\"]}" >/dev/null
ck "加回后候选项目 2 条" "2" "$(rpcc settings/get '{}' | arrlen projects)"
# 复原成无头景的起点（并发 6 / 自动压缩 350000 / 温度未设）。
rpcc settings/set '{"serve.max_concurrency":6,"model":null}' >/dev/null

[ "$fail" = 0 ] || { echo "自检有 FAIL——浏览器验收前先修"; exit 1; }

# ---- 6. 浏览器验收：无头或人工 ----
CHROME_BIN="${CHROME:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}"
NODE_BIN="$(command -v node || true)"
HEADLESS=1
[ -x "$CHROME_BIN" ] || HEADLESS=0
[ -n "$NODE_BIN" ] || HEADLESS=0
if [ "$HEADLESS" = "1" ]; then
  echo "== headless（Chrome + node CDP）=="
  "$NODE_BIN" "$HERE/web-settings-headless.mjs" "$URL" "$TOK_TAIL" "$PROJ" "$PROJ2" \
    --chrome "$CHROME_BIN" &
  NODE_PID=$!
  wait "$NODE_PID"; rc=$?
  NODE_PID=""
  [ "$rc" = 0 ] || exit 1
  echo "无头验收全绿。现场已清理（KEEP=1 可保留复跑）"
  exit 0
fi

# 无人值守（c_gqo32q 口径）：无头条件缺 + stdin 非 TTY 报环境能力缺。
if [ ! -t 0 ]; then
  miss=""
  [ -x "$CHROME_BIN" ] || miss="Chrome（${CHROME_BIN}）"
  [ -n "$NODE_BIN" ] || miss="${miss:+${miss} + }node"
  echo "FAIL: 无头验收条件缺（${miss}）且 stdin 非 TTY——无人值守没有人工清单可走。装上缺的组件或 CHROME=<路径> 重跑。" >&2
  exit 3
fi

cat <<EOF

== 无头条件缺（Chrome/node）——人工手测清单（浏览器）==
  打开：$URL
  1. 点「设置」→「服务配置」tab
  2. 默认 provider / 默认模型是下拉，列出的是有凭据车道（deepseek、glm）；
     默认模型行说明写「新对话的默认值」：改它不会换掉已粘住模型的旧对话
     （改完的 live 行也写明「只影响新对话」）
  3. 温度框留空时占位写「留空 = 车道默认，不发行该键」；填 0.7 后立刻
     保存，表单末尾出两行提示；打开 ~/.seek/config.json（本沙盒是 $cfgfile）
     应见 "temperature": 0.7；清空再保存，该键消失
  4. 并发上限改 5 →「已保存 · 重启 seek serve 生效：并发上限」+
     「已保存 · 下一条消息生效：本次未改」两行；控件显示 5
  5. 并发上限填 99 →「没保存：…out of range…（已恢复原值）」，控件退回 5
  6. 自动压缩开关关/开各试一次；选「按比例」填 0.35 保存，文件里只有
     at_fraction；再选「按 token 数」填 350000，文件里只有 at_tokens
  7. 候选项目：$PROJ / $PROJ2 各一条，点任一条的 ✕ 它消失（重启提示两行）；
     添加框写 $TMP 里任一存在的绝对路径点 ＋，该条出现
  8. web 监听填 0.0.0.0:8790 → 被拒；候选项目填不存在路径 → 被拒
  9. 以上每次保存都读回一致；无任何「改了就生效」的假话（live/restart 分开点名）

按 Enter 结束并清理（KEEP=1 保留现场）…
EOF
read -r _

echo "done"
