package agenttypes

// The built-in agent types. Body strings land verbatim in child system
// prompts, so any edit resets the prompt cache; explore and plan must pin
// "plan-analyze".

// Builtins returns the three compile-time defaults in a stable order.
// The returned Definitions are shared read-only; callers must not
// mutate them (Set.Add stores the pointer as-is).
func Builtins() []*Definition {
	return builtinDefs
}

var builtinDefs = []*Definition{
	{
		Name:        "general-purpose",
		Description: "Full tool set (minus agent/ask_user); inherits the parent session's model, effort, and permissions.",
		// nil Tools = inherit the parent registry minus the universal
		// agent/ask_user exclusions.
		Tools:  nil,
		Body:   "", // no extra clause; the standard subagent role intro alone
		Origin: OriginBuiltin,
		Source: "builtin:general-purpose",
	},
	{
		Name:        "explore",
		Description: "Read-only parallel research (read/grep/list_dir/git/webfetch) forced into plan-analyze; returns bulleted findings.",
		Tools: []string{
			"read", "grep", "list_dir", "git", "webfetch",
		},
		Workflow: "plan-analyze",
		Body:     "You are in research-only mode. You cannot write, edit, or run mutating commands. Return findings as bulleted summary.",
		Origin:   OriginBuiltin,
		Source:   "builtin:explore",
	},
	{
		Name:        "plan",
		Description: "Read-only investigation that returns a numbered, structured action plan the parent (or a human reviewer) can execute step by step.",
		Tools: []string{
			"read", "grep", "list_dir", "git", "webfetch",
		},
		Workflow: "plan-analyze",
		Body:     "You are in plan-analyze mode. Investigate the task and return a numbered, structured plan in your final summary — explicit steps the parent (or a human reviewer) can execute. You cannot run mutating tools yourself.",
		Origin:   OriginBuiltin,
		Source:   "builtin:plan",
	},
}
