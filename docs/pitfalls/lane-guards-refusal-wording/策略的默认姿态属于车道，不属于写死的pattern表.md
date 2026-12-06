### 策略的默认姿态写在车道里、不写死在 pattern 表里——同一张表不该服务两种人群
- **Saw**: 2026-12-02（c_wi7hzl）`seek acp` + `SEEK_ACP_YOLO=1`：用户明说推送，模型仍被 no-remote 闸拒绝；c_ajza7r 只改文案。
- **Why**: `internal/autopilot/guard.go` 的 `remotePatterns`/`IsRemoteMutatingOnLane` 只有「车道名进文案」一个参数，**拦不拦**三车道共用一张写死的表；而「有没有人在场」是车道属性：ACP 人就在编辑器里（push 常是用户当场指令），goal/autopilot 才是无人值守。
- **Fix**: `LaneGuardDefault(lane)`（acp 关，goal/autopilot/未知 开——fail closed）；`GuardPolicy{defaults < config remote_guard.lanes < $SEEK_REMOTE_GUARD}`（`ResolveGuardPolicy`）；pattern 表是编译期默认集、配置只能 append，故「不拦 git push」只来自车道被关。e2e 双向（`cmd/seek/remote_guard_e2e_test.go`）。
- **Lesson**: 策略随车道不同时，把结论做成车道属性（表驱动 + 可覆盖）；开关只加不减让「为什么没拦」只有一个答案。
- **Refs**: `internal/config/config.go`（`RemoteGuardConfig`）、`cmd/seek/guard_policy.go`、`docs/guide-config.md`、`docs/guide-zed.md` §5.1；同族 `lane-guards-refusal-wording/闸的拒绝文案是给模型的指令面——写错场合等于教模型绕过.md`
