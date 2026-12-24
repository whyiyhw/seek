package projectmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func writeMD(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// markRepo makes dir look like a working-tree root.
func markRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, gitMarker), 0o755); err != nil {
		t.Fatal(err)
	}
}

// isolateHome pins os.UserHomeDir at a directory outside the fixture
// tree, so a dotfiles repo at the developer's real home can't change
// what these tests measure.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows's os.UserHomeDir
	return home
}

func TestLoad_FoundAtCwd(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	writeMD(t, filepath.Join(root, Filename), "# rules\n- be careful\n")
	got, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path == "" {
		t.Fatalf("expected to find AGENTS.md, got empty path")
	}
	if !strings.Contains(got.Content, "be careful") {
		t.Errorf("content = %q", got.Content)
	}
	if got.Bytes == 0 {
		t.Errorf("Bytes not set")
	}
}

func TestLoad_FoundAtProjectRoot(t *testing.T) {
	// AGENTS.md at <root> (a repo), cwd at <root>/src/pkg/sub.
	isolateHome(t)
	root := t.TempDir()
	markRepo(t, root)
	writeMD(t, filepath.Join(root, Filename), "repo rules\n")
	deep := filepath.Join(root, "src", "pkg", "sub")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Load(deep)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path == "" || !strings.Contains(got.Content, "repo rules") {
		t.Errorf("did not reach the repo root; got=%+v", got)
	}
}

func TestLoad_GitFileMarkerCounts(t *testing.T) {
	// A worktree / submodule carries `.git` as a FILE, not a dir.
	isolateHome(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, gitMarker), []byte("gitdir: /elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeMD(t, filepath.Join(root, Filename), "worktree rules\n")
	deep := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Load(deep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Content, "worktree rules") {
		t.Errorf("file-form .git not treated as a root marker; got=%+v", got)
	}
}

func TestLoad_NearestWins(t *testing.T) {
	// When both <root>/AGENTS.md and <root>/sub/AGENTS.md exist, the
	// nearer one wins — a subproject can override its parent's rules.
	isolateHome(t)
	root := t.TempDir()
	markRepo(t, root)
	writeMD(t, filepath.Join(root, Filename), "outer rules\n")
	sub := filepath.Join(root, "sub")
	writeMD(t, filepath.Join(sub, Filename), "inner rules\n")

	got, err := Load(sub)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Content, "inner rules") {
		t.Errorf("expected inner to win, got %q", got.Content)
	}
	if strings.Contains(got.Content, "outer rules") {
		t.Errorf("outer leaked through: %q", got.Content)
	}
}

func TestLoad_DoesNotAscendPastRepoRoot(t *testing.T) {
	// A parent directory's AGENTS.md belongs to whatever lives there; a
	// repo nested beside it must not inherit those rules.
	isolateHome(t)
	parent := t.TempDir()
	writeMD(t, filepath.Join(parent, Filename), "parent-of-repo rules\n")
	repo := filepath.Join(parent, "repo")
	markRepo(t, repo)
	deep := filepath.Join(repo, "src")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Load(deep)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "" || got.Skipped != "" {
		t.Errorf("walk escaped the repo root: got %+v", got)
	}
}

func TestLoad_NoRepoMarkerKeepsDocumentedWalk(t *testing.T) {
	// A plain non-git tree keeps the documented rule: nearest file
	// within five levels. The repo boundary only ever NARROWS the walk.
	isolateHome(t)
	parent := t.TempDir()
	writeMD(t, filepath.Join(parent, Filename), "parent rules\n")
	child := filepath.Join(parent, "notes")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Load(child)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Content, "parent rules") {
		t.Errorf("non-git tree lost its parent file; got=%+v", got)
	}
}

func TestLoad_HomeStopsWalkInNonGitTree(t *testing.T) {
	// The hole the home stop closes: a non-git tree below ~ used to
	// reach ~/AGENTS.md through the five-level walk.
	home := isolateHome(t)
	homeMD := filepath.Join(home, Filename)
	writeMD(t, homeMD, "global rules\n")
	deep := filepath.Join(home, "notes", "sub")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Load(deep)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "" || got.Content != "" {
		t.Fatalf("home file injected through a non-git tree: %+v", got)
	}
	if got.Skipped != homeMD {
		t.Errorf("Skipped = %q, want %q (the caller's spelling)", got.Skipped, homeMD)
	}
}

func TestLoad_HomeFileIsCwdsOwnWhenYouSitInHome(t *testing.T) {
	// "Never climb INTO home" is the rule, so running in home is not
	// climbing: ~/AGENTS.md is this cwd's own file and reads normally.
	// What is forbidden is reaching it from BELOW (the next test).
	home := isolateHome(t)
	markRepo(t, home)
	homeMD := filepath.Join(home, Filename)
	writeMD(t, homeMD, "home rules\n")

	got, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path == "" || !strings.Contains(got.Content, "home rules") {
		t.Errorf("cwd's own file lost when running in home: %+v", got)
	}
	if got.Skipped != "" {
		t.Errorf("nothing to report when the file was read: %q", got.Skipped)
	}
}

func TestLoad_HomeFileIsNotReportedWhenAbsent(t *testing.T) {
	// Nothing to announce when there is no file — the wiring layer
	// prints Skipped verbatim.
	home := isolateHome(t)
	got, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if got.Skipped != "" || got.Path != "" {
		t.Errorf("expected an empty result, got %+v", got)
	}
}

func TestLoad_HomeRepoDoesNotLeakIntoSubdirs(t *testing.T) {
	// A dotfiles repo at ~ must not behave like a project root for
	// directories underneath it — otherwise ~/AGENTS.md is a global
	// instruction file again, just laundered through `.git`. The refusal
	// is reported so the wiring layer can point at soul.md.
	home := isolateHome(t)
	markRepo(t, home)
	homeMD := filepath.Join(home, Filename)
	writeMD(t, homeMD, "global rules\n")
	work := filepath.Join(home, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Load(work)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "" || got.Content != "" {
		t.Errorf("home file injected from a subdirectory: %+v", got)
	}
	if got.Skipped != homeMD {
		t.Errorf("Skipped = %q, want %q (the caller's spelling)", got.Skipped, homeMD)
	}
}

func TestLoad_NoneFoundReturnsEmpty(t *testing.T) {
	isolateHome(t)
	got, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "" || got.Content != "" || got.Skipped != "" {
		t.Errorf("expected empty result, got %+v", got)
	}
}

func TestLoad_AscendBounded(t *testing.T) {
	// Place AGENTS.md at the repo root, then descend deeper than
	// maxAscend. We expect Load NOT to find it — the cap exists so seek
	// doesn't pay a long fd chain from a deep working dir.
	isolateHome(t)
	root := t.TempDir()
	markRepo(t, root)
	writeMD(t, filepath.Join(root, Filename), "out of reach\n")

	deep := root
	for range maxAscend + 2 {
		deep = filepath.Join(deep, "x")
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Load(deep)
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "" {
		t.Errorf("ascend cap not enforced: found %s from depth %d", got.Path, maxAscend+2)
	}
}

func TestLoad_TruncatesOversizedFile(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	// Write maxBytes + 100 bytes of 'a' followed by a sentinel that
	// MUST not survive truncation.
	big := strings.Repeat("a", maxBytes+10) + "SENTINEL"
	writeMD(t, filepath.Join(root, Filename), big)

	got, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncate {
		t.Errorf("Truncate flag not set on oversized file")
	}
	if strings.Contains(got.Content, "SENTINEL") {
		t.Errorf("content past the cap leaked through")
	}
	if !strings.Contains(got.Content, "truncated") {
		t.Errorf("missing truncation marker: %q", got.Content[len(got.Content)-200:])
	}
}

func TestSection_EmptyForMissing(t *testing.T) {
	if got := (Result{}).Section(); got != "" {
		t.Errorf("empty Result.Section = %q, want empty string", got)
	}
}

func TestSection_EmptyForSkipped(t *testing.T) {
	if got := (Result{Skipped: "/home/u/AGENTS.md"}).Section(); got != "" {
		t.Errorf("skipped Result.Section = %q, want empty string", got)
	}
}

func TestSection_LabelsSource(t *testing.T) {
	r := Result{Content: "x", Path: "/tmp/AGENTS.md"}
	out := r.Section()
	for _, want := range []string{"# Project instructions", "/tmp/AGENTS.md", "x"} {
		if !strings.Contains(out, want) {
			t.Errorf("Section missing %q:\n%s", want, out)
		}
	}
}

func TestLoad_Truncates4ByteEmojiAtBoundary(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	// Emoji "🚀" (U+1F680) is 4 bytes in UTF-8: F0 9F 9A 80.
	// Fill to maxBytes-3, then append the emoji → total = maxBytes+1.
	body := strings.Repeat("a", maxBytes-3) + "🚀"
	writeMD(t, filepath.Join(root, Filename), body)

	got, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncate {
		t.Errorf("Truncate flag not set")
	}
	if !utf8.ValidString(got.Content) {
		t.Errorf("Content is not valid UTF-8 after truncation (raw bytes): %#v",
			[]byte(got.Content))
	}
	if strings.Contains(got.Content, "🚀") {
		t.Errorf("4-byte emoji leaked through truncation")
	}
}

func TestLoad_TruncatesMultiByteAtBoundary(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	// Fill to maxBytes-2 then append a 3-byte Chinese character "界" (U+754C).
	// Total = maxBytes+1 → triggers truncation.
	// Byte-level cut at maxBytes would split "界" into 0xE7 0x95 | 0x8C.
	body := strings.Repeat("a", maxBytes-2) + "界"
	writeMD(t, filepath.Join(root, Filename), body)

	got, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncate {
		t.Errorf("Truncate flag not set")
	}
	// The entire Content must be valid UTF-8 — no broken runes.
	if !utf8.ValidString(got.Content) {
		t.Errorf("Content is not valid UTF-8 after truncation (raw bytes): %#v",
			[]byte(got.Content))
	}
	// The multi-byte character "界" should be completely removed,
	// not partially present as garbled bytes.
	if strings.Contains(got.Content, "界") {
		t.Errorf("Multi-byte character leaked through truncation")
	}
}

func TestLoad_TruncatesExactBoundary_NoMultiByteSplit(t *testing.T) {
	isolateHome(t)
	root := t.TempDir()
	// Exactly maxBytes bytes of ASCII — no multi-byte boundary issue.
	body := strings.Repeat("x", maxBytes)
	writeMD(t, filepath.Join(root, Filename), body)

	got, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Truncate {
		t.Errorf("Truncate flag should be false for exact boundary")
	}
	if !utf8.ValidString(got.Content) {
		t.Errorf("Content is not valid UTF-8")
	}
	if len(got.Content) != maxBytes {
		t.Errorf("Content length = %d, want %d", len(got.Content), maxBytes)
	}
}
