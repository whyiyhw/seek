### 手测脚本的「等人按 Enter」在无人值守车道会变成假绿；排除理由会随脚本改进腐化
- **Saw**: ① `scripts/selftest.sh` 以「等人按 Enter（交互阻塞）」排除 `web-sessions-manual`，但脚本早有 Chrome+node 无头分支（断言完自己 `exit 0`），条件不全才落 `read -r _`；stdin 关闭时 `read` 读 EOF 即过——无凭据绿（c_n63pat/c_hinacy/c_txz6vz）。② 头注释已有「排除理由会腐化，默认倾向重判」（c_kwiajf），c_gqo32q 打开时仍有两条过时臂：`web-stream-manual` 理由「移出前先补 exit 3」、`web-md-manual` 有无头分支却未进判据；此后 c_5m3fm6/c_txz6vz/c_ni7mzw 三张 W5 卡撞墙。
- **Why**: 理由写的是当时脚本形态，无头分支后加没人重读；`read -r _` 在 TTY 上等人、非 TTY 读 EOF 返回 0。复查纪律只作用于已有条目，对新作者无约束——可加一行 `xxx-manual) echo "交互阻塞" ;;`，缺口在增量。
- **Fix**: 移出排除表进发现名单，头注释加「改脚本形态时重读本表」；人工清单前加 `[ -t 0 ] || exit 3` 点名缺 Chrome/node。c_gqo32q 同判据收 `web-stream-manual`/`web-md-manual`；`web-memory-manual` 保留（无 `*-headless.mjs`）；`web-stop-manual`（c_5m3fm6）已同法走完。c_gqo32q 头注释补「新增门禁」三条：①新增 `*-manual.sh` 默认不进排除表；②「有无头分支但缺非 TTY 退路」不合法（`[ ! -t 0 ] → exit 3` 三行可修）；③排除条目须写结构性理由+依据，「补 X 后可移出」＝自证过时、当场重判。
- **Lesson**: 「阻塞」类排除判据必须有对应非交互断言，否则静默失效。写纪律先问「约束存量还是增量」——描述既有状态的文档只管存量，要挡下一次须写默认值与举证责任；「记得复查」不产生闸。
- **并入**（c_ewisjj 同根合并）: 「排除表纪律只写在「存量复查」侧就没有闸——新增脚本照样加一行带借口的排除臂」。
- **Refs**: `scripts/selftest.sh` 头注释「新增门禁」+排除表+`excluded_reason` 注释、`scripts/web-{sessions,stream,md,memory,stop}-manual.sh`；cards c_gqo32q/c_kwiajf/c_5m3fm6
