#!/usr/bin/env python3
"""c_n4p44k 手测记录裁剪器。

SEEK_ACP_LOG 是逐帧原始日志，一次运行就带几十上百 KB 的工具输出转储
(read 回显、terminal/output)，整份进仓库太重。这里只留「判据帧」：

  - initialize 的 clientInfo（一行；capabilities 裁掉）
  - session/set_mode / session/new / session/load（方法是判据）
  - 带 modes 的 session/load / session/new 应答（compact 成
    `RESULT-modes {...}`——load 后从零起步就看这一行）
  - session/update 里的 current_mode_update（模式推送）
  - session/update 里的 plan（清单）
  - session/update 里的 _seek_turn_stop（turn 结局）
  - 名为 bash 的 tool_call / tool_call_update（起止两帧，cancel 场景靠它）
  - session/request_permission 的 options（审批菜单的形态）+ 它的 result
  - rawOutput 里以 "[plan:" 开头的 propose 工具结果

**帧重组**：TraceLog 按 write(2) 落盘，一次协议写的读侧可能分批到达，于是
一帧 JSON 会跨多行（每行各自带 `<ts> pid=<pid> <<|>> ` 前缀）。直接逐行
json.loads 会把大帧（session/load 的请求、它的 modes 应答）整条丢掉——
c_n4p44k 上一轮的裁剪就是这样丢了 load 证据。这里按 (pid, 方向) 累积，
能 parse 即成一帧。

用法：extract-frames.py <raw.log> > <trimmed.log>
"""
import json
import re
import sys

PREFIX = re.compile(r"^(\d{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z) pid=(\d+) (<<|>>) ")
KEEP_UPDATES = {"current_mode_update", "plan", "_seek_turn_stop"}
MAX_OPTIONS_LINE = 1200  # option 名字很长；保留整张菜单，但裁掉 toolCall.content
MAX_BUFFER = 256 * 1024  # 迟迟 parse 不了的残帧不无限累积


def frames(path):
    """Yield (ts, pid, dir, dict) for every reassembled JSON frame."""
    buf = {}  # (pid, dir) -> [ts, text]
    for line in open(path, "rb").read().decode("utf-8", "replace").splitlines():
        m = PREFIX.match(line)
        if not m:
            continue
        ts, pid, d, body = m.group(1), m.group(2), m.group(3), line[m.end():]
        key = (pid, d)
        cur = buf.get(key)
        if cur is None:
            cur = buf[key] = [ts, body]
        else:
            cur[1] += body
        if len(cur[1]) > MAX_BUFFER:
            buf.pop(key, None)
            continue
        text = cur[1]
        # 只在可能闭合的位置尝试 parse，避免每行都付一次 json.loads。
        if text.rstrip() and text.rstrip()[-1] not in "}]" and not text.rstrip().endswith('"'):
            continue
        try:
            d_obj = json.loads(text)
        except json.JSONDecodeError:
            continue
        buf.pop(key, None)
        yield cur[0], pid, d, d_obj


def interesting(d):
    m = d.get("method")
    if m in ("initialize", "session/new", "session/set_mode", "session/load", "session/cancel", "session/prompt"):
        return True
    if m == "session/request_permission":
        return True
    res = d.get("result")
    if isinstance(res, dict) and "modes" in res:
        return True
    if m == "session/update":
        u = d["params"]["update"]
        if u.get("sessionUpdate") in KEEP_UPDATES:
            return True
        if u.get("name") == "bash":
            return True
        raw = u.get("rawOutput")
        if isinstance(raw, str) and raw.startswith("[plan:"):
            return True
        if isinstance(raw, dict) and str(raw.get("output", "")).startswith("[plan:"):
            return True
    return False


def trim(d):
    d = dict(d)
    if d.get("method") == "session/request_permission":
        p = dict(d["params"])
        tc = dict(p.get("toolCall", {}))
        tc.pop("content", None)  # 正文和 options 同源，去重
        p["toolCall"] = tc
        d["params"] = p
    if d.get("method") == "initialize":
        p = dict(d["params"])
        p.pop("clientCapabilities", None)  # 保留 clientInfo 就够定位客户端版本
        d["params"] = p
    if d.get("method") in ("session/new", "session/load"):
        p = dict(d["params"])
        p.pop("mcpServers", None)  # 带 Bearer，且不是判据
        d["params"] = p
    if d.get("method") == "session/prompt":
        p = dict(d["params"])
        text = "".join(s.get("text", "") for s in p.get("prompt", []) if s.get("type") == "text")
        p.pop("prompt", None)
        p["text"] = text.split("<paseo-message")[0].strip()[:300]
        d["params"] = p
    res = d.get("result")
    if isinstance(res, dict) and "modes" in res:
        modes = res["modes"]
        return {
            "RESULT-modes": {
                "currentModeId": modes.get("currentModeId"),
                "availableModes": [m.get("id") for m in modes.get("availableModes", [])],
            }
        }
    return d


def main():
    out = []
    for ts, pid, d, obj in frames(sys.argv[1]):
        if not interesting(obj):
            continue
        body = json.dumps(trim(obj), ensure_ascii=False, separators=(",", ":"))
        if len(body) > MAX_OPTIONS_LINE and obj.get("method") == "session/request_permission":
            body = body[:MAX_OPTIONS_LINE] + " …(truncated)"
        out.append(f"{ts} pid={pid}{d}{body}")
    print("\n".join(out))


if __name__ == "__main__":
    main()
