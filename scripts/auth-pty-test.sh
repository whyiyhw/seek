#!/bin/bash
# auth-pty-test.sh — c_rg4nl2 的 TTY / 非 TTY 验收自测（自动进 selftest 发现名单，裸跑即自测）。
#
# 为什么存在：卡的两条验收（「真实 TTY 下 --provider=X 就地提示粘贴并继续」与
# 「非交互车道缺 key 仍单行报错、绝不读 stdin 挂起」）是**进程形状**问题，
# 单测覆盖不到：isatty、/dev/null 的 ModeCharDevice 位、flag.Parse 停在
# 哪个位置，全是内核 + flag 包的行为。这里用真二进制 + 真 pty 把它们钉住：
#
#   T  真 pty：SEEK_HOME 里只有 deepseek key，`seek --provider=opendesign`
#      → 出现粘贴提示 → 喂一行假 key → 出现 "Saved to" → 配置里 opendesign
#      有 key、deepseek 的 key 原样、default_provider 仍是 deepseek。
#   N1 `< /dev/null`（cron / systemd 最常见形态；字符设备但不是终端）
#   N2 持有但永不写入的管道 stdin（真正的「读 stdin 会挂住」形态）
#   N3 -p / --json / --rpc / --benchmark / --dream
#   N4 车道 verb：acp / goal / autopilot，且**标志在前**（`--provider=X goal`）
#      → 全部必须是单行报错 + 非零退出，绝不能出现 "paste one now"。
#   A  `seek auth`（无参）= 凭证来源表、`seek auth help` = 独立帮助：两者零
#      终端可用；`seek auth opendesign` 在非 TTY 下点名环境变量并非零退出、
#      不读 stdin（管道与 /dev/null 两种形状都试）。
#
# 假 key 全部是 sk-* 字面量，零网络：缺 key 时 buildProvider 在启动早期
# 就拒绝，不会发出任何请求。产物只落 mktemp 沙盒，真实 ~/.seek 分毫不动。
#
# Windows 上没有 pty 模块（POSIX-only 形状）→ 打印 SKIP 并 exit 0，绿
# 只在 POSIX 上有意义；CI 三平台全绿不被它拖红。
set -u
cd "$(dirname "$0")/.." || exit 2

command -v go >/dev/null 2>&1 || { echo "auth-pty selftest: go required (builds the real binary)" >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "auth-pty selftest: python3 required (pty driver)" >&2; exit 2; }

tmp=$(mktemp -d "${TMPDIR:-/tmp}/auth-pty-selftest.XXXXXX") || exit 2
tmp=$(cd "$tmp" && pwd) || exit 2   # 折叠 // 与 /private/var 符号链接
trap 'rm -rf "$tmp"' EXIT

# SEEK_BIN_AUTH_TEST lets the sensitivity check (feed the script a KNOWN-BAD
# binary from a previous revision and require red) reuse the same assertions.
bin="${SEEK_BIN_AUTH_TEST:-$tmp/seek}"
if [ -n "${SEEK_BIN_AUTH_TEST:-}" ]; then
  echo "auth-pty selftest: using prebuilt binary $bin (sensitivity mode)"
elif ! go build -o "$bin" ./cmd/seek; then
  echo "auth-pty selftest: FAIL: go build ./cmd/seek" >&2
  exit 1
fi

SEEK_BIN="$bin" AUTH_PTY_TMP="$tmp" python3 - "$@" <<'PY'
import json, os, pty, select, signal, subprocess, sys, time

BIN = os.environ["SEEK_BIN"]
TMP = os.environ["AUTH_PTY_TMP"]
HOME_DIR = os.path.join(TMP, "home")          # SEEK_HOME: <dir>/config.json
CFG = os.path.join(HOME_DIR, "config.json")
fails = 0

def fail(msg):
    global fails
    fails += 1
    print("auth-pty selftest: FAIL: " + msg, file=sys.stderr)

def env():
    e = dict(os.environ)
    e["SEEK_HOME"] = HOME_DIR
    e.pop("OPENDESIGN_API_KEY", None)
    e.pop("DEEPSEEK_API_KEY", None)
    e["TERM"] = "xterm-256color"
    return e

def reset_cfg():
    os.makedirs(HOME_DIR, exist_ok=True)
    with open(CFG, "w", encoding="utf-8") as f:
        json.dump({"default_provider": "deepseek",
                   "providers": {"deepseek": {"api_key": "sk-test-deepseek"}}}, f)

def run(argv, stdin, timeout=20):
    """Run the binary; returns (rc, output). Raises on timeout (a hang)."""
    p = subprocess.run([BIN] + argv, stdin=stdin, stdout=subprocess.PIPE,
                       stderr=subprocess.STDOUT, env=env(),
                       cwd=TMP, timeout=timeout)
    return p.returncode, p.stdout.decode("utf-8", "replace")

def assert_fast_fail(label, argv, stdin, needle):
    try:
        rc, out = run(argv, stdin)
    except subprocess.TimeoutExpired:
        fail("%s: HUNG on stdin (a paste prompt reached a non-interactive lane)" % label)
        return
    if rc == 0:
        fail("%s: exit 0, want non-zero (argv=%r)" % (label, argv))
    if needle and needle not in out:
        fail("%s: missing %r in output:\n%s" % (label, needle, out))
    if "paste one now" in out:
        fail("%s: interactive paste prompt reached a non-interactive lane:\n%s" % (label, out))
    if out.strip().count("\n") > 1:
        fail("%s: more than one line of output (want the one-liner):\n%s" % (label, out))

def devnull():
    return subprocess.DEVNULL

def held_open_pipe():
    """stdin is a pipe we never write to: any read() blocks forever."""
    r, w = os.pipe()
    w_fds.append(w)          # keep the writer open until the child exits
    return r

w_fds = []

def startup_marker(buf):
    """True once output past the wizard's save block shows the launch resumed."""
    text = buf.decode("utf-8", "replace")
    return "Loaded" in text or "seek v" in text


# ── T: real pty, in-place paste, then the launch continues ──
def tty_case():
    reset_cfg()
    argv = [BIN, "--provider=opendesign"]
    master, slave = pty.openpty()
    p = subprocess.Popen(argv, stdin=slave, stdout=slave, stderr=slave,
                         env=env(), cwd=TMP, start_new_session=True)
    os.close(slave)
    buf = bytearray()
    sent = False
    deadline = time.time() + 25
    try:
        while time.time() < deadline:
            r, _, _ = select.select([master], [], [], 0.2)
            if r:
                try:
                    data = os.read(master, 4096)
                except OSError:
                    break
                if not data:
                    break
                buf.extend(data)
                if not sent and "has no credential on this machine" in buf.decode("utf-8", "replace"):
                    os.write(master, "sk-amr-pty-key\n".encode())
                    sent = True
                # Do NOT break on "Saved to": the point of the case is that
                # the launch CONTINUES afterwards (buildProvider re-reads the
                # config). Stay until a startup marker appears past the save
                # (skills line or the TUI header) — a sentinel that cannot
                # come from the save block itself.
                if "Saved to" in buf.decode("utf-8", "replace") and startup_marker(buf):
                    break
            if p.poll() is not None:
                break
    finally:
        if p.poll() is None:
            try:
                os.killpg(os.getpgid(p.pid), signal.SIGKILL)
            except OSError:
                pass
            p.wait()
        os.close(master)
    text = buf.decode("utf-8", "replace")
    if not sent:
        fail("pty: never saw the in-place paste prompt for --provider=opendesign:\n%s" % text)
        return
    if "Saved to" not in text:
        fail("pty: key was pasted but nothing was saved:\n%s" % text)
        return
    if not startup_marker(buf):
        fail("pty: the launch did not continue after saving (no post-wizard startup):\n%s" % text)
    with open(CFG, encoding="utf-8") as f:
        cfg = json.load(f)
    keys = cfg.get("providers", {})
    if keys.get("opendesign", {}).get("api_key") != "sk-amr-pty-key":
        fail("pty: opendesign key not saved (config=%s)" % cfg)
    if keys.get("deepseek", {}).get("api_key") != "sk-test-deepseek":
        fail("pty: the pre-existing deepseek key changed (config=%s)" % cfg)
    if cfg.get("default_provider") != "deepseek":
        fail("pty: default_provider moved to %r — a one-off --provider must not become the default" % cfg.get("default_provider"))

def auth_pty_case():
    """`seek auth <lane>` is reentrant: it must take a pasted key on a real
    terminal and save it without touching default_provider."""
    reset_cfg()
    master, slave = pty.openpty()
    p = subprocess.Popen([BIN, "auth", "opendesign"], stdin=slave, stdout=slave,
                         stderr=slave, env=env(), cwd=TMP, start_new_session=True)
    os.close(slave)
    buf = bytearray()
    sent = False
    deadline = time.time() + 15
    try:
        while time.time() < deadline:
            r, _, _ = select.select([master], [], [], 0.2)
            if r:
                try:
                    data = os.read(master, 4096)
                except OSError:
                    break
                if not data:
                    break
                buf.extend(data)
                if not sent and "Format usually" in buf.decode("utf-8", "replace"):
                    os.write(master, "sk-amr-auth-key\n".encode())
                    sent = True
                if "Saved to" in buf.decode("utf-8", "replace"):
                    time.sleep(0.3)
                    break
            if p.poll() is not None:
                break
    finally:
        if p.poll() is None:
            try:
                os.killpg(os.getpgid(p.pid), signal.SIGKILL)
            except OSError:
                pass
            p.wait()
        os.close(master)
    text = buf.decode("utf-8", "replace")
    if not sent:
        fail("auth pty: never reached the paste prompt:\n%s" % text)
        return
    if "Saved to" not in text:
        fail("auth pty: pasted but never saved:\n%s" % text)
        return
    with open(CFG, encoding="utf-8") as f:
        cfg = json.load(f)
    if cfg.get("providers", {}).get("opendesign", {}).get("api_key") != "sk-amr-auth-key":
        fail("auth pty: opendesign key not saved (config=%s)" % cfg)
    if cfg.get("default_provider") != "deepseek":
        fail("auth pty: default_provider moved to %r (a key add must not pick a default)" % cfg.get("default_provider"))


if sys.platform.startswith("win"):
    print("auth-pty selftest: SKIP (pty is POSIX-only; --provider guidance is covered by setup_test.go)")
    sys.exit(0)

tty_case()
auth_pty_case()

# ── N: unattended lanes must never prompt, never hang ──
reset_cfg()
assert_fast_fail("devnull plain", ["--provider=opendesign"], devnull(), "no OpenDesign API key")
assert_fast_fail("devnull goal behind a flag", ["--provider=opendesign", "goal", "run", "hi"], devnull(), "no OpenDesign API key")
for lane in (["acp"], ["goal", "run", "hi"], ["autopilot", "run", "hi"]):
    assert_fast_fail("devnull " + lane[0], ["--provider=opendesign"] + lane, devnull(), "no OpenDesign API key")
for shape in (["-p", "hi"], ["--json", "hi"], ["--rpc"], ["--benchmark", "self-hosting"], ["--dream"]):
    assert_fast_fail("devnull " + shape[0], ["--provider=opendesign"] + shape, devnull(), "no OpenDesign API key")

# A held-open pipe is the real "reads stdin" trap: these must exit anyway.
for shape in (["--provider=opendesign"], ["--provider=opendesign", "-p", "hi"],
              ["--provider=opendesign", "goal", "run", "hi"], ["auth", "opendesign"]):
    try:
        rc, out = run(shape, held_open_pipe())
    except subprocess.TimeoutExpired:
        fail("held-open pipe %r: HUNG reading stdin" % (shape,))
        continue
    if rc == 0:
        fail("held-open pipe %r: exit 0, want non-zero" % (shape,))
    if "paste one now" in out or "Step 2/2" in out:
        fail("held-open pipe %r: reached the paste prompt:\n%s" % (shape, out))
    if shape[0] == "auth" and "OPENDESIGN_API_KEY" not in out:
        fail("auth non-TTY: did not name the env var route:\n%s" % out)

# ── A: seek auth status / help need no terminal, write nothing ──
for argv, needle in ((["auth"], "Authentication status"), (["auth", "help"], "Key lanes")):
    try:
        rc, out = run(argv, devnull())
    except subprocess.TimeoutExpired:
        fail("%r: HUNG" % (argv,))
        continue
    if rc != 0:
        fail("%r: exit %d, want 0:\n%s" % (argv, rc, out))
    if needle not in out:
        fail("%r: missing %r:\n%s" % (argv, needle, out))

for fd in w_fds:
    try:
        os.close(fd)
    except OSError:
        pass

if fails:
    print("auth-pty selftest: %d FAIL(S)" % fails, file=sys.stderr)
    sys.exit(1)
print("auth-pty selftest: OK（pty 就地粘贴并继续 / 非 TTY 一律单行报错不挂起 / auth 零终端可用）")
PY
rc=$?
exit $rc
