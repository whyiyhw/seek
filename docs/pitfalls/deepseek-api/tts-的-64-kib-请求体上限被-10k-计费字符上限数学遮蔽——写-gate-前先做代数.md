### TTS 的 64 KiB 请求体上限被 10k 计费字符上限数学遮蔽——写 gate 前先做代数
- **Saw**: S1 TTS 客户端实现时的本能 gate「拒绝超 64 KiB 的请求体」不可达：通过字符校验的 TTSRequest marshal 不出超限 body（先写 raw-UTF-8 长度预检，后被数学推翻）
- **Why**: 字符上限钉死 rune ≤10,000；JSON 每 rune 最坏膨胀：1 字节控制字符转义成 6 字节（`\uXXXX`）→ ~60 KB + ~50 字段开销，恒 < 64 KiB。raw 预检更死：4 字节 rune × 10,000 = 40 KB 封顶
- **Fix**: 不发 body gate；`TTSMaxBodyBytes` 留作已发布约束的文档 + 带推导的 tripwire 注释（`pkg/deepseek/tts.go`）。`TestTTS_RequestValidation` 钉住最坏膨胀 body 低于上限——将来加字段改变膨胀率，测试先红
- **Lesson**: API 上限能从另一个推导时，先代数后 gate——被遮蔽的上限检查是伪装成覆盖率的死代码。常量连同推导保留，下次加字段重跑数学
- **Refs**: `pkg/deepseek/tts.go`, api-docs.deepseek.com/guides/tts
