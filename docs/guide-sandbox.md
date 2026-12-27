# seek OS 沙箱 — 内核级安全边界 / OS sandbox

沙箱是 seek **无人值守安全**的核心。当 autopilot 子代理或 **yolo 车道**（`sandbox.enabled`，见 §4）需要限制子进程的写操作时，沙箱提供**内核级**的 jail——不依赖 Docker、不依赖容器运行时，零额外依赖。

> The sandbox provides **kernel-level** confinement for unattended execution — no Docker, no container runtime, zero extra dependencies.

当前支持两个平台：**macOS Seatbelt** 和 **Linux Landlock**。不支持的平台（Windows、BSD）没有 jail：autopilot 降级为 worktree 逻辑隔离，而 `sandbox.enabled` 会**启动即失败**（failIfUnavailable，见 §4）。

设计与决策见 [`docs/prd/archive/feature-sandbox.md`](prd/archive/feature-sandbox.md)。

---

## 1. 它能做什么 / What it confines

| 操作 | macOS (Seatbelt) | Linux (Landlock) |
|------|-----------------|-------------------|
| **文件读** | ✅ 允许全部 | ✅ 允许全部 |
| **文件写** | ✅ **只允许白名单目录** | ✅ **只允许白名单目录** |
| **网络** | ✅ **默认禁止，可放行** | ❌ Landlock 不管网络 |
| **exec** | ✅ 允许（sandbox-exec 限制）| ✅ 允许 |
| **内核要求** | 内置（需 `sandbox-exec`） | Linux ≥ 5.13（Landlock ABI ≥ 1） |

### macOS
- **Seatbelt**（`sandbox-exec`）：虽然标记为 deprecated，但功能完好，零 cgo，完全符合 seek 的架构（`CGO_ENABLED=0`）
- 网络默认**禁止**，通过 `AllowNetwork` 放行
- 用 SBPL（Seatbelt Profile Language）生成策略

### Linux
- **Landlock**：Linux 内核 LSM，从 5.13 开始可用
- **内核版本校验**：自动探测 ABI 版本并降级不支持的权限（如 `REFER` 需要 ABI 2、`TRUNCATE` 需要 ABI 3、`IOCTL_DEV` 需要 ABI 5）
- 通过 **re-exec trampoline** 实现：进程 exec 自身→应用 landlock→再 exec 目标命令。**fail-closed**——如果 jail 创建失败，进程退出而不执行命令
- **网络不管**——Landlock 不管理网络（这是设计使然）
- 运行 Landlock 需要 `no_new_privs`（trampoline 自动设置）

---

## 2. 如何启用 / How to enable

沙箱默认集成在 autopilot 子代理中，**自动检测**可用性：

```go
// autopilot 模式下，子代理的 bash 自动包砂箱
// macOS: sandbox-exec 存在即可
// Linux: 内核 ≥ 5.13 + Landlock 未禁用
if sandbox.Available() {
    bt = bt.WithSandbox(sandbox.Options{
        WritableDirs: []string{worktreePath},
    })
}
```

主代理的 **yolo 车道**是显式开关（`"sandbox": {"enabled": true}`，§4），走的是**执行时判定**的 gate 而不是上面这种构造时的静态选项——因为 yolo 是运行状态（`/yolo`、`--yolo`、车道自己 elevation），不是启动参数：

```go
// cmd/seek/main.go：一次解析，每条命令重新求值
sandboxGate, err := resolveSandboxGate(bashCfg, policy, sandbox.Available())
if err != nil { return err }               // failIfUnavailable
if sandboxGate != nil { goalBash = goalBash.WithSandboxGate(sandboxGate) }
```

### 验证沙箱是否可用

```bash
# 查看 seek 日志中是否出现 sandbox 相关行（stderr）
seek autopilot run "一个小测试" 2>&1 | grep -i sandbox
```

### Linux 确认 Landlock 支持

```bash
# 检查内核是否支持 Landlock
grep landlock /proc/self/status
# → "Landlock: supported" 或 "not"

# 查看 ABI 版本
cat /proc/sys/kernel/landlock/abi
# → 1、2、3 等（越大功能越多）
```

如果内核不支持但需要 sandbox，可以用系统包管理器升级内核，或回退到 worktree 逻辑隔离（autopilot 默认行为）。

---

## 3. 架构设计 / Architecture

### macOS: seatbelt

```
bash("rm -rf /etc")          sandbox-exec -p <SBPL> rm -rf /etc
     │                              │
     ▼                              ▼
  [denied, writes] ←───   seatbelt 内核模块
                              │
                         read+exec ✅   write: 只允许 worktree/ + /tmp/
                         network ❌
```

### Linux: Landlock trampoline

```
bash("rm -rf /etc")
     │
     ▼
  seek（原进程）
     │  Detects Landlock ABI >= 1
     ▼
  seek re-exec（trampoline argv）
     │  ↓ no_new_privs
     │  ↓ landlock_create_ruleset（fail-closed）
     │  ↓ landlock_restrict_self
     ▼
  /bin/sh -c "rm -rf /etc"
     │
     ▼
  [denied by Landlock——/etc 不在 writable dirs 中]
```

trampoline 的关键设计决策：
- **Fail-closed**：landlock 创建失败 → exit nonzero，绝不降级执行
- **只在子进程生效**：Landlock 加在重新拉起的 trampoline 进程上，只约束它执行的 bash 命令；seek 自己的读/写/edit 工具不受约束（见 §5）
- **ABI 版本掩码**：规避内核版本差异（ABI 1 有 `LANDLOCK_ACCESS_FS_EXECUTE`、ABI 2 有 `REFER` 等）

---

## 4. 用户配置 / User configuration

### yolo 车道：`sandbox` 段（c_5hdekz）

autopilot 的子代理一直有沙箱；**主代理的 yolo 车道**从 c_5hdekz 起可以显式打开，配置项在 `~/.seek/config.json`：

```json
"sandbox": { "enabled": true }
```

- **缺省 = 关**：没有这个段（所有旧配置）行为与之前完全一致，yolo bash 不受约束。
- 打开后，**`Preference == yolo` 的每一条 bash 命令**都被内核 jail 到 project root（`policy.CWD()`）：`touch ../outside.txt` 失败，`echo ok > ./in.txt` 成功。
- **判定用的是 LIVE preference**，不是启动快照：`--yolo`、TUI 的 `/yolo`、`SEEK_ACP_YOLO`、autopilot/goal 车道自己的 elevation，任一时刻生效，从**下一条命令**开始受约束。ACP 车道 `session/new` 的 `Reanchor` 也会把可写根跟着会话走。
- **`failIfUnavailable`**：打开了但本机没有后端（Windows / BSD 无原语，Linux 内核 < 5.13 或 Landlock 被关，macOS 缺 `/usr/bin/sandbox-exec`）→ **启动直接失败**，而不是悄悄不 jail 地跑。安全开关能静默失效比没有开关更糟：用户会因此停止手工复核。
- **只管写，不管读，也不管网络**：见 §5。网络必须保持开放——这个车道从来不是网络受限（no-remote 守卫管的是 `git push`/PR，不是 socket），关掉会让无人值守 worker 的 `go mod download` / `git fetch` 全挂。
- **子代理跟着自己的姿态**：`agent` 工具派出的子代理在同一开关下也按**它自己的 policy** 判定——yolo 会话派生的子代理（继承 yolo）其 bash 同样被 jail 到该子代理的 cwd，ask/plan 姿态的不加 jail。

非 yolo（Ask/Deny，即有人在旁边逐条批准的会话）**不加 jail**：那里的写由人放行，静默拒掉一个人类刚刚批准过的写入是另一种错误。

CLI flag 仍无（未来考虑 `seek sandbox check` / `--sandbox-mode`）。

---

## 5. 已知限制 / Known limitations

| 限制 | 说明 |
|------|------|
| **只挡写，不挡读（本卡范围）** | 当前两端都**不限制读与 exec**：`sandbox_darwin.go` 是 `(allow default)` + `(deny file-write*)`，`internal/sandbox/sandbox.go` 的包注释明写只管写、不管读和 exec。`~/.ssh`、`~/.aws/credentials` 仍可被无人值守的命令读走。**读侧是另一个工程**（c_5hdekz 单独立项）：SBPL 要加 `(deny file-read* (subpath "~/.ssh"))` 一族、并处理「allow default 在前、deny 在后」的覆盖顺序；Landlock 是允许表不是拒绝表，要改成 `LANDLOCK_ACCESS_FS_READ_FILE` 的白名单语义 |
| **只管 bash 子进程** | 内核 jail 套的是 bash 起的子进程（`sandbox.Argv` 包住的 argv）——同一进程里的 `write` / `edit` / `apply_patch` 类工具根本不在它的作用域，yolo 下它们仍能写到 project root 之外。这是**整个沙箱特性**的边界，不是 yolo 接线引入的；把 in-process 工具也约束住需要另一套机制（策略层，而不是内核层） |
| **yolo 会话派生的子代理按「子代理自己的姿态」判定** | `sandbox.enabled` 会传到 `agent` 工具派出的子代理（`bashSandboxYolo`，gate 读**子代理自己**的 policy）：yolo 会话派出的子代理继承 yolo，因此其 bash 也被 jail 到该子代理的 cwd（worktree）；ask/plan 姿态的子代理不受约束（那里有人在逐条批准）。autopilot 车道仍走原来的静态 worktree jail，两套不叠加 |
| **Windows 不支持** | 没有等效的内核级原语，`sandbox.Available() == false`：autopilot 回退 worktree 隔离，`sandbox.enabled` 启动即失败（failIfUnavailable）。`internal/sandbox/platform_test.go` 在该平台显式 skip 并打印原因 |
| **Landlock 不管网络（Linux）** | Linux 端网络只能靠防火墙或 namespace 隔离——未来可考虑 bpf |
| **Seatbelt 已标记 deprecated** | 但无替代方案，功能完好，macOS 未移除 |
| **内核要求** | Linux < 5.13 不支持 Landlock，macOS 需要 sandbox-exec |
| **不可逃逸** | 一旦 landlock 应用，进程无法解除——这是功能而非 bug |
| **`go build`/`go test` 在 jail 里需要可写的 `GOCACHE`** | 默认缓存在 `$HOME/Library/Caches`（macOS）或 `~/.cache/go-build`（Linux），project root 之外 → 第一个构建就 `operation not permitted`。无人值守车道要跑 `go test` 就得让缓存落在可写集合内（`GOCACHE=<project>/.gocache`，或用 `TMPDIR` 默认值）。这是 c_5hdekz 实测撞到的，不写下来会再撞一次 |

---

> **下一步**：了解 autopilot 如何利用沙箱 → [`guide-autopilot.md`](guide-autopilot.md)
> 
> **参考**：Landlock 官方文档 — <https://landlock.io>
