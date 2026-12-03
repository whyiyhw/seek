### 同一 config 键在 main.go 里有两个插入点，因为 -resume 的继承夹在中间

- **Saw**: 给 `--model` / `--temperature` 加 config 回落时，温度那段紧挨 `parseTemperatureFlag` 就行，模型那段必须放到 `if *model == ""` 的**第二个**分支；放同一处会让 `-resume` 的会话模型被 config 顶掉，而单测一个都不会红。
- **Why**: `cmd/seek/main.go` 的 `*model` 三级来源的赋值顺序就是优先级：`--model`（flag.Parse）→ `loaded.Model`（第一处，`-resume` 粘性）→ 车道默认（第二处）。config 要落在「flag 之下、车道默认之上、高于 resumed session.Model」，只能插第二处。
- **Fix**: config `model` 的回落写成 `*model = runCfg.ModelOr(modelDefault)`，位置就是原来的 `*model = modelDefault`（c_c2hckz）。
- **Lesson**: 往「按赋值顺序编码优先级」的函数里加来源，依据是「谁在它之前写过这个变量」，不是「哪段看着像做默认值」；给每个来源写端到端断言，否则顺序错位是静默的。
- **Refs**: `cmd/seek/main.go`（`if *model == ""` 两处）、`cmd/seek/config_model_temperature_test.go`（`TestConfigModelE2E_Precedence`）
