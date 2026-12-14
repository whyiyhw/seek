### dsh_cua 的程序体既不是 ESM 也不是 CommonJS——静态 import 与 require 都不可用

- **Saw**: `cua_run_code` 里 `import { writeFile } from "node:fs/promises"` 报 `SyntaxError: 'import' and 'export' may appear only with 'sourceType: module'`；换成 `require("node:fs/promises")` 报 `ReferenceError: require is not defined`。同时 `await import("node:fs/promises")` 正常，且 `typeof module === "undefined"`。
- **Why**: dsh 的 PTC 运行时把程序当脚本求值（顶层 `await` 支持），既不注入 CJS 的 `require`/`module`，也不按 module 解析静态 import。两种「显而易见的写法」各自撞不同的墙，报错文案互不指向彼此。
- **Fix**: 动态 import（`const fs = await import("node:fs/promises")`）；`docs/guide-mcp.md` § Writing `cua_run_code` programs 记下这条与工作区 cwd（`$DSH_CUA_WORKSPACE`，默认 `~/.dsh/cua-mcp/workspace/`）。同处记下 `cua.reset` 不在程序内 `cua` 对象上（只有 `findApps/getApp/getCapabilities/getState/listApps`），reset 是独立工具 `cua_reset`。
- **Lesson**: 沙箱里「支持动态 import + 顶层 await + 无 require」是一个具体组合，别按「Node 就是 CJS」或「都是 ESM」推断；先探 `typeof require` / `typeof module` 再写程序。API 参考工具返回的成员表是该版本的事实来源。
- **Refs**: `docs/guide-mcp.md` § Writing `cua_run_code` programs、`@deepseek-ai/dsh-ptc-runtime-node`、`@deepseek-ai/dsh-cua-mcp`（`cua_reset` / `cua_get_api_reference`）
