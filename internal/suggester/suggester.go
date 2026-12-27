// Package suggester is the v4 柱 D "suggested reply" subsystem: after each
// main LLM turn ends, it runs a side-channel inference to predict what the
// user is likely to say next, and on mispredict injects a calibration system
// note into the next turn's messages so the model can self-correct.
package suggester

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// defaultModel is the model used for prediction calls. Flash tier —
// cheap + low latency — because predictions are speculative UX hints,
// not load-bearing decisions.
const defaultModel = deepseek.ModelV41Flash

// maxPredictionTokens caps the prediction length. 80 tokens ≈ one
// sentence in English / one short clause in Chinese; anything longer
// is the model going off the rails and gets discarded post-hoc.
const maxPredictionTokens = 80

// systemPrompt instructs the prediction model. Kept short and explicit
// so the cheap Flash model has zero room to embellish.
const systemPrompt = `You predict the user's next message in a coding-assistant conversation.

Output ONLY the predicted next message text — no quotes, no explanation,
no "I think the user would say…" preamble. 1 short sentence, ≤ 15 words.

If the prior assistant turn ended in a multiple-choice question
("[A] do X, [B] do Y"), predict the choice the user is most likely
to make + minimal expansion ("A" / "A 方案" / "用 A").

If the prior assistant turn ended ambiguously (no clear next step),
output an empty line.

Never assume facts not in the transcript.`

const predictNextSentinel = "<predict-next/>"

// Predictor runs side-channel "what will the user say next" calls.
// Constructed once at startup; safe for concurrent use (the embedded
// DeepSeek client is concurrent-safe).
type Predictor struct {
	client *deepseek.Client
	model  string
}

// Option configures a Predictor.
type Option func(*Predictor)

// New constructs a Predictor. client must be non-nil; the predictor
// shares it with the main agent (the main client's transport, retries,
// auth all transparently apply to side-channel calls too).
func New(client *deepseek.Client, opts ...Option) *Predictor {
	p := &Predictor{
		client: client,
		model:  defaultModel,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

const maxHistoryTurns = 2

func predictionSuffix(msgs []deepseek.Message, maxTurns int) []deepseek.Message {
	// Scan backwards from the tail. Find the start of the Nth
	// user message (counting from the end). Drop everything before it.
	seen := 0
	start := 0
	for i, msg := range slices.Backward(msgs) {
		// A machine-written user message (auto-continue, guidance,
		// read-vision image …) is not a turn of the human's.
		if msg.Role == deepseek.RoleUser && !agent.IsMachineUserMessage(msg) {
			seen++
			if seen >= maxTurns {
				start = i
				break
			}
		}
	}
	out := make([]deepseek.Message, len(msgs)-start)
	copy(out, msgs[start:])
	return out
}

// Suggest predicts the user's next message; best-effort, it returns "" on any
// failure or cancellation and on a nil predictor.
func (p *Predictor) Suggest(ctx context.Context, history []deepseek.Message) string {
	if p == nil || p.client == nil {
		return ""
	}

	// Images never ride this side channel (same as Summarise): an Asset-only
	// part would fail the marshal, and the guess is about text.
	prepared := deepseek.WithoutImages(deepseek.StripReasoningContent(history))
	prepared = predictionSuffix(prepared, maxHistoryTurns)

	msgs := make([]deepseek.Message, 0, len(prepared)+3)
	msgs = append(msgs, deepseek.Message{
		Role:    deepseek.RoleSystem,
		Content: systemPrompt,
	})
	msgs = append(msgs, prepared...)
	msgs = append(msgs, deepseek.Message{
		Role:    deepseek.RoleUser,
		Content: predictNextSentinel,
	})

	resp, err := p.client.Chat(ctx, &deepseek.ChatRequest{
		Model:     p.model,
		Messages:  msgs,
		MaxTokens: maxPredictionTokens,
		// Thinking must be explicitly DISABLED for the prediction call —
		// V4-Flash currently defaults to thinking-mode-on at the API level,
		// which drains the max_tokens budget on reasoning_content and leaves
		// content empty.
		Thinking: &deepseek.ThinkingMode{Type: "disabled"},
	})
	if err != nil {
		// Silent failure — UX hint, not load-bearing.
		return ""
	}
	if resp == nil || len(resp.Choices) == 0 {
		return ""
	}
	return cleanPrediction(resp.Choices[0].Message.Content)
}

const minPredictionRunes = 2

var genericPredictions = map[string]struct{}{
	// English affirmations
	"ok": {}, "okay": {}, "k": {}, "yes": {}, "yep": {}, "yeah": {},
	"sure": {}, "thanks": {}, "thank you": {}, "thx": {},
	"great": {}, "cool": {}, "nice": {}, "got it": {}, "alright": {},
	// English negations
	"no": {}, "nope": {}, "nah": {},
	// English fillers / context-poor continuations
	"continue": {}, "next": {}, "go ahead": {}, "do it": {}, "go for it": {},
	"keep going": {},
	// Chinese affirmations
	"好": {}, "好的": {}, "好啊": {}, "可以": {}, "可以的": {},
	"嗯": {}, "嗯嗯": {}, "对": {}, "对的": {}, "是": {}, "是的": {},
	"没问题": {}, "知道了": {}, "了解": {}, "明白": {}, "明白了": {},
	"收到": {}, "谢谢": {}, "谢了": {}, "感谢": {},
	// Chinese negations
	"不": {}, "不用": {}, "不要": {}, "不行": {},
	// Chinese fillers / context-poor continuations
	"继续": {}, "继续吧": {}, "下一步": {}, "去吧": {},
}

func cleanPrediction(raw string) string {
	if raw == "" {
		return ""
	}
	// First non-empty line.
	var line string
	for l := range strings.SplitSeq(raw, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			line = l
			break
		}
	}
	if line == "" {
		return ""
	}
	// Drop wrapping quotes — the model sometimes ignores the
	// "no quotes" instruction.
	line = strings.TrimSpace(line)
	for _, pair := range [][2]string{
		{`"`, `"`},
		{`'`, `'`},
		{"“", "”"},
		{"‘", "’"},
		{"「", "」"},
	} {
		if strings.HasPrefix(line, pair[0]) && strings.HasSuffix(line, pair[1]) && len(line) > len(pair[0])+len(pair[1]) {
			line = strings.TrimSpace(line[len(pair[0]) : len(line)-len(pair[1])])
		}
	}
	if line == "" || line == predictNextSentinel {
		return ""
	}
	runeCount := len([]rune(line))
	if runeCount > 200 {
		return ""
	}
	if runeCount < minPredictionRunes {
		return ""
	}
	// Denylist match — `normalize` from match.go strips ASCII punct
	// and lowercases, so "OK!" / "好的。" / " thanks " all funnel into
	// the same canonical key.
	if _, ok := genericPredictions[normalize(line)]; ok {
		return ""
	}
	return line
}

// PredictionTimeout is the default ctx budget callers should give Suggest.
const PredictionTimeout = 5 * time.Second
