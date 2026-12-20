### 同一份 PDF 的两次上传，解析结果并不总是完整——上传返回 id ≠ 全部页面已进上下文
- **Saw**: 烟测 2 页 PDF：多数 `prompt_tokens≈1941`；11-18 偶发 `1079`（第 2 页口令 `NOT IN DOCUMENT`）；2026-12-20 夜跑 `1031` 答 `NOT IN DOCUMENT`，同 SHA 重跑 `1941` 全中。
- **Why**: 未定论——或某页未就绪，或截断；反例见过（`prompt_tokens≈1022` 仍答对）。
- **Fix**: 烟测只断言第 1 页事实；缺码时换新 resolver 重传一次，新 prompt ≥ 旧×1.25 且答出才过（`askLaunchCode`）；`GET /files/{id}` 只有元数据无 `page_count`（c_y2akdi）；transcript 记 `{file_id, 页数, 估旗}`。
- **Lesson**: e2e 断言挑最不易被实现细节削掉的证据——同页内的事实比「某页存在」稳。
- **Refs**: `pkg/deepseek/files_smoke_test.go`；上一条 `page_count / expires_at`。
