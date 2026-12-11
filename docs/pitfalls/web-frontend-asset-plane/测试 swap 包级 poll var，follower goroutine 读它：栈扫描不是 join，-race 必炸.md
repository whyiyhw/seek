### 测试 swap 包级 poll var，follower goroutine 读它：栈扫描不是 join，-race 必炸
- **Saw**: `go test -race ./internal/controlplane/` 间歇 DATA RACE（TestWeb_TopicHooksHeadIntegrity）：write `webfrontend_hookstopic_test.go:36`（t.Cleanup 还原 `hooksTopicPoll`）vs read `webfrontend_hookstopic.go:93`（`hooksFollowLoop`：`time.NewTicker(hooksTopicPoll)`）。
- **Why**: follower 首读可晚于 `waitHooksHubEmpty` 栈扫描；轮询 `runtime.Stack` 到函数名消失不建 happens-before。
- **Fix**: 读点移入被 join 的 goroutine：`subscribeHooksTopic`（handler、持 f.mu）读 `hooksTopicPoll` 传给 `hooksFollowLoop(fo, fl, poll)`，handler 由 `httptest.Server.Close`（defer 先于 t.Cleanup）join；`subagentsTopicPoll`/`followLoop` 同构（W5 c_xz2bey）。
- **Lesson**: 包级 var 在 spawn 处按值捕获；等退出用 done chan/WaitGroup，非栈扫描。
- **Refs**: `internal/controlplane/webfrontend_hookstopic.go`, `internal/controlplane/webfrontend_topic.go`
