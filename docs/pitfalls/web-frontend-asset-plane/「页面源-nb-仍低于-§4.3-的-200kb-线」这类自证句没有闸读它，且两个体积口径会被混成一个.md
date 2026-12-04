### 「页面源 N B 仍低于 §4.3 的 200KB 线」这类自证句没有闸读它，且两个体积口径常被混成一个
- **Saw**: `docs/prd/feature-web-frontend.md` §13.3 的 c_o4v4h7 行写「**全前端源合计** html 301508B + `static/markdown.js` 6267B … 仍低于 §4.3 的 200KB 触发线」。两处同错：① 301508 与 303898 都 > 204800；② 6267B 是 `markdown.js` 的**旧**体积（c_x2au4t 交付面，此后三卡涨到 11750B）。返工第 2 轮的 `grep '303898'` / `grep 'web-gate'` 两条断言逮住。
- **Why**: §4.3 的 200KB 是「static/ 拆分后**全部前端源**合计」——**源字节求和**；`scripts/web-gate.sh` 的 204800B 是「构建产物相对 pin 的**净增**」——**二进制 delta**。两个数同量级，极易写成「页面源 X 仍低于 200KB」；而这类句子不在任何闸的读取范围——`go test` 只看 embed hash/字符串钉子、`web-gate` 只看二进制净增，散文自相矛盾可以绿着进 main。
- **Fix**: 改实测并写清分家：c_rek5gq 296572、合并前 main（41a5a6ad）303898、本卡尖端 313258、吸收 c_sbiect 后 321967（11750B 均已计），全部 > 204800；web-gate 另一口径 pin 32077112 / built 32173840 / delta +96728B，绿；超线处置另立 c_tlkp4n。
- **Lesson**: 文档里「低于 <阈值>」「还在预算内」的自证句必须写清 **① 量的是什么（口径、哪些文件相加）② 数怎么来的（哪次实测）**；体积数字每次 merge main 后重测（`纯吸收-main-的合并也能涨同树-delta` 同源），两个 200KB 口径出现时显式写「勿混用」。
- **Refs**: `docs/prd/feature-web-frontend.md` §4.3 / §13.3（c_o4v4h7 行）、`scripts/web-gate.sh`（`BUDGET=$((200*1024))` 作用在 delta 上）、`scripts/web-size-baseline.txt`、卡 c_o4v4h7 返工第 2 轮、c_tlkp4n。
