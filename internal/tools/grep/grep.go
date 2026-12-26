// Package grep implements the `grep` tool: search for a pattern across a
// file, directory, or glob and return matching lines with surrounding
// context. Pairs with read(offset, limit) — grep finds the line number,
// read fetches the precise range — so the model never has to slurp an
// entire file just to locate a symbol.
package grep

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/tools"
)

var schemaBytes = []byte(`{
  "type": "object",
  "properties": {
    "pattern":       {"type": "string",  "description": "Regular expression to search for. Use fixed=true for a literal string match."},
    "path":          {"type": "string",  "description": "File path, directory (searched recursively), or glob (e.g. 'internal/**/*.go'). Relative paths are resolved from the working directory."},
    "include":       {"type": "string",  "description": "Only search files whose name, or whose path, matches this glob (e.g. '*.go', '*_test.go'). Applied after path expansion. '**' is not supported here — express deep paths with the path argument instead. Use this instead of a shell --include flag."},
    "invert":        {"type": "boolean", "description": "Return lines that do NOT match, like grep -v. Combine with count_only to count non-matching lines."},
    "files_only":    {"type": "boolean", "description": "Return only the paths of files containing at least one match (grep -l). Mutually exclusive with count_only."},
    "count_only":    {"type": "boolean", "description": "Return one count per file plus a true total (grep -c). The count is NOT capped by max_matches — this is the argument to reach for when the question is 'how many', which paging matches can never answer. Mutually exclusive with files_only."},
    "context_lines": {"type": "integer", "description": "Lines of context before and after each match. Default 3, max 10.", "minimum": 0, "maximum": 10},
    "before":        {"type": "integer", "description": "Context lines before each match; overrides context_lines for that side. Use with after for an asymmetric window.", "minimum": 0, "maximum": 10},
    "after":         {"type": "integer", "description": "Context lines after each match; overrides context_lines for that side.", "minimum": 0, "maximum": 10},
    "fixed":         {"type": "boolean", "description": "Treat pattern as a literal string, not a regex. Default false."},
    "ignore_case":   {"type": "boolean", "description": "Case-insensitive matching. Default false."},
    "max_matches":   {"type": "integer", "description": "Stop after this many matches. Default 20, max 200. Increase only when a broad pattern returns too few results. Ignored by count_only.", "minimum": 1, "maximum": 200}
  },
  "required": ["pattern", "path"],
  "additionalProperties": false
}`)

const description = "Search for a regex (or literal string) across a file, directory, or glob. Returns matching lines with surrounding context and line numbers. Dot-prefixed (hidden) entries are skipped when walking a directory — name a hidden path explicitly to search inside it. Use this to locate a symbol or pattern, then follow up with read(offset, limit) to extract the precise range — avoids reading entire files into context. Reach for this BEFORE bash grep/rg: `include` covers --include, `invert` covers -v, `files_only` covers -l, and `count_only` covers -c — including the aggregate questions (how many matches, which files) that paging max_matches can never answer exactly, because the count is not capped."

// Args is the decoded argument struct.
// ContextLines is a pointer so we can distinguish "not provided" (nil → use
// default 3) from "explicitly 0" (pointer to 0 → no context lines shown).
type Args struct {
	Pattern      string `json:"pattern"`
	Path         string `json:"path"`
	Include      string `json:"include,omitempty"`
	Invert       bool   `json:"invert,omitempty"`
	FilesOnly    bool   `json:"files_only,omitempty"`
	CountOnly    bool   `json:"count_only,omitempty"`
	ContextLines *int   `json:"context_lines,omitempty"`
	Before       *int   `json:"before,omitempty"`
	After        *int   `json:"after,omitempty"`
	Fixed        bool   `json:"fixed,omitempty"`
	IgnoreCase   bool   `json:"ignore_case,omitempty"`
	MaxMatches   int    `json:"max_matches,omitempty"`
}

// validFields is the strict-decode whitelist AND the field list the
// missing-field errors advertise. One slice so the two can never drift.
var validFields = []string{
	"pattern", "path", "include", "invert", "files_only", "count_only",
	"context_lines", "before", "after", "fixed", "ignore_case", "max_matches",
}

const (
	defaultContextLines = 3
	defaultMaxMatches   = 20
	maxAllowedMatches   = 200
	maxFileSizeBytes    = 2 * 1024 * 1024 // 2 MiB — skip binary/generated blobs

	// maxOutputBytes is the hard upper bound on the formatted grep
	// result string returned to the model. Picked so two back-to-back
	// greps cost ≤ ~8K tokens — well inside the 128K context window
	// even on top of a verbose transcript. PRD: see CLAUDE.md "Token
	// & prefix-cache constraints" §2 — tool output limits MUST be
	// enforced inside the tool itself.
	//
	// Why this matters: a broad pattern like `grep -r "llm"` against a
	// large codebase can return 20 matches × ~7 lines × variable line
	// length and easily exceed 50 KiB. Two such calls fill the model's
	// context, leaving zero room for /compact to recover. Hard cap
	// here is the safety belt for that failure mode.
	maxOutputBytes = 16 * 1024

	// maxLineChars truncates single matched lines that are absurdly
	// long (minified JS, generated TypeScript, multi-MB JSON declared
	// on one line). Without this a single match can blow the per-
	// output cap on its own.
	maxLineChars = 240
)

// Tool is the grep tool implementation.
type Tool struct{ policy *permission.Policy }

// New returns a grep tool. The policy anchors relative paths and gates
// searches outside the working directory, exactly as it does for read.
func New(p *permission.Policy) Tool { return Tool{policy: p} }

func (Tool) Name() string            { return "grep" }
func (Tool) Description() string     { return description }
func (Tool) Schema() json.RawMessage { return schemaBytes }
func (Tool) ReadOnly() bool          { return true }

func (t Tool) Execute(_ context.Context, raw json.RawMessage) (string, error) {
	var a Args
	if err := tools.UnmarshalStrict("grep", raw, &a, validFields...); err != nil {
		return "", err
	}
	if a.Pattern == "" {
		return "", tools.MissingField("grep", "pattern", raw, validFields...)
	}
	if a.Path == "" {
		return "", tools.MissingField("grep", "path", raw, validFields...)
	}
	if a.FilesOnly && a.CountOnly {
		return "", fmt.Errorf("grep: files_only and count_only are mutually exclusive (files_only lists paths, count_only counts matches)")
	}

	// Symmetric context comes from context_lines; before/after override
	// one side each. Both are optional so the common call never mentions
	// them.
	before, after := defaultContextLines, defaultContextLines
	if a.ContextLines != nil {
		before = max(*a.ContextLines, 0)
		after = before
	}
	if a.Before != nil {
		before = max(*a.Before, 0)
	}
	if a.After != nil {
		after = max(*a.After, 0)
	}

	if a.MaxMatches <= 0 {
		a.MaxMatches = defaultMaxMatches
	}
	if a.MaxMatches > maxAllowedMatches {
		a.MaxMatches = maxAllowedMatches
	}

	pat := a.Pattern
	if a.Fixed {
		pat = regexp.QuoteMeta(pat)
	}
	if a.IgnoreCase {
		pat = "(?i)" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return "", fmt.Errorf("grep: invalid pattern %q: %w", a.Pattern, err)
	}

	// The gate runs inside: a refusal must come before anything on disk is
	// looked at, and must reach the model as read's refusal does.
	files, skipped, err := t.expandPath(a.Path)
	if errors.Is(err, permission.ErrDenied) {
		return "", err
	}
	if err != nil {
		return "", fmt.Errorf("grep: %w", err)
	}
	if a.Include != "" {
		files = filterInclude(files, a.Include)
	}
	note := ""
	if skipped > 0 {
		note = fmt.Sprintf("\n(%d path(s) not searched: they lead outside the working directory)\n", skipped)
	}

	// count_only answers "how many" exactly. It deliberately does NOT
	// honour max_matches: the whole point is that a capped count is a
	// wrong count, and max_matches' cap notice reports the TRUNCATED
	// number (see eval/cases/grep-refine-not-flood). The output is one
	// line per file, so the budget is bounded by the file row cap below,
	// not by match count.
	if a.CountOnly {
		return t.countResults(a.Pattern, a.Path, files, re, a.Invert) + note, nil
	}

	// files_only is grep -l: "which files contain at least one match".
	// It must NOT be capped by max_matches (that is a MATCH budget; a
	// file with three hits would eat three slots before the next file is
	// even opened). Its own bound is maxAllowedMatches FILES, which keeps
	// the row count and the byte size bounded for the same reason
	// count_only bounds its breakdown.
	if a.FilesOnly {
		return t.filesOnlyResults(a.Pattern, a.Path, files, re, a.Invert) + note, nil
	}

	var (
		results   []fileResult
		totalHits int
		capped    bool
	)

	for _, f := range files {
		if totalHits >= a.MaxMatches {
			capped = true
			break
		}
		blocks, err := searchFile(t.policy.Resolve(f), re, before, after, a.MaxMatches-totalHits, a.Invert)
		if err != nil || len(blocks) == 0 {
			continue
		}
		totalHits += countHits(blocks)
		results = append(results, fileResult{path: f, matches: blocks})
	}
	// A single file can exhaust the quota without triggering the loop-top
	// check. Catch it here so the LLM always gets a "capped" notice when
	// results were cut short.
	if totalHits >= a.MaxMatches {
		capped = true
	}

	if totalHits == 0 {
		return fmt.Sprintf("grep: %q — no matches in %s\n", a.Pattern, a.Path) + note, nil
	}

	out := formatResults(a.Pattern, results, totalHits, capped)
	// Final safety belt: even with match capping + per-line truncation,
	// the formatted output can still exceed budget when every match
	// has the maximum context window AND many files contribute. Trim
	// to maxOutputBytes here so two greps never fill the context.
	return truncateOutput(out, maxOutputBytes-len(note)) + note, nil
}

// maxCountRows bounds the per-file rows in count_only output. The TOTAL
// is always exact; only the breakdown is capped, sorted desc so the
// biggest contributors survive. Without this a count over a big tree
// would silently lose its tail to the byte clamp — and a truncated list
// of counts reads as a complete one.
const maxCountRows = 40

// countResults renders grep -c: exact total plus per-file counts. A file
// with zero matches is omitted (grep -c prints it; we do not, because the
// model asking "how many" does not need 3,000 zero rows).
func (t Tool) countResults(pattern, path string, files []string, re *regexp.Regexp, invert bool) string {
	type row struct {
		path string
		n    int
	}
	var (
		rows  []row
		total int
	)
	for _, f := range files {
		n, err := countFileHits(t.policy.Resolve(f), re, invert)
		if err != nil || n == 0 {
			continue
		}
		total += n
		rows = append(rows, row{f, n})
	}
	if total == 0 {
		return fmt.Sprintf("grep: %q — no matches in %s\n", pattern, path)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].n != rows[j].n {
			return rows[i].n > rows[j].n
		}
		return rows[i].path < rows[j].path
	})

	var sb strings.Builder
	fmt.Fprintf(&sb, "grep: %q — %d match(es) across %d file(s)\n", pattern, total, len(rows))
	shown := len(rows)
	if shown > maxCountRows {
		shown = maxCountRows
	}
	for _, r := range rows[:shown] {
		fmt.Fprintf(&sb, "%7d  %s\n", r.n, r.path)
	}
	if len(rows) > shown {
		fmt.Fprintf(&sb, "… %d more file(s) with matches not listed (total above is exact) …\n", len(rows)-shown)
	}
	return sb.String()
}

// countFileHits returns how many lines in path satisfy the pattern —
// the exact number, uncapped. Same file guards as searchFile (size,
// binary) so a count never disagrees with a listing about what counts as
// a readable file.
func countFileHits(path string, re *regexp.Regexp, invert bool) (int, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if info.Size() > maxFileSizeBytes {
		return 0, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if isBinary(data) {
		return 0, nil
	}
	n := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		if re.MatchString(line) != invert {
			n++
		}
	}
	return n, nil
}

// filesOnlyResults renders grep -l: just the paths, uncapped by
// max_matches (see the call site). Capped at maxAllowedMatches files so
// a search over a huge tree still fits the byte budget; the notice says
// how many were left out so a truncated list never reads as complete.
func (t Tool) filesOnlyResults(pattern, path string, files []string, re *regexp.Regexp, invert bool) string {
	var hits []string
	for _, f := range files {
		n, err := countFileHits(t.policy.Resolve(f), re, invert)
		if err != nil || n == 0 {
			continue
		}
		hits = append(hits, f)
	}
	if len(hits) == 0 {
		return fmt.Sprintf("grep: %q — no matches in %s\n", pattern, path)
	}
	var sb strings.Builder
	fileWord := "file"
	if len(hits) != 1 {
		fileWord = "files"
	}
	shown := len(hits)
	if shown > maxAllowedMatches {
		shown = maxAllowedMatches
	}
	fmt.Fprintf(&sb, "grep: %q — %d %s contain matches\n", pattern, len(hits), fileWord)
	for _, h := range hits[:shown] {
		sb.WriteString(h)
		sb.WriteByte('\n')
	}
	if len(hits) > shown {
		fmt.Fprintf(&sb, "… %d more file(s) not listed (refine path/include to narrow) …\n", len(hits)-shown)
	}
	return sb.String()
}

// filterInclude keeps files whose base name OR path matches the glob.
// `**` is accepted and stripped so `**/*.go` behaves as `*.go` — the
// docs say to express deep paths with `path` instead, but silently
// returning zero matches for the documented-as-unsupported form would be
// a trap.
func filterInclude(files []string, include string) []string {
	glob := strings.TrimPrefix(include, "**/")
	glob = strings.TrimPrefix(glob, "./")
	if glob == "" {
		return files
	}
	out := files[:0:0]
	for _, f := range files {
		if ok, _ := filepath.Match(glob, filepath.Base(f)); ok {
			out = append(out, f)
			continue
		}
		// Nested globs like `internal/*/*.go` match the whole path.
		if ok, _ := filepath.Match(glob, filepath.ToSlash(f)); ok {
			out = append(out, f)
		}
	}
	return out
}

// truncateOutput trims out to fit limit bytes and replaces the tail
// with a human-readable notice telling the model exactly how to refine
// the call. Cuts on a line boundary so the last visible match isn't a
// half-line that confuses the LLM.
func truncateOutput(out string, limit int) string {
	if len(out) <= limit {
		return out
	}
	const noticeTemplate = "\n... (grep output truncated at %d KiB to protect context budget; %d KiB of additional matches were dropped — refine the `pattern` (more specific regex) or `path` (narrower scope) to see the rest)\n"
	// Reserve headroom for the notice so the final length stays ≤ budget.
	headroom := len(fmt.Sprintf(noticeTemplate, maxOutputBytes/1024, 9999)) + 8
	cut := max(limit-headroom, 0)
	// Back up to the previous newline so we don't slice a line in half.
	if nl := strings.LastIndex(out[:cut], "\n"); nl >= 0 {
		cut = nl + 1
	}
	dropped := (len(out) - cut + 1023) / 1024
	return out[:cut] + fmt.Sprintf(noticeTemplate, maxOutputBytes/1024, dropped)
}

// fileResult holds all matched blocks for a single file.
type fileResult struct {
	path    string
	matches []matchBlock
}

// matchBlock is a run of lines that should be printed together:
// [start..end] inclusive, with matchLines marking which are actual hits.
type matchBlock struct {
	start      int // 1-based
	lines      []string
	matchLines map[int]bool // 1-based absolute line numbers that matched
}

func searchFile(path string, re *regexp.Regexp, before, after, maxHits int, invert bool) ([]matchBlock, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxFileSizeBytes {
		return nil, nil // silently skip large / binary files
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if isBinary(data) {
		return nil, nil
	}

	fileLines := strings.Split(string(data), "\n")
	// Remove trailing empty element caused by a final newline.
	if len(fileLines) > 0 && fileLines[len(fileLines)-1] == "" {
		fileLines = fileLines[:len(fileLines)-1]
	}

	// Collect 1-based line numbers of matches. invert flips the
	// predicate — the same loop serves grep -v with no second pass.
	var hitLines []int
	for i, line := range fileLines {
		if re.MatchString(line) != invert {
			hitLines = append(hitLines, i+1)
			if len(hitLines) >= maxHits {
				break
			}
		}
	}
	if len(hitLines) == 0 {
		return nil, nil
	}

	// Merge nearby hits into contiguous blocks to avoid redundant context.
	type interval struct{ lo, hi int }
	var intervals []interval
	for _, ln := range hitLines {
		lo := max1(1, ln-before)
		hi := min1(len(fileLines), ln+after)
		if len(intervals) > 0 && lo <= intervals[len(intervals)-1].hi+1 {
			intervals[len(intervals)-1].hi = max1(intervals[len(intervals)-1].hi, hi)
		} else {
			intervals = append(intervals, interval{lo, hi})
		}
	}

	hitSet := make(map[int]bool, len(hitLines))
	for _, ln := range hitLines {
		hitSet[ln] = true
	}

	var blocks []matchBlock
	for _, iv := range intervals {
		b := matchBlock{
			start:      iv.lo,
			lines:      fileLines[iv.lo-1 : iv.hi],
			matchLines: hitSet,
		}
		blocks = append(blocks, b)
	}
	return blocks, nil
}

func countHits(blocks []matchBlock) int {
	seen := make(map[int]bool)
	for _, b := range blocks {
		for ln := range b.matchLines {
			seen[ln] = true
		}
	}
	return len(seen)
}

func formatResults(pattern string, results []fileResult, total int, capped bool) string {
	var sb strings.Builder

	fileWord := "file"
	if len(results) != 1 {
		fileWord = "files"
	}
	capNote := ""
	if capped {
		capNote = " (capped — refine the pattern or path to see more)"
	}
	fmt.Fprintf(&sb, "grep: %q — %d match(es) across %d %s%s\n",
		pattern, total, len(results), fileWord, capNote)

	for _, r := range results {
		fmt.Fprintf(&sb, "\n%s\n", r.path)
		prevEnd := -1
		for _, b := range r.matches {
			if prevEnd >= 0 && b.start > prevEnd+1 {
				sb.WriteString("  ---\n")
			}
			for i, line := range b.lines {
				absLine := b.start + i
				display := truncateLine(line)
				if b.matchLines[absLine] {
					fmt.Fprintf(&sb, "> %5d  %s\n", absLine, display)
				} else {
					fmt.Fprintf(&sb, "  %5d  %s\n", absLine, display)
				}
			}
			prevEnd = b.start + len(b.lines) - 1
		}
	}
	return sb.String()
}

// expandPath gates a path argument and resolves it into a sorted list of
// regular files. Supports: exact file, directory (recursive walk), and
// globs including **.
//
// Files are spelled the way the caller spelled the path (relative in,
// relative out); policy.Resolve turns a spelling back into the path to
// open. skipped counts the paths left out because they lead outside what
// the policy allows, almost always through a symlink.
func (t Tool) expandPath(raw string) (files []string, skipped int, err error) {
	clean := filepath.Clean(raw)
	before, after, doubleStar := strings.Cut(raw, "**")
	base, rest := splitGlob(clean)
	if doubleStar {
		base = filepath.Clean(before)
	}

	// A glob is checked at the directory it starts from, before it is
	// expanded: that is the narrowest path known to cover every match.
	scope, err := t.policy.CheckReadTree(t.policy.Resolve(base))
	if err != nil {
		return nil, 0, err
	}

	// Allows before Stat: the literal spelling of a pattern can lie outside
	// its base ("x/**/../../../etc"), and must not reveal what exists there.
	full := t.policy.Resolve(clean)
	if !scope.Allows(full) {
		return nil, 1, nil
	}
	if info, err := os.Stat(full); err == nil {
		if info.IsDir() {
			return t.walk(scope, clean, "")
		}
		return []string{clean}, 0, nil
	}

	// Not found as-is — treat as glob.
	if !containsGlob(raw) {
		return nil, 0, fmt.Errorf("no such file or directory: %s", raw)
	}

	if doubleStar {
		// Strip a leading separator via TrimPrefix, never after[0]: a pattern
		// that ENDS in ** (e.g. "internal/**") leaves an empty suffix, and
		// indexing it panicked — in-process, with no recover, so it crashed
		// the whole host.
		suffix := strings.TrimPrefix(strings.TrimPrefix(after, "/"), string(filepath.Separator))
		return t.walk(scope, base, suffix)
	}

	// Match below base rather than on the absolute pattern: a project whose
	// own path contains [ or * must not have it read as a glob.
	dir := t.policy.Resolve(base)
	matches, err := fs.Glob(scopedDir{os.DirFS(dir), dir, scope, &skipped}, filepath.ToSlash(rest))
	if err != nil {
		return nil, 0, err
	}
	for _, m := range matches {
		show := filepath.Join(base, filepath.FromSlash(m))
		full := t.policy.Resolve(show)
		// scopedDir allowed the directory it was listed from, so only a match
		// that is itself a link can lead elsewhere.
		fi, err := os.Lstat(full)
		if err == nil && !fi.Mode().IsRegular() {
			if !scope.Allows(full) {
				skipped++
				continue
			}
			fi, err = os.Stat(full)
		}
		if err == nil && !fi.IsDir() {
			files = append(files, show)
		}
	}
	sort.Strings(files)
	return files, skipped, nil
}

// scopedDir is the tree fs.Glob matches in. It refuses to list a directory
// the scope does not allow: filtering the matches afterwards would hide the
// files, but whether anything was filtered would still tell a pattern like
// "link*/a*" which names exist on the other side of the link.
type scopedDir struct {
	fs.FS
	root    string
	scope   permission.ReadScope
	skipped *int
}

func (d scopedDir) ReadDir(name string) ([]fs.DirEntry, error) {
	full := filepath.Join(d.root, filepath.FromSlash(name))
	if !d.scope.Allows(full) {
		// Glob also tries to list the plain files a "*" matched.
		if fi, err := os.Stat(full); err == nil && fi.IsDir() {
			*d.skipped++
		}
		return nil, fs.ErrPermission
	}
	return fs.ReadDir(d.FS, name)
}

// splitGlob cuts a cleaned pattern at the last separator before its first
// metacharacter, so rest holds the whole glob and base none of it.
// Cleaning has already moved every ".." to the front, i.e. into base.
func splitGlob(clean string) (base, rest string) {
	meta := "*?["
	if filepath.Separator != '\\' {
		meta += `\` // an escape, not a separator
	}
	i := strings.IndexAny(clean, meta)
	if i < 0 {
		return clean, ""
	}
	dir, _ := filepath.Split(clean[:i])
	return filepath.Clean(dir), clean[len(dir):]
}

// walkSkip reports whether a walked entry should be filtered out as hidden.
// Dot-prefixed entries are skipped — EXCEPT the walk ROOT itself. WalkDir hands
// the root back with its literal name, so for `grep .` the root's Name() IS
// ".", and a naive hidden check SkipDir'd the whole walk: every search of the
// working directory returned "no matches" with no error. The root is always an
// explicit user choice (`grep .github` means "search .github"), while hidden
// CHILDREN stay filtered so a `.` root still doesn't descend into .git.
func walkSkip(path, root string, d os.DirEntry) bool {
	if path == root {
		return false
	}
	return strings.HasPrefix(d.Name(), ".")
}

// walk lists the files below dir. A non-empty suffix is the part of a
// pattern after "**": a glob for the file's name or its path below dir.
func (t Tool) walk(scope permission.ReadScope, dir, suffix string) (files []string, skipped int, err error) {
	root := t.policy.Resolve(dir)
	// WalkDir does not enter a root that is itself a symlink, and a project
	// opened through one has exactly that as its working directory.
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if walkSkip(path, root, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		if suffix != "" {
			byName, _ := filepath.Match(suffix, filepath.Base(rel))
			byPath, _ := filepath.Match(suffix, rel)
			if !byName && !byPath {
				return nil
			}
		}
		// WalkDir never descends through a symlink, so a regular file here is
		// inside root. Anything else may point elsewhere.
		show := filepath.Join(dir, rel)
		if !d.Type().IsRegular() && !scope.Allows(path) {
			skipped++
			return nil
		}
		files = append(files, show)
		return nil
	})
	sort.Strings(files)
	return files, skipped, err
}

func containsGlob(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

func isBinary(data []byte) bool {
	check := data
	if len(check) > 512 {
		check = check[:512]
	}
	return bytes.IndexByte(check, 0) >= 0
}

// truncateLine clips a single source line to maxLineChars when it
// would otherwise blow the output budget on its own (minified JS,
// generated declarations, multi-MB JSON-on-one-line). Rune-aware so
// CJK / UTF-8 source doesn't get cut mid-codepoint. Returns the line
// unchanged when it fits.
func truncateLine(s string) string {
	// Fast path: ASCII check. Most source lines are ASCII; counting
	// bytes is enough.
	if len(s) <= maxLineChars {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLineChars {
		return s
	}
	return string(runes[:maxLineChars]) + " …(truncated)"
}

func max1(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min1(a, b int) int {
	if a < b {
		return a
	}
	return b
}
