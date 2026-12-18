### 等 ActiveCount==0 再断言终止事件——而 ActiveCount 在事件落盘之前就被清了
- **Saw**: `go test -race ./...` 在 `TestSpawnBackground_TurnCtxCancelDoesNotKillChild` 偶发红：`no failed reason=canceled event after session ctx cancel`（pending notices=0 的同族现象早已在 `TestSpawnBackground_FailureNotice` 出现过一次，当时只补了那一条用例的等待条件）。
- **Why**: `Manager.runAndFinish` 的次序是「从 `m.active` 删除 → 分类结果 → `appendEvent` 落盘 → 返回 → goroutine 才 `enqueueNotice`」。所以 `ActiveCount()==0` 只是「删出 active 之后」，与「`failed` 事件已在 `subagents.jsonl` 里」之间没有 happens-before——`waitFor(... ActiveCount()==0)` 之后立刻 `readEvents` 可以读到还没追加的行。
- **Fix**: 等待条件改成断言**目标事实本身**（`waitFor(... indexEvents 里存在 failed/reason=canceled/该 sub_sid)`），`ActiveCount()==0` 降级成事后 `t.Errorf` 的附带检查。`88dbef5a` 修的是同一根因的 notice 一侧（该提交说明了「notice 在 active 删除之后才入队」），本条把事件一侧补上。
- **Lesson**: 用一个「代理信号」（计数归零、goroutine 退出以外的任何状态位）代替「目标事实」做等待条件，等于把竞态写进测试；等待条件必须与被断言的事实同一个（同一把锁内可见，或同一文件里的那一行）。
- **Refs**: `internal/subagent/manager.go` `runAndFinish`（delete(m.active) → appendEvent 的次序）、`internal/subagent/background_test.go`、姊妹 `结束不等-run-close-out-的-e2e-测试把-d-c3-写回留给了-tempdir-清理竞态.md`
