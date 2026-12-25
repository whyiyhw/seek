### 多选的 `items` 是互斥两分支：切到 `anyOf` 就必须把 `type` 也摘掉——零值字段会照发 `"type":""`
- **Saw**: `ask_user` 的 `multi_select` 问句在客户端只显示裸 id（`a` / `b` / `c`），人话标签只能整串折进字段 `description`。
- **Why**: schema 的 `MultiSelectItems` 是 `UntitledMultiSelectItems`(`{type:"string",enum}`) **或** `TitledMultiSelectItems`(`{anyOf:[EnumOption…]}`, **无 type**) 的 union；Go 侧一个 `ElicitationItems` 里 `Type string \`json:"type"\`` 不带 omitempty，切成 anyOf 时零值会照发 `"type":""`——而行内断言只看结构体，看不见这个空串。
- **Fix**: `internal/acp/elicitation.go` 的 `Type`/`Enum` 都改 omitempty、加 `AnyOf []EnumOption`；`cmd/seek/acp_askuser.go` 多选分支发 `anyOf`（label 空时回落 id）并删掉 `describeOptions`；测试一律断言**线上 JSON**：`items` 无 `type`/`enum` 键（`*string` 指针判缺席）、`anyOf` 每项 const+title 非空（c_w5afz4）。
- **Lesson**: 客户端按 union 逐分支校验，「加一个可选字段」在 wire 上不是加法——先看目标分支**禁止**哪些字段；`type` 这类判别位**在场即选中**（`""` 不等于 `"string"`，会落进 catch-all 分支，反证：`{anyOf:"garbage",type:""}` 也被放行）。同一串字节在不同 SDK 上含义不同，所以断言要落在线上 JSON 上而不是结构体上。
- **Refs**: `@agentclientprotocol/sdk` `types.gen.d.ts:1189-1243`（`MultiSelectItems`/`TitledMultiSelectItems`）、Paseo 0.21.5 app.asar 的 `readMultiSelectOptions`（`anyOf→oneOf→enum`）、`docs/evidence/c_w5afz4/evidence.md` §3
