// Blaming the sandbox for a failed command requires ALL of:
//
//   - confinement was actually configured for this command, and
//   - the command exited non-zero, and
//   - the output carries a platform-specific signature.
//
// Runner failure is identified by seek's own marker rather than by exit code
// alone: 127 is also "command not found", so the exit code gates and the
// marker identifies.

package bash

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/whyiyhw/seek/internal/sandbox"
)

// sandboxDiagnosis classifies a non-zero exit from a confined command.
type sandboxDiagnosis int

const (
	// sandboxDiagNone means nothing in the output points at the sandbox.
	sandboxDiagNone sandboxDiagnosis = iota
	// sandboxDiagDenied means the jail refused an action the command
	// attempted. The command ran; the model should stop retrying paths
	// outside the writable set.
	sandboxDiagDenied
	// sandboxDiagRunnerFailed means the jail could not be applied, so
	// the command did not run at all. This is seek's problem, not the
	// model's, and it must not be mistaken for a denial.
	sandboxDiagRunnerFailed
)

// runnerFailureMarkers identify seek's own confinement machinery reporting
// that it could not establish the jail.
//
// The Linux trampoline prints "seek sandbox: …" and exits 127 rather than
// running the command unconfined (internal/sandbox/sandbox_linux.go
// RunTrampolineIfRequested — fail-closed by design).
//
// ⚠️ These are matched PER LINE, after subtracting benignSandboxNotices —
// never as a substring of the whole output.
var runnerFailureMarkers = []string{
	"seek sandbox:",
	"sandbox-exec:",
}

// benignSandboxNotices are lines seek's confinement machinery may print on a
// SUCCESSFUL path even though they share a prefix with the fatal ones. They
// must be excluded before any fatal-marker match.
//
// **If you add any informational output prefixed `seek sandbox:` (a
// partial-enforcement notice, a degraded-rung warning, a debug line), you MUST
// add its exact text here in the same change.** Otherwise every ordinary
// non-zero exit under a sandbox starts reporting as a jail failure, and
// `TestDiagnoseSandbox_BenignNoticeIsNotRunnerFailure` is the test that will
// tell you.
var benignSandboxNotices = []string{}

// Comparison is on the trimmed, lowercased line and must be EXACT: a prefix or
// substring test here would re-create the very ambiguity the exclusion exists
// to remove.
func isBenignNotice(line string) bool {
	for _, n := range benignSandboxNotices {
		if line == strings.ToLower(strings.TrimSpace(n)) {
			return true
		}
	}
	return false
}

// denialSignatures are the errno texts a confined command produces when
// the jail refuses it. Platform-specific because the two backends map
// denial to different errnos: seatbelt returns EPERM, landlock EACCES.
func denialSignatures() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"operation not permitted",
			// Some tools report the raw errno name instead.
			"eperm",
		}
	case "linux":
		return []string{
			"permission denied",
			"eacces",
		}
	default:
		return nil
	}
}

// opt is the confinement that was configured; nil means the command ran
// unconfined and no diagnosis is possible — an important gate, because without
// it every ordinary "Permission denied" would be blamed on a sandbox that was
// never in the picture.
func diagnoseSandbox(opt *sandbox.Options, exitCode int, output string) (sandboxDiagnosis, string) {
	if opt == nil || exitCode == 0 {
		return sandboxDiagNone, ""
	}
	lower := strings.ToLower(output)

	// Runner failure first: it is the more serious reading, and getting
	// it wrong in the other direction ("you were denied" for a command
	// that never ran) is the worse lie.
	//
	// Matched per line with benign notices subtracted, NOT as a substring
	// of the whole output — see benignSandboxNotices for the incident
	// that shape prevents.
	for line := range strings.SplitSeq(lower, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || isBenignNotice(line) {
			continue
		}
		for _, m := range runnerFailureMarkers {
			if strings.Contains(line, strings.ToLower(m)) {
				return sandboxDiagRunnerFailed, "seek's OS sandbox could not be applied, so this command did NOT run " +
					"(it fails closed rather than running unconfined). This is an environment problem on seek's side, " +
					"not something the command can be rewritten to avoid — report it rather than retrying variations."
			}
		}
	}

	for _, sig := range denialSignatures() {
		if strings.Contains(lower, sig) {
			return sandboxDiagDenied, "seek's OS sandbox is active for this command and denies filesystem writes " +
				"outside " + writableSummary(opt) + ". If the failure above is a write outside that set, it is " +
				"blocked deliberately — retrying the same path, or the same write via another command, will fail " +
				"identically. Write inside the allowed directories instead."
		}
	}

	return sandboxDiagNone, ""
}

// Naming the actual directories matters: "the sandbox denied you" tells the
// model to give up, while naming where it CAN write tells it what to do next.
func writableSummary(opt *sandbox.Options) string {
	if len(opt.WritableDirs) == 0 {
		return "the system temp directory"
	}
	quoted := make([]string, 0, len(opt.WritableDirs))
	for _, d := range opt.WritableDirs {
		quoted = append(quoted, fmt.Sprintf("%q", d))
	}
	return strings.Join(quoted, ", ") + " and the system temp directory"
}
