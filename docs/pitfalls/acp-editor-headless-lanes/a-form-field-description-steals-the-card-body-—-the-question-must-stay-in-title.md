### 表单字段的 `description` 会抢走卡片的「正文」——问句该留在 `title` 上
- **Saw**: 多选问句在 Paseo 的卡片上，正文是那张「Alpha (a) / Beta (b) / …」的标签表，真正的问句 `Which features?` 只显示成一行的 header，看着像在问一堆 id。
- **Why**: 客户端得自己决定卡片正文取哪一句话，Paseo 的 `buildHeaderAndQuestion`（app.asar，acp 内部 elicitation）规则是：`title` 与 `description` 同时在且 `title` ≤48 字符、无换行 → **header=`title`，正文=`description`**；只有 `title` 时才是 header=`Question N`、正文=`title`。
- **Fix**: 多选分支不再填字段 `description`（删掉唯一的调用点 `describeOptions`），标签改由 `items.anyOf[i].title` 逐行承载；`TestBuildElicitationParams_MultiChoice` 把「ids alone are unreadable」拆成 (a) `Description==""`、(b) 每行 const+title 非空（c_w5afz4）。逐字节复刻该函数跑出的对照在 `docs/evidence/c_w5afz4/evidence.md` §1。
- **Lesson**: 把信息塞进 `description` 之前先问「客户端会把它当正文还是当副标题」——`title` 才是问句该待的地方，而「补一句提示」的 `description` 会把真正的问句挤进 header。同一条 wire 上，「有地方放标签了」不等于「原来那个地方可以留着」。
- **Refs**: Paseo 0.21.5 `buildHeaderAndQuestion`（`isElicitationSchema` 分支）、`cmd/seek/acp_askuser.go` 多选分支、`docs/guide-zed.md` §5.7 形状约定
