# seek Autopilot — 无人值守编排 / Unattended orchestration

Autopilot 让 seek **在无人值守时自主完成复杂任务**：接收一个目标 → 分解为子任务 → 并行 spawn 隔离的 worktree 子代理 → 聚合结果 → 本地 commit。它把你的项目变成一个**睡觉时也在工作的团队**。

> Autopilot lets seek complete complex goals **while you're away**: take a goal → decompose → parallel worktree sub-agents → aggregate → local commit. It turns your project into a **team that works while you sleep**.

设计与决策见 [`docs/prd/archive/feature-autopilot.md`](prd/archive/feature-autopilot.md)。

---

## 1. 快速开始 / Quick start

```bash
# 一条命令完成：分解→并行 worktree fleet→commit→报告
seek autopilot run "重构 User 模型，添加邮箱验证字段，更新相关 service 和 test"

# 查看结果摘要（含 per-task commit SHA）
→ [autopilot] 4/4 tasks succeeded
  User model: 添加 email_verified 字段 + 迁移 (abc1234)
  Service: 添加 verifyEmail 方法 (def5678)
  Tests: User + Service 单元测试 (ghi9012)
  Docs: 更新字段文档 (jkl3456)
```

### 工作原理

```
"重构 User 模型…"
     │
     ▼
  Decomposer (DeepSeek) ──→ 任务列表
     │                        ├─ 1. User model 字段
     │                        ├─ 2. Service 方法
     │                        ├─ 3. Test 用例
     │                        └─ 4. 文档更新
     │
     ▼
  Fleet (并行 worktree 子代理)
     ├─ worktree-1 → edit → 本地 commit
     ├─ worktree-2 → edit → 本地 commit
     ├─ worktree-3 → edit → 本地 commit
     └─ worktree-4 → edit → 本地 commit
     │
     ▼
  Report ──→ 摘要 + 每个任务的 commit SHA
```

---

## 2. 安全边界 / Safety (design-first)

Autopilot 的**默认安全姿态是保守的**：

| 保护层 | 说明 |
|--------|------|
| **Worktree 隔离** | 每个子代理在独立的 git worktree 中工作，与主树物理隔离 |
| **No-remote 守卫** | 所有子代理的 `bash` 拒绝 `git push` / `git remote` 等远程操作——只产生本地 commit |
| **OS 沙箱**（macOS / Linux） | 子代理的 bash 被 seatbelt/landlock 限定在自己的 worktree 目录内（见 [`guide-sandbox.md`](guide-sandbox.md)） |
| **Per-task commit** | 每个子任务成功时产生一个本地 commit，你早上 review + push |
| **无默认远程操作** | 不会自动 push / 开 PR，除非显式 opt-in（未来 `--open-pr`） |

> **一句话**：autopilot 产出本地 commit + 摘要，人在早上 review 再合。不会"睡着时代码被推到生产"。

---

## 3. 前提条件 / Prerequisites

1. **一个 seek 二进制**（>= v0.8.0）
2. **配置文件好的 provider / API key**（`~/.seek/config.json` 或环境变量）
3. **在当前 git 仓库内执行**（autopilot 需要 git worktree 支持）
4. **沙箱**（可选但推荐）：macOS 自动检测 `sandbox-exec`；Linux 需要内核 >= 5.13（Landlock）

---

## 4. CLI 用法 / Command reference

```bash
seek autopilot run "<goal>"           # 执行一个目标
seek --yolo autopilot run "<goal>"    # 同上（自动等价：车道自升 yolo，见下）
```

| 参数 | 说明 |
|------|------|
| `"<goal>"` | 用引号包裹的自然语言目标。越具体越好。例：`"为 README 添加安装指南的 macOS 截图"` |

当前为 MVP，暂无可选 flags。未来会添加 `--model`、`--max-tasks`、`--open-pr` 等扩展。

**flag 位置**：Go 的 `flag.Parse` 在第一个位置参数处停止，`autopilot` 就是位置参数 —— 所以**所有 flag 必须写在子命令之前**。车道探测读的是 `flag.Parse` 之后剩下的位置参数（不是 `argv[1]`），因此 `seek --yolo autopilot run "<goal>"` 可用（`--provider` / `--model` 等同理）。

```bash
seek autopilot run "g" --yolo     # ✗ 报错「"--yolo" is a flag… put it BEFORE the subcommand」，不会把 flag 折进 goal
```

错误信息会点名出错的那个 flag，并给出该 flag 的正确位置，不是一律提示 `--yolo`。

**权限姿态**：autopilot 车道**自动升到 yolo**（无人可问，且 no-remote 堡 `LaneAutopilot` 仍拒 `git push` / PR 类远程变更，只放行本地 edit/bash——这是车道默认，可用 `remote_guard.lanes.autopilot` / `$SEEK_REMOTE_GUARD` 关掉，见 [guide-config.md](guide-config.md) 「No-remote 守卫」）。所以 worker 能跑 `go test ./...`，「done」才可能是"自己验过"的 done。`--yolo` 在这个车道可写可不写——它只是显式确认，不会让车道更松。历史缺陷（pref 停在 deny，worker bash 全拒）见 [`docs/pitfalls/typed-agents-orchestration/autopilot-lane-never-elevates-preference…`](pitfalls/typed-agents-orchestration/autopilot-lane-never-elevates-preference-so-every-worker-bash-is-denied-and-yolo-has-nowhere-to-go.md)。

**cron 计费闸**：cron 触发的 run（`SEEK_AUTOPILOT_CRON` 非空）在 metered 车道上若无 `SEEK_AUTOPILOT_ALLOW_METERED` 会直接拒跑（v8 §9.1，见 [`guide-cron.md`](guide-cron.md)）。这道闸也是按**解析出来的车道**判定的，所以 `seek --yolo autopilot run` 这种 flag 在前的新形状同样绕不过去。

也可以在 cron 中使用：

```bash
# 每天检查 CI 状态（结合 cron）
seek cron create --name nightly-refactor --at @daily --autopilot "清理过期 TODO 注释"

# 或直接注册一次性任务（模型自排的 schedule_wakeup 工具已退役，
# 需要"一小时后检查这个"时用 --max-runs 1 创建一次性 job）
seek cron create --name check-ci-later --at @every 1h --max-runs 1 "检查 CI 结果并汇报"
```

---

## 5. 输出解读 / Understanding the report

运行完成后 autopilot 输出类似：

```
[autopilot: 分解] "重构 User 模型…" → 4 个子任务
  ├─ 1. 修改 User 结构体，添加 email_verified, verified_at 字段
  ├─ 2. 添加 verifyEmail 方法和相关校验
  ├─ 3. 编写 model + service 单元测试
  └─ 4. 更新 API 文档

[autopilot: fleet] 4/4 子代理完成
  ✓ task 1: commit abc1234 (worktree-1)
  ✓ task 2: commit def5678 (worktree-2)
  ✓ task 3: commit ghi9012 (worktree-3)
  ✓ task 4: commit jkl3456 (worktree-4)

[autopilot: 摘要]
  4 个任务全部成功。所有改动均已本地 commit。
  建议 review 后手动 push：
    git log --oneline origin/main..HEAD
```

你有三种方式 review 结果：

```bash
# 查看 autopilot 产生的所有 commit
git log --all --oneline

# 复查每个 worktree（清理前）
seek worktree list

# 丢弃不满意的 worktree 改动
seek worktree remove <name>
```

---

## 6. 故障排查 / Troubleshooting

| 现象 | 原因与解决 |
|------|-----------|
| `autopilot requires a saved session in a git repo` | 不在 git 仓库内，或用了 `--no-save`。在 git 项目中运行 |
| `autopilot requires a model provider` | 未配置 API key。运行 `seek setup` |
| 子代理全部失败 | 常见原因：目标过于模糊（"改进项目"）或太大。尝试更具体的指令，如"为 User 模型添加 email_verified 字段" |
| `usage: seek autopilot run "<goal>"` | 只输入了 `seek autopilot` 没加 `run`。正确语法：`seek autopilot run "你的目标"` |

---

## 7. 与 cron / push 集成 / Integration

Autopilot 与 seek 的时序子系统天然集成：

- **cron 定时触发**：`seek cron create --name auto-refactor --at @daily --autopilot "清理过期 TODO"`
- **完成后通知**：autopilot 使用 cron 的推送通知通道，可 push 到手机 / Slack（见 [`guide-webhooks.md`](guide-webhooks.md)）
- **verdict 台账**：每次 run 结束在 `SEEK_HOME/autopilot/reports.jsonl` 追加一行 JSON（时间戳 / goal / run 级 verdict / pass-doubt-fail 计数 / model / token 与成本 / git Δ / judge 错误），可积累、可脚本化统计。写失败只进 stderr，不影响 run 结果

---

> **下一步**：了解子代理如何安全地隔离执行 → [`guide-sandbox.md`](guide-sandbox.md)（OS 沙箱）
