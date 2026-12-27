package tui

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/whyiyhw/seek/internal/askuser"
	"github.com/whyiyhw/seek/internal/glamour"
	"github.com/whyiyhw/seek/internal/i18n"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/routines"
	"github.com/whyiyhw/seek/internal/subagent"
	"github.com/whyiyhw/seek/pkg/agent"
)

// View renders the LIVE region only.
//
// CRITICAL: do NOT pad sb with trailing newlines to push the input to the
// absolute terminal floor. The renderer's cursor-up + EraseScreenBelow handles
// frame-to-frame height changes natively; let the live region sit where it
// sits.
func (m Model) View() tea.View {
	if !m.ready {
		// Pre-WindowSizeMsg: minimal hint so the user doesn't see a
		// blank screen if bubbletea takes a moment to size up.
		return tea.NewView(styleMuted.Render(i18n.T("view.starting")) + "\n")
	}

	var sb strings.Builder

	// Gate on promptHistory, not m.turns (which increments at TurnEnd):
	// otherwise the banner splits the conversation and its late removal
	// over-erases scrollback.
	if m.turns == 0 && len(m.promptHistory) == 0 {
		// Narrow-terminal fallback: skip the pixel banner if the
		// terminal is too small to render it without wrapping.
		if m.width >= pixelBannerMinWidth {
			sb.WriteByte('\n')
			sb.WriteString(renderBanner(m.bannerFrame))
			sb.WriteByte('\n')
			// Meta line: CWD (muted) · seek+version (User cyan) · creator (Accent magenta)
			sb.WriteString(styleMuted.Render("  " + m.opts.CWD + "  ·  "))
			sb.WriteString(lipgloss.NewStyle().Foreground(colourUser).Render("seek " + VersionString()))
			sb.WriteString(styleMuted.Render("  ·  "))
			sb.WriteString(lipgloss.NewStyle().Foreground(colourAccent).Render(Creator))
		} else {
			// Narrow fallback: same three segments on one line, no wordmark
			sb.WriteString(styleMuted.Render("  seek · " + m.opts.CWD + "  ·  "))
			sb.WriteString(lipgloss.NewStyle().Foreground(colourUser).Render(VersionString()))
			sb.WriteString(styleMuted.Render("  ·  "))
			sb.WriteString(lipgloss.NewStyle().Foreground(colourAccent).Render(Creator))
		}
		sb.WriteByte('\n')
		sb.WriteByte('\n')
	}

	// Second-tier provider banner: warn that DeepSeek-exclusive features
	// (cache stats) are disabled.
	if m.opts.ProviderName != "" {
		banner := lipgloss.NewStyle().
			Foreground(colourTool).
			Render(i18n.T("view.provider_banner", m.opts.ProviderName))
		sb.WriteString(banner)
		sb.WriteString("\n")
	}

	if len(m.opts.PlanSteps) > 0 {
		sb.WriteString(renderPlanTaskList(m.opts.PlanSteps, m.opts.PlanCurrentIdx))
	}

	// Covers the two silent gaps: before the first token, and while the model
	// streams tool_call arguments, which raise no TUI event.
	if m.streaming &&
		m.curContent == "" && m.curReasoning == "" && len(m.activeTools) == 0 {
		fmt.Fprintf(&sb, "%s %s\n", m.spinner.View(), styleMuted.Render(m.streamingLabel()))
	}

	// Constant height keeps the input from twitching as tools complete within
	// a turn.
	if len(m.activeTools) > 0 {
		var parts []string
		for _, t := range m.activeTools {
			if t.finished {
				continue
			}
			label, style := formatActiveToolLabel(t.name, t.args)
			if elapsed := formatToolElapsed(time.Since(t.started)); elapsed != "" {
				label += " · " + elapsed
			}
			parts = append(parts, m.spinner.View()+" "+style.Render(label))
		}
		var done, failed int
		for _, t := range m.activeTools {
			if t.finished {
				if t.failed {
					failed++
				} else {
					done++
				}
			}
		}
		if done > 0 {
			parts = append(parts, styleMuted.Render(fmt.Sprintf("✓ %d done", done)))
		}
		if failed > 0 {
			parts = append(parts, styleToolError.Render(fmt.Sprintf("! %d failed", failed)))
		}
		if len(parts) > 0 {
			fmt.Fprintf(&sb, "%s\n", strings.Join(parts, " · "))
		}
	}

	// Distill spinner — shown while /distill's reasoner call is
	// in-flight (10-90s). Same pattern as active tool lines above.
	if m.distilling {
		elapsed := formatToolElapsed(time.Since(m.distillSince))
		label := fmt.Sprintf("distilling %d messages …", m.distillMsgCount)
		if elapsed != "" {
			label += " · " + elapsed
		}
		fmt.Fprintf(&sb, "%s %s\n", m.spinner.View(), styleToolLine.Render(label))
	}

	// Skill-distill spinner — the /distill skill pass runs in parallel
	// with the M pass, so both spinners can be up at once; each names
	// what it's waiting for.
	if m.skillDistilling {
		elapsed := formatToolElapsed(time.Since(m.distillSince))
		label := "distilling skill drafts …"
		if m.skillDistillGate != "" {
			label += " · " + m.skillDistillGate
		}
		if elapsed != "" {
			label += " · " + elapsed
		}
		fmt.Fprintf(&sb, "%s %s\n", m.spinner.View(), styleToolLine.Render(label))
	}

	// Streaming assistant text (volatile — committed at MessageEnd).
	if m.curContent != "" {
		body := styleAssistantText.Render(wrap(m.curContent, m.width-2))
		fmt.Fprintf(&sb, "%s\n%s\n", styleAssistantLabel.Render("▸ seek"), body)
	}

	if m.curReasoning != "" {
		if m.showReasoning {
			// Shown reasoning streams BEFORE content, so no chunk commit can
			// bound it yet (the guard runs on content deltas). Render only the
			// TAIL — a thinking stream taller than the terminal is unreadable
			// anyway and would trip the inline-renderer freeze.
			sb.WriteString(styleReasoning.Render(reasoningBlock(
				foldReasoningTail(m.curReasoning, m.width, m.reasoningTailRows()))))
			sb.WriteString("\n")
		} else {
			label := "reasoning…"
			if !m.streamStartTime.IsZero() {
				if el := formatToolElapsed(time.Since(m.streamStartTime)); el != "" {
					label = fmt.Sprintf("reasoning… %s", el)
				}
			}
			fmt.Fprintf(&sb, "%s %s\n", m.spinner.View(), styleReasoning.Render("▸ "+label+" (Ctrl+R to toggle)"))
		}
	}

	var bottomBuf strings.Builder

	// Queue / steer hint — only meaningful mid-stream.
	if m.streaming {
		if hint := m.renderQueueHint(); hint != "" {
			bottomBuf.WriteString(hint)
			bottomBuf.WriteString("\n")
		}
	}

	if m.setupKeyEntry {
		bottomBuf.WriteString(styleMuted.Render(fmt.Sprintf(
			"✎ paste API key for %s — Enter to save, Esc to cancel",
			m.setupProvider)))
		bottomBuf.WriteString("\n")
	}

	switch {
	case m.pendingApproval != nil:
		bottomBuf.WriteString(m.renderApprovalPrompt())
	case m.pendingBatch != nil:
		// v2 multi-question stack — takes precedence over v1
		// pendingQuestion since handleBatchKey installs a faux
		// pendingQuestion for the active question internally.
		bottomBuf.WriteString(m.renderBatchStack())
	case m.pendingQuestion != nil:
		bottomBuf.WriteString(m.renderUserQuestion())
	case m.distillReviewOpen:
		bottomBuf.WriteString(m.renderDistillReview())
	case m.skillReviewOpen:
		bottomBuf.WriteString(m.renderSkillReview())
	case m.helpOverlayOpen:
		bottomBuf.WriteString(m.renderHelpOverlay())
	case m.commandMenuOpen:
		bottomBuf.WriteString(m.renderCommandMenu())
	case m.modelPickerOpen:
		bottomBuf.WriteString(m.renderModelPicker())
	case m.pathPicker.open:
		bottomBuf.WriteString(m.renderPathPicker())
	}

	// Separator between the content / popup zone and the bottom block
	// (input + status bar). Always drawn — the input and status bar
	// are always present — so it is a stable demarcation.
	bottomBuf.WriteString(styleMuted.Render(strings.Repeat("─", m.width)))
	bottomBuf.WriteString("\n")

	if hint := m.renderSuggestedReplyHint(); hint != "" {
		bottomBuf.WriteString(hint)
		bottomBuf.WriteString("\n")
	}

	bottomBuf.WriteString(m.renderInput())
	bottomBuf.WriteString("\n")

	// The status bar must be the last row; inline mode has no fixed top, so
	// moving it above the input leaves it floating mid-screen.
	bottomBuf.WriteString(m.renderStatusBar())

	sb.WriteString(bottomBuf.String())

	return tea.NewView(sb.String())
}

func (m Model) relayout() Model {
	if m.width == 0 || m.height == 0 {
		return m
	}
	m.input.SetWidth(m.width - 2)

	if m.md == nil || m.mdWidth != m.width {
		m.md = newMarkdownRenderer(m.width, m.opts.GlamourStyle)
		m.mdWidth = m.width
	}
	// Long-reply chunk threshold: the assistant live block must stay under the
	// terminal height MINUS the rest of the live region — tool status (1),
	// reasoning placeholder (1), bottom block (separator + input + status, ~6)
	// and a 2-row safety margin. If the TOTAL live region exceeds the
	// terminal, the inline renderer's cursor-up breaks AND the overflow rows
	// (tool status, reasoning placeholder, segment label) get pushed into the
	// terminal scrollback, where they interleave with committed segments and
	// read as format corruption.
	//
	// The floor is 4, not a "sane minimum" like 12: a floor above height-10 on
	// short terminals (height ≤ 22 — vertical splits) re-enables the overflow
	// the threshold exists to prevent.
	base := max(m.height-10, 4)
	m.chunkThreshold = base
	m.ready = true
	return m
}

func (m Model) renderStatusBar() string {
	now := m.now
	if now.IsZero() {
		now = time.Now()
	}
	tier := pricing.CurrentTier(now)
	nextTier, nextAt := pricing.NextTransition(now)

	var streamElapsed time.Duration
	if m.streaming && !m.streamStartTime.IsZero() {
		streamElapsed = time.Since(m.streamStartTime)
	}

	doneCount := 0
	for _, st := range m.opts.PlanSteps {
		if st.Status == "completed" || st.Status == "skipped" {
			doneCount++
		}
	}

	return RenderStatusBar(StatusSnapshot{
		Model:            m.opts.Model,
		Effort:           m.opts.Effort,
		Yolo:             m.opts.Yolo,
		Plan:             m.opts.Plan,
		PlanSubstate:     m.opts.PlanSubstate,
		PlanStepsTotal:   len(m.opts.PlanSteps),
		PlanStepsDone:    doneCount,
		Tier:             tier,
		NextTier:         nextTier,
		NextAt:           nextAt,
		Usage:            m.opts.Tracker.Cumulative(),
		LastUsage:        m.opts.Tracker.Last(),
		AutoCompactAt:    m.autoCompactAt(),
		CumulativeCost:   m.opts.Tracker.CumulativeCost(),
		Streaming:        m.streaming,
		Now:              now,
		Width:            m.width,
		StreamElapsed:    streamElapsed,
		StreamDeltaBytes: m.streamDeltaBytes,
		UpgradeAvailable: m.upgradeAvailable,
		SubagentsActive:  subagentsActiveCount(m.opts.Subagents),
		SubagentsDone:    subagentsDoneCount(m.opts.Subagents),
		CronsRegistered:  cronsRegisteredCount(),
		GoalActive:       m.goalActive,
		GoalTurns:        m.goalTurns,
		GoalMaxTurns:     m.goalCaps.MaxTurns,
	})
}

func subagentsActiveCount(m *subagent.Manager) int {
	if m == nil {
		return 0
	}
	return m.ActiveCount()
}

// PEEK semantics by contract (the Notifier owns the drain); the only cost is
// the noticeMu lock, held briefly by the enqueue/drain sides.
func subagentsDoneCount(m *subagent.Manager) int {
	if m == nil {
		return 0
	}
	return len(m.PendingNotices())
}

// Any I/O error returns 0 so the badge disappears.
func cronsRegisteredCount() int {
	store, err := routines.OpenStore()
	if err != nil {
		return 0
	}
	jobs, err := store.List()
	if err != nil {
		return 0
	}
	return len(jobs)
}

// Priority: pendingSteerText (transitive — only set while cancelStream is
// propagating) > queuedText. Both states are mutually exclusive during
// steady-state but the steer path briefly holds both before streamEndMsg
// clears queuedText, so the precedence matters.
func (m Model) renderQueueHint() string {
	switch {
	case m.pendingSteerText != "":
		preview := truncateOneLine(m.pendingSteerText, 60)
		return styleMuted.Render(i18n.T("view.queue.steering")) + styleMuted.Render(preview)
	case m.queuedText != "":
		preview := truncateOneLine(m.queuedText, 60)
		return styleMuted.Render(i18n.T("view.queue.queued")) + styleMuted.Render(preview)
	case m.injectedPreview != "":
		preview := truncateOneLine(m.injectedPreview, 60)
		return styleMuted.Render(i18n.T("view.queue.injected")) + styleMuted.Render(preview)
	}
	return ""
}

// streamingLabel returns the "thinking…" placeholder text for the live
// region. After the first second it appends the elapsed time so the user
// knows the agent is alive during slow first-token or tool-gap windows.
func (m Model) streamingLabel() string {
	if m.streamStartTime.IsZero() {
		return i18n.T("view.thinking")
	}
	elapsed := time.Since(m.streamStartTime)
	if elapsed < time.Second {
		return i18n.T("view.thinking")
	}
	s := int(elapsed.Seconds())
	if s < 60 {
		return i18n.T("view.thinking_s", s)
	}
	return i18n.T("view.thinking_ms", s/60, s%60)
}

func renderPlanTaskList(steps []agent.PlanStep, currentIdx int) string {
	if len(steps) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(styleMuted.Render("▾ plan"))
	sb.WriteByte('\n')
	for i, st := range steps {
		switch st.Status {
		case "completed":
			sb.WriteString(styleMuted.Render(fmt.Sprintf("  ✓ %d. %s", i+1, st.Text)))
		case "in_progress":
			sb.WriteString(lipgloss.NewStyle().Foreground(colourTool).Bold(true).Render(fmt.Sprintf("  ▸ %d. %s", i+1, st.Text)))
		case "skipped":
			sb.WriteString(styleMuted.Render(fmt.Sprintf("  — %d. %s (skipped)", i+1, st.Text)))
		default: // pending
			sb.WriteString(styleMuted.Render(fmt.Sprintf("  · %d. %s", i+1, st.Text)))
		}
		sb.WriteByte('\n')
	}
	_ = currentIdx // status mark on the step itself is the source of truth
	sb.WriteByte('\n')
	return sb.String()
}

// formatTokensK renders a token count as a compact string: raw below
// 1000, one-decimal "Xk" above (e.g. 99600 → "99.6k").
func formatTokensK(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("%.1fk", float64(n)/1000)
}

// menuMaxRows is the fixed-height popup contract: every filter-driven
// menu/picker renders exactly this many item rows regardless of how many
// candidates match. Without this, filtering would shrink the popup as the user
// types and grow it as they backspace — which under inline mode visibly shifts
// the input up and down on every keystroke.
const menuMaxRows = 8

func menuWindow(total, selected int) (start, end int) {
	if total <= menuMaxRows {
		return 0, total
	}
	start = max(selected-menuMaxRows/2, 0)
	end = start + menuMaxRows
	if end > total {
		end = total
		start = end - menuMaxRows
	}
	return start, end
}

// padMenuRows appends blank lines to sb so the menu's item section
// reaches exactly menuMaxRows rows. emitted is how many item rows the
// caller already wrote. No-op when the menu was already full.
func padMenuRows(sb *strings.Builder, emitted int) {
	for i := emitted; i < menuMaxRows; i++ {
		sb.WriteByte('\n')
	}
}

// Fixed-height rendering (menuMaxRows + footer) keeps the input from shifting
// as the user narrows the filter.
func (m Model) renderPathPicker() string {
	var sb strings.Builder
	if len(m.pathPicker.filtered) == 0 {
		sb.WriteString(styleMuted.Render("  (no files match — Esc to dismiss)"))
		sb.WriteByte('\n')
		// One row already emitted ("no files match"); pad the rest.
		padMenuRows(&sb, 1)
	} else {
		start, end := menuWindow(len(m.pathPicker.filtered), m.pathPicker.selected)
		for i := start; i < end; i++ {
			p := m.pathPicker.filtered[i]
			if m.pathPicker.token != "" {
				sb.WriteString(m.renderHighlightedPath(p, i == m.pathPicker.selected))
			} else {
				// No token — plain list (empty @ prompt).
				if i == m.pathPicker.selected {
					sb.WriteString(styleMenuSelected.Render("▸ " + p))
				} else {
					sb.WriteString(styleMenuItem.Render("  " + p))
				}
			}
			sb.WriteString("\n")
		}
		padMenuRows(&sb, end-start)
	}
	sb.WriteString(styleMuted.Render("  Tab to insert · ↑/↓ to navigate · Esc to dismiss"))
	sb.WriteString("\n")
	return sb.String()
}

func (m Model) renderHighlightedPath(path string, selected bool) string {
	token := m.pathPicker.token
	if token == "" {
		if selected {
			return styleMenuSelected.Render("▸ " + path)
		}
		return styleMenuItem.Render("  " + path)
	}

	q := strings.ToLower(token)
	base := filepath.Base(path)
	matchIdx := -1

	// Tier 1: basename prefix (case-insensitive).
	if strings.HasPrefix(strings.ToLower(base), q) {
		matchIdx = len(path) - len(base)
	}
	// Tier 2: full-path substring.
	if matchIdx < 0 {
		matchIdx = strings.Index(strings.ToLower(path), q)
	}
	if matchIdx < 0 {
		// Should not happen since filtered paths all match, but be safe.
		if selected {
			return styleMenuSelected.Render("▸ " + path)
		}
		return styleMenuItem.Render("  " + path)
	}

	matchEnd := matchIdx + len(token)
	before := path[:matchIdx]
	matched := path[matchIdx:matchEnd]
	after := path[matchEnd:]

	itemStyle := styleMenuItem
	prefix := "  "
	if selected {
		itemStyle = styleMenuSelected
		prefix = "▸ "
	}
	// The matched portion gets the accent highlight style regardless of
	// selection state, so the matching characters always stand out.
	return itemStyle.Render(prefix+before) + styleMatchHighlight.Render(matched) + itemStyle.Render(after)
}

func (m Model) renderUserQuestion() string {
	if m.pendingQuestion == nil {
		return ""
	}
	q := m.pendingQuestion.Question
	var sb strings.Builder

	sb.WriteString(styleApprovalHeader.Render("? " + q.Question))
	sb.WriteString("\n")

	if m.pendingQuestionFreeText {
		sb.WriteString(styleMuted.Render("  ✎ typing your own answer — Enter to submit · Esc to go back to choices"))
		sb.WriteString("\n")
		return sb.String()
	}

	otherIdx := len(q.Options)
	for i, opt := range q.Options {
		sb.WriteString(formatQuestionRow(i, opt.Label, opt.Description,
			i == m.pendingQuestionCursor,
			q.MultiSelect,
			m.pendingQuestionSelected[i],
		))
		sb.WriteString("\n")
	}
	// Auto-appended Other row. Slightly different label so the
	// user reads it as "I want to write my own answer" rather
	// than picking a fifth option.
	sb.WriteString(formatQuestionRow(otherIdx, "Other — type your own answer", "",
		otherIdx == m.pendingQuestionCursor,
		q.MultiSelect,
		m.pendingQuestionSelected[otherIdx],
	))
	sb.WriteString("\n")

	hint := i18n.T("menu.hint.simple")
	if q.MultiSelect {
		hint = i18n.T("menu.hint.toggle")
	}
	sb.WriteString(styleMuted.Render(hint))
	sb.WriteString("\n")

	if m.pendingQuestionCursor < len(q.Options) {
		opt := q.Options[m.pendingQuestionCursor]
		if opt.Preview != "" {
			preview := truncatePreview(opt.Preview, previewMaxLines, previewMaxCols)
			if m.width >= previewSidePanelMinCols {
				// Wide terminal — assemble picker + preview side
				// by side. Replace the picker output we just built
				// with the joined version.
				panel := stylePreviewBox.Render(preview)
				joined := lipgloss.JoinHorizontal(lipgloss.Top, sb.String(), "  ", panel)
				return joined + "\n"
			}
			// Narrow terminal — inline below the picker.
			sb.WriteString("\n")
			sb.WriteString(stylePreviewBox.Render(preview))
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

// Preview rendering knobs. See feature-askuser-v2.md §5.3.
const (
	previewMaxLines         = 12  // truncate vertically
	previewMaxCols          = 80  // truncate horizontally
	previewSidePanelMinCols = 100 // wide-terminal threshold
)

var stylePreviewBox = lipgloss.NewStyle().
	Border(lipgloss.NormalBorder()).
	BorderForeground(colourMuted).
	Padding(0, 1)

// truncatePreview caps a preview string to at most maxLines lines and maxCols
// runes per line.
func truncatePreview(s string, maxLines, maxCols int) string {
	if s == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	truncated := false
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	for i, line := range lines {
		// Rune-aware truncation — multi-byte chars (CJK / box-
		// drawing glyphs) shouldn't get sliced mid-byte.
		runes := []rune(line)
		if len(runes) > maxCols {
			lines[i] = string(runes[:maxCols])
			truncated = true
		}
	}
	out := strings.Join(lines, "\n")
	if truncated {
		out += "\n" + styleMuted.Render("[truncated]")
	}
	return out
}

// formatQuestionRow renders one picker row. selected applies only in
// multi-select mode (Space toggle); cursor applies in both.
func formatQuestionRow(_ int, label, description string, cursor, multi, selected bool) string {
	// Marker column: cursor arrow + (multi-select only) checkbox.
	marker := "  "
	if cursor {
		marker = "▸ "
	}
	box := ""
	if multi {
		if selected {
			box = "[x] "
		} else {
			box = "[ ] "
		}
	}
	row := marker + box + label
	if description != "" {
		row += "  " + description
	}
	if cursor {
		return styleMenuSelected.Render(row)
	}
	if multi && selected {
		// Toggled-on rows in multi-select stand out even when the
		// cursor isn't on them, so the user can scan the page and
		// see "what have I picked so far?".
		return styleAssistantLabel.Render(row)
	}
	return styleMenuItem.Render(row)
}

func (m Model) renderBatchStack() string {
	if m.pendingBatch == nil {
		return ""
	}
	var sb strings.Builder
	questions := m.pendingBatch.Batch.Questions
	total := len(questions)

	// Top header — shows progress when there's more than one
	// question. Single-question batches skip this to match the v1
	// look exactly.
	if total > 1 {
		hdr := fmt.Sprintf("? %d question%s · %d of %d",
			total, plural(total), m.pendingBatchIdx+1, total)
		sb.WriteString(styleApprovalHeader.Render(hdr))
		sb.WriteString("\n")
	}

	// Already-answered questions: dim, with chosen labels.
	for i := 0; i < m.pendingBatchIdx; i++ {
		q := questions[i]
		ans := m.pendingBatchAnswers[i]
		topic := batchTopicLabel(q, i+1)
		sb.WriteString(styleMuted.Render("  ✓ " + topic + ": " + summariseAnswer(q, ans)))
		sb.WriteString("\n")
	}

	if m.pendingBatchIdx < total {
		q := questions[m.pendingBatchIdx]
		if total > 1 {
			topic := batchTopicLabel(q, m.pendingBatchIdx+1)
			sb.WriteString(styleAssistantLabel.Render("▸ " + topic))
			sb.WriteString("\n")
		}
		// Set a transient pendingQuestion for rendering only; Model is a value
		// type, so this doesn't mutate Update's state.
		mview := m
		mview.pendingQuestion = &askuser.Request{Question: q}
		sb.WriteString(mview.renderUserQuestion())
	}

	// Pending (not-yet-asked) questions: just the topic label.
	for i := m.pendingBatchIdx + 1; i < total; i++ {
		q := questions[i]
		topic := batchTopicLabel(q, i+1)
		sb.WriteString(styleMuted.Render("  · " + topic))
		sb.WriteString("\n")
	}

	return sb.String()
}

// batchTopicLabel returns the chip-style label for a question in
// a batch stack — prefers q.Header (the v2 field) and falls back
// to a numbered "Question N" when no header was set.
func batchTopicLabel(q askuser.Question, n int) string {
	if q.Header != "" {
		return q.Header
	}
	return fmt.Sprintf("Question %d", n)
}

func summariseAnswer(q askuser.Question, ans askuser.Answer) string {
	if ans.Cancelled {
		return "(cancelled)"
	}
	if ans.FreeText != "" {
		txt := ans.FreeText
		if len(txt) > 40 {
			txt = txt[:37] + "..."
		}
		return `"` + txt + `"`
	}
	if len(ans.ChosenIDs) == 0 {
		return "(empty)"
	}
	// Map ChosenIDs back to labels for display.
	labels := make([]string, 0, len(ans.ChosenIDs))
	for _, id := range ans.ChosenIDs {
		for _, opt := range q.Options {
			if opt.ID == id {
				labels = append(labels, opt.Label)
				break
			}
		}
	}
	if len(labels) == 0 {
		return strings.Join(ans.ChosenIDs, ", ")
	}
	return strings.Join(labels, ", ")
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// renderHelpOverlay draws the /help content as a dismissable overlay
// in the live region. The overlay replaces the old scrollback-based
// help output so it doesn't mix with the conversation history.
func (m Model) renderHelpOverlay() string {
	if !m.helpOverlayOpen || m.helpContent == "" {
		return ""
	}
	// Don't compute a centered panel against m.height: the needed scrollback
	// accounting caused drift bugs (docs/pitfalls.md).
	var sb strings.Builder
	sb.WriteString(m.helpContent)
	sb.WriteString("\n")
	sb.WriteString(styleMuted.Render("Press Esc or q to close help"))

	maxW := max(min(m.width-6, 100), 20)
	return lipgloss.NewStyle().
		Border(lipgloss.NormalBorder()).
		BorderForeground(colourMuted).
		Padding(0, 1).
		Width(maxW).
		Render(sb.String()) + "\n"
}

// renderApprovalPrompt draws the inline y/N/a chooser shown while a
// dangerous tool waits for a decision. For edit actions it also renders
// the unified diff so the user can see exactly what will change.
func (m Model) renderApprovalPrompt() string {
	req := m.pendingApproval
	if req == nil {
		return ""
	}
	var subject string
	switch req.Action.Kind {
	case permission.KindBash:
		subject = fmt.Sprintf("bash %q", truncateOneLine(req.Action.Command, 100))
	case permission.KindMemoryRemember:
		// Tagline is the one-line summary — show it next to the name so
		// the user knows what they're committing to project memory
		// without having to read the (possibly long) content body.
		if req.Action.Display.MemoryTagline != "" {
			subject = fmt.Sprintf("save memory %q — %s",
				req.Action.Display.MemoryName,
				truncateOneLine(req.Action.Display.MemoryTagline, 100))
		} else {
			subject = fmt.Sprintf("save memory %q", req.Action.Display.MemoryName)
		}
	case permission.KindSkillInstall:
		// The source is what the model deduced, so show it: the user can catch
		// a hallucinated URL before files land.
		subject = fmt.Sprintf("install skill %q from %s to %s",
			req.Action.Display.SkillName,
			truncateOneLine(req.Action.Display.SkillSource, 80),
			req.Action.Display.SkillTarget)
	case permission.KindMCP:
		subject = fmt.Sprintf("MCP tool %s on server %s",
			req.Action.Display.MCPTool, req.Action.Display.MCPServer)
	default:
		subject = fmt.Sprintf("%s %q (outside CWD)", req.Action.Kind, req.Action.Path)
	}

	var sb strings.Builder
	sb.WriteString(styleApprovalHeader.Render("⚠ approve " + subject + "?"))
	// ASCII "-" (not U+2212) keeps the line free of ambiguous-width glyphs.
	if d := req.Action.Display.Diff; d != "" {
		st := diffStats(d)
		stats := fmt.Sprintf("  %d hunks · +%d -%d", st.hunks, st.adds, st.dels)
		if st.total > maxDiffLines {
			stats += fmt.Sprintf(" · %d lines", st.total)
		}
		sb.WriteString(styleMuted.Render(stats))
	}
	sb.WriteString("\n")

	if req.Action.Display.Diff != "" {
		sb.WriteString(renderDiff(req.Action.Display.Diff, m.approvalDiffOffset))
	}

	// [a] and [d] share one Kind label, and Esc (= [n]) goes unlisted,
	// so the line stays under 80 columns even for the longest Kind
	// (memory_remember: 76) — a wrapped footer grows the live region.
	sb.WriteString(styleMuted.Render(fmt.Sprintf(
		"  [y] once  [n] deny  [a] always / [d] never: %s (this session)",
		req.Action.Kind)))
	sb.WriteString("\n")
	return sb.String()
}

// maxDiffLines is the approval diff window's fixed height (marker rows
// included). Fixed — not grow-on-demand — because the live region must
// stay inside one terminal height (the inline-renderer freeze pitfall);
// diffs taller than the window are read by SCROLLING it with j/k, never
// by expanding it.
const maxDiffLines = 24

// diffStat summarises a unified diff for the approval header: hunk
// count, added/deleted line counts, total raw lines.
type diffStat struct {
	hunks, adds, dels, total int
}

func diffStats(udiff string) diffStat {
	lines := strings.Split(strings.TrimRight(udiff, "\n"), "\n")
	st := diffStat{total: len(lines)}
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "@@"):
			st.hunks++
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
			// file headers — neither adds nor dels
		case strings.HasPrefix(l, "+"):
			st.adds++
		case strings.HasPrefix(l, "-"):
			st.dels++
		}
	}
	return st
}

func clampDiffOffset(offset int, udiff string) int {
	if udiff == "" {
		return 0
	}
	total := len(strings.Split(strings.TrimRight(udiff, "\n"), "\n"))
	maxOff := max(total-(maxDiffLines-2), 0)
	return min(max(offset, 0), maxOff)
}

// Diffs taller than maxDiffLines render as a scrollable window: two marker
// rows (position above / below + the j/k hint) bracket maxDiffLines-2 content
// rows, so the block's height is CONSTANT at every scroll position — the input
// box below must not twitch as the user scrolls (same fixed-height discipline
// as menuMaxRows). offset is the first visible diff line, pre-clamped by
// clampDiffOffset in the key handler.
func renderDiff(udiff string, offset int) string {
	lines := strings.Split(strings.TrimRight(udiff, "\n"), "\n")
	total := len(lines)

	var sb strings.Builder
	emit := func(l string) {
		switch {
		case strings.HasPrefix(l, "+"):
			sb.WriteString(lipgloss.NewStyle().Foreground(colourOk).Render(l))
		case strings.HasPrefix(l, "-"):
			sb.WriteString(lipgloss.NewStyle().Foreground(colourToolErr).Render(l))
		case strings.HasPrefix(l, "@"):
			sb.WriteString(lipgloss.NewStyle().Foreground(colourUser).Render(l))
		default:
			sb.WriteString(styleMuted.Render(l))
		}
		sb.WriteString("\n")
	}

	if total <= maxDiffLines {
		for _, l := range lines {
			emit(l)
		}
		return sb.String()
	}

	offset = clampDiffOffset(offset, udiff)
	window := maxDiffLines - 2 // two rows reserved for the markers
	if above := offset; above > 0 {
		sb.WriteString(styleMuted.Render(fmt.Sprintf("  … %d lines above", above)))
	} else {
		sb.WriteString(styleMuted.Render("  (top of diff)"))
	}
	sb.WriteString("\n")
	for _, l := range lines[offset : offset+window] {
		emit(l)
	}
	if below := total - offset - window; below > 0 {
		sb.WriteString(styleMuted.Render(fmt.Sprintf("  … %d lines below · [j/k] scroll", below)))
	} else {
		sb.WriteString(styleMuted.Render("  (end of diff)"))
	}
	sb.WriteString("\n")
	return sb.String()
}

// Fixed-height rendering (menuMaxRows item rows + 1 footer) keeps the input
// position pinned as the user types and the filtered list shrinks; without
// this, every keystroke would resize the popup and shift the input up or down.
func (m Model) renderCommandMenu() string {
	var sb strings.Builder
	if len(m.commandMenuFiltered) == 0 {
		sb.WriteString(styleMuted.Render("  (no commands match — Esc to dismiss)"))
		sb.WriteByte('\n')
		padMenuRows(&sb, 1)
	} else {
		start, end := menuWindow(len(m.commandMenuFiltered), m.commandMenuSelected)
		for i := start; i < end; i++ {
			c := m.commandMenuFiltered[i]
			row := fmt.Sprintf("%-22s  %s", c.usage, c.description)
			if i == m.commandMenuSelected {
				sb.WriteString(styleMenuSelected.Render("▸ " + row))
			} else {
				sb.WriteString(styleMenuItem.Render("  " + row))
			}
			sb.WriteString("\n")
		}
		padMenuRows(&sb, end-start)
	}
	sb.WriteString(styleMuted.Render("  Tab to complete · ↑/↓ to navigate · Esc to dismiss"))
	sb.WriteString("\n")
	return sb.String()
}

// isCurrentPickerItem returns true when id matches the currently-active value
// for the open picker.
func (m Model) isCurrentPickerItem(id string) bool {
	switch m.pickerPurpose {
	case "effort":
		current := m.opts.Effort
		if current == "" {
			current = "off"
		}
		return id == current
	default: // "model", "", "setup-provider"
		return id == m.opts.Model
	}
}

func (m Model) renderModelPicker() string {
	var sb strings.Builder
	if len(m.modelPickerFiltered) == 0 {
		sb.WriteString(styleMuted.Render("  (no models — Esc to dismiss)"))
		sb.WriteByte('\n')
		padMenuRows(&sb, 1)
	} else {
		start, end := menuWindow(len(m.modelPickerFiltered), m.modelPickerSelected)
		for i := start; i < end; i++ {
			mc := m.modelPickerFiltered[i]
			marker := "  "
			// The (current) suffix goes in the description, not the id: %-32s
			// never truncates, so a long id would overflow and wrap.
			desc := mc.description
			if m.isCurrentPickerItem(mc.id) {
				desc = desc + " (current)"
			}
			row := fmt.Sprintf("%-32s  %s", mc.id, desc)
			if i == m.modelPickerSelected {
				sb.WriteString(styleMenuSelected.Render("▸ " + row))
			} else {
				sb.WriteString(styleMenuItem.Render(marker + row))
			}
			sb.WriteString("\n")
		}
		padMenuRows(&sb, end-start)
	}
	sb.WriteString(styleMuted.Render("  Tab/Enter to switch · ↑/↓ to navigate · Esc to dismiss"))
	sb.WriteString("\n")
	return sb.String()
}

func highlightRefs(text string) string {
	re := regexp.MustCompile(`(@[\w.\-/]+)`)
	parts := re.Split(text, -1)
	matches := re.FindAllString(text, -1)

	var styled strings.Builder
	for i, part := range parts {
		if part != "" {
			styled.WriteString(styleUserText.Render(part))
		}
		if i < len(matches) {
			styled.WriteString(styleRefHighlight.Render(matches[i]))
		}
	}
	return styled.String()
}

func (m Model) renderSuggestedReplyHint() string {
	if m.suggestedReply == "" || !m.suggestedReplyValid {
		return ""
	}
	if m.input.Value() != "" {
		return ""
	}
	if m.streaming || m.setupKeyEntry || m.reviewBranchEntry {
		return ""
	}
	return styleMuted.Render("  ↳ tab: " + truncateOneLine(m.suggestedReply, max(20, m.width-12)))
}

// renderInput returns the textarea's view with @-prefixed file references
// highlighted in the accent colour. It post-processes the textarea.View()
// output so the user sees purple @-refs as they type.
func (m Model) renderInput() string {
	re := regexp.MustCompile(`@[\w.\-/]+`)
	return re.ReplaceAllStringFunc(m.input.View(), func(match string) string {
		return styleRefHighlight.Render(match)
	})
}

// width == 0 (replay before the program starts) skips wrapping and lets the
// terminal wrap.
func renderUserBlock(text string, width int) string {
	label := styleUserLabel.Render("▌ you")
	body := dimMarkers(highlightRefs(text))
	if width > 0 {
		body = lipgloss.NewStyle().Width(width - 2).Render(body)
	}
	return "\n" + label + "\n" + body
}

// dimMarkers mutes every "[image: " and "[file: " marker line — the
// collapsed display for natively-attached and OCR-era images
// (feature-vision §7.3: folded marker, not thumbnail) and for routed
// documents (feature-deepseek-app-api F5). One rule covers live
// submit, scrollback and replay since they all go through
// renderUserBlock; each prefix is a wire-format family ("[image: "
// shared with the 柱 Q blocks, "[file: " pinned by
// fileroute.TestMarker_Family), so every variant of either marker
// dims identically.
func dimMarkers(s string) string {
	if !strings.Contains(s, "[image: ") && !strings.Contains(s, "[file: ") {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "[image: ") || strings.HasPrefix(l, "[file: ") {
			lines[i] = styleMuted.Render(l)
		}
	}
	return strings.Join(lines, "\n")
}

// Callers wrap the whole string in styleReasoning (italic + dim), so this
// stays a pure, deterministic formatter — safe for renderAssistantBlock's
// byte-identical live/replay contract.
func reasoningBlock(reasoning string) string {
	return "▸ reasoning\n" + indent(reasoning, "│ ")
}

// reasoningTailRows is the rendered-row budget for shown streaming
// reasoning: chunkThreshold minus the rows the rest of the live block
// needs (label, a couple of content rows, the fold marker). Keeps the
// live region inside one terminal height during a long thinking phase,
// where no chunk commit can fire yet (the guard runs on content
// deltas; reasoning streams first).
func (m Model) reasoningTailRows() int {
	if m.chunkThreshold <= 0 {
		return 1 << 30 // no layout yet — never fold
	}
	n := m.chunkThreshold - 4
	if n < 3 {
		return 3
	}
	return n
}

// Wrapping matches shouldChunkCommit's row estimate (wrap at width-2) so the
// estimate follows the actual render shape.
func foldReasoningTail(reasoning string, width, maxRows int) string {
	wrapped := wrap(reasoning, width-2)
	lines := strings.Split(wrapped, "\n")
	if len(lines) <= maxRows {
		return wrapped
	}
	keep := max(
		// one row goes to the fold marker
		maxRows-1, 1)
	return "… (earlier reasoning folded)\n" + strings.Join(lines[len(lines)-keep:], "\n")
}

// Returns "" when content is empty so callers can drop the no-op tea.Println —
// pure tool-call turns (reasoning + tool_calls, no narrative) MUST NOT emit a
// `▸ seek` block (the `↳ tool(...)` lines already convey what happened).
//
// Markdown rendering happens INSIDE the function (via md) so live and replay
// get byte-identical output for the same (content, reasoning, width, md,
// showReasoning) inputs.
func renderAssistantBlock(content, reasoning string, showReasoning bool, width int, md *glamour.TermRenderer) string {
	return renderAssistantBlockLabel(content, reasoning, showReasoning, width, md, "▸ seek")
}

func renderAssistantBlockLabel(content, reasoning string, showReasoning bool, width int, md *glamour.TermRenderer, label string) string {
	if content == "" {
		return ""
	}
	rendered := renderMarkdown(md, content)
	if rendered == "" {
		rendered = content
	}
	out := styleAssistantLabel.Render(label) + "\n" + rendered
	if reasoning != "" {
		if showReasoning {
			out += "\n" + styleReasoning.Render(reasoningBlock(reasoning))
		} else {
			out += "\n" + styleReasoning.Render("▸ reasoning hidden — Ctrl+R to toggle during streaming")
		}
	}
	_ = width // wrap is already applied via the Markdown renderer
	return out
}

// d == 0 suppresses the duration tail (replay has no recorded duration;
// formatCommittedDuration already drops sub-100ms operations anyway).
// completionTokens == 0 suppresses the token tail.
func renderToolResultLine(name, args, result string, err error, d time.Duration, completionTokens int) string {
	if err != nil {
		var head string
		if name == skillToolName {
			head = fmt.Sprintf("  ✦ skill: %s → ERROR: ", parseSkillName(args))
		} else {
			head = fmt.Sprintf("  ↳ %s(%s) → ERROR: ", name, args)
		}
		body := colorizeDiffBlocks(err.Error(), styleToolError)
		tail := durationTail(d)
		return styleToolError.Render(head) + body + styleToolError.Render(tail)
	}

	tokenTail := formatTokenTail(completionTokens)
	var head string
	if name == skillToolName {
		head = styleToolSkill.Render(fmt.Sprintf("  ✦ skill: %s → %d bytes%s%s",
			parseSkillName(args), len(result), durationTail(d), tokenTail))
	} else {
		head = styleToolLine.Render(fmt.Sprintf("  ↳ %s(%s) → %d bytes%s%s",
			name, args, len(result), durationTail(d), tokenTail))
	}
	body := extractDiffSection(result)
	if body == "" {
		return head
	}
	return head + "\n" + colorizeDiffBody(body)
}

// skillToolName matches internal/tools/skilltool.toolName; duplicated as a
// constant here to avoid pulling the whole tool package into the TUI's
// import graph for one string comparison.
const skillToolName = "Skill"

func formatActiveToolLabel(name, args string) (string, lipgloss.Style) {
	if name == skillToolName {
		return fmt.Sprintf("✦ skill: %s …", parseSkillName(args)), styleToolSkill
	}
	return fmt.Sprintf("%s(%s) …", name, args), styleToolLine
}

// Tolerates args truncated by truncateOneLine: falls back to "?".
func parseSkillName(args string) string {
	var v struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(args), &v); err == nil && v.Name != "" {
		return v.Name
	}
	return "?"
}

func extractDiffSection(s string) string {
	const open = "```diff\n"
	_, after, ok := strings.Cut(s, open)
	if !ok {
		return ""
	}
	body := after
	if end := strings.Index(body, "\n```"); end != -1 {
		body = body[:end]
	}
	return body
}

func colorizeDiffBody(s string) string {
	var out strings.Builder
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		var rendered string
		switch {
		case strings.HasPrefix(ln, "---"), strings.HasPrefix(ln, "+++"):
			rendered = styleMuted.Render(ln)
		case strings.HasPrefix(ln, "+"):
			rendered = styleDiffAdd.Render(ln)
		case strings.HasPrefix(ln, "-"):
			rendered = styleToolError.Render(ln)
		default:
			rendered = styleMuted.Render(ln)
		}
		out.WriteString(rendered)
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// This is a TUI-display-only transformation. The tool's own result string —
// what the LLM sees — stays plain text; colours are added at scrollback-commit
// time and never travel back through the API. That separation is the
// load-bearing property: the model gets clean bytes, the human gets visual
// differentiation.
func colorizeDiffBlocks(s string, defaultStyle lipgloss.Style) string {
	if !strings.Contains(s, "```diff") {
		return defaultStyle.Render(s)
	}
	lines := strings.Split(s, "\n")
	var out strings.Builder
	inDiff := false
	for i, ln := range lines {
		var rendered string
		switch {
		case !inDiff && strings.HasPrefix(ln, "```diff"):
			inDiff = true
			rendered = styleMuted.Render(ln)
		case inDiff && strings.HasPrefix(ln, "```"):
			inDiff = false
			rendered = styleMuted.Render(ln)
		case inDiff:
			switch {
			// `---` / `+++` file headers come BEFORE `-` / `+` add/del
			// detection — otherwise HasPrefix("---", "-") would mis-classify
			// them as deletions.
			case strings.HasPrefix(ln, "---"), strings.HasPrefix(ln, "+++"):
				rendered = styleMuted.Render(ln)
			case strings.HasPrefix(ln, "+"):
				rendered = styleDiffAdd.Render(ln)
			case strings.HasPrefix(ln, "-"):
				rendered = styleToolError.Render(ln)
			default:
				// Hunk headers (`@@ ...`) and unchanged context lines go
				// here. Muted keeps them readable but pushes the eye to
				// the `+`/`-` differences, which is where the signal is.
				rendered = styleMuted.Render(ln)
			}
		default:
			rendered = defaultStyle.Render(ln)
		}
		out.WriteString(rendered)
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// durationTail is the trailing " · 0.8s" / " · 1m23s" we hang off
// completed tool lines. Empty for sub-100ms operations (read of a
// small file etc.) since the noise outweighs the info there.
func durationTail(d time.Duration) string {
	s := formatCommittedDuration(d)
	if s == "" {
		return ""
	}
	return " · " + s
}

func formatCommittedDuration(d time.Duration) string {
	switch {
	case d < 100*time.Millisecond:
		return ""
	case d < time.Second:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	default:
		mins := int(d.Minutes())
		secs := int(d.Seconds()) % 60
		return fmt.Sprintf("%dm%ds", mins, secs)
	}
}

// formatToolElapsed is the live counterpart for in-flight tools. Same
// shape as the committed version but empty for sub-1s — no point
// flickering "0s ←→ 1s" right at the start.
func formatToolElapsed(d time.Duration) string {
	if d < time.Second {
		return ""
	}
	return formatCommittedDuration(d)
}

// formatTokenTail formats a completion token count for display after the
// elapsed-time tail on both the live spinner line and the committed line.
// Returns e.g. " · ↓2.3ktok" or " · ↓489tok". Empty string when n == 0.
func formatTokenTail(n int) string {
	if n == 0 {
		return ""
	}
	return " · ↓" + formatTokensK(n) + "tok"
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

func wrap(s string, width int) string {
	if width <= 4 {
		return s
	}
	return lipgloss.NewStyle().Width(width).Render(s)
}

// The empty-style fallback pins "dark": glamour v2 has no WithAutoStyle.

// The host pre-detects the style BEFORE the program starts (cmd/seek does
// this) to avoid the OSC 11 query leaking into the textarea — see PRD §4.9 and
// docs/pitfalls.md.
func newMarkdownRenderer(width int, style string) *glamour.TermRenderer {
	if width < 20 {
		width = 20
	}
	opts := []glamour.TermRendererOption{
		glamour.WithWordWrap(width - 2),
		glamour.WithEmoji(),
	}
	if style != "" {
		opts = append(opts, glamour.WithStandardStyle(style))
	} else {
		// v2 removed WithAutoStyle (its runtime OSC query was the
		// leak-into-textarea pitfall anyway). Explicit dark matches v2's
		// own default AND detectGlamourStyle's non-tty fallback.
		opts = append(opts, glamour.WithStylePath("dark"))
	}
	r, err := glamour.NewTermRenderer(opts...)
	if err != nil {
		return nil
	}
	return r
}

func renderMarkdown(r *glamour.TermRenderer, text string) string {
	if text == "" || r == nil {
		return text
	}
	out, err := r.Render(text)
	if err != nil {
		return text
	}
	return strings.TrimRight(out, "\n")
}
