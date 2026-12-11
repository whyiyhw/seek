### 中文注释的 bash 脚本三连坑：`$var（` 拆名、sed BRE `\{`、函数变量互踩（c_ldu44u price-audit.sh 实录）
- **Saw**: ① `$d（${days} 天…` 报 `line 153: d<garbled>: unbound variable`；② `sed -n '/…OpenCodeGoModel\{/,/^}/p'` BSD sed 报 RE 错、零命中，自测三状态 rc=2；③ 两函数共用裸 `tmp=`，`audit_root` 的 `rm -rf "$tmp"` 删了 `live_report` 临时目录。
- **Why**: ① C/POSIX locale 下 bash 按字节解析变量名，全角字符并进名字（UTF-8 下能跑）；② BRE `\{` 起区间量词 `{n,m}`，字面 `{` 勿转义（ERE 无此坑）；③ 函数赋值默认全局。
- **Fix**: ① `${d}（`；② 锚点改 `\[\]OpenCodeGoModel{`；③ live 侧改名 `rtmp`（或 `local`）；另加零命中=完整性错 exit 2 守卫。
- **Lesson**: 非 ASCII 紧跟变量一律 `${var}`；sed 字面 `{`/`[` 转义 BRE 与 ERE 相反；巡检零命中须报错——静默空输出最坏。
- **Refs**: `scripts/price-audit.sh`、`internal/pricing/ledger.go` 头注
