// c_n4p44k permission driver: answer a pending permission request with an
// explicit selectedActionId (the paseo CLI cannot name one; the SDK can).
//
// usage: node paseo-drive.mjs <agentIdPrefix> <actionId|deny|deny:msg> <waitSec>
//
// Needs the paseo client package; it lives inside the app bundle, so run it
// with NODE_PATH pointing there (the run that produced these logs used
// /private/tmp/paseo-asar.x/node_modules — re-extract if that is gone):
//   NODE_PATH=/path/to/node_modules node docs/evidence/c_n4p44k/scripts/paseo-drive.mjs <id> approve_batch 60
import { DaemonClient } from "@getpaseo/client/internal/daemon-client";
import { readFileSync } from "node:fs";
const [agentPrefix, action, waitSec = "60"] = process.argv.slice(2);
const cred = readFileSync("/Users/whyiyhw/.paseo/local-credential", "utf8").trim();
const c = new DaemonClient({
  url: "ws://127.0.0.1:6767/ws",
  clientId: "cid_c_n4p44kdrive",
  clientType: "cli",
  localCredential: () => cred,
  clientInfo: { appKind: "cli", platform: "macos", name: "c_n4p44k-driver" },
  reconnect: { enabled: false },
});
await c.connect();
const deadline = Date.now() + Number(waitSec) * 1000;
let hit = null;
while (Date.now() < deadline && !hit) {
  const r = await c.fetchAgent({ agentId: agentPrefix });
  const a = r?.agent;
  const pend = (a?.pendingPermissions ?? []).filter(p => p.name !== undefined || p.id);
  if (pend.length) hit = { agentId: a.id, req: pend[0] };
  else await new Promise(r => setTimeout(r, 1000));
}
if (!hit) { console.log("NO_PENDING_PERMISSION"); await c.close(); process.exit(2); }
console.log("pending:", JSON.stringify({ agentId: hit.agentId, id: hit.req.id, name: hit.req.name }));
const response = action.startsWith("deny")
  ? { behavior: "deny", ...(action.includes(":") ? { message: action.split(":").slice(1).join(":") } : {}) }
  : { behavior: "allow", selectedActionId: action };
await c.respondToPermission(hit.agentId, hit.req.id, response);
console.log("answered:", JSON.stringify(response));
await c.close();
