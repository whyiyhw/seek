### 「有 TTY」不等于「stdin 是字符设备」——/dev/null 让无人值守启动停在一个没人能答的粘贴提示上
- **Saw**: `seek --provider=opendesign < /dev/null`（cron / systemd / 服务管理器最常见的手势）在 pty 实测里弹出「opendesign has no credential — paste one now」，然后读 stdin 到 EOF 报 `setup: aborted at key entry`。`seek auth opendesign < /dev/null` 同样进了粘贴分支。用管道 `printf '' | seek ...` 反而正确报单行错误——同一条「非交互」验收项，两种 stdin 形状一个过一个不过。
- **Why**: `stdinIsTTY` 用的是 `stat.Mode()&os.ModeCharDevice != 0`，而 **/dev/null 与 Windows 的 NUL 都是字符设备**。字符设备只回答「是不是按字节流访问」，不回答「有没有人在敲键盘」。PTY 和 /dev/null 在这一位上完全一样，所以 `isTTY` 为真，交互闸放行。
- **Fix**: 卡 `c_rg4nl2`：`stdinIsTTY` 改用 `isatty.IsTerminal || isatty.IsCygwinTerminal`（`cmd/seek/hooks_trust.go` 早就在用同一个判据）；`TestStdinIsTTY_DevNullIsNotATerminal` 直接开 `os.DevNull` 断言为假，把一个平台设施钉进单测。
- **Lesson**: 询问「现在是人还是脚本」时用 `isatty`，不要用 `ModeCharDevice`。反例清单：`/dev/null`、`/dev/zero`、`NUL` 全是字符设备。同样的坑对 `stdinIsPiped`（= `!ModeCharDevice`）成立：它会把 /dev/null 判成「有管道输入」，只是当前恰好没有依赖这一位的路径。
- **Refs**: `cmd/seek/setup.go`、`cmd/seek/main.go`（`startupKeyPromptAllowed` 的调用点）、`cmd/seek/hooks_trust.go`（正确判据的先例）。
