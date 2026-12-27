package git

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Argument rules. The subcommand whitelist alone does not make a call
// read-only: options decide what `branch`, `tag`, `reflog` and `ls-remote` do,
// and a few options make even `diff` or `blame` leave the project. This tool
// runs unasked in every mode, so whatever gets through here is ungated.
//
// git accepts any unambiguous abbreviation of a long option ("--forc"), so a
// refusal must match abbreviations too, and an allowlist must demand the full
// spelling.

// blockedLong and blockedShort are refused for every subcommand: they write
// files, run programs, point git elsewhere or change refs.
var blockedLong = []string{
	"--git-dir", "--work-tree", "--exec-path", "--exec",
	"--upload-pack", "--receive-pack", "--output",
	"--delete", "--force", "--prune", "--help",
}

var blockedShort = []string{"-c", "-C", "-o", "-d", "-D", "-f"}

// blockedFor adds options that read a file from anywhere, which the `read`
// tool would have to ask about. fileFlags are their short forms: the first
// letter takes the file, and either letter ends a cluster of short options,
// because the rest of the argument is its value.
var (
	blockedFor = map[string][]string{
		"blame":    {"--contents", "--ignore-revs-file"},
		"ls-files": {"--exclude-from"},
	}
	fileFlags = map[string]string{"blame": "SL", "ls-files": "Xx"}
)

// notAbbreviations are options in their own right that happen to begin like a
// refused one.
var notAbbreviations = []string{"--ignore-rev", "--exclude"}

// optionRule is a complete option allowlist, for subcommands that can do more
// than read. long maps each option to whether it consumes the next argument.
type optionRule struct {
	short string
	long  map[string]bool
}

var refFilters = map[string]bool{
	"--list": false, "--ignore-case": false, "--omit-empty": false,
	"--color": false, "--no-color": false, "--column": false, "--no-column": false,
	"--sort": true, "--format": true, "--points-at": true,
	"--contains": true, "--no-contains": true, "--merged": true, "--no-merged": true,
}

var allowedOptions = map[string]optionRule{
	"branch": {short: "arvli", long: with(refFilters,
		"--all", "--remotes", "--verbose", "--abbrev", "--no-abbrev")},
	"tag": {short: "lin0123456789", long: refFilters},
	"ls-remote": {short: "hbtq", long: map[string]bool{
		"--heads": false, "--branches": false, "--tags": false, "--refs": false,
		"--symref": false, "--quiet": false, "--get-url": false, "--exit-code": false,
		"--sort": true,
	}},
}

func with(base map[string]bool, flags ...string) map[string]bool {
	out := make(map[string]bool, len(base)+len(flags))
	for k, v := range base {
		out[k] = v
	}
	for _, f := range flags {
		out[f] = false
	}
	return out
}

// prepareArgs checks the caller's args and returns the ones to run, with the
// list form of `branch`, `tag` and `reflog` spelled out so that git itself
// rejects anything that would change a ref.
func prepareArgs(sub string, args []string) ([]string, error) {
	for _, a := range args {
		if blocked(sub, a) {
			return nil, fmt.Errorf("arg %q is not allowed for read-only git access. For mutating operations use bash", a)
		}
	}

	// The one listing that --list does not combine with. Only on its own: as
	// the value of another option it would switch the protection off.
	if sub == "branch" && len(args) == 1 && args[0] == "--show-current" {
		return args, nil
	}

	var positional []string
	if rule, ok := allowedOptions[sub]; ok {
		var err error
		if positional, err = rule.check(sub, args); err != nil {
			return nil, err
		}
	}

	switch sub {
	case "branch", "tag":
		if len(positional) > 0 && !selectsRefs(args) {
			return nil, fmt.Errorf("`git %s %s` would create a %s, which is not allowed for read-only git access. To list matching names add --list; to create one use bash", sub, positional[0], sub)
		}
		return append([]string{"--list"}, args...), nil

	case "reflog":
		if len(args) > 0 {
			switch args[0] {
			case "show", "exists", "list":
				return args, nil
			case "expire", "delete", "drop", "write", "migrate":
				return nil, fmt.Errorf("`git reflog %s` is not allowed for read-only git access: it changes history that cannot be recovered. Use bash", args[0])
			}
		}
		return append([]string{"show"}, args...), nil

	case "ls-remote":
		// The first one is the remote; the rest are patterns for ref names.
		if len(positional) > 0 {
			if err := checkRemote(positional[0]); err != nil {
				return nil, err
			}
		}

	case "diff":
		// Inside one repository diff shows only what git tracks. But with
		// --no-index, or unasked when a path lies outside the repository, it
		// is a plain comparison that prints any two files.
		outside := outsideRepo
		if slices.ContainsFunc(args, comparesPlainFiles) {
			outside = outsideProject
		}
		for _, a := range args {
			if a != devNull && outside(a) {
				return nil, fmt.Errorf("%q is outside the project directory, so comparing it is not allowed here. Use read for files outside the project; if this is a search string, attach it to its option (-S%s)", a, a)
			}
		}
	}
	return args, nil
}

// blocked reports whether arg is a refused option, in full, abbreviated, or
// with a value attached.
func blocked(sub, arg string) bool {
	if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
		return false
	}
	if !strings.HasPrefix(arg, "--") {
		letters := fileFlags[sub]
		i := strings.IndexAny(arg, letters)
		return slices.Contains(blockedShort, arg) || i > 0 && arg[i] == letters[0]
	}
	name, _, _ := strings.Cut(arg, "=")
	if slices.Contains(notAbbreviations, name) {
		return false
	}
	isPrefix := func(option string) bool { return strings.HasPrefix(option, name) }
	return slices.ContainsFunc(blockedLong, isPrefix) || slices.ContainsFunc(blockedFor[sub], isPrefix)
}

// check validates args against the allowlist and returns the positional ones.
func (r optionRule) check(sub string, args []string) ([]string, error) {
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(positional, args[i+1:]...), nil
		}
		if !strings.HasPrefix(a, "-") {
			positional = append(positional, a)
			continue
		}
		if !strings.HasPrefix(a, "--") {
			if len(a) > 1 && strings.Trim(a[1:], r.short) == "" {
				continue
			}
			return nil, r.refuse(sub, a)
		}
		name, _, attached := strings.Cut(a, "=")
		takesNext, ok := r.long[name]
		if !ok {
			return nil, r.refuse(sub, a)
		}
		if takesNext && !attached {
			i++
		}
	}
	return positional, nil
}

func (r optionRule) refuse(sub, arg string) error {
	names := make([]string, 0, len(r.long))
	for n := range r.long {
		names = append(names, n)
	}
	slices.Sort(names)
	return fmt.Errorf("arg %q is not allowed for read-only `git %s`. Allowed: %s. For anything else use bash", arg, sub, strings.Join(names, " "))
}

// selectsRefs reports whether args already ask for a listing, so a bare name
// is a pattern and not a ref to create.
func selectsRefs(args []string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		name, _, _ := strings.Cut(a, "=")
		switch name {
		case "--list", "--contains", "--no-contains", "--merged", "--no-merged", "--points-at":
			return true
		}
		return strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsAny(a, "ln")
	})
}

// checkRemote accepts a configured remote's name or a network address. Any other
// scheme, and the "<name>::" form, makes git run a program called
// git-remote-<name>. A local path makes it work in that folder, with whatever
// config lies there.
func checkRemote(repo string) error {
	scheme, _, isURL := strings.Cut(repo, "://")
	if isURL && slices.Contains([]string{"https", "http", "ssh", "git"}, scheme) {
		return nil
	}
	if isURL || strings.Contains(repo, "::") || isLocalPath(repo) {
		return fmt.Errorf("remote %q is not allowed for read-only git access: use a configured remote's name or an https, http, ssh or git URL. For a local repository use bash", repo)
	}
	return nil
}

func isLocalPath(repo string) bool {
	if repo == "" || strings.ContainsAny(repo[:1], `./\~`) || filepath.VolumeName(repo) != "" {
		return true
	}
	// git tries these endings itself.
	for _, ending := range []string{"", ".git", ".bundle"} {
		if _, err := os.Stat(repo + ending); err == nil {
			return true
		}
	}
	return false
}

const devNull = "/dev/null" // git's spelling on every platform

func comparesPlainFiles(arg string) bool {
	return arg == devNull || len(arg) > 2 && strings.HasPrefix("--no-index", arg)
}

// outsideProject reports whether arg, read as a path, leads out of the working
// directory.
func outsideProject(arg string) bool {
	cwd, err := os.Getwd()
	return err != nil || leadsOutOf(cwd, cwd, arg)
}

// outsideRepo is the same for the repository around the working directory,
// which reaches further when seek was started in a subfolder.
func outsideRepo(arg string) bool {
	cwd, err := os.Getwd()
	if err != nil {
		return true
	}
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return leadsOutOf(dir, cwd, arg)
		}
		if dir == filepath.Dir(dir) {
			return leadsOutOf(cwd, cwd, arg)
		}
	}
}

// leadsOutOf resolves arg from cwd, following symlinks the way the OS would
// when git opens it, and reports whether it ends up outside root. Arguments
// that are not paths (revisions, options) stay inside by this rule.
func leadsOutOf(root, cwd, arg string) bool {
	if arg == "" {
		return false
	}
	path := arg
	if !filepath.IsAbs(arg) && !os.IsPathSeparator(arg[0]) && filepath.VolumeName(arg) == "" {
		// Not filepath.Join: it would drop "link/.." before the link is followed.
		path = cwd + string(filepath.Separator) + arg
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return true
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return !within(realRoot, resolved)
	}
	return !within(root, path) && !within(realRoot, path)
}

func within(root, path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, abs)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// inBareRepo reports whether the working directory itself looks like a
// repository, so that git could take it for one and obey the config file in it.
// A normal .git folder is protected (internal/permission gates writes to it);
// loose files in the project are not, and git config can name programs to run.
func inBareRepo() bool {
	exists := func(name string) bool { _, err := os.Stat(name); return err == nil }
	return exists("HEAD") && (exists("objects") || exists("commondir"))
}
