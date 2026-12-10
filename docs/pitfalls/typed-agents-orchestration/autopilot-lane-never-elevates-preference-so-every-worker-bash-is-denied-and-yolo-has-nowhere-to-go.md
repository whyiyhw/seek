### `seek autopilot run` 车道从不升 pref，且 `--yolo` 没有可表达的位置——产线 subagent 的 bash 全被拒
- **Saw**: 2026-11-21（c_2aymtn）worker 的 `edit`/`write` 过，`bash` 全拒 `permission denied: bash is gated; re-run seek with --yolo …`。
- **Why**: `run()` 只有 `goalMode` 分支 `SetPref(PrefYolo)`，autopilot 留 `PrefDeny`，子代理经 `ParentPolicy.Spawn` 只降不升。`--yolo` 无处放：`autopilot run "g" --yolo` 被 flag.Parse 折进 goal 串，`--yolo autopilot run` 让 `os.Args[1]` 判不出车道。
- **Fix**（c_skczdu）：车道探测读 `flag.Args()`；`initialPreference` 解出 Yolo，仍受 `LaneAutopilot` 闸（拒 `git push`）；flag 放子命令后显式报错；cron 计费闸（c_kdblc4）改判 `autopilotLane`。测试：`TestAutopilotInvocation`、`TestAutopilotFlagShapesE2E`、`TestAutopilotCronGate_E2EFiresOnFlagLedShape`。
- **Lesson**: 无人车道的 pref 必须车道自升；`os.Args[1]`→`flag.Args()` 不是单点替换——`grep 'os.Args\[1\]'` 每处都是闸，漏一处即静默绕闸。
- **Refs**: `cmd/seek/autopilot_lane.go`、`cmd/seek/main.go`（`resolveAutopilotCronLane`）、`internal/subagent/manager.go`
