### 上溯深度不是作用域——`~/AGENTS.md` 成了全局指令

- **Saw**: `~/notes` 也读到 `~/AGENTS.md`；`~/code/` 那份被邻居项目捡走；`project/get` 另抄 Stat，与注入不符。
- **Why**: `Load` 没找到项目根就继续爬，作用域成了「≤5 层最浅文件」。
- **Fix**: `.git` 为界；home 不搜不越，被拒报 `Skipped`；`project/get` 改调 `Load`。
- **Lesson**: 作用域须由对象边界表达，同一规则只留一份实现。
- **Refs**: `internal/projectmd`
