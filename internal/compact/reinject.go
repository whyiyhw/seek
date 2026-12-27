package compact

// The rule block appended to the bootstrap ack: rules that ride user turns do
// not survive compaction until the next prompt. It is constant, so bootstraps
// stay byte-identical.

// ReinjectBlock is replayed on every later request, so rewording it is a
// prompt change (TestReinjectBlock_Pinned). Its workflow line must match
// pkg/agent's reminder.
const ReinjectBlock = `[Rules after compaction — session constants, not part of the summary above.]
[Workflow: grep→read(offset,limit≤50). edit→read first.]
- The project's rules (AGENTS.md, skill manifest, permission mode) are still in the system prompt above — compaction re-prepends it. Read them there; do not reconstruct them from the summary.
- Never rewrite a message that was already sent: the prefix cache keys on the exact byte sequence of the whole history.`

// BootstrapAssistantContent is the assistant turn a compacted session
// continues from: the ack sentence, then the rule block. Bootstrap builds
// the pair through it so the seam has ONE spelling.
func BootstrapAssistantContent() string {
	return BootstrapAssistantReply + "\n\n" + ReinjectBlock
}
