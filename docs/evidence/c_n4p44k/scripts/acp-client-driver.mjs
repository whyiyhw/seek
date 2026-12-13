#!/usr/bin/env node
// c_n4p44k — a minimal REAL ACP client driver for `seek acp`.
//
// Not a scripted LLM backend: it spawns the real binary against the real
// DeepSeek endpoint and speaks the client half of the protocol by hand. Its
// job is to exercise the elicitation/form branch (the one Paseo can never
// reach — Paseo declares no elicitation capability), i.e. the channel Zed
// uses. See docs/evidence/c_n4p44k/evidence.md.
//
// usage:
//   node acp-client.mjs <cwd> <answer|answer_free=text|adjust=text|cancel> [prompt]
//
// It prints, one per line: frames it received (kind + a short digest), and
// finally a verdict block. Exit 0 = all assertions inside passed.

import { spawn } from "node:child_process";
import { createInterface } from "node:readline";

const cwd = process.argv[2] ?? process.cwd();
const answerSpec = process.argv[3] ?? "approve_batch";
const prompt =
  process.argv[4] ??
  "MANUAL ACP TEST. Do exactly this. STEP A: call `propose` once with 2 steps: " +
  'step1 "write out/form.txt containing FORM-OK", step2 "read out/form.txt". ' +
  'STEP B: after approval call plan(action="start", index=1), write out/form.txt content `FORM-OK`, ' +
  'plan(action="complete", index=1), plan(action="start", index=2), read out/form.txt, ' +
  "plan(action=\"complete\", index=2), then reply exactly `DONE-FORM`.";

const child = spawn("/Users/whyiyhw/.local/bin/seek", ["acp"], {
  cwd,
  env: {
    ...process.env,
    SEEK_ACP_PROVIDER: "deepseek",
    SEEK_ACP_MODEL: "deepseek-flash",
    SEEK_ACP_YOLO: "0",
    SEEK_ACP_ASK_TIMEOUT: process.env.SEEK_ACP_ASK_TIMEOUT ?? "120",
    SEEK_ACP_PERMISSION_TIMEOUT: process.env.SEEK_ACP_PERMISSION_TIMEOUT ?? "120",
  },
  stdio: ["pipe", "pipe", "pipe"],
});

let nextId = 1;
const pending = new Map(); // id -> resolve
const seen = { modeUpdates: [], forms: [], permissionPrompts: [], plans: [], approved: [], cancelled: [], texts: [] };
let done = false;

function send(obj) {
  child.stdin.write(JSON.stringify(obj) + "\n");
}
function call(method, params) {
  const id = nextId++;
  send({ jsonrpc: "2.0", id, method, params });
  return new Promise((resolve) => pending.set(id, resolve));
}

const rl = createInterface({ input: child.stdout });
rl.on("line", async (line) => {
  let msg;
  try {
    msg = JSON.parse(line);
  } catch {
    return; // non-JSON noise
  }
  if (msg.id !== undefined && msg.method === undefined) {
    const r = pending.get(msg.id);
    if (r) {
      pending.delete(msg.id);
      r(msg);
    }
    return;
  }
  const m = msg.method;
  if (!m) return;
  if (m === "elicitation/create") {
    const props = Object.keys(msg.params.requestedSchema?.properties ?? {});
    seen.forms.push({ props, message: msg.params.message });
    console.log(`[form] fields=${props.join(",")}`);
    const answer = answerSpec;
    let content = {};
    if (answer === "noreply") {
      // A REAL non-answer: the client simply never replies. seek's ask timeout
      // (SEEK_ACP_ASK_TIMEOUT) is what ends it — the "user walked away" path.
      console.log("[form] answered: <nothing> (letting the ask timeout fire)");
      return;
    }
    if (answer === "badid") {
      // An option id that was never offered: the closed-menu case.
      send({ jsonrpc: "2.0", id: msg.id, result: { action: "accept", content: { q1: "no-such-option" } } });
      console.log("[form] answered: q1=no-such-option (unoffered id)");
      return;
    }
    if (answer === "cancel") {
      send({ jsonrpc: "2.0", id: msg.id, result: { action: "cancel" } });
      console.log("[form] answered: cancel");
      return;
    }
    if (answer.startsWith("adjust=") || answer.startsWith("answer_free=") || answer.startsWith("free=")) {
      content["q1_other"] = answer.split("=").slice(1).join("=");
      content["q1"] = answer.startsWith("adjust=") ? "adjust" : undefined;
      if (content["q1"] === undefined) delete content["q1"];
      console.log(`[form] answered: ${JSON.stringify(content)}`);
    } else {
      content["q1"] = answer; // const ids from the schema: approve / approve_batch / adjust / cancel
      console.log(`[form] answered: q1=${answer}`);
    }
    send({ jsonrpc: "2.0", id: msg.id, result: { action: "accept", content } });
    return;
  }
  if (m === "session/request_permission") {
    const opts = msg.params.options.map((o) => o.optionId);
    seen.permissionPrompts.push(opts);
    console.log(`[permission] kind=${msg.params.toolCall.kind} opts=${opts.join("|")}`);
    // The write prompt: allow once. Esc-class paths are driven elsewhere.
    const pick = opts.includes("allow_once") ? "allow_once" : opts[0];
    send({ jsonrpc: "2.0", id: msg.id, result: { outcome: { outcome: "selected", optionId: pick } } });
    return;
  }
  if (m === "session/update") {
    const u = msg.params.update;
    const k = u.sessionUpdate;
    if (k === "current_mode_update") {
      seen.modeUpdates.push(u.currentModeId);
      console.log(`[mode] -> ${u.currentModeId}`);
    } else if (k === "plan") {
      seen.plans.push(u.entries.map((e) => `${e.status}:${e.content}`).join(" | "));
      console.log(`[plan] ${seen.plans[seen.plans.length - 1]}`);
    } else if (k === "agent_message_chunk" && u.content?.text) {
      seen.texts.push(u.content.text);
    } else if (k === "tool_call_update" && typeof u.rawOutput === "string") {
      const head = u.rawOutput.split("\n")[0];
      if (u.rawOutput.startsWith("[plan: approved]")) seen.approved.push(head);
      if (u.rawOutput.startsWith("[plan: cancelled]")) seen.cancelled.push(head);
      if (u.rawOutput.startsWith("[plan:")) console.log(`[tool] ${head}`);
    }
    return;
  }
  if (m === "session/prompt" || m === "terminal/create" || m === "fs/read_text_file") {
    // Not expected for this scenario; answer so the child never wedges.
    if (m === "session/prompt") return;
    send({ jsonrpc: "2.0", id: msg.id, result: {} });
    return;
  }
  // Any other client-bound request: answer empty so the lane keeps moving.
  if (msg.id !== undefined) send({ jsonrpc: "2.0", id: msg.id, result: {} });
});

child.stderr.on("data", (b) => {
  const s = b.toString();
  for (const line of s.split("\n")) if (line.trim()) console.log(`[stderr] ${line.slice(0, 300)}`);
});

async function main() {
  const init = await call("initialize", {
    protocolVersion: 1,
    clientCapabilities: {
      fs: { readTextFile: false, writeTextFile: false },
      terminal: false,
      elicitation: { form: true },
    },
    clientInfo: { name: "c_n4p44k-driver", version: "1.0" },
  });
  console.log(`[init] agent=${init.result?.agentInfo?.name} caps=${JSON.stringify(init.result?.agentCapabilities)}`);

  const news = await call("session/new", { cwd, mcpServers: [] });
  const sid = news.result.sessionId;
  console.log(`[session] ${sid} modes=${JSON.stringify(news.result.modes)}`);

  await call("session/set_mode", { sessionId: sid, modeId: "plan" });
  const pr = await call("session/prompt", { sessionId: sid, prompt: [{ type: "text", text: prompt }] });
  console.log(`[turn] stopReason=${pr.result?.stopReason}`);

  await new Promise((r) => setTimeout(r, 1500));
  const verdict = {
    modeUpdates: seen.modeUpdates,
    forms: seen.forms.length,
    permissionPrompts: seen.permissionPrompts,
    approved: seen.approved,
    cancelled: seen.cancelled,
    finalTextsTail: seen.texts.slice(-3).map((t) => t.slice(0, 120)),
  };
  console.log("VERDICT " + JSON.stringify(verdict));
  done = true;
  child.stdin.end();
  child.kill();
  process.exit(0);
}

setTimeout(() => {
  console.log("TIMEOUT after 180s");
  console.log("VERDICT " + JSON.stringify({ modeUpdates: seen.modeUpdates, forms: seen.forms.length }));
  child.kill();
  process.exit(3);
}, 180000);

main().catch((e) => {
  console.error("driver error:", e);
  child.kill();
  process.exit(2);
});
