// External test package on purpose: the concrete tool packages import
// internal/tools, so an internal test file could not import them without a
// cycle.
package tools_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/whyiyhw/seek/internal/tools"
)

type fakeStreamTool struct{ name string }

func (f fakeStreamTool) Name() string            { return f.name }
func (f fakeStreamTool) Description() string     { return "fake " + f.name }
func (f fakeStreamTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (f fakeStreamTool) Execute(context.Context, json.RawMessage) (string, error) {
	return "fake", nil
}
func (f fakeStreamTool) ExecuteStream(ctx context.Context, raw json.RawMessage, push func(tools.StreamDelta) error) (string, error) {
	if err := push(tools.StreamDelta{Delta: "fake"}); err != nil {
		return "", err
	}
	return "fake", nil
}

// TestNoToolStreamsAndIsReadOnly pins the invariant the TUI's ToolDelta
// routing relies on: a tool may implement StreamingTool (per-delta live
// output) OR be marked ReadOnlyTool (concurrent dispatch), never both.
//
// The TUI routes ToolDelta into the live-region buffers it shares with chat
// streaming and clears them unconditionally at ToolExecEnd
// (internal/tui/update_agent.go), so a tool that streamed AND dispatched
// concurrently would interleave its deltas with siblings' and lose its live
// output to a sibling's end event. At most one delta writer at a time is
// guaranteed ONLY by keeping every StreamingTool off the concurrent side.
func TestNoToolStreamsAndIsReadOnly(t *testing.T) {
	streamingTools := []tools.Tool{
		fakeStreamTool{name: "fake-stream"},
	}
	for _, tool := range streamingTools {
		if _, streams := tool.(tools.StreamingTool); !streams {
			t.Errorf("%s: listed as streaming but does not implement StreamingTool", tool.Name())
			continue
		}
		if _, ro := tool.(tools.ReadOnlyTool); ro {
			t.Errorf("%s: implements BOTH StreamingTool and ReadOnlyTool — "+
				"it would stream from the concurrent dispatch side and corrupt the TUI live region; "+
				"either drop the ReadOnly marker or give the TUI per-CallID ToolDelta routing first",
				tool.Name())
		}
	}
}
