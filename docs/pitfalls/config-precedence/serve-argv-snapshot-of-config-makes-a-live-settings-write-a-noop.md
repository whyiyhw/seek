### serve 把启动快照灌进子进程 argv，让「live」的写口静默不生效
- **Saw**: `settings/set` 标 `live` 的 `model`/`temperature` 写后子进程照旧；写口测文件、执行器测 argv，各自绿。
- **Why**: `executorConfig` 把启动值 `cfg.ModelOr("")`/`cfg.TemperatureValue()` 灌进 `controlplane.ExecutorConfig`，`attempt` 每轮追加 `--model`/`--temperature`；显式旗标压过子进程重读的 config.json，至 `seek serve` 重启。
- **Fix**: 删 `ExecutorConfig` 的 `Model`/`Temperature` 及 argv 追加，只留 `MaxParallel`；只带 binding 级 `req.Model`。`TestConfigModelE2E_LiveWriteLandsNextRun`：无覆盖无 `--model`，`config.UpdateRaw` 写 `model` 后下次 spawn 带新 id；`-resume` 粘性模型仍优先。
- **Lesson**: 「下条消息生效」先数读者（服务端+子进程）；服务端值转抄进子进程＝双层读变单层；分类与实现同断言钉。
- **Refs**: `internal/controlplane/executor.go`,`internal/servecli/servecli.go`,`cmd/seek/config_model_temperature_test.go`,c_rek5gq
