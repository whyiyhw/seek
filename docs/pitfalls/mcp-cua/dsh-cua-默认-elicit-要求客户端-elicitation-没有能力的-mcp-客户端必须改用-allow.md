### dsh_cua 默认 elicit 要求客户端 elicitation，没有能力的 MCP 客户端必须改用 allow

- **Saw**: `dsh --profile cua-mcp` 的 `cua_run_code` 在 `DSH_CUA_CONSENT=elicit`（默认）下报错：`The connected MCP client does not support elicitation, so nobody can grant this request; start the server with DSH_CUA_CONSENT=allow …`；seek 的 MCP 客户端 `initialize` 声明空 `capabilities`，stdio 路径也不回服务端请求。
- **Why**: dsh 的同意模式 `elicit` 走 MCP elicitation（服务端→客户端请求）；seek 只实现 tools 能力（initialize/list/call），没有 elicitation handler。直接配 `dsh_cua` 等于没有任何人能批准应用访问。
- **Fix**: mcp.json 里 `dsh_cua` 显式 `env.DSH_CUA_CONSENT=allow`，同时 `guard: true` 让 seek 侧 `permission.KindMCP` 按调用弹 y/N（`readOnlyHint` 工具免问，plan-analyze/PrefDeny 拒绝）；`docs/guide-mcp.md` 记了配置与理由。
- **Lesson**: 外部 MCP server 的交互式同意若依赖 elicitation，无 elicitation 的客户端必须先确认它的降级开关，并用自己一侧的权限门补齐；别默认「客户端会弹窗」。
- **Refs**: `@deepseek-ai/dsh-cua-mcp/lib/index.js`（`elicitAnswer`）、`pkg/mcp/types.go`（`clientCapabilities`）、`internal/tools/mcptool/bridge.go`（`guard`→`KindMCP`）、`docs/guide-mcp.md`
