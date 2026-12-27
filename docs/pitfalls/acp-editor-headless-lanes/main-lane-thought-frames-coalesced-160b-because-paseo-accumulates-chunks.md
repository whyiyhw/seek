### 主车道 reasoning 一 delta 一帧占出站 78%——Paseo 按 (kind,messageId) 累积
- **Saw**: 14h 采样 672177 帧 thought_chunk 占出站 134/171MB。
- **Why**: `acpUpdate` 对 reasoning/ToolDelta 一 delta 一帧。
- **Fix**: `acpThoughtPump`：换行/≥160B/rune 边界/键切换冲刷，非 delta 先 flush，末帧前兜底。
- **Lesson**: 先量帧数与信封占比；验收断文本相等+帧序不变。
- **Refs**: `acp_thought_pump.go`
