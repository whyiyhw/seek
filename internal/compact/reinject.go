package compact

// reinject.go — the deterministic rule block appended to the bootstrap
// assistant reply (card c_e4th3j).
//
// THE GAP. Agent.Reset re-prepends cfg.SystemPrompt, so the system prompt
// does not survive compaction by luck — it survives on purpose. What does
// NOT survive is every rule that rides a USER turn: the per-turn
// mode/workflow reminder pkg/agent appends, and each PrePromptOut.Prepend
// block (memory snapshot, <context> blocks, shell hooks). Those fire only
// when a turn starts with a user prompt, so between a compaction and the
// next prompt a compacted session runs with the summary plus the system
// prompt and none of the injected rules. Idle-then-resumed and
// auto-compacted sessions can sit in that state; a model that lost its
// workflow rule re-reads whole files instead of grepping (the expensive,
// cache-hostile shape).
//
// THE FIX, deliberately the small one: a constant, model-free block
// appended to the ack of the bootstrap pair — the assistant turn
// immediately before whatever the session does next. Recency is the whole
// mechanism: it sits at the very tail of the bytes the model reads, the
// same place and the same reason as pkg/agent's own per-turn reminder.
// Nothing here calls a model, reads the clock or touches disk, so two
// Bootstrap calls on the same summary are byte-identical (prefix cache,
// and a transcript that can be diffed).
//
// WHY NOT MORE. The project's AGENTS.md text is already one of the system
// prompt's segments and Reset re-prepends it; copying any of it here makes
// the THIRD copy of the same prompt that this file's sibling refuses
// (ForkSnapshot's child-write comment: the header's SystemPrompt field is
// the one authority, a stored system line is not). The memory snapshot is
// the hook's context, re-injected on the next user turn by design, not a
// rule this package should fork. So the block carries ONLY what lives
// exclusively on per-turn injections, restated as constants, plus a
// pointer to where the project rules still are.

// ReinjectBlock is appended (after a blank line) to
// BootstrapAssistantReply. It is wire-visible prose — replayed on every
// later request of a compacted session — so rewording it is a prompt
// change, not a refactor: TestReinjectBlock_Pinned fails until the new
// text is reviewed and the pin updated in the same commit.
//
// The bracketed workflow line is the per-turn reminder restated verbatim;
// pkg/agent's TestReinjectBlock_RestatesWorkflowReminder guards the two
// copies against drifting apart.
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
