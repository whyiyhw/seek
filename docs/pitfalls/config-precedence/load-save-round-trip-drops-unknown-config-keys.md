### Load→Save 打包 config.json 会静默抹掉本版本不认识的键，而没有任何测试会红

- **Saw**: 给 web 设置面板加写口（c_rek5gq）时，最自然的实现是 `cfg, _ := config.Load(); mutate(&cfg); config.Save(cfg)`。对一份手写过 `"a_future_key"`、或由更新版本 seek 写过未知 `serve.*` 子键的 config.json，这条路径会**静默删除**那些键：`Config` 结构体没有对应字段，`json.Marshal` 只发结构体字段，`Load` 阶段连报错都没有（未知 JSON 键被忽略是向后兼容的**承诺**，不是 bug）。全绿套件里没有一条会红，除非专门构造一份带未知键的文件。
- **Why**: `Config` 是文件的**投影**，不是文件本身。`Load` 的宽松（未知键忽略）+ `Save` 的严格（只写结构体字段）单独看都对，组合起来就是「读进来再写出去 = 丢掉一切自己不认识的东西」，而配置文件恰恰是用户/未来版本手写内容的落点。
- **Fix**: 写口改走 `config.UpdateRaw`（`internal/config/rawwrite.go`）：按 `map[string]json.RawMessage` 读整个顶层对象，只改白名单键（`serve` / `auto_compact` 也只在段内改自己的子键、保留其它子键），再整体序列化写回；原子写与 0600 复用 `config.Save` 的 tmp+rename（`writeAtomic` 全包只有一份实现）。测试钉死「写一次后未知顶层键与未知 `serve` 子键原样还在」「被拒的调用文件字节不变」。
- **Lesson**: 只要一个子系统「读文件 → 改 → 写回」，先问「这份读进来的表示是否无损」。`Load` 到结构体再 `Save` 只对「结构体就是文件 schema 唯一真相」成立；允许用户手写、允许版本间增键的配置类 YAML/JSON 都不成立。写口按**原始字节表示**改，只动自己认识的键。
- **Refs**: `internal/config/rawwrite.go`（`UpdateRaw` / `writeAtomic`；早前这条 Refs 把文件名写错了一个字母，本仓并无那个文件）、`internal/config/rawwrite_test.go`、`internal/servecli/settings_write.go`、`internal/servecli/settings_write_test.go`、卡 c_rek5gq。
