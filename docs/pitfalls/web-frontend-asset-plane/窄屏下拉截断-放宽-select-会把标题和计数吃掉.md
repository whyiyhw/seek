### 窄屏下拉截断：放宽 select 会把标题和计数吃掉——该改的是选项文案
- **Saw**: 390px 记忆面板下拉显示「f1eb7d5f · 3 条 · 1 ▾」，日期裁成「1」像条数。
- **Why**: 选项宽 182px，≤480px `.pane-bar select` 限 `38vw`（148px）；`max-width: none` 把「记忆」+ 计数挤到 0–20px。
- **Fix**: 窄屏去日期（131px），`matchMedia('(max-width: 480px)')` `change` 就地重排（`TestWeb_PageMemoryPickerNarrow`）。
- **Lesson**: 先量自然宽，再问空间归谁；缩文案，不抢宽度。
- **Refs**: `internal/controlplane/webfrontend.html`（`memOptLabel`）
