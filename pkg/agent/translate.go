package agent

import (
	"encoding/json"
	"fmt"

	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// Drops attachments, leaving an in-band note: the text-only default for
// summarise/compact, so side channels never upload bytes by accident.
func msgsToLLM(msgs []deepseek.Message) []llm.Message {
	return msgsToLLMWithAttachments(msgs, false, false)
}

// Callers decide keepImages/keepFiles (internal/modelcap) and resolve assets
// before conversion; non-PDF documents stay behind with a note.
func msgsToLLMWithAttachments(msgs []deepseek.Message, keepImages, keepFiles bool) []llm.Message {
	out := make([]llm.Message, 0, len(msgs))
	for _, m := range msgs {
		lm := llm.Message{
			Role:       m.Role,
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
			ToolName:   m.Name,
		}
		if len(m.Images) > 0 {
			if keepImages {
				for _, p := range m.Images {
					if p.URL != "" {
						lm.Images = append(lm.Images, llm.Image{URL: p.URL})
					}
				}
			}
			if len(lm.Images) == 0 {
				lm.Content += fmt.Sprintf("\n\n[image: %d 张图片未透传 — 当前模型不支持图片输入]", len(m.Images))
			}
		}
		if len(m.Files) > 0 {
			dropped := 0
			if keepFiles {
				for _, p := range m.Files {
					f := llm.File{Filename: p.Asset, URL: p.Data}
					if f.Sendable() {
						lm.Files = append(lm.Files, f)
					} else {
						dropped++
					}
				}
			}
			switch {
			case !keepFiles:
				lm.Content += fmt.Sprintf("\n\n[file: %d 个文档未透传 — 当前模型不支持文件输入]", len(m.Files))
			case dropped > 0:
				lm.Content += fmt.Sprintf("\n\n[file: %d 个文档未透传 — 二线车道仅支持 PDF 附件（Word/PPT 需 DeepSeek 车道）]", dropped)
			}
		}
		for _, tc := range m.ToolCalls {
			lm.ToolCalls = append(lm.ToolCalls, llm.ToolCall{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			})
		}
		out = append(out, lm)
	}
	return out
}

// toolsToLLM converts the registry's tool definitions into llm.ToolDef
// slices for second-tier providers. The schemas are passed through
// verbatim — they're JSON Schema objects that every provider understands.
func toolsToLLM(reg *tools.Registry) []llm.ToolDef {
	if reg == nil {
		return nil
	}
	names := reg.Names()
	out := make([]llm.ToolDef, 0, len(names))
	for _, name := range names {
		t := reg.Lookup(name)
		if t == nil {
			continue
		}
		out = append(out, llm.ToolDef{
			Name:        t.Name(),
			Description: t.Description(),
			Schema:      json.RawMessage(t.Schema()),
		})
	}
	return out
}
