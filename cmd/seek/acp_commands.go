package main

// Post-handshake notifications. With no skills the command inventory is still
// sent, empty: Paseo settles its picker on an empty batch instead of waiting
// out its quiet window.

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/skill"
)

// acpCommandDescMaxRunes caps a command description: skill descriptions
// are "when to use this" paragraphs, a picker row wants one line.
const acpCommandDescMaxRunes = 160

// acpCommandHint is the unstructured-input hint for a skill command.
const acpCommandHint = "task (optional)"

// acpSkillCommands lists the skills as ACP commands, in the set's order.
// nil/empty set → empty (never nil) slice.
func acpSkillCommands(skills *skill.Set) []acp.AvailableCommand {
	out := []acp.AvailableCommand{}
	if skills == nil {
		return out
	}
	for _, sk := range skills.List() {
		out = append(out, acp.AvailableCommand{
			Name:        sk.Name,
			Description: acpCommandDescription(sk.Description),
			Input:       &acp.AvailableCommandInput{Hint: acpCommandHint},
		})
	}
	return out
}

// acpCommandDescription flattens a skill description to its first line,
// capped. A skill with none still needs a description (schema-required).
func acpCommandDescription(desc string) string {
	if i := strings.IndexByte(desc, '\n'); i >= 0 {
		desc = desc[:i]
	}
	desc = strings.TrimSpace(desc)
	if desc == "" {
		return "Run this skill."
	}
	if utf8.RuneCountInString(desc) > acpCommandDescMaxRunes {
		desc = string([]rune(desc)[:acpCommandDescMaxRunes]) + "…"
	}
	return desc
}

// acpExpandSkillCommand rewrites a prompt that starts with an advertised
// skill command ("/<name>" then end or whitespace) into skill.UsePrompt's
// text; any other prompt — including a "/path/like/this" or an unknown
// name — is returned unchanged, byte for byte.
func acpExpandSkillCommand(text string, skills *skill.Set) string {
	if skills == nil || !strings.HasPrefix(text, "/") {
		return text
	}
	rest := text[1:]
	end := strings.IndexFunc(rest, unicode.IsSpace)
	if end < 0 {
		end = len(rest)
	}
	name := rest[:end]
	if name == "" || skills.Get(name) == nil {
		return text
	}
	return skill.UsePrompt(name, strings.TrimSpace(rest[end:]))
}

// SessionStarted implements acp.SessionStarter: right after a session/new
// or session/load response, advertise the command inventory and — for a
// loaded conversation — its title.
func (b *acpBackend) SessionStarted(sessionID string, send func(acp.SessionUpdate)) {
	send(acp.SessionUpdate{SessionID: sessionID, Update: acp.NewAvailableCommandsUpdate(acpSkillCommands(b.skills))})
	b.mu.Lock()
	st := b.sessions[sessionID]
	b.mu.Unlock()
	b.announceTitle(st, sessionID, send)
}

// Called from the turn goroutine (gate held) or the read loop for a session no
// turn is touching, so st.title needs no lock.
func (b *acpBackend) announceTitle(st *acpSession, sessionID string, send func(acp.SessionUpdate)) {
	if st == nil || b.store == nil {
		return
	}
	header := ""
	if st.sess != nil {
		header = st.sess.Title
	}
	title := session.ResolveTitle(b.store.Dir(), st.id, header, "")
	if title == "" || title == st.title {
		return
	}
	st.title = title
	send(acp.SessionUpdate{SessionID: sessionID, Update: acp.NewSessionInfoUpdate(title)})
}
