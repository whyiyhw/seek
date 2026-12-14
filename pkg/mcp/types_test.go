package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToolDef_Annotations(t *testing.T) {
	var def ToolDef
	raw := `{"name":"cua_get_api_reference","inputSchema":{"type":"object"},
		"annotations":{"title":"Computer use API reference","readOnlyHint":true,"destructiveHint":false,"idempotentHint":true,"openWorldHint":false}}`
	if err := json.Unmarshal([]byte(raw), &def); err != nil {
		t.Fatal(err)
	}
	if !def.ReadOnlyHint() {
		t.Fatal("readOnlyHint: true not parsed")
	}
	if def.Annotations == nil || def.Annotations.DestructiveHint == nil || *def.Annotations.DestructiveHint {
		t.Errorf("destructiveHint = %+v", def.Annotations)
	}
	for _, raw := range []string{
		`{"name":"x"}`,
		`{"name":"x","annotations":{}}`,
		`{"name":"x","annotations":{"readOnlyHint":false}}`,
	} {
		var d ToolDef
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			t.Fatal(err)
		}
		if d.ReadOnlyHint() {
			t.Errorf("%s: ReadOnlyHint must default false", raw)
		}
	}
}

func TestCallToolResult_ImageContent(t *testing.T) {
	var res CallToolResult
	raw := `{"content":[
		{"type":"text","text":"line one"},
		{"type":"image","data":"iVBORw0KGgo=","mimeType":"image/png"},
		{"type":"text","text":"line two"}]}`
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatal(err)
	}
	// TextContent keeps its text-only contract: images never join the text.
	if got := res.TextContent(); got != "line one\nline two" {
		t.Errorf("TextContent = %q", got)
	}
	if len(res.Content) != 3 || res.Content[1].Type != "image" ||
		res.Content[1].Data != "iVBORw0KGgo=" || res.Content[1].MimeType != "image/png" {
		t.Fatalf("image block not decoded: %+v", res.Content)
	}
	if strings.Contains(res.TextContent(), "iVBORw0KGgo=") {
		t.Error("TextContent leaked image data")
	}
}
