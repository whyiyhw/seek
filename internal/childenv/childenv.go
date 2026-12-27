// Package childenv builds scrubbed environments for children whose command or
// code seek does not control: os/exec inherits everything, and the OS sandbox
// confines only files. Default to scrubbing at any new exec site.
package childenv

import (
	"os"
	"strings"
)

// Substring match on the uppercased name. "AUTH" is deliberately absent: it
// would scrub SSH_AUTH_SOCK and break ssh-backed git push.
var sensitiveSubstrings = []string{
	"KEY",
	"SECRET",
	"TOKEN",
	"PASSWORD",
	"PASSWD",
	"CREDENTIAL",
}

// sensitivePrefixes: SEEK_* is not secret but must not silently steer a nested
// seek process.
var sensitivePrefixes = []string{
	"SEEK_",
}

// IsSensitive reports whether a variable with this name should be
// withheld from child processes. Matching is case-insensitive; an empty
// name is not sensitive (callers filter malformed entries separately).
func IsSensitive(name string) bool {
	return IsCredential(name) || hasSensitivePrefix(name)
}

// IsCredential reports whether a name looks credential-bearing, without the
// SEEK_* namespace, which internal/redact must not mask (that would corrupt
// printed paths).
func IsCredential(name string) bool {
	if name == "" {
		return false
	}
	up := strings.ToUpper(name)
	for _, s := range sensitiveSubstrings {
		if strings.Contains(up, s) {
			return true
		}
	}
	return false
}

// hasSensitivePrefix is the SEEK_* half of IsSensitive.
func hasSensitivePrefix(name string) bool {
	if name == "" {
		return false
	}
	up := strings.ToUpper(name)
	for _, p := range sensitivePrefixes {
		if strings.HasPrefix(up, p) {
			return true
		}
	}
	return false
}

// Scrub returns env without sensitive or "="-less entries; keep matches
// exactly (case-insensitive), so the escape hatch cannot re-leak neighbours.
func Scrub(env []string, keep ...string) []string {
	var keepSet map[string]struct{}
	if len(keep) > 0 {
		keepSet = make(map[string]struct{}, len(keep))
		for _, k := range keep {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			keepSet[strings.ToUpper(k)] = struct{}{}
		}
	}

	out := make([]string, 0, len(env))
	for _, e := range env {
		eq := strings.IndexByte(e, '=')
		if eq <= 0 {
			// No "=", or an empty name ("=value"). Neither is a usable
			// child env entry.
			continue
		}
		name := e[:eq]
		if _, ok := keepSet[strings.ToUpper(name)]; ok {
			out = append(out, e)
			continue
		}
		if IsSensitive(name) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Sanitized is Scrub(os.Environ(), keep...); append to the result to add
// variables.
func Sanitized(keep ...string) []string {
	return Scrub(os.Environ(), keep...)
}
