package tui

// Same modal shape, different accept semantics:
//
//   - M candidate 'y'  → Project.Add (distill.go)
//   - skill candidate 'y' → skillmgr.DraftStore.WriteDraft — a DRAFT
//     under ~/.seek/skills/.drafts/, invisible to every session until
//     the human's `seek skill drafts approve` (the M-SD2 gate).
//   - skill candidate 's' → skillmgr.WriteProjectSkill — a DIRECT
//     install to <project>/.seek/skills/ (bridge §4, M-B3). The 🛠
//     candidate's description is already a reasoner-written
//     when-to-use (the extraction prompt's hard constraint), so `s`
//     needs ZERO conversion calls: render + write, done. The review
//     keystroke is the gate — the user has read description, evidence
//     and body line by line in this very modal (bridge §2.2: gate
//     looseness follows "has a human seen the content"). `y` keeps the
//     slow draft lane untouched; the automatic M-SD2 path still has
//     NO direct-write ability whatsoever.

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/whyiyhw/seek/internal/skilldistill"
	"github.com/whyiyhw/seek/internal/skillmgr"
)

type skillDistillDoneMsg struct {
	candidates []skilldistill.SkillCandidate
	rejected   []skilldistill.Rejection
	err        error
	dryRun     bool
}

func (m *Model) handleSkillDistillDone(msg skillDistillDoneMsg) []tea.Cmd {
	m.skillDistilling = false

	if msg.err != nil {
		return []tea.Cmd{m.appendHistory(styleErr.Render("  ! skill distill failed: " + msg.err.Error()))}
	}
	if msg.dryRun {
		return []tea.Cmd{m.appendHistory(renderSkillDryRunReport(
			m.skillDistillGate, msg.candidates, msg.rejected))}
	}

	// appendHistory returns the tea.Cmd that prints: a bare call silently
	// drops the line. See docs/pitfalls.md.
	var cmds []tea.Cmd
	for _, r := range msg.rejected {
		cmds = append(cmds, m.appendHistory(styleMuted.Render("  · skill candidate rejected — "+r.String())))
	}
	if len(msg.candidates) == 0 {
		if len(msg.rejected) == 0 {
			cmds = append(cmds, m.appendHistory(styleMuted.Render("  · skill distill: no reusable procedure found in this session")))
		}
		return cmds
	}

	if m.distillReviewOpen {
		// M review in progress — hold the skill candidates; the M
		// review's exit chains into opening this one.
		m.pendingSkill = append(m.pendingSkill, msg.candidates...)
		cmds = append(cmds, m.appendHistory(styleMuted.Render(fmt.Sprintf(
			"  · skill distill: %d draft candidate(s) queued behind the memory review", len(msg.candidates)))))
		return cmds
	}
	return append(cmds, m.openSkillReview(msg.candidates)...)
}

// openSkillReview starts (or chains into) the skill review modal.
func (m *Model) openSkillReview(candidates []skilldistill.SkillCandidate) []tea.Cmd {
	m.skillCandidates = candidates
	m.skillIdx = 0
	m.skillSaved = 0
	m.skillDropped = 0
	m.skillInstalled = 0
	m.skillReviewOpen = true
	m.input.Blur()
	return []tea.Cmd{m.appendHistory(styleMuted.Render(fmt.Sprintf(
		"  · skill distill: %d draft candidate(s) — [y] save draft  [s] install to project  [n] drop  [q] quit", len(candidates))))}
}

func (m Model) handleSkillDistillKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if !m.skillReviewOpen {
		return m, nil
	}
	switch msg.String() {
	case "ctrl+c", "esc":
		return m.exitSkillReview(true)
	}
	if len(msg.Text) != 1 {
		return m, nil
	}
	switch strings.ToLower(msg.Text) {
	case "y":
		return m.skillAcceptCurrent()
	case "s":
		return m.skillInstallCurrent()
	case "n":
		return m.skillDropCurrent()
	case "q":
		return m.exitSkillReview(true)
	}
	return m, nil
}

// The same-name refusal is the caller-side contract from §2.3: any layer
// owning the name means "edit the existing skill", never a second copy —
// refused with a line, no advance, y/n stay live.
func (m Model) skillInstallCurrent() (tea.Model, tea.Cmd) {
	if m.skillIdx >= len(m.skillCandidates) {
		return m.exitSkillReview(false)
	}
	cand := m.skillCandidates[m.skillIdx]

	if m.opts.Skills != nil {
		if existing := m.opts.Skills.Get(cand.Name); existing != nil {
			return m, m.appendHistory(styleErr.Render(fmt.Sprintf(
				"  ! skill %q already installed (source %s) — edit the existing skill (`seek skill update` / edit the file) instead of installing this candidate", cand.Name, existing.Source)))
		}
	}

	var cmds []tea.Cmd
	md, err := skilldistill.RenderProjectSkillMD(cand, nil)
	if err == nil {
		var dir string
		dir, err = skillmgr.WriteProjectSkill(skillmgr.WriteProjectOptions{
			ProjectDir: m.opts.CWD,
			Name:       cand.Name,
			MD:         md,
		})
		if err == nil {
			m.skillInstalled++
			cmds = append(cmds, m.appendHistory(styleMuted.Render(fmt.Sprintf(
				"  · skill installed: %s (takes effect next session)", dir))))
		}
	}
	if err != nil {
		cmds = append(cmds, m.appendHistory(styleErr.Render(fmt.Sprintf(
			"  ! install skill %q failed: %v", cand.Name, err))))
		m.skillDropped++
	}

	m.skillIdx++
	if m.skillIdx >= len(m.skillCandidates) {
		m2, cmd := m.exitSkillReview(false)
		cmds = append(cmds, cmd)
		return m2, tea.Batch(cmds...)
	}
	return m, tea.Batch(cmds...)
}

func (m Model) skillAcceptCurrent() (tea.Model, tea.Cmd) {
	if m.skillIdx >= len(m.skillCandidates) {
		return m.exitSkillReview(false)
	}
	cand := m.skillCandidates[m.skillIdx]

	dir, err := saveSkillDraft(m, cand)
	var cmds []tea.Cmd
	if err != nil {
		cmds = append(cmds, m.appendHistory(styleErr.Render(fmt.Sprintf("  ! draft %q failed: %v", cand.Name, err))))
		m.skillDropped++
	} else {
		m.skillSaved++
		cmds = append(cmds, m.appendHistory(styleMuted.Render(fmt.Sprintf(
			"  · skill draft saved: %s\n    install (human gate): seek skill install %s [--project]", dir, dir))))
	}
	m.skillIdx++
	if m.skillIdx >= len(m.skillCandidates) {
		m2, cmd := m.exitSkillReview(false)
		cmds = append(cmds, cmd)
		return m2, tea.Batch(cmds...)
	}
	return m, tea.Batch(cmds...)
}

func (m Model) skillDropCurrent() (tea.Model, tea.Cmd) {
	if m.skillIdx >= len(m.skillCandidates) {
		return m.exitSkillReview(false)
	}
	m.skillDropped++
	m.skillIdx++
	if m.skillIdx >= len(m.skillCandidates) {
		return m.exitSkillReview(false)
	}
	return m, nil
}

// exitSkillReview tears down the skill modal and prints the summary.
// abort=true (q / Esc / Ctrl+C) skips the remaining candidates on
// purpose — the suffix says so, mirroring the M review's exit.
func (m Model) exitSkillReview(aborted bool) (tea.Model, tea.Cmd) {
	remaining := len(m.skillCandidates) - m.skillIdx
	m.skillReviewOpen = false
	m.skillCandidates = nil
	m.skillIdx = 0
	m.input.Focus()

	var suffix string
	if aborted && remaining > 0 {
		suffix = fmt.Sprintf(", %d skipped", remaining)
	}
	summary := fmt.Sprintf("  · skill distill review done: %d draft(s) saved, %d dropped", m.skillSaved, m.skillDropped)
	if m.skillInstalled > 0 {
		summary += fmt.Sprintf(", %d installed", m.skillInstalled)
	}
	cmds := []tea.Cmd{m.appendHistory(styleMuted.Render(summary + suffix))}

	if len(m.pendingMCandidates) > 0 {
		cands := m.pendingMCandidates
		m.pendingMCandidates = nil
		m2, cmd := m.openMReviewFromPending(cands)
		cmds = append(cmds, cmd)
		return m2, tea.Batch(cmds...)
	}
	return m, tea.Batch(cmds...)
}

func (m Model) openMReviewFromPending(cands memoryCandidates) (tea.Model, tea.Cmd) {
	m.distillCandidates = cands
	m.distillIdx = 0
	m.distillSaved = 0
	m.distillDropped = 0
	m.distillSkilled = 0
	m.distillEditing = false
	// Same per-review reset as handleDistillDone: the pay-once cache is
	// keyed by idx, which recycles across reviews.
	m.distillConvertCache = nil
	m.distillReviewOpen = true
	m.input.Blur()
	return m, m.appendHistory(styleMuted.Render(fmt.Sprintf(
		"  · distill: %d candidate(s) — review with [y] save  [n] drop  [e] edit  [s] → skill  [q] quit", len(cands))))
}

func saveSkillDraft(m Model, cand skilldistill.SkillCandidate) (string, error) {
	md, err := skilldistill.RenderSKILLMD(cand)
	if err != nil {
		return "", err
	}

	genModel := ""
	if m.opts.SkillDistiller != nil {
		genModel = m.opts.SkillDistiller.Model
	}
	if genModel == "" {
		genModel = skilldistill.DefaultModel
	}
	side := skillmgr.DraftSidecar{
		Status:         skillmgr.DraftStatusReviewable,
		Recurrence:     1,
		SuggestedScope: "project", // manual path: one session, one project (PRD §5.4)
		Sources:        []skillmgr.DraftSource{currentDraftSource(m)},
		Evidence:       cand.Evidence,
		Generator: &skillmgr.DraftGenerator{
			Model:     genModel,
			PromptRev: skilldistill.PromptRev,
		},
	}
	verdict := "PASS"
	if cand.L2Note != "" {
		verdict = "GREY"
	}
	side.FilterTrace = []skillmgr.FilterTraceEntry{{
		Stage:   "L2",
		Verdict: verdict,
		Reason:  cand.L2Note,
	}}

	store := &skillmgr.DraftStore{UserDir: m.opts.DraftsUserDir}
	return store.WriteDraft(md, side)
}

// Missing session or project handles degrade to empty strings rather than
// blocking the draft write.
func currentDraftSource(m Model) skillmgr.DraftSource {
	src := skillmgr.DraftSource{At: time.Now().UTC().Format(time.RFC3339)}
	if m.opts.Session != nil {
		src.SessionID = m.opts.Session.ID
	}
	if m.opts.MemoryProject != nil {
		src.ProjectID = m.opts.MemoryProject.ID
	}
	return src
}

func (m Model) renderSkillReview() string {
	if !m.skillReviewOpen || m.skillIdx >= len(m.skillCandidates) {
		return ""
	}
	cand := m.skillCandidates[m.skillIdx]

	var sb strings.Builder
	header := fmt.Sprintf("🛠 skill candidate %d/%d: %s",
		m.skillIdx+1, len(m.skillCandidates), cand.Name)
	sb.WriteString(styleApprovalHeader.Render(header))
	sb.WriteString("\n")

	for line := range strings.SplitSeq(strings.TrimRight(cand.Description, "\n"), "\n") {
		sb.WriteString(styleMuted.Render("  " + line))
		sb.WriteString("\n")
	}
	if cand.L2Note != "" {
		sb.WriteString(styleErr.Render("  ⚠ " + cand.L2Note))
		sb.WriteString("\n")
	}
	if len(cand.Evidence) > 0 {
		sb.WriteString("\n")
		sb.WriteString(styleMuted.Render("  evidence (verbatim from this session):"))
		sb.WriteString("\n")
		for _, ev := range cand.Evidence {
			for line := range strings.SplitSeq(strings.TrimRight(ev, "\n"), "\n") {
				sb.WriteString("    | ")
				sb.WriteString(line)
				sb.WriteString("\n")
			}
		}
	}
	sb.WriteString("\n")
	for line := range strings.SplitSeq(strings.TrimRight(cand.Body, "\n"), "\n") {
		sb.WriteString("    ")
		sb.WriteString(line)
		sb.WriteString("\n")
	}
	sb.WriteString("\n")
	sb.WriteString(styleMuted.Render("  [y] save draft  [s] install to project  [n] drop  [q] quit review"))
	sb.WriteString("\n")
	return sb.String()
}

const skillDryRunBodyPreviewLines = 20

// The rejection lines are byte-identical to the real run's, so the two can be
// diffed.
func renderSkillDryRunReport(gateDetail string, kept []skilldistill.SkillCandidate, rejected []skilldistill.Rejection) string {
	var sb strings.Builder
	for _, r := range rejected {
		sb.WriteString(styleMuted.Render("  · skill candidate rejected — " + r.String()))
		sb.WriteString("\n")
	}

	var shape, evidence, l2, grey int
	for _, r := range rejected {
		switch r.Stage {
		case skilldistill.StageShape:
			shape++
		case skilldistill.StageEvidence:
			evidence++
		case skilldistill.StageL2:
			l2++
		}
	}
	for _, c := range kept {
		if c.L2Note != "" {
			grey++
		}
	}
	l0 := "L0 PASS"
	if gateDetail != "" {
		l0 += " — " + gateDetail
	}
	fmt.Fprintf(&sb, "%s\n", styleMuted.Render(fmt.Sprintf(
		"  · skill dry-run funnel: %s · L1 extraction returned %d candidate(s) · drops shape %d / evidence %d / L2 %d · would-draft %d (grey %d)",
		l0, len(kept)+len(rejected), shape, evidence, l2, len(kept), grey)))

	for i, cand := range kept {
		header := fmt.Sprintf("🛠 skill candidate %d/%d: %s — dry-run, nothing written",
			i+1, len(kept), cand.Name)
		sb.WriteString(styleApprovalHeader.Render(header))
		sb.WriteString("\n")

		for line := range strings.SplitSeq(strings.TrimRight(cand.Description, "\n"), "\n") {
			sb.WriteString(styleMuted.Render("  " + line))
			sb.WriteString("\n")
		}
		if cand.L2Note != "" {
			sb.WriteString(styleErr.Render("  ⚠ L2: GREY — " + cand.L2Note))
		} else {
			sb.WriteString(styleMuted.Render("  L2: PASS"))
		}
		sb.WriteString("\n")

		if len(cand.Evidence) > 0 {
			sb.WriteString("\n")
			sb.WriteString(styleMuted.Render("  evidence (verbatim from this session):"))
			sb.WriteString("\n")
			for _, ev := range cand.Evidence {
				for line := range strings.SplitSeq(strings.TrimRight(ev, "\n"), "\n") {
					sb.WriteString("    | ")
					sb.WriteString(line)
					sb.WriteString("\n")
				}
			}
		}
		sb.WriteString("\n")

		// Rendered in memory only; surfaces the render failure 'y' would hit
		// in the real review.
		if _, err := skilldistill.RenderSKILLMD(cand); err != nil {
			sb.WriteString(styleErr.Render(fmt.Sprintf("  ⚠ would fail to render: %v", err)))
			sb.WriteString("\n")
		} else {
			lines := strings.Split(strings.TrimRight(cand.Body, "\n"), "\n")
			for _, line := range lines[:min(len(lines), skillDryRunBodyPreviewLines)] {
				sb.WriteString("    ")
				sb.WriteString(line)
				sb.WriteString("\n")
			}
			if rem := len(lines) - skillDryRunBodyPreviewLines; rem > 0 {
				sb.WriteString(styleMuted.Render(fmt.Sprintf(
					"    … (+%d more body lines — full body shows in the real review)", rem)))
				sb.WriteString("\n")
			}
		}
	}

	if len(kept) == 0 && len(rejected) == 0 {
		sb.WriteString(styleMuted.Render("  · skill distill: no reusable procedure found in this session (dry-run — nothing written)"))
		sb.WriteString("\n")
		return sb.String()
	}
	fmt.Fprintf(&sb, "%s\n", styleMuted.Render(fmt.Sprintf(
		"  · dry-run done: %d draft(s) would be produced — nothing written; rerun /distill to review and save", len(kept))))
	return sb.String()
}

func startSkillDistillCmd(m *Model, dryRun bool) tea.Cmd {
	distiller := m.opts.SkillDistiller
	history := m.opts.Agent.Messages()
	parentCtx := m.opts.Ctx
	skills := m.opts.Skills
	manifest := ""
	if skills != nil {
		manifest = skills.Manifest()
	}
	var mIndex []skilldistill.MEntry
	if m.opts.MemoryProject != nil {
		for _, e := range m.opts.MemoryProject.Index() {
			mIndex = append(mIndex, skilldistill.MEntry{Name: e.Name, Tagline: e.Tagline})
		}
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parentCtx, 90*time.Second)
		defer cancel()
		kept, rejected, err := distiller.Extract(ctx, history, manifest, mIndex, skills)
		return skillDistillDoneMsg{candidates: kept, rejected: rejected, err: err, dryRun: dryRun}
	}
}
