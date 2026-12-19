#!/usr/bin/env node
// web-tree-headless.mjs — c_ux7lvk 工具调用树验收的无头浏览器半边
// （scripts/web-tree-manual.sh 的驱动）。
//
// 零依赖：Node ≥22（全局 fetch + WebSocket），经 Chrome DevTools 协议
// 驱动本机 headless Chrome。消息一律用页面自己的 fetch(q('/msg')) 发出。
//
// 断言三面（桩 seek 按 -p 消息文本切场景，见 web-tree-manual.sh）：
//   流式面 → 「树」场景：
//     过程态：三行调用树——grep 顶层、read 缩进一层（区间包含嵌套）、
//             行尾耗时（秒级实数据）、✘ bash bad 态；
//     收口：整泡替换成终文本「树完成。」，trow 清零（零回归）。
//   会话面 → 夹具会话：
//     三个树行（read/bash/xss）行尾带结果规模；tool 消息全数独立成泡
//     （W4.4 逐条渲染零回归）；展开 read 行——参数全文、结果摘要截断
//     （END_MARK 不进 DOM）、「复制全文」把整串交给剪贴板层（钩子
//     __copySink 拿到 END_MARK）；再点行收起；XSS 字面渲染不执行。
//   兜底 → appendMsg 毒消息（getter 抛错）：树→老形态→占位行全灭时落
//     「（消息渲染失败）」，后续消息恢复，页面不白屏。
//
// 用法：node scripts/web-tree-headless.mjs <页面URL> <桩项目路径> <夹具会话sid>
//       [--chrome <chrome 可执行文件>] [--dbg-port <CDP 端口>]
// 退出码：0 全部断言过；1 启动/断言失败（stderr 带 DOM 现场）。
import { spawn } from 'node:child_process';
import { setTimeout as delay } from 'node:timers/promises';
import { mkdtempSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { disposeHeadlessChrome } from './web-headless-chrome.mjs';

const argv = process.argv.slice(2);
const trace = m => console.error('[trace] ' + m);
const opt = (name, dflt) => {
  const i = argv.indexOf(name);
  if (i < 0) return dflt;
  const v = argv[i + 1];
  argv.splice(i, 2);
  return v;
};
const CHROME = opt('--chrome', process.env.CHROME
  || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome');
const dbgPort = parseInt(opt('--dbg-port', '18794'), 10);
const pageUrl = argv[0];
const projDir = argv[1];
const treeSid = argv[2];
if (!pageUrl || !projDir || !treeSid) {
  console.error('usage: web-tree-headless.mjs <pageUrl> <projDir> <treeSid> [--chrome path] [--dbg-port n]');
  process.exit(1);
}
if (typeof WebSocket !== 'function') {
  console.error('need Node ≥22 (global WebSocket) — 或改跑人工清单');
  process.exit(1);
}
const WATCHDOG_MS = 120_000;
const watchdog = setTimeout(() => {
  console.error(`FAIL: watchdog ${WATCHDOG_MS}ms——驱动卡死（见上面最后一条 trace）`);
  process.exit(1);
}, WATCHDOG_MS);
watchdog.unref();

// ---- 1. 起 headless Chrome，抓调试目标 ----
const profile = mkdtempSync(path.join(tmpdir(), 'seek-ux7lvk-chrome.'));
const chrome = spawn(CHROME, [
  '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
  '--disable-extensions', `--remote-debugging-port=${dbgPort}`,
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
  if (chrome.exitCode !== null) break;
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

// ---- 2. CDP：最小 Runtime.evaluate 客户端 ----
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
// 非 Runtime 域的 CDP 调用（Input.dispatchKeyEvent / Emulation…）：真按键走这一条，
// JS 合成的 keydown 不触发浏览器的 Tab 焦点移动，测不出「Tab 到不到」。
async function call(method, params = {}) {
  const r = await new Promise((res, rej) => {
    const id = ++seq;
    pending.set(id, { res, rej });
    ws.send(JSON.stringify({ id, method, params }));
  });
  if (r && r.exceptionDetails) throw new Error('cdp ' + method + ' failed');
  return r;
}
const KEYS = {
  Tab: { key: 'Tab', code: 'Tab', vk: 9 },
  Enter: { key: 'Enter', code: 'Enter', vk: 13, text: '\r' },
  ArrowRight: { key: 'ArrowRight', code: 'ArrowRight', vk: 39 },
};
async function press(name, { shift = false } = {}) {
  const k = KEYS[name];
  if (!k) throw new Error('unknown key ' + name);
  const modifiers = shift ? 8 : 0;
  await call('Input.dispatchKeyEvent', {
    type: k.text ? 'keyDown' : 'rawKeyDown',
    key: k.key, code: k.code,
    windowsVirtualKeyCode: k.vk, nativeVirtualKeyCode: k.vk,
    modifiers, ...(k.text ? { text: k.text } : {}),
  });
  await call('Input.dispatchKeyEvent', {
    type: 'keyUp', key: k.key, code: k.code,
    windowsVirtualKeyCode: k.vk, nativeVirtualKeyCode: k.vk, modifiers,
  });
}
const send = text => evalJS(
  `fetch(q('/msg'), { method: 'POST',
     headers: { 'Content-Type': 'application/json', 'X-Seek-Conversation': CONV },
     body: JSON.stringify({ text: ${JSON.stringify(text)} }) }).then(r => r.status)`);
const clickSel = sel => evalJS(`(document.querySelector(${JSON.stringify(sel)})||{click(){}}).click(),'ok'`);

// 聊天面快照：流式调用树断言读这一份。
const snapshot = () => evalJS(`(() => ({
  msgs: [...document.querySelectorAll('#list > .msg')].map(el => ({
    txt: el.textContent,
    trows: [...el.querySelectorAll('.tcall')].map(t => ({
      txt: t.textContent,
      // 状态载体是图标位与 .bad 类，不在文字里（c_25d2ey 起 ✔/✘ 走 sprite）。
      nm: t.querySelector('.nm')?.textContent || '',
      dur: t.querySelector('.dur')?.textContent || '',
      ic: (t.querySelector('use')?.getAttribute('href') || '').replace('#i-', ''),
      bad: t.classList.contains('bad'),
      ml: parseFloat(getComputedStyle(t).marginLeft) || 0,
    })),
  })),
  nstream: document.querySelectorAll('.msg.streaming').length,
  ntrow: document.querySelectorAll('.tcall').length,
}))()`);

// ---- 3. 场景驱动 + 断言 ----
const fails = [];
const ck = (name, ok, detail) => {
  console.log((ok ? '  ok  ' : '  FAIL') + ' ' + name + (ok ? '' : '：' + detail));
  if (!ok) fails.push(name);
};
const dump = async () => { try { console.log(JSON.stringify(await snapshot(), null, 1)); } catch { /* 页面已关 */ } };

// 就绪：/state 探测落定（不再「连接中」即 SSE 判定过鉴权并已挂流）。
trace('等页面就绪');
for (let i = 0; i < 100; i++) {
  await delay(150);
  let ready = '';
  try {
    ready = await evalJS(`(document.getElementById('status').textContent.includes('连接中') ? '' : '1')`);
  } catch { /* 页面尚未执行到脚本或导航中，继续轮询 */ }
  if (ready) break;
  if (i === 99) { console.error('FAIL: 15s 页面未就绪'); process.exit(1); }
}

// 轮询直到谓词过或超时；history 收集过程态（嵌套/耗时只在过程态可见）。
async function until(what, snap, pred, ms) {
  const t0 = Date.now();
  let s = await snap();
  const history = [s];
  while (!pred(s)) {
    if (Date.now() - t0 > ms) throw new Error(`等 ${what} 超时（${ms}ms）`);
    await delay(120);
    s = await snap();
    history.push(s);
  }
  return { s, history };
}

// ---- 景 A：流式调用树（live）----
trace('景 A：/bind + 「树」');
try {
  if ((await send(`/bind ${projDir}`)) !== 202) throw new Error('POST /bind 非 202');
  await until('bind 应答', snapshot, s => s.msgs.some(m => m.txt.includes('已绑定项目')), 8000);
  if ((await send('树')) !== 202) throw new Error('POST 非 202');
  const { s: fin, history } = await until('树收口', snapshot,
    s => s.nstream === 0 && s.msgs.some(m => m.txt.includes('树完成。')), 15000);

  // 取「三行俱在」的最后过程帧（收口前一拍：耗时已冻结、缩进仍在）。
  const full = [...history].reverse().find(h => h.ntrow === 3);
  ck('过程态：三行调用树出现', !!full,
    `ntrow 轨迹：${history.map(h => h.ntrow).join(' ')}`);
  if (full) {
    const rows = full.msgs.flatMap(m => m.trows);
    const grep = rows.find(r => r.txt.includes('grep'));
    const read = rows.find(r => r.txt.includes('read'));
    const bash = rows.find(r => r.txt.includes('bash'));
    ck('嵌套：read 缩进一层（区间包含），grep 顶层',
      !!grep && !!read && read.ml > grep.ml && grep.ml === 0,
      JSON.stringify(rows.map(r => [r.txt, r.ml])));
    // 行尾耗时冻结 = 图标已从 loader 换成终态、.dur 是「· <fmtDur>」；成功行
    // check 图标且无 .bad，失败行 x 图标且带 .bad。旧写法按「✔ grep ·」文字断言，
    // 工具行图标化之后就一直红（main 上同样 3 条）。
    const frozen = r => /^· \d+(\.\d+)?(ms|s)$/.test(r.dur);
    const brief = r => JSON.stringify([r.ic, r.bad, r.nm, r.dur]);
    ck('耗时：grep 行冻结秒级实值（check 图标 + 名 + · N.Ns）',
      !!grep && grep.ic === 'check' && !grep.bad && grep.nm === 'grep'
        && /^· \d+\.\d+s$/.test(grep.dur),
      (grep && brief(grep)) || '无 grep 行');
    ck('耗时：read 行也有冻结值',
      !!read && read.ic === 'check' && !read.bad && read.nm === 'read'
        && /^· \d+\.\d+s$/.test(read.dur),
      (read && brief(read)) || '无 read 行');
    ck('✘ bash 行 bad 态',
      !!bash && bash.ic === 'x' && bash.bad && bash.nm === 'bash' && frozen(bash),
      (bash && brief(bash)) || '无 bash 行');
  }
  ck('收口：整泡替换终文本（树完成。）+ trow 清零（零回归）',
    fin.ntrow === 0 && fin.msgs.some(m => m.txt.includes('树完成。')),
    `ntrow=${fin.ntrow}`);
} catch (e) { ck('景 A 流式调用树', false, e.message); await dump(); }

// ---- 景 B：会话浏览器调用树（history）----
trace('景 B：会话面板 + 夹具');
try {
  // 📚 弹出面板已随 main 的侧栏常驻化（c_txz6vz）退役——列表常驻 #sess-list，
  // 无头视口窄可能默认收起，显式展开后再断言可见性。
  await evalJS(`typeof setSide === 'function' && setSide(false, false), 'ok'`);   // W6-8：setSide(v, store)
  const srows = () => evalJS(`(() => ({
    sideOpen: !document.body.classList.contains('side-collapsed'),
    rows: [...document.querySelectorAll('#sess-list .sess-row')].map(r => r.dataset.sid),
  }))()`);
  const { s: listed } = await until('会话列表', srows,
    s => s.rows.includes(`${treeSid}`), 10000);
  ck('侧栏开：夹具会话在列', listed.sideOpen, '');

  await evalJS(`(document.querySelector(${JSON.stringify(
    `#sess-list .sess-row[data-sid="${treeSid}"] .sess-open`)})||{click(){}}).click(),'ok'`);
  const treeSnap = () => evalJS(`(() => ({
    tnodes: [...document.querySelectorAll('#hist .tcall')].map(t => ({
      nm: t.querySelector('.nm').textContent,
      sm: t.querySelector('.sm').textContent,
      rs: t.querySelector('.rs').textContent,
    })),
    ntoolBubble: document.querySelectorAll('#hist .msg.tool').length,
    nscript: document.scripts.length,
    xssTree: typeof window.__xssTree,
  }))()`);
  const { s: tr } = await until('树行渲染', treeSnap, s => s.tnodes.length >= 3, 10000);
  const [readRow, bashRow, xssRow] = tr.tnodes;
  ck('树行 3 个（read/bash/xss）', tr.tnodes.length === 3,
    JSON.stringify(tr.tnodes.map(t => t.nm)));
  ck('行内参数摘要（read 带 path）', !!readRow && readRow.sm.includes('pkg/agent/agent.go'),
    readRow && readRow.sm);
  // c_jf3grt：行内给「首键=值 + 其余键计数」，不再裸出 JSON 原文；
  // 全文在展开面板的参数节（下面「展开：参数全文」断言）。
  ck('参数摘要化：首键=值（+N 计余键，无 JSON 花括号/引号）',
    !!readRow && /^path=pkg\/agent\/agent\.go \+1$/.test(readRow.sm)
    && !readRow.sm.includes('{'),
    readRow && readRow.sm);
  ck('结果并入行：read 行尾 5008 字符', !!readRow && readRow.rs.includes('5008'),
    readRow && readRow.rs);
  ck('结果并入行：bash 行尾规模（登记进表）', !!bashRow && /字符/.test(bashRow.rs),
    bashRow && bashRow.rs);
  ck('tool 消息并入调用行（W6-3：不再单独成块）', tr.ntoolBubble === 0,
    `got ${tr.ntoolBubble}`);
  ck('XSS：args 字面渲染、未执行（摘要=payload=… 同样字面）',
    !!xssRow && xssRow.sm.startsWith('payload=') && xssRow.sm.includes('<script>')
    && tr.xssTree === 'undefined'
    && tr.nscript === 3,  // 2 → 3：main 主题切换的 <head> 防 FOUC 内联块（c_ni7mzw）
    JSON.stringify(xssRow) + ` xssTree=${tr.xssTree} nscript=${tr.nscript}`);

  // 展开 read 行：参数全文 + 结果摘要截断（END_MARK 不进 DOM）。
  const openDetail = async () => {
    await evalJS(`[...document.querySelectorAll('#hist .tcall')][0].click(),'ok'`);
    return evalJS(`(() => {
      const row = [...document.querySelectorAll('#hist .tcall')][0];
      const d = row.nextElementSibling;
      return {
        hidden: d.hidden,
        labels: [...d.querySelectorAll('.tlabel')].map(l => l.textContent),
        pres: [...d.querySelectorAll('.tpre')].map(p => ({
          len: p.textContent.length, txt: p.textContent,
        })),
        ncopies: d.querySelectorAll('.tcopy').length,
        // 可访问树读回：展开态是按钮的「值」（c_tbg7zi）。
        expanded: row.getAttribute('aria-expanded'),
        controls: row.getAttribute('aria-controls'),
        controlsHit: !!row.getAttribute('aria-controls')
          && document.getElementById(row.getAttribute('aria-controls')) === d,
      };
    })()`);
  };
  const d1 = await openDetail();
  ck('展开：面板可见 + 参数/结果两节', !d1.hidden && d1.pres.length === 2,
    JSON.stringify(d1.labels));
  ck('展开：参数全文（含 path）', d1.pres[0].txt.includes('"path"'), d1.pres[0].txt.slice(0, 80));
  ck('截断：结果摘要无 END_MARK（DOM 只装摘要）',
    !d1.pres[1].txt.includes('END_MARK') && d1.pres[1].len <= 4100,
    `len=${d1.pres[1].len}`);
  ck('截断：标签带「共 5008 字符」规模', d1.labels.some(l => l.includes('共 5008 字符')),
    JSON.stringify(d1.labels));
  ck('可访问树：展开后 aria-expanded=true，aria-controls 指向那块 .tdetail',
    d1.expanded === 'true' && d1.controlsHit, JSON.stringify([d1.expanded, d1.controls]));

  // 复制全文：两条路径（clipboard API / execCommand 兜底）都把整串交给
  // 剪贴板层——钩子 __copySink 记录实际递交的文本（headless 无剪贴板
  // 权限时 writeText 拒绝 → 兜底路径，钩子同样命中）。
  await evalJS(`(() => {
    window.__copySink = null;
    if (navigator.clipboard && navigator.clipboard.writeText) {
      const o = navigator.clipboard.writeText.bind(navigator.clipboard);
      navigator.clipboard.writeText = t => { window.__copySink = String(t); return o(t); };
    }
    const oe = document.execCommand.bind(document);
    document.execCommand = (c, ...r) => {
      if (c === 'copy') window.__copySink = String((document.activeElement || {}).value || '');
      return oe(c, ...r);
    };
  })();'ok'`);
  await evalJS(`[...document.querySelectorAll('#hist .tcall')][0]
    .nextElementSibling.querySelectorAll('.tcopy')[1].click(),'ok'`);
  await delay(200);
  const sink = await evalJS(`window.__copySink`);
  ck('复制全文：整串递交剪贴板层（含 END_MARK，5008 字符）',
    typeof sink === 'string' && sink.includes('END_MARK') && sink.length === 5008,
    `sink.len=${sink && sink.length}`);

  // 收起：再点行 → hidden。
  await evalJS(`[...document.querySelectorAll('#hist .tcall')][0].click(),'ok'`);
  const hidden = await evalJS(`[...document.querySelectorAll('#hist .tcall')][0]
    .nextElementSibling.hidden`);
  ck('收起：再点行面板隐藏', hidden === true, `got ${hidden}`);

  // ---- 景 B2：对话区三处语义缺口（c_tbg7zi）----
  // ① 可访问树已经在上面的展开断言里读回；②③ 要真键盘与真可访问属性，
  // JS 合成的事件不触发浏览器自己的 Tab 焦点移动，所以走 CDP 真按键。
  ck('#hist 带 role=log + aria-live=polite（新消息能被播报）',
    await evalJS(`(() => { const h = document.getElementById('hist'); return h.getAttribute('role') === 'log' && h.getAttribute('aria-live') === 'polite'; })()`), '');

  // ② 纯文本消息的「复制全文」必须只用 Tab 就到得了。夹具里 mi=5（「读完了。」）
  // 只有一段 <p> 与这颗钮——.turn-meta 若用 display:none / visibility:hidden 藏，
  // 它没有任何可聚焦后代，键盘永远唤不出（2.1.1）。
  await evalJS(`document.querySelectorAll('#hist .tcall')[0].focus(), 'ok'`);
  await press('Tab');
  await press('Tab');
  const tab2 = await evalJS(`(() => {
    const a = document.activeElement;
    if (!a || !a.classList.contains('tcopy')) return { hit: false, tag: a && a.tagName, cls: a && a.className };
    const msg = a.closest('.msg');
    const focusables = [...msg.querySelectorAll('button, a[href], input, select, textarea, [tabindex]')];
    return {
      hit: true,
      mi: msg && msg.dataset.mi,
      txt: (msg.querySelector('.txt') || {}).textContent || '',
      onlyFocusable: focusables.length === 1,
      opacity: getComputedStyle(msg.querySelector('.turn-meta')).opacity,
    };
  })()`);
  ck('Tab 只按两次就落到纯文本消息的「复制全文」（2.1.1）',
    tab2.hit && tab2.onlyFocusable && (tab2.txt || '').includes('读完了'),
    JSON.stringify(tab2));
  ck('聚焦时 .turn-meta 现身（opacity=1）', tab2.hit && tab2.opacity === '1', JSON.stringify(tab2));

  // ⑤ 横向溢出的表进 Tab 序、键盘可滚：390px 下塞一张宽表，Tab 进去 → → 键滚。
  await call('Emulation.setDeviceMetricsOverride',
    { width: 390, height: 700, deviceScaleFactor: 2, mobile: true });
  await delay(150);
  await evalJS(`appendMsg({ role: 'assistant', content: '宽表夹具：\\n\\n| 模块 | 待办数 | 最近提交 |\\n| --- | ---: | --- |\\n| billing/invoice | 2 | 3f2a9c1d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f6071 |\\n| billing/refund | 1 | 9d8c7b6a5f4e3d2c1b0a998877665544332211fedc' }), 'ok'`);
  await delay(400);
  const tbl = await evalJS(`(() => {
    const w = [...document.querySelectorAll('#hist .md-tbl')].at(-1);
    if (!w) return { found: false };
    const r = { found: true, sw: w.scrollWidth, cw: w.clientWidth,
                tab: w.getAttribute('tabindex'), sl: w.scrollLeft };
    w.focus();
    return { ...r, focused: document.activeElement === w };
  })()`);
  ck('溢出的表进 Tab 序（tabindex=0）', tbl.found && tbl.sw > tbl.cw && tbl.tab === '0',
    JSON.stringify(tbl));
  await press('ArrowRight');
  await press('ArrowRight');
  await delay(120);
  const scrolled = await evalJS(`(() => {
    const w = [...document.querySelectorAll('#hist .md-tbl')].at(-1);
    return { sl: w ? w.scrollLeft : -1, l: w ? w.classList.contains('md-scroll-l') : false };
  })()`);
  ck('键盘 → 键能滚横滚区（右缘渐隐随之让位）',
    scrolled.sl > 0 && scrolled.l, JSON.stringify(scrolled));
  await call('Emulation.clearDeviceMetricsOverride');
  await delay(150);
} catch (e) { ck('景 B 会话调用树', false, e.message); await dump(); }

// ---- 景 C：渲染兜底（不白屏）----
trace('景 C：毒消息兜底');
try {
  const fb = await evalJS(`(() => {
    const box = document.getElementById('hist');
    const before = box.childElementCount;
    appendMsg({ get role() { return 'assistant'; },
                get content() { return 'poison'; },
                get tool_calls() { throw new Error('poison'); } });
    appendMsg({ role: 'assistant', content: 'fallback 之后恢复' });
    const kids = [...box.children];
    return {
      grew: kids.length - before,
      last1: kids.at(-2).textContent,
      last2: kids.at(-1).textContent,
      alive: !!(document.getElementById('status') && document.getElementById('form')
                && document.getElementById('list')),
    };
  })()`);
  ck('兜底：毒消息落占位行「（消息渲染失败）」', fb.last1 === '（消息渲染失败）', fb.last1);
  ck('兜底：后续消息恢复渲染', fb.grew === 2 && fb.last2.includes('fallback 之后恢复'),
    JSON.stringify(fb));
  ck('兜底：页面不白屏（部件俱在）', fb.alive, JSON.stringify(fb));
} catch (e) { ck('景 C 兜底', false, e.message); await dump(); }

console.log(fails.length ? `\n${fails.length} 项断言失败` : '\n全部断言通过（c_ux7lvk 调用树无头验收）');
process.exit(fails.length ? 1 : 0);
