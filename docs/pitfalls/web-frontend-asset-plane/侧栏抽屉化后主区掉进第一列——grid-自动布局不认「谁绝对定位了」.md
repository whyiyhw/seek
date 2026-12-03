### 侧栏抽屉化后主区掉进第一列——grid 自动布局不认「谁绝对定位了」
- **Saw**: W6-8 把 `#shell` 改成两列网格（侧栏 280 | 主区），≤480px 抽屉态给 `#side` 挂 `position: absolute`。抽屉一开，中栏量出 56px——正好是收起轨那列的宽（2026-11-28，c_eq3eak）。
- **Why**: 绝对定位盒子脱离网格流，自动布局（auto-placement）当它不存在，把 `#center` 排进第一个空格子——第一列。flex 时代主区靠 `flex: 1` 拿宽，没有格子可掉。
- **Fix**: 两列各钉死：`#side { grid-column: 1 }`、`#center { grid-column: 2 }`。抽屉态 `#side` 脱流，第一列空着，主区仍在第二列（宽 = 视口 − 56）。
- **Lesson**: 从 flex 换成 grid，子元素归属要显式写——顺序在 flex 里保证位置，在 grid 里脱流兄弟一出现，后面的元素就往前补位。抽屉 / 弹层这类脱流节点所在 grid container 都要查 grid-column。
- **Refs**: `internal/controlplane/webfrontend.html`，`scripts/web-mobile-headless.mjs`「中栏 = 视口 − 轨 56」
