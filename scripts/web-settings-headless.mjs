#!/usr/bin/env node
// web-settings-headless.mjs — 设置面板「逐项可编辑」的无头验收半边
// （scripts/web-settings-manual.sh 的驱动；卡 c_o4v4h7）。
//
// 零依赖：Node ≥22（全局 fetch + WebSocket），经 Chrome DevTools 协议驱动
// 本机 headless Chrome。全部交互走真实 UI 路径（控件的 value + change
// 事件——页面监听的正是 change），页面自己的 rpc() 用来回读 settings/get，
// 断言的是「服务端真的变了」而不是「我把控件写成这样了」。
//
// 断言景（对应 manual 清单 1–8）：
//   控件面 → 服务配置 tab 恰 8 行；provider/模型是下拉、温度/并发/监听是
//            数字或文本框、yolo/自动压缩是开关、候选项目有 ✕ 与 ＋；
//            值与 fixture 一致；温度占位写「留空 = 车道默认，不发行该键」
//   选模型 → 下拉选 glm-5.3 → settings/get 回读 model=glm-5.3；
//            live 行点名默认模型；清回空值 → 键消失
//   温度   → 填 0.7 → 回读 0.7；清空 → 回读无该键（不是 0）
//   非法值 → 并发 99 → err 行带 out of range + 控件回滚显示原值；
//            web 监听 0.0.0.0:8790 同理
//   两行提示 → 每次成功保存都有 #set-live-note 与 #set-restart-note，
//            改并发时 restart 行点名「并发上限」、live 行写「本次未改」
//   压缩二选一 → 开关「按比例」+ 0.35 → at_fraction=0.35 且 at_tokens 键
//            消失；切回「按 token 数」+ 350000 反向
//   候选项目 → 点一条的 ✕，候选项目数减一；添加框写第二条路径点 ＋，数加回
//
// 用法：node scripts/web-settings-headless.mjs <页面URL> <token尾6位> <项目1> <项目2>
//       [--chrome <chrome 可执行文件>]（默认 CHROME env 或 macOS 标准位）
// 退出码：0 全部断言过；1 启动/断言失败。
import { spawn } from 'node:child_process';
import { setTimeout as delay } from 'node:timers/promises';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { disposeHeadlessChrome } from './web-headless-chrome.mjs';

const argv = process.argv.slice(2);
const trace = m => console.error('[trace] ' + m);
const chromeIdx = argv.indexOf('--chrome');
const CHROME = chromeIdx > 0 ? argv[chromeIdx + 1]
  : process.env.CHROME
  || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
const args = argv.filter((a, i) => a !== '--chrome' && i !== chromeIdx + 1);
const pageUrl = args[0];
const ADDR = new URL(pageUrl).host;   // serve 实际监听地址（web 监听行钉的就是它）
const TOK_TAIL = args[1];
const PROJ = args[2];
const PROJ2 = args[3];
if (!pageUrl || !TOK_TAIL || !PROJ || !PROJ2) {
  console.error('usage: web-settings-headless.mjs <pageUrl> <tokenTail> <proj> <proj2> [--chrome path]');
  process.exit(1);
}
if (typeof WebSocket !== 'function') {
  console.error('need Node ≥22 (global WebSocket) — 或改跑人工清单');
  process.exit(1);
}
const WATCHDOG_MS = 180_000;
const watchdog = setTimeout(() => {
  console.error(`FAIL: watchdog ${WATCHDOG_MS}ms——驱动卡死（见上面最后一条 trace）`);
  process.exit(1);
}, WATCHDOG_MS);
watchdog.unref();

// ---- 1. 起 headless Chrome，抓调试目标 ----
const dbgPort = 18832;   // 与 web-theme(18797)/mobile(18813) 等错开
const profile = mkdtempSync(path.join(tmpdir(), 'seek-settings-chrome.'));
const chrome = spawn(CHROME, [
  '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
  '--disable-extensions', '--window-size=1440,900',
  `--remote-debugging-port=${dbgPort}`,
  `--user-data-dir=${profile}`, pageUrl,
], { stdio: ['ignore', 'ignore', 'pipe'] });
trace(`chrome pid=${chrome.pid} 起动，等 DevTools 目标（${pageUrl}）`);
const chromeErr = [];
chrome.stderr.on('data', d => chromeErr.push(d));
process.on('exit', () => disposeHeadlessChrome(chrome, profile));   // 杀 Chrome + 删一次性 profile
process.on('SIGTERM', () => process.exit(1));
process.on('SIGINT', () => process.exit(1));

let target = null;
for (let i = 0; i < 100 && !target; i++) {
  await delay(200);
  if (chrome.exitCode !== null) break;   // 同步查活：await 死亡 Promise 会把活进程等成死等
  try {
    const list = await (await fetch(`http://127.0.0.1:${dbgPort}/json/list`,
      { signal: AbortSignal.timeout(2000) })).json();
    target = list.find(t => t.type === 'page' && t.webSocketDebuggerUrl
      && !t.url.startsWith('devtools'));
  } catch { /* DevTools 未起，继续轮询 */ }
}
if (!target) {
  console.error('FAIL: 20s 内未见 Chrome 调试目标；stderr 尾部：\n'
    + chromeErr.join('').split('\n').slice(-5).join('\n'));
  process.exit(1);
}
trace('目标已连：' + target.url);

// ---- 2. CDP：Runtime.evaluate ----
const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
trace('CDP WebSocket 已开');
let seq = 0;
const pending = new Map();
ws.onmessage = e => {
  const m = JSON.parse(e.data);
  if (m.id && pending.has(m.id)) {
    const { res, rej } = pending.get(m.id);
    pending.delete(m.id);
    m.error ? rej(new Error(m.error.message)) : res(m.result);
  }
};
async function evalJS(expr) {
  const r = await new Promise((res, rej) => {
    const id = ++seq;
    pending.set(id, { res, rej });
    ws.send(JSON.stringify({ id, method: 'Runtime.evaluate',
      params: { expression: expr, awaitPromise: true, returnByValue: true } }));
  });
  if (r.exceptionDetails) {
    throw new Error('page eval failed: ' + JSON.stringify(r.exceptionDetails).slice(0, 300));
  }
  return r.result.value;
}

// ---- 3. 场景驱动 + 断言 ----
const fails = [];
const ck = (name, ok, detail) => {
  console.log((ok ? '  ok  ' : '  FAIL') + ' ' + name + (ok ? '' : '：' + detail));
  if (!ok) fails.push(name);
};
const until = async (what, jsPred, ms = 8000) => {
  for (let i = 0; i < Math.ceil(ms / 150); i++) {
    await delay(150);
    let v = false;
    try { v = await evalJS(jsPred); } catch { /* 导航中，上下文重建 */ }
    if (v) { trace('就绪：' + what); return true; }
  }
  return false;
};
const clickSel = sel => evalJS(`(document.querySelector(${JSON.stringify(sel)})||{click(){}}).click(),'ok'`);
const isSetOpen = `document.body.classList.contains('settings-view')`;
const setReady = `${isSetOpen} && document.getElementById('set-body').children.length >= 1`;
const waitReady = async () => until('页面就绪',
  `document.readyState==='complete' && !!document.getElementById('set-btn')`);
const openSettings = async () => {
  if (await evalJS(isSetOpen)) {
    await clickSel('.set-tab[data-tab="general"]');
    return until('通用 tab 落定', `!!document.querySelector('#set-theme button')`);
  }
  await clickSel('#set-btn');
  return until('设置模态落定', setReady);
};
const openSetTab = async name => {
  if (!await openSettings()) return false;
  await clickSel(`.set-tab[data-tab="${name}"]`);
  return until(`设置 ${name} tab 落定`,
    `document.querySelector('.set-tab[data-tab="${name}"].on')
       && document.getElementById('set-body').children.length >= 1`);
};
// 页面自己的 rpc（与 UI 同一条线），用来回读服务端此刻的投影。
const getSnap = () => evalJS(`rpc('settings/get', {})`);
// 控件写入：value + change（页面监听的就是 change），不伪造 click。
const setCtl = (id, value) => evalJS(`(() => {
  const el = document.getElementById(${JSON.stringify(id)});
  if (!el) return 'missing';
  el.value = ${JSON.stringify(String(value))};
  el.dispatchEvent(new Event('change', { bubbles: true }));
  return 'ok';
})()`);
const toggleCtl = (id, on) => evalJS(`(() => {
  const el = document.getElementById(${JSON.stringify(id)});
  if (!el) return 'missing';
  el.checked = ${on ? 'true' : 'false'};
  el.dispatchEvent(new Event('change', { bubbles: true }));
  return 'ok';
})()`);
// 一次保存的回包两行 + err 行（重画后的 DOM 里取）。
const saveNotes = () => evalJS(`(() => ({
  live: (document.getElementById('set-live-note') || {}).textContent || '',
  restart: (document.getElementById('set-restart-note') || {}).textContent || '',
  err: (document.getElementById('set-save-err') || {}).textContent || '',
}))()`);

// ============ 景 0：页面就绪 + 设置模态 ============
trace('景 0：就绪');
if (!await waitReady()) {
  console.error('FAIL: 15s 页面未就绪');
  process.exit(1);
}

// ============ 景 1：八行控件面 ============
trace('景 1：控件面');
if (!await openSetTab('serve')) ck('服务配置 tab 打开', false, '#set-body 未落定');
{
  const s = await evalJS(`(() => {
    const q = id => document.getElementById(id);
    const val = id => { const el = q(id); return el ? (el.type === 'checkbox' ? el.checked : el.value) : null; };
    return {
      rows: document.querySelectorAll('#set-body .set-row').length,
      provider: q('set-provider') ? q('set-provider').tagName : '',
      providerVal: val('set-provider'),
      providerOpts: q('set-provider') ? [...q('set-provider').options].map(o => o.value) : [],
      model: q('set-model') ? q('set-model').tagName : '',
      modelVal: val('set-model'),
      modelGroups: q('set-model') ? q('set-model').querySelectorAll('optgroup').length : 0,
      // 模型行的 hint 文案（.set-row .d）：返工第 2 轮要求它落「新对话的默认值」
      // 口径（会话粘性下老对话不受它影响），不是笼统的「下一条消息生效」。
      modelHint: (() => {
        const el = q('set-model');
        const row = el && el.closest ? el.closest('.set-row') : null;
        const d = row ? row.querySelector('.d') : null;
        return d ? d.textContent : '';
      })(),
      temp: q('set-temp') ? q('set-temp').type : '',
      tempVal: val('set-temp'),
      tempPh: q('set-temp') ? q('set-temp').placeholder : '',
      conc: val('set-conc'),
      yolo: q('set-yolo') ? q('set-yolo').type : '',
      yoloVal: val('set-yolo'),
      addr: val('set-addr'),
      compact: q('set-compact') ? q('set-compact').type : '',
      compactVal: val('set-compact'),
      mode: val('set-compact-mode'),
      thr: val('set-compact-val'),
      paths: [...document.querySelectorAll('#set-body .set-proj .p')].map(p => p.textContent),
      rmBtns: document.querySelectorAll('#set-body .set-proj .btn-icon[data-path]').length,
      addBtn: !!q('set-proj-add-btn'),
      note: document.getElementById('set-serve-note') ? document.getElementById('set-serve-note').textContent : '',
    };
  })()`);
  ck('服务配置 tab 恰 8 行', s.rows === 8, `rows=${s.rows}`);
  ck('默认 provider 是下拉且值=deepseek', s.provider === 'SELECT' && s.providerVal === 'deepseek',
    JSON.stringify([s.provider, s.providerVal]));
  ck('provider 下拉项 = 空 + 两条有凭据车道（deepseek/glm）',
    s.providerOpts.length === 3 && s.providerOpts.includes('deepseek') && s.providerOpts.includes('glm'),
    JSON.stringify(s.providerOpts));
  ck('默认模型是下拉（optgroup 按车道分组）且值=空（fixture 未设）',
    s.model === 'SELECT' && s.modelVal === '' && s.modelGroups === 2,
    JSON.stringify([s.model, s.modelVal, s.modelGroups]));
  // 返工第 2 轮验收 (a)：model 行的 hint 必须落「新对话」口径——语义是
  // 「新对话的默认值」，不是「下一条消息生效」（会话粘住 model 的老对话不吃它）。
  ck('默认模型行 hint 写「新对话」口径（不是笼统的下一条消息生效）',
    s.modelHint.includes('新对话'), s.modelHint);
  ck('默认模型 hint 不承诺改变已有对话（点名 composer 模型 chip）',
    s.modelHint.includes('chip') || s.modelHint.includes('已有对话'), s.modelHint);
  ck('温度是数字框且值=空', s.temp === 'number' && s.tempVal === '', JSON.stringify([s.temp, s.tempVal]));
  ck('温度占位写清「留空 = 车道默认，不发行该键」',
    s.tempPh.includes('留空') && s.tempPh.includes('不发行该键'), s.tempPh);
  ck('并发上限=6（配置值非默认 4）', s.conc === '6', String(s.conc));
  ck('yolo 是开关且=开', s.yolo === 'checkbox' && s.yoloVal === true, JSON.stringify([s.yolo, s.yoloVal]));
  ck('web 监听可编辑且=fixture 地址', s.addr === ADDR, String(s.addr));
  ck('自动压缩是开关且=开', s.compact === 'checkbox' && s.compactVal === true,
    JSON.stringify([s.compact, s.compactVal]));
  ck('自动压缩口径=按 token 数、阈值=350000', s.mode === 'tokens' && s.thr === '350000',
    JSON.stringify([s.mode, s.thr]));
  ck('候选项目两条（fixture 两条路径都在）',
    s.paths.length === 2 && s.paths.includes(PROJ) && s.paths.includes(PROJ2), JSON.stringify(s.paths));
  // 每条一个「移除」钮（带 data-path），外加一个添加钮——添加钮也挂 .btn-icon，
  // 所以只数带 data-path 的那些，别把 ＋ 算成第三条的移除钮。
  ck('每条候选项目各一个移除钮 + 一个添加钮', s.rmBtns === 2 && s.addBtn === true,
    JSON.stringify([s.rmBtns, s.addBtn]));
  ck('顶部说明动态点名 live 与 restart 两组',
    s.note.includes('下一条消息生效') && s.note.includes('重启 seek serve 生效'), s.note);
  ck('面板无「这些值只读」旧文案', !s.note.includes('这些值只读'), s.note);
}

// ============ 景 2：选模型 → 立刻写 → settings/get 回读变化 ============
trace('景 2：改模型');
{
  const snap0 = await getSnap();
  ck('起点 model 为空', (snap0.model || '') === '', JSON.stringify(snap0.model));
  await setCtl('set-model', 'glm-5.3');
  await until('模型保存回包（live 行落地）', `!!document.getElementById('set-live-note')`);
  const notes = await saveNotes();
  ck('live 行点名默认模型', notes.live.includes('默认模型'), notes.live);
  // 返工第 2 轮：live 行如实限定「默认模型只影响新对话」——别让读者以为
  // 改完就换了手上这个（可能被 -resume 会话粘住的）对话的模型。
  ck('live 行点明默认模型只影响新对话', notes.live.includes('只影响新对话'), notes.live);
  ck('restart 行写「本次未改」', notes.restart.includes('本次未改'), notes.restart);
  const snap1 = await getSnap();
  ck('settings/get 回读 model=glm-5.3（真的落盘）', snap1.model === 'glm-5.3', String(snap1.model));
  const shown = await evalJS(`document.getElementById('set-model').value`);
  ck('表单按服务端投影重画为新值', shown === 'glm-5.3', shown);
  // 清回空值 → 键消失（不是空串键）。
  await setCtl('set-model', '');
  await until('清模型回包落地', `!!document.getElementById('set-live-note')`);
  const snap2 = await getSnap();
  ck('清回空值 → settings/get model 回到空', (snap2.model || '') === '', String(snap2.model));
}

// ============ 景 3：温度留空 = 不发键；填值 = 0.7 ============
trace('景 3：温度');
{
  await setCtl('set-temp', '0.7');
  await until('温度保存回包落地', `!!document.getElementById('set-live-note')`);
  const snap = await getSnap();
  ck('填 0.7 → settings/get 回读 0.7', snap.temperature === 0.7, String(snap.temperature));
  await setCtl('set-temp', '');
  await until('清温度回包落地', `!!document.getElementById('set-live-note')`);
  const snap2 = await getSnap();
  ck('清空 → settings/get 不再带 temperature 键（null），不是 0',
    snap2.temperature === undefined || snap2.temperature === null, String(snap2.temperature));
}

// ============ 景 4：非法值被拒 + 面板回滚显示原值 ============
trace('景 4：非法值');
{
  await setCtl('set-conc', '99');
  await until('非法并发被拒（err 行落地）', `!!document.getElementById('set-save-err')`, 8000);
  const notes = await saveNotes();
  ck('err 行 = 没保存 + 服务端原因（out of range）',
    notes.err.includes('没保存') && notes.err.includes('out of range'), notes.err);
  const shown = await evalJS(`document.getElementById('set-conc').value`);
  ck('被拒后控件回滚显示原值 6', shown === '6', String(shown));
  const snap = await getSnap();
  ck('被拒后服务端仍是 6', snap.max_concurrency === 6, String(snap.max_concurrency));

  await setCtl('set-addr', '0.0.0.0:8790');
  await until('非法监听被拒（err 行落地）', `!!document.getElementById('set-save-err')`, 8000);
  const notes2 = await saveNotes();
  ck('非法 web 监听被拒且原因在 err 行', notes2.err.includes('没保存'), notes2.err);
  const shown2 = await evalJS(`document.getElementById('set-addr').value`);
  ck('被拒后监听控件回滚为 fixture 地址', shown2 === ADDR, shown2);
}

// ============ 景 5：restart 组的一行也点名对 + 值真变 ============
trace('景 5：改并发 6→5');
{
  await setCtl('set-conc', '5');
  await until('并发保存回包', `!!document.getElementById('set-restart-note')`);
  const notes = await saveNotes();
  ck('restart 行点名并发上限、live 行写本次未改',
    notes.restart.includes('并发上限') && notes.live.includes('本次未改'),
    JSON.stringify([notes.live, notes.restart]));
  const snap = await getSnap();
  ck('settings/get 回读 max_concurrency=5', snap.max_concurrency === 5, String(snap.max_concurrency));
  await setCtl('set-conc', '6');   // 复原，后续景的 fixture 假定是 6
  await until('并发复原回包', `!!document.getElementById('set-restart-note')`);
}

// ============ 景 6：自动压缩二选一（token 数 ⇄ 比例）============
trace('景 6：自动压缩口径');
{
  await setCtl('set-compact-mode', 'fraction');   // 换形态不落盘，只清框
  await setCtl('set-compact-val', '0.35');
  await until('比例值回包落地', `!!document.getElementById('set-live-note')`);
  const snap = await getSnap();
  ck('切比例后 at_fraction=0.35', snap.auto_compact_fraction === 0.35, String(snap.auto_compact_fraction));
  ck('切比例后 at_tokens=0（键已移除）', (snap.auto_compact_tokens || 0) === 0, String(snap.auto_compact_tokens));
  // 切回 token 数口径并填 350000。
  await setCtl('set-compact-mode', 'tokens');
  await setCtl('set-compact-val', '350000');
  await until('token 阈值回包落地', `!!document.getElementById('set-live-note')`);
  const snap2 = await getSnap();
  ck('切回 token 数后 at_tokens=350000', snap2.auto_compact_tokens === 350000, String(snap2.auto_compact_tokens));
  ck('切回后 at_fraction=0（键已移除）', (snap2.auto_compact_fraction || 0) === 0,
    String(snap2.auto_compact_fraction));
  // 越界比例 1.5 被拒（另一条非法值面）。
  await setCtl('set-compact-mode', 'fraction');
  await setCtl('set-compact-val', '1.5');
  await until('越界比例被拒', `!!document.getElementById('set-save-err')`);
  const notes = await saveNotes();
  ck('比例 1.5 被拒且原因在 err 行', notes.err.includes('没保存') && notes.err.includes('fraction'),
    notes.err);
  // 复原：token 数 350000、开关打开。
  await setCtl('set-compact-mode', 'tokens');
  await setCtl('set-compact-val', '350000');
  await until('复原 token 阈值', `!!document.getElementById('set-live-note')`);
}

// ============ 景 7：自动压缩开关关 → 两个键都清 ============
trace('景 7：关闭自动压缩');
{
  await toggleCtl('set-compact', false);
  await until('关闭压缩回包', `!!document.getElementById('set-restart-note')`);
  let snap = await getSnap();
  ck('关闭后 at_tokens / at_fraction 都为 0',
    (snap.auto_compact_tokens || 0) === 0 && (snap.auto_compact_fraction || 0) === 0,
    JSON.stringify([snap.auto_compact_tokens, snap.auto_compact_fraction]));
  const disabled = await evalJS(`(() => ({
    mode: document.getElementById('set-compact-mode').disabled,
    val: document.getElementById('set-compact-val').disabled,
  }))()`);
  ck('关闭后口径选择与阈值框禁用（不会误写）', disabled.mode === true && disabled.val === true,
    JSON.stringify(disabled));
  await toggleCtl('set-compact', true);
  await until('重开压缩回包', `!!document.getElementById('set-restart-note')`);
  await setCtl('set-compact-val', '350000');
  await until('重开并写阈值', `!!document.getElementById('set-live-note')`);
  snap = await getSnap();
  ck('重开后 at_tokens=350000（fixture 复原）', snap.auto_compact_tokens === 350000,
    String(snap.auto_compact_tokens));
}

// ============ 景 8：候选项目增删 ============
trace('景 8：候选项目');
{
  // 点 PROJ 那条的 ✕：剩 PROJ2。
  // 精确匹配这一行（PROJ 是 PROJ2 的前缀，includes() 会点错行）。
  await evalJS(`(() => {
    const want = '移除候选项目 ' + ${JSON.stringify(PROJ)};
    const btns = [...document.querySelectorAll('#set-body .set-proj .btn-icon[data-path]')];
    const hit = btns.find(b => (b.getAttribute('aria-label') || '') === want);
    if (hit) hit.click();
  })()`);
  await until('移除候选项回包', `!!document.getElementById('set-restart-note')`);
  const notes = await saveNotes();
  ck('移除后 restart 行点名候选项目', notes.restart.includes('候选项目'), notes.restart);
  let snap = await getSnap();
  ck('移除后服务端候选项目 1 条且是 PROJ2',
    (snap.projects || []).length === 1 && snap.projects[0] === PROJ2, JSON.stringify(snap.projects));
  // 添加框写 PROJ 点 ＋：回两条。
  await evalJS(`(() => {
    const el = document.getElementById('set-proj-add');
    el.value = ${JSON.stringify(PROJ)};
    document.getElementById('set-proj-add-btn').click();
  })()`);
  await until('添加候选项回包', `!!document.getElementById('set-restart-note')`);
  snap = await getSnap();
  ck('添加后服务端候选项目 2 条且含 PROJ',
    (snap.projects || []).length === 2 && snap.projects.includes(PROJ), JSON.stringify(snap.projects));
  const shown = await evalJS(`[...document.querySelectorAll('#set-body .set-proj .p')]
    .map(p => p.textContent)`);
  ck('表单重画后两条路径都在', shown.length === 2 && shown.includes(PROJ), JSON.stringify(shown));
  // 不存在路径被拒（添加框 —— 服务端必须是「存在的绝对目录」）。
  await evalJS(`(() => {
    const el = document.getElementById('set-proj-add');
    el.value = '/tmp/seek-settings-does-not-exist-' + Date.now();
    document.getElementById('set-proj-add-btn').click();
  })()`);
  await until('不存在路径被拒', `!!document.getElementById('set-save-err')`);
  const notes2 = await saveNotes();
  ck('不存在的项目路径被拒且原因在 err 行', notes2.err.includes('没保存'), notes2.err);
  snap = await getSnap();
  ck('被拒后候选项目仍是 2 条', (snap.projects || []).length === 2, JSON.stringify(snap.projects));
}

// ============ 景 9：provider 下拉改车道 → 回读一致 ============
trace('景 9：改 provider');
{
  await setCtl('set-provider', 'glm');
  await until('provider 保存回包', `!!document.getElementById('set-live-note')`);
  const snap = await getSnap();
  ck('改 provider 为 glm → settings/get 回读 glm', snap.default_provider === 'glm',
    String(snap.default_provider));
  await setCtl('set-provider', 'deepseek');
  await until('provider 复原回包', `!!document.getElementById('set-live-note')`);
  const snap2 = await getSnap();
  ck('复原 provider 为 deepseek', snap2.default_provider === 'deepseek', String(snap2.default_provider));
}

// ============ 景 10：关模态 + 回到设置行（回归：控件没把焦点圈养打破）====
trace('景 10：关模态');
{
  await evalJS(`document.getElementById('set-close').click()`);
  await until('模态关闭', `!document.body.classList.contains('settings-view')`, 3000);
  const s = await evalJS(`({ open: document.body.classList.contains('settings-view'),
    focus: document.activeElement.id })`);
  ck('✕ 关闭模态且焦点回侧栏「设置」行', s.open === false && s.focus === 'set-btn', JSON.stringify(s));
}

// ---- 收尾 ----
console.log(fails.length === 0
  ? '\n无头验收全绿（控件面/改模型回读/温度留空/非法值回滚/live·restart 两行/压缩二选一/候选项目增删/provider 往返）'
  : `\nFAIL×${fails.length}：${fails.join('；')}`);
process.exit(fails.length === 0 ? 0 : 1);
