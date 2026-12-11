### resource_link 是 ACP 基线不是能力——不申报 embeddedContext 只是把 @ 引用变成 link，不是让它消失
- **Saw**: Zed 里 @ 一个文件或附选区，模型完全看不见，也没有任何提示。`PromptParams.Segments()` 只留 text/image，其余块静默丢弃；`server_test.go` 还把 `{Type:"resource_link"}` → dropped 写成了断言；guide-zed 写着「不申报 embeddedContext ⇒ 客户端不会发」。
- **Why**: schema `PromptCapabilities`：「Baseline agent functionality requires support for ContentBlock::Text and ContentBlock::ResourceLink」——link 没有能力位，agent MUST 收；能力位只管 `resource`（embeddedContext）/image/audio。客户端看到没有 embeddedContext 就**降级成 resource_link** 发来，于是「没申报」恰好把每次 @ 都送进了被丢的那个分支。
- **Fix**: 卡 c_u2urne：`internal/acp/resource.go` 把 link 渲成 `@path` 引用行、`resource` 文本内联为 `<context type="file">`（32 KiB/块、128 KiB/prompt），未知块行内注明；申报 `embeddedContext=true`。
- **Lesson**: 对 ACP 的「不申报 X ⇒ 客户端不发 X」先查 schema 里 X 是不是基线、客户端的降级形态是什么；丢弃分支一律行内注明而不是静默——锁死丢弃行为的测试本身就是 bug 的证据。规范以客户端打包的 `@agentclientprotocol/sdk/schema/schema.json` 为准（Paseo `app.asar`，SDK 0.17.1）。
- **Refs**: `internal/acp/resource.go`、`cmd/seek/main.go` `buildACPPromptText`、`docs/guide-zed.md` §5.4
