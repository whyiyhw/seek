### resource_link 是 ACP 基线不是能力——不申报 embeddedContext 只是把 @ 引用变成 link，不是让它消失
- **Saw**: Zed 里 @ 文件/选区，模型看不见也无提示：`Params.Segments()` 只留 text/image；`server_test.go` 断言 `{Type:"resource_link"}` → dropped；guide-zed 称「不申报 embeddedContext ⇒ 客户端不会发」。
- **Why**: `PromptCapabilities`：Baseline agent functionality requires `ContentBlock::ResourceLink`——agent MUST 收；能力位只管 `resource`/image/audio。客户端无 embeddedContext 即降级发 resource_link，正进丢弃分支。
- **Fix**: c_u2urne `internal/acp/resource.go`：link 渲成 `@path` 行，`resource` 内联 `<context type="file">`（32 KiB/块、128 KiB/prompt），未知块行内注明；申报 `embeddedContext=true`。
- **Lesson**: 「不申报 X ⇒ 不发 X」先查 X 是否基线、如何降级；锁死丢弃的测试就是 bug 证据。以 `@agentclientprotocol/sdk/schema/schema.json` 为准。
- **Refs**: `cmd/seek/main.go` `buildACPPromptText`、`docs/guide-zed.md` §5.4
