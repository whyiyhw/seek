### `[]byte(x)` 的 Fun 是 `*ast.ArrayType`
- **Saw**: 守卫只认 Ident byte，只扫到 1 个 schema。
- **Why**: `[]byte` 转换 Fun 是 ArrayType{Elt}。
- **Fix**: 加分支；断言已扫数≥20。
- **Lesson**: 守卫须报已扫数。
- **Refs**: `internal/guards/contracts.go:SchemaMaximaViolations`
