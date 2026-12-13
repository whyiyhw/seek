### ACP propose approval said "execute" while the policy stayed read-only
- **Saw**: in ACP plan mode the user approves a plan; the model is told "you are now in plan-execute", then every write is denied with "plan mode: write is not allowed" and the model loops through `[plan: duplicate]` re-proposals.
- **Why**: the workflow flip on `PlanProposalApproved` / `PlanProposalCancelled` lived only in the TUI's event handler (`applyAgentEvent` → `SetPlanSubstate`). The ACP lane mounted propose and its form, but its event loop ignored those events, so the policy never left `WorkflowPlanAnalyze`.
- **Fix**: c_ai7m6p — `planBridge.SetSubstateHook`. The ACP lane moves workflow and label synchronously inside the propose call, and the Prompt loop announces `current_mode_update`.
- **Lesson**: a tool whose side effect is "change the permission state" must not rely on one front end consuming an event. Wire every lane that mounts the tool, and pin each with an e2e that asserts the side effect, not just the tool result.
- **Refs**: `cmd/seek/planbridge.go`, `cmd/seek/main.go` applyPlanSubstate, `cmd/seek/acp_planexec_e2e_test.go`, `docs/design/acp-plan-execute.md`.
