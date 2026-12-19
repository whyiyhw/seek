// Package redact masks credential VALUES on the way into the transcript.
//
// # Why this exists
//
// The credential scrub has two sides, and only one of them existed:
//
//   - INPUT side — internal/childenv decides which variables a child
//     process may inherit, per VARIABLE NAME; internal/agenthook lets a
//     PreToolUse hook deny a call or rewrite its args.
//   - OUTPUT side — what a tool prints. `npm test` echoing a token, a
//     compiler error quoting a key, `env` dumping everything: none of it
//     is visible to a name-based deny rule, and every byte of it lands in
//     a deepseek.Message, then in ~/.seek/sessions/<id>.jsonl, and stays
//     there for the life of the file.
//
// This package is the output-side counterpart. It matches on VALUES, not
// names, and deliberately only on values that come from variables
// internal/childenv already classifies as credential-bearing
// (childenv.IsCredential) — the same name set that stops the child from
// seeing them in the first place. So there is no entropy heuristic here
// and no scanner over unknown text: the candidate list is "what seek's
// own environment says is a credential", which is the list the name
// predicate already owns. A variable nobody classifies as a credential
// contributes nothing to mask.
//
// # Deliberate exclusions
//
//   - Internal/childenv's SEEK_* namespace is scrubbed from children but
//     is NOT secret (paths, flags). Masking SEEK_HOME's value would
//     corrupt every path a tool prints; only IsCredential counts here.
//   - Values shorter than MinValueLen are left alone. A one-character
//     token is not a secret, and masking short common strings ("true",
//     "1", a bare "test") would rewrite arbitrary output.
//   - Keys that live ONLY in ~/.seek/config.json (no environment
//     variable) are out of scope: they have no name to classify them by.
//     A tool that cats that file can still surface them.
//
// # One built Redactor per session
//
// The candidate set is read ONCE (FromEnv) when the agent is constructed,
// so a Redactor is immutable and therefore safe to call from the
// concurrent dispatch batch as well as the sequential one. Same
// discipline as the system prompt's session date: capture at the
// boundary, never recompute per turn.
package redact

import (
	"os"
	"sort"
	"strings"

	"github.com/whyiyhw/seek/internal/childenv"
)

// Marker is the fixed replacement text. One constant, not a per-variable
// form: a transcript reader (and a grep, in the acceptance test) must be
// able to find the masked spans without knowing which variable leaked.
const Marker = "[redacted]"

// MinValueLen is the shortest value this package will mask. Below it a
// match is far more likely to be a word the tool legitimately printed
// than a credential.
const MinValueLen = 8

// Redactor masks credential values. The zero value (and a nil *Redactor)
// is a no-op, so callers don't need to branch on "was anything built".
type Redactor struct {
	replacer *strings.Replacer
}

// New builds a Redactor from env entries of the "NAME=value" form. Only
// entries whose NAME childenv.IsCredential accepts contribute; the rest
// are ignored. Values shorter than MinValueLen are skipped.
//
// Longest value first: a credential that happens to be a prefix of a
// longer one must not win the match and leave the tail standing.
func New(env []string) *Redactor {
	seen := make(map[string]struct{}, len(env))
	var values []string
	for _, e := range env {
		name, value, ok := strings.Cut(e, "=")
		if !ok || name == "" || len(value) < MinValueLen {
			continue
		}
		if !childenv.IsCredential(name) {
			continue
		}
		if _, dup := seen[value]; dup {
			continue
		}
		seen[value] = struct{}{}
		values = append(values, value)
	}
	if len(values) == 0 {
		return nil
	}
	sort.Slice(values, func(i, j int) bool {
		if len(values[i]) != len(values[j]) {
			return len(values[i]) > len(values[j])
		}
		return values[i] < values[j]
	})
	pairs := make([]string, 0, 2*len(values))
	for _, v := range values {
		pairs = append(pairs, v, Marker)
	}
	return &Redactor{replacer: strings.NewReplacer(pairs...)}
}

// FromEnv is New(os.Environ()) — the environment seek itself was started
// with, which is the one a child process could have echoed.
func FromEnv() *Redactor {
	return New(os.Environ())
}

// String returns s with every credentialed value replaced by Marker.
// Nil-safe and safe for concurrent use (strings.Replacer is).
func (r *Redactor) String(s string) string {
	if r == nil || r.replacer == nil || s == "" {
		return s
	}
	return r.replacer.Replace(s)
}
