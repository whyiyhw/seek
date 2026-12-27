// readonly.go — classify bash commands as "side-effect-free" so a narrow
// set of inspectors (go vet, go list, which, …) runs without asking, in
// every mode: headless, plan-analyze, everything.
//
// Design constraints.
//
//   - Conservative. False positives (allowing a write-capable command)
//     are far worse than false negatives (asking about a safe one). When
//     in doubt, return false.
//
//   - Flags are allowlisted, not just commands. A harmless subcommand can
//     carry a flag that runs a program (go vet -toolexec), edits source
//     (go vet -fix) or writes settings (go env -w), and new Go releases
//     add more. An unknown flag means "ask".
//
//   - A command that loads code, recipes or paths from the project is out,
//     however harmless it sounds, because the model can edit those files:
//     make (evaluates $(shell) and "+" recipes even under -n), pnpm
//     (.pnpmfile.cjs), yarn (yarn-path), npm (.npmrc says where it writes
//     and deletes logs, and on Windows which npm-cli.js runs). For the same
//     reason the program itself must lie outside the project.
//
//   - What we check must be what the shell runs. shellWords accepts only
//     plain words and simple quotes; anything the shell would rewrite
//     (globs, variables, escapes, braces) is refused, since the result
//     could be a flag. Chaining, redirection and substitution are refused
//     anywhere, even inside quotes.
//
//   - No env extension. SEEK_PLAN_READONLY_BASH was proposed in the
//     design but deferred: env-driven extension is an obvious place to put
//     a foot-gun and can be added later if a real need surfaces.

package bash

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// safeForm is one command that may run unasked, with every flag it may carry.
// In flags, "-x" stands alone, "-x=" takes an attached value and "-x:" takes a
// value either way (-x v, -x=v).
type safeForm struct {
	words string
	flags string
	// need is a flag that must be present, before the first operand.
	need string
	// operand: at least one is required.
	operand bool
	// posix: the name means something else to cmd.exe.
	posix bool
}

var safeForms = []safeForm{
	{words: "go vet", flags: "-json -n -v -x -race -tags: -c:"},
	{words: "go list", flags: "-m -u -e -v -deps -test -find -versions -retracted -json -json= -f: -tags:"},
	{words: "go env", flags: "-json -changed"},
	{words: "go version", flags: "-m -v -json"},
	{words: "go doc", flags: "-all -c -cmd -short -src -u"},
	// Not `go mod download`: it fetches any module named and writes go.sum.
	{words: "go mod graph", flags: "-x"},
	{words: "go mod verify"},
	{words: "go mod why", flags: "-m -vendor"},
	// Only the dry run: without -n, go build emits binaries.
	{words: "go build", flags: "-n -v -x -race -trimpath -tags: -o:", need: "-n"},
	{words: "which", flags: "-a", operand: true},
	{words: "type", flags: "-a -t -p", operand: true, posix: true}, // cmd.exe's type prints a file
	{words: "command -v", operand: true, posix: true},
}

// isReadOnlySafe reports whether cmd is one of the side-effect-free forms
// above. permission.Check allows such a call in every mode without asking.
// cwd is the project root.
func isReadOnlySafe(cmd, cwd string) bool {
	windows := runtime.GOOS == "windows"
	if !readOnlySafe(cmd, windows) {
		return false
	}
	words, _ := shellWords(cmd, windows)
	return !liesInProject(words[0], cwd)
}

// liesInProject reports whether PATH leads to a program under cwd, such as
// a wrapper in the project's own bin folder.
func liesInProject(program, cwd string) bool {
	path, err := exec.LookPath(program)
	if err != nil {
		return errors.Is(err, exec.ErrDot) // PATH holds a relative folder
	}
	// Fails on Windows when a folder on the way is a junction, which is how
	// Scoop and CI runners install Go. The path as given then has to do.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	root, err := os.Stat(cwd)
	if err != nil {
		return true
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if fi, err := os.Stat(dir); err == nil && os.SameFile(fi, root) {
			return true
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

func readOnlySafe(cmd string, windows bool) bool {
	if hasShellMetachars(strings.TrimSpace(cmd)) {
		return false
	}
	tokens, ok := shellWords(cmd, windows)
	if !ok {
		return false
	}
	for _, f := range safeForms {
		words := strings.Fields(f.words)
		if len(tokens) >= len(words) && slices.Equal(tokens[:len(words)], words) {
			return !(f.posix && windows) && f.allows(tokens[len(words):])
		}
	}
	return false
}

// allows checks the arguments. Any token starting with "-" has to be a listed
// flag, wherever it stands, so a flag can't pass as another flag's value or as
// an operand.
func (f safeForm) allows(args []string) bool {
	flags := strings.Fields(f.flags)
	needed, operands := f.need == "", 0
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			operands++
			continue
		}
		name, _, attached := strings.Cut(args[i], "=")
		switch {
		case !attached && slices.Contains(flags, name):
			needed = needed || (name == f.need && operands == 0)
		case attached && (slices.Contains(flags, name+"=") || slices.Contains(flags, name+":")):
		case !attached && slices.Contains(flags, name+":"):
			i++
			if i == len(args) || strings.HasPrefix(args[i], "-") {
				return false
			}
		default:
			return false
		}
	}
	return needed && (operands > 0 || !f.operand)
}

// shellWords splits cmd the way the shell will, or reports false when it holds
// anything the shell would rewrite first. Single quotes are literal on POSIX
// and ordinary characters to cmd.exe. A closing quote must end the word: Windows
// programs split their own command line, and "" inside quotes means different
// things to them and to us.
func shellWords(cmd string, windows bool) ([]string, bool) {
	const plain = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./:@,+=-"
	var words []string
	var word strings.Builder
	inWord := false
	for i := 0; i < len(cmd); i++ {
		switch c := cmd[i]; {
		case c == ' ' || c == '\t':
			if inWord {
				words = append(words, word.String())
				word.Reset()
			}
			inWord = false
		case c == '"' || (c == '\'' && !windows):
			body, _, closed := strings.Cut(cmd[i+1:], string(c))
			if !closed || (c == '"' && strings.ContainsAny(body, "$`\\%!^")) {
				return nil, false
			}
			word.WriteString(body)
			i += len(body) + 1
			if i+1 < len(cmd) && cmd[i+1] != ' ' && cmd[i+1] != '\t' {
				return nil, false
			}
			inWord = true
		case strings.IndexByte(plain, c) >= 0:
			word.WriteByte(c)
			inWord = true
		default:
			return nil, false
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, true
}

// hasShellMetachars returns true when cmd contains any character that
// could break out of the single-command interpretation: chaining,
// piping, redirection, command/variable substitution, subshells, or
// newlines.
func hasShellMetachars(cmd string) bool {
	if strings.ContainsAny(cmd, ";|&<>`\n\r()") {
		return true
	}
	if strings.Contains(cmd, "$(") || strings.Contains(cmd, "${") {
		return true
	}
	return false
}
