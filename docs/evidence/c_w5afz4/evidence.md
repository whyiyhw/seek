# c_w5afz4 收工记录：多选改发 titled items（`items.anyOf`）

日期 2026-12-18。分支 `drive/c_w5afz4`。
任务：`ask_user` 的 `multi_select` 问句在 ACP 上把选项人话标签折进字段 `description`，客户端只能显示裸 id。
改成发 schema 的 **TitledMultiSelectItems** 分支（`items:{anyOf:[EnumOption…]}`，无 `type`）。

## 1. 兼容性核实（动手前，①）

| 对端 | 版本 | 读法 | 结论 |
|---|---|---|---|
| Paseo（真机 app） | 0.21.5 | `readMultiSelectOptions`：`items.anyOf` → `readTitledOptions`；再 `oneOf`；再 `enum`（三路都吃）。`readTitledOptions` 要求每个条目 `{const:string, title?:string}`，`label = nonEmpty(title) ?? const` | **reader 认 titled**（见 §3 复刻跑出的行）；但**本机 seek provider 走不到这段代码**——`extends:"acp"` 解析到 `GenericACPAgentClient`（内置 provider 线，无 `createElicitation`），能画表单的是同包的插件线（`acp-internal/connection.js` 硬编码 `elicitation.form`）。见 `docs/guide-zed.md` §5.7「客户端现状」 |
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

**一条反直觉的核实结果（2026-12-18 复核，含原文更正）**：把 `type:""` 混进 titled `items`，zod 校验**不报错**——不是因为 `looseObject` 松散，而是 `MultiSelectItems` 的**第三支**是给未来变体留的 catch-all `{type:string; [k]:unknown}`，而 `""` 不等于 `"string"`（`"string"` 被 `excludeKnownTags` 保留给 untitled 支）。实测三个本地 SDK 副本：

| items | 1.9.0 / 1.4.0 | 0.22.1 |
|---|---|---|
| `{anyOf:[{const:"a",title:"Alpha"}]}` | ACCEPT（落 titled） | ACCEPT（落 titled） |
| `+ type:"string"` | ACCEPT，**type 被剥掉**，仍落 titled | 同左 |
| `+ type:""` | ACCEPT，`anyOf` **原样未校验**地留在 catch-all 支 | ACCEPT，type 被剥、落 titled |
| `{type:"string", enum:[…], anyOf:[…]}`（两分支同时发） | ACCEPT，结果只剩 untitled（`anyOf` 被丢） | 同左 |

决定性证据：1.9.0/1.4.0 连 `{anyOf:"garbage", type:""}` 都 ACCEPT——titled 分支根本没被读；0.22.1 对它 REJECT，但没有 catch-all 时它会把 `type:""` 剥掉。

所以「这样发客户端会拒」是错的，「这样发大概没事」也是错的：**同一串字节在不同 SDK 上落到不同分支**——按 variant tag 分派的客户端会把它当自定义变体，按字段在场读原始 JSON 的仍看得到 `anyOf`。wire 事实只有一条：titled 分支的 `type` 是 schema **没定义**的成员，`omitempty` 是唯一可靠的防线，因为**行为差异只在带 tag 时出现**。这一点已写进 `docs/pitfalls/acp-editor-headless-lanes/`（同条也记了「行内断言只看得见结构体、看不见线上 JSON」）。

## 4. 留在车道外的

- **真 Zed 的渲染**（§1 末行）：本机没客户端，未验。
- 真机 Paseo 手测（起 `paseo run` 看卡片行）：本卡不含，而且**当前 config 下不可能**——`/tmp/seek-acp.log` 当日全部 0.21.5 真实握手（15/15）`clientCapabilities` 都不带 `elicitation`，`elicitation/create` 0 帧，seek 走的是 request_permission 兜底（多选因此直接 `cancelled`）。有表单渲染能力的是同 asar 的插件线，`extends:"acp"` 的 provider 解析不到它；哪天下沉到内置 provider 才能真上屏。协议层形状由 §2/§3 的 e2e + 复刻覆盖。
