package tui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/whyiyhw/seek/internal/i18n"
	"github.com/whyiyhw/seek/internal/keymap"
	"github.com/whyiyhw/seek/internal/uitrace"
)

// Written to os.Stderr so it bypasses bubbletea's render buffer — most
// terminals beep on the byte regardless of alt-screen / cursor state.
var beepCmd tea.Cmd = func() tea.Msg {
	fmt.Fprint(os.Stderr, "\a")
	return nil
}

var defaultKeymapFallback = keymap.NewDefault()

// keymap returns the active KeyMap for this Model. Always non-nil so
// callers don't need defensive nil checks at every dispatch site.
func (m Model) keymap() *keymap.KeyMap {
	if m.opts.Keymap != nil {
		return m.opts.Keymap
	}
	return defaultKeymapFallback
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.helpOverlayOpen {
		m.helpOverlayOpen = false
		m.helpContent = ""
		// The interrupt action (default ctrl+c) must quit even with the
		// overlay open — the help text itself advertises "ctrl+c → quit seek",
		// and swallowing it would make the user press it twice.
		if m.keymap().Resolve(msg) == keymap.ActionInterrupt {
			(&m).persistSession()
			return m, tea.Quit
		}
		return m, nil
	}

	// An open approval prompt grabs ALL keys — the agent goroutine is
	// blocked waiting on this answer, so nothing else can usefully
	// happen until the user picks y / n / a.
	if m.pendingApproval != nil {
		return m.handleApprovalKey(msg)
	}

	// v2 multi-question batch picker is checked BEFORE the single-question
	// path — and that order is load-bearing. handleBatchKey installs a
	// TRANSIENT faux m.pendingQuestion for the active question on every
	// keypress and can leave it set between keys (e.g. after an arrow-key nav
	// that didn't complete an answer). If the single-question branch ran
	// first, that leaked faux request would capture the next key and route it
	// to handleQuestionKey, whose completion sends to an orphaned channel —
	// silently dropping the answer.
	if m.pendingBatch != nil {
		return m.handleBatchKey(msg)
	}

	// An open single-question ask_user picker grabs everything for the
	// same reason: the tool's goroutine is parked on the Reply channel.
	if m.pendingQuestion != nil {
		return m.handleQuestionKey(msg)
	}

	// Distill review modal grabs all keys until the user finishes the
	// pass. Edit-mode (one of the y/n/e/q states) reuses the main
	// input area for textarea-style content editing.
	if m.distillReviewOpen {
		return m.handleDistillKey(msg)
	}

	if m.skillReviewOpen {
		return m.handleSkillDistillKey(msg)
	}

	// @-path picker has the same priority as the slash menu; the
	// trigger character ("@" vs "/") makes them mutually exclusive
	// in practice.
	if m.pathPicker.open {
		switch msg.String() {
		case "tab":
			m.applyPathCompletion()
			return m, nil
		case "enter":
			// With zero results we fall through so the user can still submit /
			// queue plain text starting with @.
			if len(m.pathPicker.filtered) > 0 {
				m.applyPathCompletion()
				return m, nil
			}
		case "up":
			if m.pathPicker.selected > 0 {
				m.pathPicker.selected--
			}
			return m, nil
		case "down":
			if m.pathPicker.selected < len(m.pathPicker.filtered)-1 {
				m.pathPicker.selected++
			}
			return m, nil
		case "esc":
			m.pathPicker.open = false
			m.pathPicker.filtered = nil
			m.pathPicker.selected = 0
			return m, nil
		}
		// Other keys fall through (typing more chars refines the
		// filter via updatePathCompleter at end of handleKey).
	}

	// Slash-command menu takes priority when open. It can only open
	// when input is focused (i.e. not streaming), so menu navigation
	// and stream cancellation never compete for the same key.
	if m.commandMenuOpen {
		switch msg.String() {
		case "tab":
			//   exact-name match (any alias) → accept that command
			//                                  (+ trailing space). Handles
			//                                  /skill when /skills also
			//                                  matches — the user typed the
			//                                  shorter name explicitly, so
			//                                  honour it instead of bell-ing
			//                                  on a no-progress LCP. Also
			//                                  promotes aliases to canonical
			//                                  (`/s` → `/steer `).
			//   0 candidates                 → terminal bell, no input change
			//   1 candidate                  → autocomplete + trailing space
			//   2+ candidates with LCP gain  → fill to longest common prefix
			//                                  (visible progress), picker stays
			//                                  open so user can either keep
			//                                  typing to disambiguate or use
			//                                  ↑/↓ + Enter to pick
			//   2+ candidates, no LCP gain   → complete the HIGHLIGHTED row
			//                                  (name + trailing space), same
			//                                  as a single-candidate Tab.
			//                                  ↑/↓ chooses which row. (Earlier
			//                                  this rang a bell, but the bell
			//                                  is silent on most terminals so
			//                                  Tab felt dead — `/re` being the
			//                                  canonical complaint. Tab now
			//                                  always makes visible progress;
			//                                  it still differs from Enter,
			//                                  which RUNS the command now vs
			//                                  Tab staging it for args.)
			input := m.input.Value()
			// Exact-name match wins over LCP — user typed the full
			// canonical name (or an alias), accept this command.
			var exactMatch *command
			for i, c := range m.commandMenuFiltered {
				if slices.Contains(c.names, input) {
					exactMatch = &m.commandMenuFiltered[i]
				}
				if exactMatch != nil {
					break
				}
			}
			if exactMatch != nil {
				m.input.SetValue(exactMatch.names[0] + " ")
				m.commandMenuOpen = false
				m.commandMenuFiltered = nil
				m.commandMenuSelected = 0
				m.updateCommandMenu()
				return m, nil
			}
			switch len(m.commandMenuFiltered) {
			case 0:
				return m, beepCmd
			case 1:
				name := m.commandMenuFiltered[0].names[0]
				m.input.SetValue(name + " ")
				m.commandMenuOpen = false
				m.commandMenuFiltered = nil
				m.commandMenuSelected = 0
				// updateCommandMenu's state machine reads the new textarea
				// value and opens the model picker when it sees
				// "/model<space>" — without this call the user gets a stuck
				// "/model " with no candidates until the next keystroke.
				m.updateCommandMenu()
				return m, nil
			default:
				lcp := longestCommonCandidatePrefix(m.commandMenuFiltered)
				if lcp == "" || lcp == input {
					name := m.commandMenuFiltered[m.commandMenuSelected].names[0]
					m.input.SetValue(name + " ")
					m.commandMenuOpen = false
					m.commandMenuFiltered = nil
					m.commandMenuSelected = 0
					m.updateCommandMenu()
					return m, nil
				}
				m.input.SetValue(lcp)
				// Re-filter on the new (longer) prefix so the picker
				// shrinks to the still-matching candidates.
				m.updateCommandMenu()
				return m, nil
			}
		case "enter":
			// Zero candidates (user typed "/xxxxx") → fall through so the
			// literal text can be queued/submitted.
			if len(m.commandMenuFiltered) > 0 {
				name := m.commandMenuFiltered[m.commandMenuSelected].names[0]
				m.commandMenuOpen = false
				m.commandMenuFiltered = nil
				m.commandMenuSelected = 0
				m.input.Reset()
				if handled, cmd := dispatchCommand(&m, name); handled {
					return m, cmd
				}
				return m, nil
			}
		case "up":
			if m.commandMenuSelected > 0 {
				m.commandMenuSelected--
			}
			return m, nil
		case "down":
			if m.commandMenuSelected < len(m.commandMenuFiltered)-1 {
				m.commandMenuSelected++
			}
			return m, nil
		case "esc":
			m.commandMenuOpen = false
			m.commandMenuFiltered = nil
			m.commandMenuSelected = 0
			m.input.Reset()
			return m, nil
		}
		// Other keys fall through to the normal switch (Enter still
		// submits, character keys still type into the textarea — which
		// then refreshes the filter via updateCommandMenu).
	}

	// Backspace and printable characters fall through to the textarea when
	// purpose=="model"; every other picker swallows them to stay modal.
	if m.modelPickerOpen {
		switch msg.String() {
		case "tab", "enter":
			if m.pickerPurpose == "review" {
				return m.handleReviewPick()
			}
			m.applyModelChoice(m.modelPickerSelected)
			return m, nil
		case "up":
			if m.modelPickerSelected > 0 {
				m.modelPickerSelected--
			}
			return m, nil
		case "down":
			if m.modelPickerSelected < len(m.modelPickerFiltered)-1 {
				m.modelPickerSelected++
			}
			return m, nil
		case "esc":
			m.modelPickerOpen = false
			m.modelPickerFiltered = nil
			m.modelPickerSelected = 0
			m.pickerPurpose = ""
			return m, nil
		}
		// Auto-opened pickers (/model, /effort, /review, /skill, /skill use,
		// /help with trailing space): Backspace + printable chars fall through
		// so the user can keep editing the textarea (backspace the space to
		// dismiss, or type a full id to bypass the picker). Modal pickers
		// (e.g. /setup, or Enter-opened with empty input) swallow all other
		// keys.
		autoOpened := strings.HasPrefix(m.pickerPurpose, subcmdPurposePrefix)
		switch m.pickerPurpose {
		case "model", "effort", "review", "skill-verb", "skill-name", "help-topic":
			autoOpened = true
		}
		if autoOpened {
			// Backspace, space, and printable characters fall through to
			// the textarea (backspace the space to dismiss, or type a
			// full id to bypass the picker); everything else is swallowed.
			if msg.String() != "backspace" && msg.String() != "space" && len(msg.Text) == 0 {
				return m, nil
			}
		} else {
			// Modal picker (e.g. /setup): swallow all other keys.
			return m, nil
		}
	}

	// Inline mode: PgUp/PgDn/Home/End and the mouse wheel all go to
	// the terminal's native scrollback. We no longer intercept them.

	if msg.Code == tea.KeyTab &&
		m.suggestedReply != "" &&
		m.suggestedReplyValid &&
		m.input.Value() == "" {
		m.input.SetValue(m.suggestedReply)
		m.suggestedReplyValid = false
		// Don't clear m.suggestedReply itself — it stays on the
		// assistant message for session persistence; only the
		// "show placeholder" gate flips off.
		return m, nil
	}

	action := m.keymap().Resolve(msg)
	switch action {
	case keymap.ActionInterrupt:
		(&m).persistSession()
		return m, tea.Quit

	case keymap.ActionCancel:
		m.suggestedReplyValid = false
		// Cancel in review branch-entry mode cancels without action.
		// Checked BEFORE the streaming branch so a streaming user
		// in branch-entry mode can cancel the entry, not the stream.
		if m.reviewBranchEntry {
			m.reviewBranchEntry = false
			m.input.Reset()
			return m, (&m).appendHistory(styleMuted.Render("  review: cancelled"))
		}
		// Cancel only does something when there's an active stream — at
		// rest we leave it alone so the textarea / future overlays can
		// claim it for their own purposes.
		if m.streaming && m.cancelStream != nil {
			m.userCanceled = true
			m.traceEvent(uitrace.EventCancel, "", 0)
			m.cancelStream()
			// Revoke any plan-execute batch pre-approval. The user
			// pressing cancel means "stop, give me back per-call
			// control" — leaving the gate open across the next
			// prompt would surprise them. The plan task list stays
			// (no auto-revert) so the model can re-arm via
			// plan(start=N) when it resumes work.
			if m.opts.RevokePlanPreApproval != nil {
				m.opts.RevokePlanPreApproval()
			}
			if m.queuedText != "" {
				m.input.SetValue(m.queuedText)
				m.queuedText = ""
			}
			m.pendingSteerText = ""
			// Mid-turn injections accepted by the agent are dropped with
			// the round: the agent's own beginTurnSession clears its
			// queue per round, and this field is only the UI echo.
			m.injectedPreview = ""
			// Don't clear m.cancelStream here — streamEndMsg will do
			// it after the stream channel actually drains, otherwise
			// the next cancel within the same race window double-cancels.
			return m, nil
		}
		// Cancel in setup key-entry mode cancels the wizard without saving.
		// Checked AFTER the streaming branch above so an in-flight
		// stream isn't accidentally bypassed.
		if m.setupKeyEntry {
			cmd := m.cancelSetup()
			return m, cmd
		}
		return m, nil

	case keymap.ActionSubmit, keymap.ActionSteer:
		// Windows/conhost paste without bracketed mode: each CRLF line ends
		// with \r which bubbletea maps to Enter. Tied to raw msg.Code — this
		// is a raw-input concern that outlives user rebindings of the submit
		// action.
		if msg.Code == tea.KeyEnter && m.enterInsertsNewlineDuringPaste() {
			m.input.InsertString("\n")
			m = m.handlePasteFolding()
			m.updateCommandMenu()
			m.updatePathCompleter()
			return m, nil
		}
		// Review branch-entry mode: submit dispatches /review <typed>.
		// Comes BEFORE setupKeyEntry — both set a flag and use the
		// textarea, and review is stateless so there's no ambiguity.
		if m.reviewBranchEntry {
			(&m).resolvePasteInInput()
			branch := strings.TrimSpace(m.input.Value())
			m.reviewBranchEntry = false
			m.input.Reset()
			if branch == "" {
				return m, (&m).appendHistory(styleErr.Render("review: no branch name entered"))
			}
			effort := m.reviewEffort
			if effort == "" {
				effort = "quick"
			}
			reviewArgs := effort
			if m.reviewFix {
				reviewArgs += " --fix"
			}
			if m.reviewComment {
				reviewArgs += " --comment"
			}
			handled, cmd := dispatchCommand(&m, "/code-review "+reviewArgs+" "+branch)
			if !handled {
				return m, (&m).appendHistory(styleErr.Render("review: invalid branch name"))
			}
			return m, cmd
		}
		if m.setupKeyEntry {
			(&m).resolvePasteInInput()
			key := strings.TrimSpace(m.input.Value())
			m.input.Reset()
			cmd := m.finishSetup(key)
			return m, cmd
		}
		// Ctrl+J inserts a newline — the textarea has InsertNewline bound to
		// "ctrl+j" (model.go:626), so the key falls through to
		// m.input.Update(msg) at the end of handleKey and the textarea handles
		// it natively. (Ctrl+Enter only newlines on Unix, where it arrives as
		// \n = KeyCtrlJ; on Windows it is collapsed to plain Enter and
		// submits.)
		if m.streaming {
			(&m).resolvePasteInInput()
			text := strings.TrimSpace(m.input.Value())
			if text == "" {
				// Empty submit on an empty textarea has no submission
				// meaning, so we reuse it as the "withdraw the pending
				// queue / steer" gesture. Without this, the only way
				// to clear a queued message was cancel, which ALSO
				// cancels the in-flight stream — too coarse when the
				// agent is already 30 seconds into a useful turn.
				if m.queuedText != "" || m.pendingSteerText != "" {
					wasSteer := m.pendingSteerText != ""
					n := len(m.queuedText)
					detail := "queue"
					if wasSteer {
						n = len(m.pendingSteerText)
						detail = "steer"
					}
					m.queuedText = ""
					m.pendingSteerText = ""
					m.traceEvent(uitrace.EventWithdraw, detail, n)
					label := "↰ withdrew queued message"
					if wasSteer {
						label = "↰ withdrew pending steer"
					}
					return m, (&m).appendHistory(styleMuted.Render("  " + label))
				}
				return m, nil
			}
			m.input.Reset()
			// Execute immediately rather than queueing/steering — otherwise
			// "/help" while streaming would arrive as the next user message to
			// the model instead of opening the overlay.
			if handled, cmd := dispatchCommand(&m, text); handled {
				return m, cmd
			}
			if action == keymap.ActionSteer {
				// Steer first tries the boundary injection: dropping the
				// in-flight turn is the expensive meaning, so it is now
				// the fallback (no mid-turn support, or a cap tripped).
				if m.tryMidTurnInject(text) {
					return m, (&m).appendHistory(styleMuted.Render(
						"  " + i18n.T("view.queue.injected") + truncateOneLine(text, 60)))
				}
				// Fallback: cancel current stream and stash text for
				// streamEndMsg to submit once the channel drains.
				steerStream(&m, text)
			} else {
				// Queue: try the boundary injection first — the text
				// lands at the next tool-batch boundary instead of
				// waiting for the whole round to return.
				if m.tryMidTurnInject(text) {
					return m, (&m).appendHistory(styleMuted.Render(
						"  " + i18n.T("view.queue.injected") + truncateOneLine(text, 60)))
				}
				m.queuedText = text
				m.traceEvent(uitrace.EventQueue, "", len(text))
			}
			return m, nil
		}
		(&m).resolvePasteInInput()
		text := strings.TrimSpace(m.input.Value())
		if text == "" {
			return m, nil
		}
		m.input.Reset()
		if handled, cmd := dispatchCommand(&m, text); handled {
			return m, cmd
		}
		return m.submit(text)

	case keymap.ActionClearScreen:
		// clear-screen mirrors /clear: blank the visible terminal; scrollback
		// above is the terminal's, untouched. No banner re-print, no
		// state reset — same semantics as the shell's `clear`.
		return m, tea.ClearScreen

	case keymap.ActionToggleReasoning:
		m.showReasoning = !m.showReasoning
		return m, nil

	case keymap.ActionCycleMode:
		m.cycleMode()
		return m, (&m).appendHistory(styleMuted.Render("  " + m.modeLabel()))

	case keymap.ActionHistoryPrev:
		// History recall — only when the textarea is empty (so it
		// doesn't fight cursor-up in a multi-line draft) OR when
		// we're already navigating history. If the gate is closed
		// (non-empty textarea), fall through so the key reaches
		// the textarea for cursor movement.
		if m.tryHistoryUp() {
			return m, nil
		}

	case keymap.ActionHistoryNext:
		if m.tryHistoryDown() {
			return m, nil
		}

	case keymap.ActionToggleHelp:
		// Open the help overlay only when the textarea is empty — otherwise
		// the key (default '?') is a literal character the user is typing into
		// a prompt.
		if m.input.Value() == "" {
			cmdHelp(&m, "")
			return m, nil
		}
	}

	// Bracketed terminal paste is handled as a dedicated tea.PasteMsg in
	// Update (update.go) — v2 no longer folds paste into key events.

	// Ctrl+Shift+V is bound too because Windows terminals EAT one of the two
	// by default and pass the other through: Windows Terminal binds plain
	// Ctrl+V to its own text paste (the keypress never reaches us), while
	// conhost with "Use Ctrl+Shift+C/V as Copy/Paste" checked intercepts
	// Ctrl+Shift+V instead. Binding both leaves the image grab reachable on a
	// stock terminal with zero configuration — and the KEY, not the terminal's
	// paste event, is the only path that can reach the bitmap: a
	// terminal-level paste of an image-only clipboard injects nothing at all
	// (paste carries UTF-8 text only).
	//
	// The ctrl+shift match is case-insensitive because Windows console input
	// capitalises the rune under Shift: the same physical chord can arrive as
	// Code 'v' or 'V' ("ctrl+shift+v" / "ctrl+shift+V").
	if s := msg.String(); s == "ctrl+v" || strings.EqualFold(s, "ctrl+shift+v") {
		if pasted, ok := m.tryClipboardPaste(); ok {
			m = pasted
			m.updateCommandMenu()
			m.updatePathCompleter()
			return m, nil
		}
	}

	// The image fold marker deletes as ONE unit: a Backspace with the
	// caret at the end of the input removes the whole marker AND cancels
	// the pending image attachment. The alternative is 30+ rune presses
	// that strand a half-marker — resolvePasteInInput only substitutes
	// the EXACT marker text, so a partial delete silently drops the image
	// and leaks marker fragments into the sent message. Guarded on the
	// caret being at the very end so editing mid-input never
	// atomically cancels an image the user is still typing around.
	if msg.String() == "backspace" && m.pastedImagePath != "" {
		val := m.input.Value()
		lastLine := val[strings.LastIndexByte(val, '\n')+1:]
		if strings.HasSuffix(val, imagePasteMarker) &&
			m.input.Line() == m.input.LineCount()-1 &&
			// Column() counts RUNES, not bytes (the emoji/em-dash in the
			// marker make the two disagree — pinned by the atomic-delete
			// tests).
			m.input.Column() == len([]rune(lastLine)) {
			m.input.SetValue(strings.TrimSuffix(val, imagePasteMarker))
			m.pastedImagePath = ""
			m.updateCommandMenu()
			m.updatePathCompleter()
			return m, nil
		}
	}

	if len(msg.Text) > 0 {
		m.lastInputRunesAt = time.Now()
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.updateCommandMenu()
	m.updatePathCompleter()

	return m, cmd
}

// cycleMode advances through the three permission modes in order:
// Ask → Plan → Yolo → Ask → ...
// Triggered by Shift+Tab.
func (m *Model) cycleMode() {
	switch {
	case m.opts.Yolo:
		// Yolo → Ask: turn off yolo, stay in Ask
		m.opts.Yolo = false
		m.opts.Plan = false
		m.opts.PlanSubstate = ""
		if m.opts.SetYolo != nil {
			m.opts.SetYolo(false)
		}
		if m.opts.SetPlan != nil {
			m.opts.SetPlan(false)
		}
		if m.opts.SetPlanSubstate != nil {
			m.opts.SetPlanSubstate("")
		}
	case m.opts.Plan:
		// Plan → Yolo: turn off plan, turn on yolo. Clear the substate
		// so it doesn't leak into Yolo or the next Ask→Plan entry.
		m.opts.Plan = false
		m.opts.Yolo = true
		m.opts.PlanSubstate = ""
		if m.opts.SetPlan != nil {
			m.opts.SetPlan(false)
		}
		if m.opts.SetYolo != nil {
			m.opts.SetYolo(true)
		}
		if m.opts.SetPlanSubstate != nil {
			m.opts.SetPlanSubstate("")
		}
	default:
		// Ask → Plan: turn on plan and start in the analyze substate,
		// matching cmdPlan's contract (PRD §2.1).
		m.opts.Plan = true
		m.opts.Yolo = false
		m.opts.PlanSubstate = "analyze"
		if m.opts.SetPlan != nil {
			m.opts.SetPlan(true)
		}
		if m.opts.SetPlanSubstate != nil {
			m.opts.SetPlanSubstate("analyze")
		}
	}
	m.refreshPlaceholder()
}

// modeLabel returns a human-readable label for the current permission
// mode, used by Shift+Tab feedback.
func (m *Model) modeLabel() string {
	switch {
	case m.opts.Yolo:
		return "mode: yolo"
	case m.opts.Plan:
		return "mode: plan"
	default:
		return "mode: ask"
	}
}

// Eligibility: textarea empty OR we're already in history-nav mode. Without
// this guard, ↑ in a multi-line draft would clobber the draft.
func (m *Model) tryHistoryUp() bool {
	if len(m.promptHistory) == 0 {
		return false
	}
	if m.historyIdx == -1 {
		if strings.TrimSpace(m.input.Value()) != "" {
			return false
		}
		m.savedDraft = m.input.Value()
		m.historyIdx = len(m.promptHistory) - 1
		m.input.SetValue(m.promptHistory[m.historyIdx])
		return true
	}
	if m.historyIdx > 0 {
		m.historyIdx--
		m.input.SetValue(m.promptHistory[m.historyIdx])
	}
	return true
}

// tryHistoryDown is the mirror — moves forwards, restoring the saved
// draft once we pass the end of history.
func (m *Model) tryHistoryDown() bool {
	if m.historyIdx == -1 {
		return false
	}
	if m.historyIdx < len(m.promptHistory)-1 {
		m.historyIdx++
		m.input.SetValue(m.promptHistory[m.historyIdx])
	} else {
		m.historyIdx = -1
		m.input.SetValue(m.savedDraft)
		m.savedDraft = ""
	}
	return true
}

// Only called on paste events (tea.PasteMsg or the conhost CRLF-Enter guard
// path) so normal typing or Ctrl+J newlines never trigger folding.
func (m Model) handlePasteFolding() Model {
	val := normalizePasteText(m.input.Value())
	lines := pasteLineCount(val)
	if lines > m.input.Height() {
		m.pastedContent = val
		m.pastedLineCount = lines
		m.input.Reset()
		m.input.SetValue(pasteFoldMarker(lines))
	}
	return m
}
