### A fixed `<path>.tmp` is crash-atomic but not writer-atomic — concurrent seek processes corrupted manifest.json
- **Saw**: ① checkpoint 并发快照测试只收到约一半事件，报 `rename ... .tmp ... : no such file or directory`。② `~/.seek/projects/<id>/manifest.json` 尾多一个 `}`（`json: Extra data`），此后每次启动内存静默加载失败。
- **Why**: 先写固定 `<path>.tmp` 再 rename；两写者（goroutine 或进程）共用 tmp，短覆盖长留尾，rename 发布混合体；赢家 rename 后输家 rename 失败。Paseo 每 agent 一个 `seek acp`，单写者假设早破。
- **Fix**: `internal/atomicfile`：`os.CreateTemp(dir, base+".*.tmp")` → sync → close → rename，错误删 temp，固定 `.tmp` 帮手全改走它；撞「目标已存在」`Stat` 后丢弃己份（内容寻址）。坏 manifest 存 `<name>.corrupt-<sha12>`，抢救首个 JSON 对象重写并打 stderr。M9.1、c_evi5ll 一族。
- **Lesson**: atomic 防崩溃也要防并发写者；tmp+rename 只防前者且需唯一 tmp 名。唯一 tmp 修撕裂，不修丢更新（read-modify-write 仍最后写者胜）。
- **并入**（c_ftnfpp）: 「Two parallel writers of the SAME content-addressed blob race on a shared `.tmp` filename」。
- **Refs**: `internal/atomicfile/atomicfile.go`, `internal/checkpoint/file.go:storeBlobLocked`, `internal/memory/project.go:loadManifestRecover`, `internal/checkpoint/checkpoint_test.go:TestFile_ConcurrentSnapshots`
