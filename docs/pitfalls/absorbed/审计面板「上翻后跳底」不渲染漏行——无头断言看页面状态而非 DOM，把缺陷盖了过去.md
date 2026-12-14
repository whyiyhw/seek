<!-- pitfalls-absorbed: original-section: web-frontend-asset-plane -->
### [已吸收] 审计面板「上翻后跳底」不渲染漏行——无头断言看页面状态而非 DOM，把缺陷盖了过去
- **Saw**: hooks 审计面板上翻期间的新行只入 `hkRows` 不入 DOM（`hkAppend` 不贴底不渲染）；点「N 新行」跳底只设 `scrollTop`，滚到的是旧内容的底，漏行要等下次推送——独立验证才发现，无头景 5 当时却绿。
- **Why**: 景 5 断言 `hkRows`（页面状态 `sessions`）含 scroll-top——状态里有、DOM 里没有，「数据在」冒充「渲染了」；滚动监听器也只清计数不补渲染。
- **Fix**: `hkJump` 改 `hkRender(true)`（行已在客户端，补渲染即可）；滚动监听器回贴底且 `hkUnread>0` 时同走 `hkRender(true)`；景 5 断言改走 DOM 侧（`rendered` 计数 + 末行文本含新行 ts/时长），跳底前先钉「DOM 缺行」现场（c_xz2bey）。
- **Lesson**: 渲染断言必须落在 DOM 上——状态字段证明「数据到了」不证明「画出来了」；对积累与渲染分离的结构，断言尤其要盯未贴底/暂停的窗口。
- **Refs**: `internal/controlplane/webfrontend.html`；`scripts/web-hooksaudit-headless.mjs`（景 5）。
- **已吸收**: 同根合并进 `headless-verification-has-four-false-green-shapes-because-the-driver-owns-its-own-verdict.md`（2026-12-14 编纂性减法；本条为该根因下的一个症状，逐条细节保留在此） → `docs/pitfalls/web-frontend-asset-plane/headless-verification-has-four-false-green-shapes-because-the-driver-owns-its-own-verdict.md`
