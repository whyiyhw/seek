### 审查脚本每跑一轮漏一份 Chrome profile——exit 钩子里删目录要 SIGKILL 加重试

- **Saw**: `$TMPDIR` 积了 75 个 `seek-review-chrome.*`（606MB，最早四天前），每跑一轮 `web-page-review.sh` 多一个。
- **Why**: profile 由 `mkdtempSync` 建在系统 temp，脚本从没删；`process.on('exit')` 只能做同步事，`chrome.kill()` 默认 SIGTERM——Chrome 关闭途中把 Preferences 写回来；换 SIGKILL 后辅助进程还要几十毫秒才退，`rmSync` 撞上就删一半。
- **Fix**: 收尾改 SIGKILL + 阻塞重试（`Atomics.wait` 100ms × 15，c_zib76h），成功/失败两路各实测无残留；c_mxura4 抽成 `scripts/web-headless-chrome.mjs`，全族 18 个共用。
- **Lesson**: 一次性子进程别指望优雅信号，删它正在写的目录要「杀硬、等稳、重试」；空页复现删得干净、真负载才输。修泄漏先 grep 全族（`mkdtempSync`）：其余 17 个又漏一轮，累计 731 份 / 2.6GB。
- **Refs**: `scripts/web-headless-chrome.mjs`（`disposeHeadlessChrome`）、各 `scripts/web-*-headless.mjs` 的 `process.on('exit', …)`
