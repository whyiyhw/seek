### text/template 一个 import 让链接器留下所有导出方法（+2.4MB）
- **Saw**: 只把 glamour 换成桩，发布包从 23.7MB 降到 15.1MB，远超 glamour 依赖本身的体量；在桩里再调用一次 `template.Execute`，体积又涨回 2.4MB。
- **Why**: 二进制里只要能调到 `reflect.Value.Method` / `MethodByName`（text/template、html/template 就是这么调用方法的），链接器就无法判断哪些方法会被反射调用，于是关掉「删除未用方法」：所有可达类型的导出方法都被留下。seek 里只有 glamour/v2/ansi 引入了 text/template，用途只是把 `{{.text}}` 套进样式里的 Format 字符串。
- **Fix**: 在 `internal/glamour` 维护 glamour 的裁剪 fork，`formatToken` 改成只替换 `{{.text}}`；同时去掉 chroma 和 bluemonday。gate 口径 −9.0MB，发布口径 −7.2MB（c_izrhl3）。
- **Lesson**: 查体积要用实验而不是 `nm` 的符号表：拿桩替换可疑依赖、分别构建、比较大小，因为反射造成的连带膨胀不会记在任何一个包头上。`internal/guards/heavydeps_test.go` 禁止 text/template、html/template、chroma、bluemonday 和上游 glamour 再次进入 ./cmd/seek。
- **Refs**: `internal/glamour/README.md`；cmd/link 的 deadcode 对 reflect Method 的处理（`ReflectMethod` 属性）。
