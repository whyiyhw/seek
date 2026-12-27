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

// acpSlashCommand splits a leading "/<name>" (terminated by end of text or
// whitespace) off text, answering the name and the bytes after it. ok=false
// when text does not start with "/" or the name is empty. "/path/like/this"
// parses as name "path" — each caller rejects by name, which is how a path
// stays a path.
func acpSlashCommand(text string) (name, rest string, ok bool) {
	if !strings.HasPrefix(text, "/") {
		return "", "", false
	}
	body := text[1:]
	end := strings.IndexFunc(body, unicode.IsSpace)
	if end < 0 {
		end = len(body)
	}
	if end == 0 {
		return "", "", false
	}
	return body[:end], body[end:], true
}

// acpBuiltinCompactCommand is the ONE builtin verb this lane answers in-band
// as a prompt prefix (acp_compact_cmd.go's runCompactCommand).
const acpBuiltinCompactCommand = "compact"

// acpBuiltinCommand reports whether a prompt's leading token names a builtin
// lane verb — a prompt the lane handles itself, with no model turn.
//
// Why a prompt prefix and not an advertised command: available_commands_update
// is the client's command PICKER, and this lane deliberately advertises skills
// only (an extra row would appear before any skill exists). The context
// headroom alert — internal/acp's usage-frame notice "ctx N% — /compact soon"
// — does not reach the user through a picker: it names a verb they type into
// the prompt box, so the lane has to answer exactly that string (card
// c_bhoej5: Paseo's inventory held skills only and 46 recorded prompts
// contained not one slash, so advice pointed at a button the client never
// had; the truncation notice used to name it too, and no longer names any
// command — pkg/agent's finish_reason=length text).
func acpBuiltinCommand(text string) bool {
	name, _, ok := acpSlashCommand(text)
	return ok && name == acpBuiltinCompactCommand
}

// acpExpandSkillCommand rewrites a prompt that starts with an advertised
// skill command ("/<name>" then end or whitespace) into skill.UsePrompt's
// text; any other prompt — including a "/path/like/this" or an unknown
// name — is returned unchanged, byte for byte.
func acpExpandSkillCommand(text string, skills *skill.Set) string {
	if skills == nil {
		return text
	}
	name, rest, ok := acpSlashCommand(text)
	if !ok || skills.Get(name) == nil {
		return text
	}
	return skill.UsePrompt(name, strings.TrimSpace(rest))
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
