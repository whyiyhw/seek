### A fixed `<path>.tmp` is crash-atomic but not writer-atomic — concurrent seek processes corrupted manifest.json
- **Saw**: ① checkpoint 的并发快照测试只收到约一半事件，日志 `rename ... .tmp ... : no such file or directory`。② `~/.seek/projects/<id>/manifest.json` 以多余的 `}` 结尾（`json: Extra data`），此后每次启动内存静默加载失败。
- **Why**: 两处都把内容先写到**固定**的 `<path>.tmp` 再 rename。两个写者（goroutine 或并发 seek 进程）打开同一个 tmp：短的那份覆盖长的那份并留下尾部，rename 把混合体发布出去；赢家的 rename 还会删掉 tmp 路径，输家的写入成功而 rename 失败。Paseo 每个 agent 起一个 `seek acp`，同一目录多进程——「单写者」假设早已不成立。
- **Fix**: 唯一 tmp 名：`os.CreateTemp(dir, base+".*.tmp")` → sync → close → rename，错误路径删 temp；收敛成 `internal/atomicfile` 一个实现，全部固定 `.tmp` 的帮手都改走它。rename 撞「目标已存在」时 `Stat` 确认后丢弃自己的副本（内容寻址，赢家字节等于你的）。内存侧把解析不了的 manifest 存成 `<name>.corrupt-<sha12>`（内容寻址，多进程命中只有一份），抢救首个 JSON 对象、重写干净并打 stderr。提交：M9.1、c_evi5ll 一族。
- **Lesson**: 「atomic」有两个对手——崩溃和并发写者；tmp+rename 只对第一个有效，且前提是 tmp 名唯一。唯一 tmp 修撕裂，不修丢更新（read-modify-write 仍是最后写者胜）。
- **并入**（c_ftnfpp 合二为一，旧标题仍可 grep）: 「Two parallel writers of the SAME content-addressed blob race on a shared `.tmp` filename」。
- **Refs**: `internal/atomicfile/atomicfile.go`, `internal/checkpoint/file.go:storeBlobLocked`, `internal/memory/project.go:loadManifestRecover`, `internal/checkpoint/checkpoint_test.go:TestFile_ConcurrentSnapshots`
