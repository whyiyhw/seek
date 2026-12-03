### serve 把启动快照灌进子进程 argv，让「live」的写口静默不生效

- **Saw**: `settings/set` 把 `model` / `temperature` 标为 `live`（「下一条消息生效」），但写完之后再发一条消息，子进程跑的还是旧模型。面板不报错、测试不红（写口测的是「文件已变」，执行器测的是「argv 带 `--model`」——两边各自绿）。
- **Why**: `internal/servecli` 的 `executorConfig` 把**serve 进程启动时**读到的 `cfg.ModelOr("")` / `cfg.TemperatureValue()` 灌进 `controlplane.ExecutorConfig.Model/Temperature`，executor 每轮拼 argv 时无脑追加 `--model` / `--temperature`。子进程确实会自己重读 config.json（`cmd/seek` 的唯一读点），但显式旗标压过它——于是文件里的新值被启动快照永久遮蔽，直到 `seek serve` 重启。分类说「下一条消息」，实现说「启动时」。
- **Fix**: 净删——`ExecutorConfig` 去掉 `Model` / `Temperature` 两个字段，executor 的两处 argv 追加一并删掉，`executorConfig` 只留 `MaxParallel`。argv 里只保留 binding 级覆盖 `req.Model`（composer 的 chip，它是「覆盖」不是「快照」）。回归断言：无 binding 覆盖时 argv 不含 `--model` / `--temperature`；`config.UpdateRaw` 写一次 `model` 后，下一次 spawn 的请求体带新 id（`TestConfigModelE2E_LiveWriteLandsNextRun`，桩 provider + 临时 SEEK_HOME）。语义差如实写进文档：`model` 是**新对话**的默认模型，`-resume` 的会话粘性模型仍压过它，老对话靠 chip 换。
- **Lesson**: 一个「下一条消息生效」的承诺，得数清楚有几个位置在读那个配置。服务端进程 + 子进程 = 两个读者；把服务端那份**转抄**进子进程的入参，等于把双层读收窄成单层，而分类表还在按双层写。分类与实现必须由同一条断言钉住：改文件 → 再 spawn → 断言新值到了子进程，而不是分别断言「文件变了」和「argv 有旗标」。
- **Refs**: `internal/controlplane/executor.go`（`ExecutorConfig` / `attempt` 的 argv 段）、`internal/servecli/servecli.go`（`executorConfig`）、`internal/servecli/settings_write.go`（live/restart 分类）、`cmd/seek/config_model_temperature_test.go`、卡 c_rek5gq 返工。
