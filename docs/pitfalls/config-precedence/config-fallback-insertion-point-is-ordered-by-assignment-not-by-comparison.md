### 同一 config 键在 main.go 里有两个插入点，因为 -resume 的继承夹在中间

- **Saw**: 给 `--model` / `--temperature` 加 config 回落时，温度那段紧挨 `parseTemperatureFlag` 就行，模型那段却必须放到 `if *model == ""` 的**第二个**分支（provider 探测之后、`-resume` 载入分支之后）；放在同一处会让 `-resume` 的会话模型被 config 顶掉，而只跑 `--model`/`--temperature` 的单测一个都不会红。
- **Why**: `cmd/seek/main.go` 的 `*model` 有三级来源，赋值顺序本身就是优先级：`--model`（flag.Parse）→ `loaded.Model`（`if *model == ""` 的第一处，`-resume` 粘性）→ 车道默认（第二处）。config 想落在「flag 之下、车道默认之上、但**高于** resumed session.Model」这个位置，只能插在第二处——即优先级靠**代码位置**表达，不靠任何显式比较。
- **Fix**: config `model` 的回落写成 `*model = runCfg.ModelOr(modelDefault)`，位置就是原来的 `*model = modelDefault`（c_c2hckz）。温度没有 resume 继承这一层，插在 flag 解析后即可。
- **Lesson**: 往这种「按赋值顺序编码优先级」的函数里加一层来源，先读完整段再决定插哪——判断依据是「谁在它之前已经写过这个变量」，不是「哪段代码看起来像做默认值的地方」。给每个来源写一条端到端断言（flag / config / resumed / lane default 四种组合），否则顺序错位是静默的。
- **Refs**: `cmd/seek/main.go`（`if *model == ""` 两处）、`cmd/seek/config_model_temperature_test.go`（`TestConfigModelE2E_Precedence`）
