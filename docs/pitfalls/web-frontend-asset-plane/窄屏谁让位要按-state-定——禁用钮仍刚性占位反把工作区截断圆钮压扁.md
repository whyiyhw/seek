### 窄屏让位方要按状态定——禁用的 chip 仍占位，反把工作区截断、圆钮压扁
- **Saw**: 390px 未绑定态（02/04）「选择工作区」截成「选择工…」，`+`/麦克风实拍 30×36 椭圆，禁用的「模型」钮占 63px。
- **Why**: c_whhdvj 定单一让位方；未绑定态 `modelTag.disabled = !id && !boundProject` 没东西可保却照占，`#attach-btn`/`#mic` 没写 `flex:none`。
- **Fix**: ≤480px 块藏 `#model-tag:disabled`，`.frow:has(#model-tag:disabled) #ws-chip` 给 `flex: 0 1 auto`（不是 `flex:none`：320px 实测溢出 20px；360–480px 宽 104px 五字完整）；基线圆钮补 `flex:none`，桌面/已绑定态不动（c_rhfhxq）。
- **Lesson**: 让位方随状态变；量到 320px，溢出更糟。
- **Refs**: `internal/controlplane/webfrontend.html`、`internal/controlplane/webfrontend_composer_unbound_test.go`
