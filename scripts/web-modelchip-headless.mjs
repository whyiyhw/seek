#!/usr/bin/env node
// web-modelchip-headless.mjs — c_sbiect composer 模型 chip 的无头浏览器
// 验收半边（scripts/web-modelchip-manual.sh 的驱动）。
//
// 零依赖：Node ≥22（全局 fetch + WebSocket），经 Chrome DevTools 协议驱
// 动本机 headless Chrome。点 chip 用元素 .click() 走真实点击路径，选行用
// mousedown（弹层行监听 mousedown——click 前 textarea 会先 blur 关层）。
//
// 断言五景：
//   绑定    → /bind 后 chip 现身（未绑定前禁用）
//   点 chip → #menu 弹出模型行（role=option，当前项带 ✓）
//   选一个  → chip 文本立刻变成该 id · 车道（乐观更新 → 服务端应答校正）
//   刷新    → reload 后 chip 仍是它（/state 回读 binding.model）
//   390px   → 窄屏 chip 仍在（不再被 display:none 藏掉）
//
// 用法：node scripts/web-modelchip-headless.mjs <页面URL> <桩项目路径>
//       [--chrome <chrome 可执行文件>]
// 退出码：0 全部断言过；1 启动/断言失败（stderr 带 DOM 现场）。
import { spawn } from 'node:child_process';
import { setTimeout as delay } from 'node:timers/promises';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { disposeHeadlessChrome } from './web-headless-chrome.mjs';

const argv = process.argv.slice(2);
const trace = m => console.error('[trace] ' + m);
const chromeIdx = argv.indexOf('--chrome');
const CHROME = chromeIdx >= 0 ? argv[chromeIdx + 1]
  : process.env.CHROME
  || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
// 剥掉 --chrome 与其值；没有这个选项时不能误删位置参数（chromeIdx=-1 时
// chromeIdx+1=0 会把 pageUrl 一起滤掉——本脚本首版即撞）。
const args = chromeIdx >= 0
  ? argv.filter((a, i) => i !== chromeIdx && i !== chromeIdx + 1)
  : argv.slice();
const pageUrl = args[0];
const projDir = args[1];
if (!pageUrl || !projDir) {
  console.error('usage: web-modelchip-headless.mjs <pageUrl> <projDir> [--chrome path]');
  process.exit(1);
}
if (typeof WebSocket !== 'function') {
  console.error('need Node ≥22 (global WebSocket) — 或改跑人工清单');
  process.exit(1);
}
const WATCHDOG_MS = 120_000;
const watchdog = setTimeout(() => {
  console.error(`FAIL: watchdog ${WATCHDOG_MS}ms——驱动卡死`);
  process.exit(1);
}, WATCHDOG_MS);
watchdog.unref();

// ---- 1. 起 headless Chrome，抓调试目标 ----
const dbgPort = 18806;   // 与 18785/1879x/18802 各脚本错开（本卡 serve 用 18805）
const profile = mkdtempSync(path.join(tmpdir(), 'seek-modelchip-chrome.'));
const chrome = spawn(CHROME, [
  '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
  '--disable-extensions', '--window-size=1440,900',
  `--remote-debugging-port=${dbgPort}`,
  `--user-data-dir=${profile}`, pageUrl,
], { stdio: ['ignore', 'ignore', 'pipe'] });
trace(`chrome pid=${chrome.pid} 起动，等 DevTools 目标（${pageUrl}）`);
const chromeErr = [];
chrome.stderr.on('data', d => chromeErr.push(d));
process.on('exit', () => disposeHeadlessChrome(chrome, profile));
process.on('SIGTERM', () => process.exit(1));
process.on('SIGINT', () => process.exit(1));

let target;
for (let i = 0; i < 50; i++) {
  try {
    const r = await fetch(`http://127.0.0.1:${dbgPort}/json/list`);
    const list = await r.json();
    target = list.find(t => t.type === 'page' && t.url.startsWith('http'));
    if (target) break;
  } catch { /* not up yet */ }
  await delay(200);
}
if (!target) {
  console.error('FAIL: 10s 内未抓到 DevTools 目标：\n'
    + chromeErr.join('').split('\n').slice(-5).join('\n'));
  process.exit(1);
}
trace('目标已连：' + target.url);

// ---- 2. CDP：最小 Runtime.evaluate 客户端 ----
const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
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
function cdp(method, params) {
  return new Promise((res, rej) => {
    const id = ++seq;
    pending.set(id, { res, rej });
    ws.send(JSON.stringify({ id, method, params }));
  });
}
async function evalJS(expr) {
  const r = await cdp('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true });
  if (r.exceptionDetails) {
    throw new Error('page eval failed: ' + JSON.stringify(r.exceptionDetails).slice(0, 300));
  }
  return r.result.value;
}

// 页面快照：chip 文本 / 可用态 / 弹层行 / 绑定态。
const snapshot = () => evalJS(`(() => {
  const tag = document.getElementById('model-tag');
  const m = document.getElementById('menu');
  return {
    chip: tag ? tag.textContent.trim() : null,
    chipHidden: tag ? tag.hidden : null,
    chipDisabled: tag ? tag.disabled : null,
    chipTitle: tag ? tag.title : '',
    menuOpen: !m.hidden,
    rows: [...m.querySelectorAll('.mi')].map(r => ({
      label: (r.querySelector('.nm') || {}).textContent || '',
      desc: (r.querySelector('.ds') || {}).textContent || '',
      check: !!r.querySelector('svg[href="#i-check"], use[href="#i-check"]'),
    })),
    status: document.getElementById('status').textContent,
  };
})()`);
const clickSel = sel => evalJS(`(document.querySelector(${JSON.stringify(sel)})||{click(){}}).click(),'ok'`);
const clickRow = label => evalJS(`(() => {
  const row = [...document.querySelectorAll('#menu .mi')]
    .find(r => (r.querySelector('.nm') || {}).textContent === ${JSON.stringify(label)});
  if (!row) return 'no-row';
  row.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
  return 'ok';
})()`);
const sendText = text => evalJS(`(() => {
  const f = document.getElementById('form');
  const i = document.getElementById('input');
  i.value = ${JSON.stringify(text)};
  i.dispatchEvent(new Event('input', { bubbles: true }));
  if (typeof f.requestSubmit === 'function') f.requestSubmit();
  return 'ok';
})()`);

const fails = [];
const ck = (name, ok, detail) => {
  console.log((ok ? '  ok  ' : '  FAIL') + ' ' + name + (ok ? '' : '：' + detail));
  if (!ok) fails.push(name);
};
const dump = async () => { try { console.log(JSON.stringify(await snapshot(), null, 1)); } catch { /* 页面已关 */ } };
async function until(what, pred, ms) {
  const t0 = Date.now();
  let s = await snapshot();
  while (!pred(s)) {
    if (Date.now() - t0 > ms) throw new Error(`等 ${what} 超时（${ms}ms）`);
    await delay(120);
    s = await snapshot();
  }
  return s;
}

// 就绪：状态行不再是「连接中」（?token= 首跳已被 303 换 cookie）。
for (let i = 0; i < 100; i++) {
  await delay(150);
  let ready = '';
  try {
    ready = await evalJS(`(document.getElementById('status').textContent.includes('连接中') ? '' : '1')`);
  } catch { /* 页面未就绪，继续轮询 */ }
  if (ready) break;
  if (i === 99) { console.error('FAIL: 15s 页面未就绪'); process.exit(1); }
}

// 景 0：未绑定时 chip 可见但禁用（没东西可切）。
trace('景 0：未绑定态');
try {
  const s = await snapshot();
  ck('chip 在标记里且可见（不再是被藏起的 span）', s.chip !== null && s.chipHidden === false, JSON.stringify(s));
  ck('未绑定 → chip 禁用', s.chipDisabled === true, JSON.stringify(s));
} catch (e) { ck('未绑定态', false, e.message); await dump(); }

// 景 1：绑定工作区后 chip 可用。
trace('景 1：绑定');
try {
  await sendText('/bind ' + projDir);
  const s = await until('绑定落地', s => s.chipDisabled === false && s.status.includes('已绑定'), 8000);
  ck('绑定后 chip 可点', s.chipDisabled === false, JSON.stringify(s));
} catch (e) { ck('绑定', false, e.message); await dump(); }

// 景 2：点 chip → 模型弹层出现（行 = id + 描述，当前项打勾）。
trace('景 2：点 chip 开弹层');
try {
  await clickSel('#model-tag');
  const s = await until('模型弹层打开', s => s.menuOpen && s.rows.length > 0, 8000);
  ck('弹层出现且行数 > 0', s.rows.length > 0, JSON.stringify(s.rows.slice(0, 3)));
  ck('行里是模型 id 形态（deepseek-flash）', s.rows.some(r => r.label === 'deepseek-flash'), JSON.stringify(s.rows.map(r => r.label).slice(0, 5)));
  ck('行里含网关 id（deepseek-v4.1-flash）', s.rows.some(r => r.label === 'deepseek-v4.1-flash'), '');
} catch (e) { ck('点 chip', false, e.message); await dump(); }

// 景 3：选一个 → chip 文本立刻变（乐观更新 + 服务端应答校正），再点开
// 时当前项打勾（菜单「当前项」的真证据，不只靠页面串断言）。
trace('景 3：选模型');
try {
  await clickRow('deepseek-v4-pro');
  const s = await until('chip 文本变', s => (s.chip || '').startsWith('deepseek-v4-pro'), 8000);
  ck('chip 文本 = 新模型 · 车道', s.chip.startsWith('deepseek-v4-pro'), s.chip);
  ck('选完弹层已关', !s.menuOpen, JSON.stringify(s));
  await clickSel('#model-tag');
  const m = await until('重开弹层', s => s.menuOpen && s.rows.length > 0, 8000);
  ck('当前项打勾', (m.rows.find(r => r.label === 'deepseek-v4-pro') || {}).check === true,
     JSON.stringify(m.rows.filter(r => r.check).map(r => r.label)));
  await evalJS(`(document.getElementById('input')||{focus(){}}).blur(),'ok'`);
} catch (e) { ck('选模型', false, e.message); await dump(); }

// 景 4：刷新后仍是它（binding.model 回读）。
trace('景 4：刷新回读');
try {
  await evalJS(`location.reload()`);
  await delay(400);
  const s0 = await snapshot().catch(() => null);
  const s = await until('reload 后就绪', s => s.chip && s.chip.startsWith('deepseek-v4-pro'), 12000);
  ck('刷新后 chip 仍是 deepseek-v4-pro', s.chip.startsWith('deepseek-v4-pro'), `${s.chip} / ${JSON.stringify(s0)}`);
} catch (e) { ck('刷新回读', false, e.message); await dump(); }

// 景 5：390px 窄屏 chip 仍在（原规则整枚藏起，等于手机上没有换模型入口）。
trace('景 5：390px');
try {
  await cdp('Emulation.setDeviceMetricsOverride',
    { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await delay(300);
  const s = await evalJS(`(() => {
    const tag = document.getElementById('model-tag');
    const st = getComputedStyle(tag);
    const r = tag.getBoundingClientRect();
    return { inner: window.innerWidth, display: st.display, w: Math.round(r.width),
             text: tag.textContent.trim(), overflow: st.overflow,
             scroll: tag.scrollWidth > tag.clientWidth };
  })()`);
  ck('390px：视口真的变窄', s.inner <= 390, JSON.stringify(s));
  ck('390px：chip 未被 display:none 藏起', s.display !== 'none', JSON.stringify(s));
  ck('390px：chip 有可见宽度', s.w > 0, JSON.stringify(s));
  ck('390px：chip 文本仍是所选模型', s.text.startsWith('deepseek-v4-pro'), JSON.stringify(s));
  // 几何自查（c_mqz4kg 出图前人眼之外的可机验部分）：chip 不能把发送键挤
  // 出可视区，也不能压在它身上——窄屏多了一枚常驻 chip，溢出/碰撞只有
  // 位置断言抓得住（web-page-review 的 32 张面板镜头照不到 composer 行）。
  const geo = await evalJS(`(() => {
    const r = el => { const b = el.getBoundingClientRect(); return { l: b.left, r: b.right, w: b.width, h: b.height }; };
    const form = document.getElementById('form').getBoundingClientRect();
    return { chip: r(document.getElementById('model-tag')), send: r(document.getElementById('send')),
             ws: r(document.getElementById('ws-chip')), form: { l: form.left, r: form.right } };
  })()`);
  ck('390px：chip 不压发送键', geo.chip.r <= geo.send.l + 0.5, JSON.stringify(geo));
  ck('390px：chip 不压工作区 chip', geo.chip.l >= geo.ws.r - 0.5, JSON.stringify(geo));
  ck('390px：chip 与左右都不出表单', geo.chip.l >= geo.form.l - 0.5 && geo.send.r <= geo.form.r + 0.5, JSON.stringify(geo));
  ck('390px：chip 有可读宽度（≥56px）', geo.chip.w >= 56, JSON.stringify(geo));
  // 窄屏点开也得出层（入口在手机上活着）。
  await clickSel('#model-tag');
  const m = await until('390px 弹层打开', s => s.menuOpen && s.rows.length > 0, 8000);
  ck('390px：点 chip 仍能开弹层', m.rows.length > 0, JSON.stringify(m.rows.slice(0, 2)));
  await cdp('Emulation.clearDeviceMetricsOverride', {});
} catch (e) { ck('390px', false, e.message); await dump(); }

console.log(fails.length ? `FAIL：${fails.length} 项未过` : '全部断言过（c_sbiect 无头验收）');
process.exit(fails.length ? 1 : 0);
