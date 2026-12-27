### 表单字段的 `description` 会抢走卡片的「正文」——问句该留在 `title` 上
- **Saw**: 多选问句的卡片正文成了「Alpha (a) / Beta (b) / …」标签表，真问句 `Which features?` 只占一行 header，看着像在问一堆 id。
- **Why**: 正文取哪一句由客户端决定。Paseo 的 `buildHeaderAndQuestion`（app.asar）规则：`title` 与 `description` 同在且 `title` ≤48 字符无换行 → **header=`title`、正文=`description`**；只有 `title` 时才是 header=`Question N`、正文=`title`。
- **Fix**: 多选分支不再填 `description`（删掉唯一调用点 `describeOptions`），标签改由 `items.anyOf[i].title` 逐行承载；`TestBuildElicitationParams_MultiChoice` 拆成 (a) `Description==""`、(b) 每行 const+title 非空（c_w5afz4）。
- **Lesson**: 塞信息进 `description` 之前先问「客户端会把它当正文还是副标题」——`title` 才是问句该待的地方，「补一句提示」会把真问句挤进 header。
- **Refs**: Paseo 0.21.5 `buildHeaderAndQuestion`（`isElicitationSchema` 分支）、`cmd/seek/acp_askuser.go` 多选分支、`docs/guide-zed.md` §5.7 形状约定、`docs/evidence/c_w5afz4/evidence.md` §1
