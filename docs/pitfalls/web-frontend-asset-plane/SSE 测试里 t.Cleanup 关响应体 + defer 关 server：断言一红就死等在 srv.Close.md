### SSE 测试里 t.Cleanup 关响应体 + defer 关 server：断言一红就死等在 srv.Close
- **Saw**: `/events?topic=hooks` 测试 `waitSubs` 断言红后不停在失败点：30s 超时 dump 显示挂在 `httptest.Server.Close()`（`blocked in Close after 5 seconds, waiting for connections`）。
- **Why**: `openEventsRaw` 把 `resp.Body.Close()` 注册为 `t.Cleanup`，而 `defer srv.Close()` 是 defer，defer 先于 Cleanup；断言失败走 `Goexit` 时 SSE 连接仍开，`srv.Close()` 无限等活跃连接。绿时 LIFO 逐个跑完，只在失败路径现形。
- **Fix**: query 补 `&conv=` 消除该失败；SSE 测试把 `defer resp.Body.Close()` 写在 `defer srv.Close()` 之前（LIFO 先关连接），helper 的 `t.Cleanup(resp.Body.Close)` 只兜底。
- **Lesson**: 长连接测试须先关连接再关 server，否则断言失败 = 挂死而非红。
- **Refs**: `internal/controlplane/webfrontend_topic_test.go`, `internal/controlplane/webfrontend_hookstopic_test.go`
