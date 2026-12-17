### 字段 write=0 只保证读方拿到零值，不保证读方是恒等

- **Saw**: 减法卡 c_ahdsc6 的卡面把 `ansi.Options.BaseURL` 的读分支判成「永久假代码」（setter 已删、全仓零赋值），要求连 `resolveRelativeURL` 一起删。按字面执行后实测：定向 fixture + 全仓 738 个 md，各按 3 风格 × 3 宽度渲染共 6651 次，其中 1161 次输出变了（全仓 md 占 1152 次、128 个文件）——`[t](docs/foo.md)` 的 href 从 `/docs/foo.md` 变成 `docs/foo.md`；而包内原有 5 个测试全绿，没有一个用例覆盖相对链接。
- **Why**: write=0 证明的是**入参恒为零值**，不是**读方恒等**。base 为空时 `url.URL.ResolveReference` 照样把文档相对引用改写成根绝对路径（`../x` → `/x`，`é` → `/%C3%A9`），这段字符串就是终端里显示的 href。上一条 `dead-option-does-not-imply-dead-default-path` 讲布尔开关的默认档位可达；这里是它的数据面：零值入参喂给会变换数据的函数，输出非平凡。「这三个分支本来就走零值」是读代码得出的结论，恰恰在读代码这一步翻车。
- **Fix**: c_ahdsc6 只删 `Options` 与元素结构体上的 `BaseURL` 字段及传参，`resolveRelativeURL` 收成单参（base 钉为空 URL）、计算原样保留，补 `TestRelativeHref_RootAbsolute`（端到端）与 `TestResolveRelativeURL_EmptyBaseIsNotIdentity`（函数级）钉住；改前改后 6651 次渲染逐字节一致。`TableWrap`/`PreserveNewLines` 两处确是恒走一支（指针/布尔判定），按卡面内联。
- **Lesson**: 判「读分支已死」不看 write=0，看**把零值代进读方跑一遍**的输出：输出 ≠ 输入就还活着。拿证据最省事的做法是渲染差分——改前用旧代码把全仓 md 渲染一遍存摘要，改完逐字节比对，再做一次阴性对照（故意按字面删）确认比对抓得住。该路径没有测试覆盖时，「测试全绿」不是行为不变的证据。
- **Refs**: `internal/glamour/ansi/renderer.go` 的 `resolveRelativeURL`、`internal/glamour/fork_test.go`、`internal/glamour/ansi/fork_test.go`、`internal/glamour/README.md` 的收缩记录行、`docs/pitfalls/tooling/dead-option-does-not-imply-dead-default-path.md`
