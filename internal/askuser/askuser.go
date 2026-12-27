// Package askuser is the channel and policy that lets a tool block on the
// user's choice.
package askuser

import (
	"errors"
	"fmt"
	"sync"
)

// Mode controls how Ask resolves a request.
type Mode int

const (
	// ModeAsk consults the askFn callback. The default for the
	// interactive TUI.
	ModeAsk Mode = iota
	// ModeDisabled returns an error from every Ask, for runs with no human.
	ModeDisabled
)

// Option is one row in the picker the user sees.
type Option struct {
	// ID is what the tool gets back when the user selects this row.
	// Must be unique within a Question; the validation lives in
	// the tool layer (this package trusts its callers).
	ID string `json:"id"`
	// Label is the short row text. One line. Renderers truncate
	// past ~80 chars.
	Label string `json:"label"`
	// Description is optional secondary text shown muted next to
	// the label. Use for "what does this option mean?" — leave
	// empty when the label is self-explanatory.
	Description string `json:"description,omitempty"`
	// Preview is optional plain text shown beside the hovered option.
	Preview string `json:"preview,omitempty"`
}

// Question is what Ask takes. The free-text "Other" row is not in Options; the
// TUI appends it, so ids cannot collide.
type Question struct {
	// Question is the prompt the user sees as a header. Should be
	// terse — long context belongs in the conversation, not the
	// picker.
	Question string
	// Header is an optional short topic label.
	Header string
	// Options is the model-provided list. Constrained to 2–4 rows
	// (tool layer enforces). The "Other" row is added by the TUI.
	Options     []Option
	MultiSelect bool
}

// Batch is a multi-question payload of 1–4 independent questions.
type Batch struct {
	Questions []Question
}

// Answer holds either ChosenIDs or FreeText, never both; on Cancelled both are
// empty.
type Answer struct {
	ChosenIDs []string
	FreeText  string
	Cancelled bool
}

// Request is what Policy.Ask emits on the channel the TUI is
// reading. Reply MUST receive exactly one Answer — askFn blocks
// on it, so a missing reply hangs the tool.
type Request struct {
	Question Question
	Reply    chan<- Answer
}

// BatchRequest is what AskBatch emits; Reply receives one Answer per question,
// by index.
type BatchRequest struct {
	Batch Batch
	Reply chan<- []Answer
}

// Policy holds the callbacks; safe for concurrent use. Without askBatchFn,
// AskBatch loops over askFn.
type Policy struct {
	mu         sync.RWMutex
	mode       Mode
	askFn      func(Question) Answer
	askBatchFn func(Batch) []Answer
}

// New returns a Policy starting in ModeAsk. SetAskFn must be called
// before Ask is invoked, otherwise Ask returns ErrNoCallback.
func New(mode Mode) *Policy {
	return &Policy{mode: mode}
}

// SetAskFn registers the callback; it is called from the tool's goroutine and
// must block until the user chooses or cancels.
func (p *Policy) SetAskFn(fn func(Question) Answer) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.askFn = fn
}

// SetAskBatchFn registers the batch callback, returning answers aligned by
// question index.
func (p *Policy) SetAskBatchFn(fn func(Batch) []Answer) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.askBatchFn = fn
}

// Mode returns the current mode.
func (p *Policy) Mode() Mode {
	if p == nil {
		return ModeDisabled
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.mode
}

// SetMode updates the active mode. Used by non-interactive launches
// to disable the channel after init.
func (p *Policy) SetMode(m Mode) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.mode = m
}

// ErrDisabled is returned by Ask when the policy is in ModeDisabled.
// The tool layer surfaces this verbatim to the LLM so it knows to
// rephrase as plain text instead of retrying.
var ErrDisabled = errors.New("askuser: interactive question not available in this mode — rephrase as a plain-text question in your reply")

// ErrNoCallback is returned by Ask when no callback has been
// registered yet. Programming error; surfaces during integration
// tests if main.go forgets to wire SetAskFn.
var ErrNoCallback = errors.New("askuser: no callback registered (programming error)")

// Ask calls the callback, releasing the lock first so concurrent Asks do not
// serialise on it.
func (p *Policy) Ask(q Question) (Answer, error) {
	if p == nil {
		return Answer{}, ErrDisabled
	}
	p.mu.RLock()
	mode := p.mode
	fn := p.askFn
	p.mu.RUnlock()

	if mode == ModeDisabled {
		return Answer{}, ErrDisabled
	}
	if fn == nil {
		return Answer{}, ErrNoCallback
	}
	return fn(q), nil
}

// AskBatch returns one Answer per question, falling back to the single-Ask
// loop without a batch callback; the lock is not held during the callback.
func (p *Policy) AskBatch(b Batch) ([]Answer, error) {
	if p == nil {
		return nil, ErrDisabled
	}
	if len(b.Questions) == 0 {
		return nil, fmt.Errorf("askuser: AskBatch with empty Questions")
	}
	p.mu.RLock()
	mode := p.mode
	batchFn := p.askBatchFn
	singleFn := p.askFn
	p.mu.RUnlock()

	if mode == ModeDisabled {
		return nil, ErrDisabled
	}
	if batchFn != nil {
		ans := batchFn(b)
		switch {
		case len(ans) == len(b.Questions):
			return ans, nil
		case len(ans) < len(b.Questions):
			pad := make([]Answer, len(b.Questions))
			copy(pad, ans)
			for i := len(ans); i < len(pad); i++ {
				pad[i] = Answer{Cancelled: true}
			}
			return pad, nil
		default:
			return ans[:len(b.Questions)], nil
		}
	}
	if singleFn == nil {
		return nil, ErrNoCallback
	}
	// v1 fallback: loop. No stack-render UX, but functionally
	// correct. Mid-batch cancel semantics: if Q_i is cancelled,
	// Q_(i+1..N) are NOT asked and get cancelled placeholders.
	answers := make([]Answer, len(b.Questions))
	for i, q := range b.Questions {
		a := singleFn(q)
		answers[i] = a
		if a.Cancelled {
			for j := i + 1; j < len(answers); j++ {
				answers[j] = Answer{Cancelled: true}
			}
			break
		}
	}
	return answers, nil
}

// ValidateBatch checks a Batch: 1–4 questions, each valid.
func ValidateBatch(b Batch) error {
	n := len(b.Questions)
	if n < 1 || n > 4 {
		return fmt.Errorf("batch must have 1-4 questions, got %d", n)
	}
	for i, q := range b.Questions {
		if err := Validate(q); err != nil {
			return fmt.Errorf("question %d: %w", i, err)
		}
	}
	return nil
}

// Validate checks the structural rules for a Question.
func Validate(q Question) error {
	if q.Question == "" {
		return errors.New("question is required")
	}
	n := len(q.Options)
	if n < 2 || n > 4 {
		return fmt.Errorf("must have 2-4 options, got %d", n)
	}
	seen := map[string]bool{}
	for i, o := range q.Options {
		if o.ID == "" {
			return fmt.Errorf("option %d: id is required", i)
		}
		if o.Label == "" {
			return fmt.Errorf("option %d (%s): label is required", i, o.ID)
		}
		if seen[o.ID] {
			return fmt.Errorf("option ids must be unique; %q appears twice", o.ID)
		}
		seen[o.ID] = true
		// "other" is reserved for the auto-appended free-text row.
		// Models that try to add their own "Other" would collide;
		// reject early with a clear message.
		if o.ID == "other" {
			return errors.New(`option id "other" is reserved — the TUI auto-appends an "Other / type your own" row; don't include it in options`)
		}
	}
	return nil
}
