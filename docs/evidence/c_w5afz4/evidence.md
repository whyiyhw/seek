# c_w5afz4 收工记录：多选改发 titled items（`items.anyOf`）

日期 2026-12-18。分支 `drive/c_w5afz4`。
任务：`ask_user` 的 `multi_select` 问句在 ACP 上把选项人话标签折进字段 `description`，客户端只能显示裸 id。
改成发 schema 的 **TitledMultiSelectItems** 分支（`items:{anyOf:[EnumOption…]}`，无 `type`）。

## 1. 兼容性核实（动手前，①）

| 对端 | 版本 | 读法 | 结论 |
|---|---|---|---|
| Paseo（真机 app） | 0.21.5 | `readMultiSelectOptions`：`items.anyOf` → `readTitledOptions`；再 `oneOf`；再 `enum`（三路都吃）。`readTitledOptions` 要求每个条目 `{const:string, title?:string}`，`label = nonEmpty(title) ?? const` | **认 titled**，且标签真的上屏（见 §3 复刻跑出的行） |
| zcode bridge | `~/.paseo/zcode-acp`（0.106.x 旁的 dist） | 目录里 grep 不到 `anyOf`/`items` 的读取逻辑（它不做 elicitation form 渲染，走 request_permission 兜底） | 不涉及 |
| ACP SDK（Zed 侧校验） | `@agentclientprotocol/sdk` 1.4.0（Paseo 内嵌）与 0.22.1（本机 openclaw 内嵌） | `zMultiSelectItems = union([zUntitledMultiSelectItems{enum,type:string}, zTitledMultiSelectItems{anyOf:[zEnumOption{const,title}]}])` | **两个分支都合法**；titled 分支不要求 `type` |
| 真 Zed | **本机未安装**（`/Applications`、`mdfind` 均无 Zed.app） | — | **未验**。只能用 `scripts/acp-client-driver.mjs` 那类手写客户端证协议合法（`cmd/seek/acp_askuser_e2e_test.go` 的 e2e 即此类），证不了人的渲染。留待主会话/人补证 |

关键约束（决定了「切换而不是追加」）：

- 两个分支是同一 union 里的**互斥**变体，同一 `items` 对象里都发是不可能同时命中的；
- 旧 Go 结构 `ElicitationItems{Type string \`json:"type"\`}` 不带 omitempty，切到 anyOf 时零值会照发 `"type":""` —— TitledMultiSelectItems 里根本没有 `type` 成员。所以 `Type`/`Enum` 都改 `omitempty`，让它在线上彻底消失。
- **字段 `description` 一并留空**（`describeOptions` 删除）：会画表单的客户端要挑一句话当卡片正文，而 Paseo 的 `buildHeaderAndQuestion` 在「短 title + description 同时在场」时把 **description** 当正文、title 降级成 header。下面是用它逐字节复刻跑出的对照（`/tmp/paseo_header.mjs`，不在库内）：

```
OLD (labels folded into description)
  card header: "Which features?"
  card question body: "Alpha (a)\nBeta (b)\nGamma (c) — the loud one"

NEW (per-item titles, no description)
  card header: "Question"
  card question body: "Which features?"
```

  即：旧形状下卡片正文是那张标签表、真正的问句只是个 header；而逐行 title 上线后同一份清单会被画两遍。留空则走「只有 title」分支，正文回到问句原文。没有替代品的 description hint（如「select one or more」）会**重新占掉**这个正文位、把问句藏起来，所以不放。

## 2. 沙盒内能证的（全部在本 worktree 跑）

- `go test -race ./internal/acp ./cmd/seek` 全绿；
- `TestBuildElicitationParams_MultiChoice`（改形状，**断言不删**、落成一对）：(a) `q1.Description == ""` —— 问句正文那一格必须留给 `title`；(b) 每个 `items.anyOf[i]` 的 `Const` 与 `Title` 都非空（`ids alone are unreadable` 的原始意图换了载体，不丢）；
- `TestBuildElicitationParams_MultiChoiceWire`（新增）：直接断言 **JSON**——`items` 里没有 `type`/`enum` 键、`anyOf` 每项 const 与 title 都非空；
- `TestBuildElicitationParams_MultiChoiceLabelFallback`（新增）：`Label` 为空的选项必须发出 **非空且等于 ID** 的 `title`（`EnumOption.title` 是必填非空串，空值会被客户端 `title ?? const` 静默降级成裸 id——这个回落是承重的，不是装饰）；
- `TestElicitationItems_BranchExclusion`（新增，`internal/acp`）：titled 分支不带 `type`/`enum`，untitled 分支不带 `anyOf`；
- `TestACPElicitationE2E_MultiSelectTitledItems`（新增）：真二进制发出的 `elicitation/create` 帧上钉死上述形状（含 `description` 缺席），回 `["a","c"]` 后模型工具结果是 `"chosen_ids":["a","c"]`；
- `TestElicitationParams_MarshalRoundTrip` 的 `items` 断言同步改成 `len(AnyOf)==3`。

`docs/evidence/c_w5afz4/schema-new-titled.json` 是 `buildElicitationParams` 实际发出的 params（用 `json.MarshalIndent` 落盘），可对照。

## 3. 对端行为复刻（不是真客户端，是源码复刻）

从 `/Applications/Paseo.app/Contents/Resources/app.asar` 里抽出 `readMultiSelectOptions` / `readTitledOptions` / `readChoiceOptions` 的**逐字节原文**复刻成脚本，喂上面那份 schema：

```
Paseo reader accepted; rows the human would see:
  label="Alpha" value="a"
  label="Beta" value="b"
  label="Gamma" value="c" description="the loud one"
old untitled shape rows: [{"value":"a","label":"a"},{"value":"b","label":"b"},...]
```

再拿 SDK 的 `zCreateElicitationRequest.safeParse` 校验同一份 params：`success: true`。

**一条反直觉的核实结果**：把 `type:""` 混进 titled `items`、甚至把两个分支同时塞进一个 `items`，SDK 1.4.0 的 zod 校验**全部放行**（`MultiSelectItems` 的第三义是 `{type: string, [k]: unknown}` 的保留分支，加 `looseObject`）。所以「这样发客户端会拒」不能拿 SDK 校验当证据——它是**静默收下**、可能悄悄退化成纯字符串字段。wire 事实只有一条：titled 分支的 `type` 是 schema **没定义**的成员，`omitempty` 是唯一可靠的防线。这一点写进 `docs/pitfalls/acp-editor-headless-lanes/`（同条也记了「行内断言只看得见结构体、看不见线上 JSON」）。

## 4. 留在车道外的

- **真 Zed 的渲染**（§1 末行）：本机没客户端，未验。
- 真机 Paseo 手测（起 `paseo run` 看卡片行）：本卡不含——Paseo 0.21.5 确实有 elicitation form 渲染，但走它需要真人点选，无人值守机器上只能脚本化答复，等价于 e2e 已覆盖的协议层。
