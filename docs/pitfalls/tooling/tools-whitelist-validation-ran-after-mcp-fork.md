### `-tools nosuch` 先 fork 全部 MCP 子进程再报 exit 2——参数校验排在副作用之后
- **Saw**: 2026-11-24 butler MCP 机器：`seek --tools nosuch` 先 fork→`mcp: loaded 9 tool(s)`→才报不存在；`--tools read` 也全量 fork（只省 244 tok）。
- **Why**: 唯一校验 `applyToolsWhitelist` 在最后一个 `reg.Add` 后（MCP 工具名要等 `ListTools`），`mcpconfig.Load()`+`LoadServers()` 却在前。
- **Fix**: `checkToolsWhitelistPreMCP` 提到 `LoadServers` 前，按 config 三分：内建名（已注册或 `postMCPTBuiltInTools`）放行；可证明无 server 提供→当场 exit 2；命中 `<server>__` 前缀或 `"prefix": false` 的裸名推迟；措辞同 `errToolsUsage`。
- **Lesson**: 前置门只拒「可证明不可能」，缺口须命名并用测试钉死（`TestCheckToolsWhitelistPreMCP_Table`+E2E 按 pid 计 fork），否则会被收紧成「未知即拒」。
- **Refs**: `cmd/seek/main.go`(`run()`),`cmd/seek/tools_precheck.go`,`cmd/seek/tools_precheck_test.go`,`internal/tools/mcptool/bridge.go`(`loadOne`),`internal/mcpconfig/config.go`(`UsePrefix`)；judge 前置④（c_xujwvq）
