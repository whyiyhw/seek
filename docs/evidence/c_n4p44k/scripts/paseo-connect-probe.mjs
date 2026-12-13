// c_n4p44k discovery probe: connected, dumped which client methods the
// bundled paseo SDK exposes (that is how the run's respondToPermission
// path was found). Throwaway — kept only so the evidence is reproducible.
// Needs the paseo client package on NODE_PATH, same as paseo-drive.mjs.
import { DaemonClient } from "@getpaseo/client/internal/daemon-client";
import { readFileSync } from "node:fs";
const cred = readFileSync("/Users/whyiyhw/.paseo/local-credential","utf8").trim();
const c = new DaemonClient({
  url: "ws://127.0.0.1:6767/ws",
  clientId: "cid_c_n4p44kprobe",
  clientType: "cli",
  localCredential: () => cred,
  clientInfo: { appKind: "cli", platform: "macos", name: "c_n4p44k-probe" },
  reconnect: { enabled: false },
});
await c.connect();
const agents = await c.listAgents?.() ?? null;
console.log("connected; has respondToPermission:", typeof c.respondToPermission);
console.log("keys:", Object.getOwnPropertyNames(Object.getPrototypeOf(c)).slice(0,40).join(","));
await c.close();
