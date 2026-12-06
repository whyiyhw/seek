### serve 把启动快照灌进子进程 argv，让「live」的写口静默不生效
- **Saw**: `settings/set` 把 `model`/`temperature` 标为 `live`，写完发消息子进程仍跑旧模型；两侧测试各自绿（写口测文件、执行器测 argv）。
- **Why**: `internal/servecli` 的 `executorConfig` 把启动时的 `cfg.ModelOr("")` / `cfg.TemperatureValue()` 灌进 `controlplane.ExecutorConfig.Model/Temperature`，`attempt` 每轮拼 argv 追加 `--model`/`--temperature`；子进程虽重读 config.json（`cmd/seek` 唯一读点），显式旗标压过它，直到 `seek serve` 重启。
- **Fix**: 净删 `ExecutorConfig` 的 `Model`/`Temperature` 与两处 argv 追加，只留 `MaxParallel`；argv 只留 binding 级 `req.Model`。断言：无覆盖时 argv 不含 `--model`；`config.UpdateRaw` 写 `model` 后下一次 spawn 带新 id（`TestConfigModelE2E_LiveWriteLandsNextRun`）；`-resume` 的粘性模型仍压过它。
- **Lesson**: 「下一条消息生效」要数清读者（服务端 + 子进程）；把服务端那份**转抄**进子进程入参，等于把双层读收窄成单层——分类与实现须同一条断言钉住。
- **Refs**: `internal/controlplane/executor.go`、`internal/servecli/servecli.go`、`internal/servecli/settings_write.go`、`cmd/seek/config_model_temperature_test.go`、c_rek5gq
