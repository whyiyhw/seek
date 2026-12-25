### 工具卡的图像字节是显示预算，不是模型额度——客户端按行读数，一帧超限整条流报错
- **Saw**: 14h 日志 37 个 `tool_call_update` 帧 >200KB，最大 1157786B；单会话 base64 合计 19.1MB。
- **Why**: imgfit 的 2 MiB 是模型侧额度，`acpRawCap` 只管 rawInput/rawOutput。Paseo 逐行解析，单行超限抛 `ProviderStreamLimitError`——整条流报错。
- **Fix**: `acpCardItem`：≤256KiB base64 原样过；超了复用 imgfit 逐档缩（PNG 放不下退 JPEG）；缩不下来（超预算 WebP）降级成文字 + `_meta.seek.images`。模型侧一字节不动。
- **Lesson**: 一张图两条通道各记各的账——先问「这条 wire 按什么单位设限」。
- **Refs**: `cmd/seek/acp_toolimage.go`、`internal/imgfit`、Paseo `createBoundedNdJsonStream`
