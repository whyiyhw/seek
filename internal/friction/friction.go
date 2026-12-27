package friction

// Pure function over []deepseek.Message — the transcript IS the state
// (AGENTS.md "Reconstruct state from the transcript"), so this package adds no
// state file and no runtime field; the RPC surface exposes the same fold
// read-only as stats/friction.

import (
	"encoding/json"
	"strings"

	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

type ToolStat struct {
	Calls   int `json:"calls"`
	Errors  int `json:"errors"`
	Denied  int `json:"denied"`
	Repeats int `json:"repeats"`
}

// Summary is the folded picture of one session's message sequence.
type Summary struct {
	// Turns counts assistant messages — one model response each, the
	// same unit the session header's Turns field tracks.
	Turns int `json:"turns"`
	// ToolCalls is the total tool_calls entries across all assistant
	// messages, including orphans that never received a result.
	ToolCalls int                 `json:"tool_calls"`
	Tools     map[string]ToolStat `json:"tools"` // keyed by tool name; never nil
}

// Fold never mutates msgs.
func Fold(msgs []deepseek.Message) Summary {
	s := Summary{Tools: map[string]ToolStat{}}
	names := map[string]string{} // tool_call ID → tool name
	seen := map[string]int{}     // name+"\x00"+canonical args → occurrences
	for _, m := range msgs {
		switch m.Role {
		case deepseek.RoleAssistant:
			s.Turns++
			for _, tc := range m.ToolCalls {
				s.ToolCalls++
				key := tc.Function.Name + "\x00" + tools.CanonicalArgs(json.RawMessage(tc.Function.Arguments))
				seen[key]++
				row := s.Tools[tc.Function.Name]
				row.Calls++
				if seen[key] > 1 {
					row.Repeats++
				}
				s.Tools[tc.Function.Name] = row
				if tc.ID != "" {
					names[tc.ID] = tc.Function.Name
				}
			}
		case deepseek.RoleTool:
			name, ok := names[m.ToolCallID]
			if !ok {
				continue
			}
			row := s.Tools[name]
			if strings.HasPrefix(m.Content, agent.ToolErrorPrefix) {
				row.Errors++
				if strings.HasPrefix(strings.TrimPrefix(m.Content, agent.ToolErrorPrefix), permission.ErrDenied.Error()) {
					row.Denied++
				}
			}
			s.Tools[name] = row
		}
	}
	return s
}
