### var(--seek-shadow) 前多写长度，box-shadow 整条失效回 none
- **Saw**: 审查读 `<style>`：`.apcard` 写成 `box-shadow: 0 4px 14px var(--seek-shadow)`；浮层只在触发审批时渲染，截屏矩阵拍不到。
- **Why**: `--seek-shadow` 是整段阴影，展开成六段长度，box-shadow 只收 2–4 个 → 计算值阶段整条失效回落 none，无报错，测试照绿。
- **Fix**: 改 `box-shadow: var(--seek-shadow)`；守卫 `cssShadowTokenProblems` 要求该 token 独占整个 box-shadow 值，带反证。
- **Lesson**: 装整段阴影的 token 只能独占属性值；失效无报错，靠读 CSS + 静态断言。
- **Refs**: `internal/controlplane/webfrontend.html`、`internal/controlplane/webfrontend_static_test.go`、卡 c_qda7cc
