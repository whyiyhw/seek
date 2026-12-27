// Vision plumbing with two serialisation forms by design: session form keeps
// `content` a string with `images`/`files` as siblings; wire form
// (ChatRequest.MarshalJSON) uses array content. Text-only bytes must not
// change (prefix cache).

package deepseek

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ImagePart is one image on a user message; exactly one of Asset (session
// JSONL only) or URL (sendable) is set.
type ImagePart struct {
	Asset string `json:"asset,omitempty"`
	URL   string `json:"url,omitempty"`
}

// Vision capability lives only in internal/modelcap.Vision; do not add a model
// list here.

// ImageLoader resolves a persisted asset name to a sendable data: URL.
// Implemented by callers (the agent layer owns the assets directory) —
// pkg/deepseek stays free of filesystem concerns.
type ImageLoader func(asset string) (dataURL string, err error)

// Appended to Content when an asset can't load; the "[image: " prefix is wire
// format shared with replay styling.
func assetMissingNote(asset, why string) string {
	return fmt.Sprintf("\n\n[image: %s — 本地资产缺失: %s]", asset, why)
}

// ResolveImages returns a request copy with Asset-only images turned into
// data: URLs; load failures drop the part with an in-band note, never abort.
// The input is not mutated.
func ResolveImages(msgs []Message, load ImageLoader) []Message {
	has := false
	for _, m := range msgs {
		if len(m.Images) > 0 {
			has = true
			break
		}
	}
	if !has {
		return msgs
	}
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		if len(m.Images) == 0 {
			out[i] = m
			continue
		}
		parts := make([]ImagePart, 0, len(m.Images))
		for _, p := range m.Images {
			switch {
			case p.URL != "" || p.Asset == "":
				parts = append(parts, p) // already sendable / defensive
			case load == nil:
				m.Content += assetMissingNote(p.Asset, "no image loader wired")
			default:
				u, err := load(p.Asset)
				if err != nil {
					m.Content += assetMissingNote(p.Asset, err.Error())
					continue
				}
				parts = append(parts, ImagePart{Asset: p.Asset, URL: u})
			}
		}
		if len(parts) == 0 {
			m.Images = nil
		} else {
			m.Images = parts
		}
		out[i] = m
	}
	return out
}

// WithoutImages returns a copy of msgs with Images cleared, for side-channel
// calls (Summarise / compact); markers in Content remain.
func WithoutImages(msgs []Message) []Message {
	has := false
	for _, m := range msgs {
		if len(m.Images) > 0 {
			has = true
			break
		}
	}
	if !has {
		return msgs
	}
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		m.Images = nil
		out[i] = m
	}
	return out
}

// wireImageURL / wireContentPart are the array-form `content` blocks
// the multimodal API accepts on user messages — image_url parts
// (vision) and file parts (Files API) share the array.
type wireImageURL struct {
	URL string `json:"url"`
}

type wireContentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *wireImageURL `json:"image_url,omitempty"`
	FileID   string        `json:"file_id,omitempty"`
}

// wireMessage is the on-wire Message: array `content` for attachments;
// PredictedNext, Images and Files never cross the API.
type wireMessage struct {
	Role             string          `json:"role"`
	Content          json.RawMessage `json:"content,omitempty"`
	Name             string          `json:"name,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
	ToolCalls        []ToolCall      `json:"tool_calls,omitempty"`
	ReasoningContent string          `json:"reasoning_content,omitempty"`
}

// An Asset-only part here means ResolveImages / ResolveFiles was skipped: fail
// loudly rather than drop an attachment. Order: text, images, files.
func toWire(m Message) (wireMessage, error) {
	w := wireMessage{
		Role:             m.Role,
		Name:             m.Name,
		ToolCallID:       m.ToolCallID,
		ToolCalls:        m.ToolCalls,
		ReasoningContent: m.ReasoningContent,
	}
	if len(m.Images) == 0 && len(m.Files) == 0 {
		if m.Content != "" {
			b, err := json.Marshal(m.Content)
			if err != nil {
				return w, err
			}
			w.Content = b
		}
		return w, nil
	}
	parts := make([]wireContentPart, 0, len(m.Images)+len(m.Files)+1)
	if m.Content != "" {
		parts = append(parts, wireContentPart{Type: "text", Text: m.Content})
	}
	for _, p := range m.Images {
		if p.URL == "" {
			return w, fmt.Errorf("deepseek: image part %q has no URL — run ResolveImages before sending", p.Asset)
		}
		parts = append(parts, wireContentPart{
			Type:     "image_url",
			ImageURL: &wireImageURL{URL: p.URL},
		})
	}
	for _, p := range m.Files {
		if p.FileID == "" {
			return w, fmt.Errorf("deepseek: file part %q has no file_id — run ResolveFiles before sending", p.Asset)
		}
		parts = append(parts, wireContentPart{
			Type:   "file",
			FileID: p.FileID,
		})
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return w, err
	}
	w.Content = b
	return w, nil
}

// MarshalJSON renders the API request form; text-only messages must stay
// byte-identical (prefix cache).
func (r ChatRequest) MarshalJSON() ([]byte, error) {
	wireMsgs := make([]wireMessage, 0, len(r.Messages))
	for _, m := range r.Messages {
		w, err := toWire(m)
		if err != nil {
			return nil, err
		}
		wireMsgs = append(wireMsgs, w)
	}
	type alias ChatRequest
	out := struct {
		alias
		Messages []wireMessage `json:"messages"`
	}{alias(r), wireMsgs}
	return json.Marshal(out)
}

// UnmarshalJSON accepts BOTH content forms so a session line remains loadable
// regardless of what wrote it: a plain string (seek's native form —
// attachments ride the sibling `images` / `files` fields) or an array of parts
// (the wire form — text parts concatenate into Content in order, image_url
// parts become URL-bearing ImageParts, file parts become FileID-bearing
// FileParts).
func (m *Message) UnmarshalJSON(data []byte) error {
	type alias Message
	var raw struct {
		alias
		Content json.RawMessage `json:"content"` // depth-0 shadows alias.Content
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*m = Message(raw.alias) // alias.Content stays zero; filled below
	if len(raw.Content) == 0 {
		return nil // content omitted (omitempty round-trip)
	}
	var s string
	if err := json.Unmarshal(raw.Content, &s); err == nil {
		m.Content = s
		return nil
	}
	var parts []wireContentPart
	if err := json.Unmarshal(raw.Content, &parts); err != nil {
		return fmt.Errorf("deepseek: message content: neither string nor parts array: %w", err)
	}
	var sb strings.Builder
	for _, p := range parts {
		switch p.Type {
		case "text":
			sb.WriteString(p.Text)
		case "image_url":
			if p.ImageURL != nil && p.ImageURL.URL != "" {
				m.Images = append(m.Images, ImagePart{URL: p.ImageURL.URL})
			}
		case "file":
			if p.FileID != "" {
				m.Files = append(m.Files, FilePart{FileID: p.FileID})
			}
		}
	}
	m.Content = sb.String()
	return nil
}
