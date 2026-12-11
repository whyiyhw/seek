### Load→Save 打包 config.json 会静默抹掉本版本不认识的键，而没有任何测试会红
- **Saw**: 给 web 设置面板加写口（c_rek5gq）时，自然写法 `cfg, _ := config.Load(); mutate(&cfg); config.Save(cfg)` 会静默删除手写的 `"a_future_key"` 或未知 `serve.*` 子键；全绿套件无一会红。
- **Why**: `Config` 是文件的投影；`Load` 宽松（忽略未知键是兼容承诺）+ `Save` 只发结构体字段，合起来＝读进来再写出去就丢掉不认识的东西。
- **Fix**: 写口走 `config.UpdateRaw`（`internal/config/rawwrite.go`）：按 `map[string]json.RawMessage` 只改白名单键（`serve`/`auto_compact` 段内改子键），原子写复用 `writeAtomic`；测试钉「未知键原样还在」「被拒调用字节不变」。
- **Lesson**: 「读→改→写回」先问读进来的表示是否无损；允许手写或跨版本增键的文件，按原始字节改、只动认识的键。
- **Refs**: `internal/config/rawwrite_test.go`、`internal/servecli/settings_write.go`、卡 c_rek5gq
