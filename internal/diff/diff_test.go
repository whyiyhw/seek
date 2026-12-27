package diff

import (
	"strings"
	"testing"
)

func TestUnified_Identical(t *testing.T) {
	if got := Unified("abc\n", "abc\n", "f.go"); got != "" {
		t.Errorf("identical content should return empty, got %q", got)
	}
}

func TestUnified_SingleLineChange(t *testing.T) {
	old := "line1\nline2\nline3\n"
	new_ := "line1\nLINE2\nline3\n"
	out := Unified(old, new_, "f.go")

	if !strings.Contains(out, "--- a/f.go") {
		t.Error("missing old header")
	}
	if !strings.Contains(out, "+++ b/f.go") {
		t.Error("missing new header")
	}
	if !strings.Contains(out, "-line2") {
		t.Error("missing deletion marker")
	}
	if !strings.Contains(out, "+LINE2") {
		t.Error("missing insertion marker")
	}
	if !strings.Contains(out, " line1") {
		t.Error("missing context line before change")
	}
	if !strings.Contains(out, " line3") {
		t.Error("missing context line after change")
	}
}

func TestUnified_Insertion(t *testing.T) {
	old := "a\nb\nc\n"
	new_ := "a\nb\nNEW\nc\n"
	out := Unified(old, new_, "f.go")
	if !strings.Contains(out, "+NEW") {
		t.Errorf("missing inserted line: %s", out)
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			t.Errorf("unexpected deletion line in pure insertion: %q\nfull output:\n%s", line, out)
		}
	}
}

func TestUnified_Deletion(t *testing.T) {
	old := "a\nb\nc\n"
	new_ := "a\nc\n"
	out := Unified(old, new_, "f.go")
	if !strings.Contains(out, "-b") {
		t.Errorf("missing deleted line: %s", out)
	}
}

func TestUnified_HunkHeader(t *testing.T) {
	// Change on line 5 of a 10-line file — hunk should reference that region.
	lines := make([]string, 10)
	for i := range lines {
		lines[i] = strings.Repeat("x", i+1)
	}
	old := strings.Join(lines, "\n") + "\n"
	lines[4] = "CHANGED"
	new_ := strings.Join(lines, "\n") + "\n"
	out := Unified(old, new_, "f.go")
	if !strings.Contains(out, "@@") {
		t.Errorf("missing @@ hunk header: %s", out)
	}
}

func TestUnified_TwoDistantHunks(t *testing.T) {
	// Changes far apart should produce two separate hunks.
	lines := make([]string, 30)
	for i := range lines {
		lines[i] = "line"
	}
	old := strings.Join(lines, "\n") + "\n"
	lines[1] = "CHANGED_EARLY"
	lines[28] = "CHANGED_LATE"
	new_ := strings.Join(lines, "\n") + "\n"
	out := Unified(old, new_, "f.go")
	count := strings.Count(out, "@@")
	if count < 2 {
		t.Errorf("expected ≥2 @@ hunks for distant changes, got %d:\n%s", count, out)
	}
}

func TestUnified_ContextBoundary(t *testing.T) {
	// Change at line 1 — context should not produce negative line refs.
	old := "FIRST\nline2\nline3\n"
	new_ := "CHANGED\nline2\nline3\n"
	out := Unified(old, new_, "f.go")
	if !strings.Contains(out, "-FIRST") {
		t.Errorf("missing deletion: %s", out)
	}
	if !strings.Contains(out, "+CHANGED") {
		t.Errorf("missing insertion: %s", out)
	}
}

func TestUnified_NoTrailingNewline(t *testing.T) {
	// Files without trailing newline should not crash.
	old := "abc"
	new_ := "xyz"
	out := Unified(old, new_, "f.go")
	if !strings.Contains(out, "-abc") || !strings.Contains(out, "+xyz") {
		t.Errorf("unexpected output for no-trailing-newline: %s", out)
	}
}

func TestUnified_EmptyOld(t *testing.T) {
	out := Unified("", "new content\n", "f.go")
	if !strings.Contains(out, "+new content") {
		t.Errorf("expected insertion from empty: %s", out)
	}
}

func TestUnified_EmptyNew(t *testing.T) {
	out := Unified("old content\n", "", "f.go")
	if !strings.Contains(out, "-old content") {
		t.Errorf("expected deletion to empty: %s", out)
	}
}

// ---- Halves: the ACP diff block's {oldText,newText} pair ------------------

func TestHalves_ChangeSplitIntoPair(t *testing.T) {
	udiff := "--- a/f.go\n+++ b/f.go\n@@ -1,3 +1,3 @@\n keep\n-old\n+new\n"
	old, new_, ok := Halves(udiff)
	if !ok {
		t.Fatal("Halves reported no change for a real diff")
	}
	if old != "old" || new_ != "new" {
		t.Errorf("Halves = %q → %q, want \"old\" → \"new\" (headers and context dropped)", old, new_)
	}
}

func TestHalves_InsertionHasEmptyOld(t *testing.T) {
	old, new_, ok := Halves(Unified("a\n", "a\nb\n", "f.go"))
	if !ok || old != "" || new_ != "b" {
		t.Errorf("insertion → (%q, %q, %v), want (\"\", \"b\", true)", old, new_, ok)
	}
}

func TestHalves_DeletionHasEmptyNew(t *testing.T) {
	old, new_, ok := Halves(Unified("a\nb\n", "a\n", "f.go"))
	if !ok || old != "b" || new_ != "" {
		t.Errorf("deletion → (%q, %q, %v), want (\"b\", \"\", true)", old, new_, ok)
	}
}

// TestHalves_MultiHunk: every hunk's change lines accumulate, so the pair
// is the union of the edits (the client diffs the two halves itself).
func TestHalves_MultiHunk(t *testing.T) {
	var before, after strings.Builder
	for i := 0; i < 40; i++ {
		if i == 2 {
			before.WriteString("OLD-A\n")
			after.WriteString("NEW-A\n")
		} else if i == 30 {
			before.WriteString("OLD-B\n")
			after.WriteString("NEW-B\n")
		} else {
			before.WriteString("ctx\n")
			after.WriteString("ctx\n")
		}
	}
	udiff := Unified(before.String(), after.String(), "f.go")
	if strings.Count(udiff, "@@") < 2 {
		t.Fatalf("fixture must produce two hunks: %s", udiff)
	}
	old, new_, ok := Halves(udiff)
	if !ok || old != "OLD-A\nOLD-B" || new_ != "NEW-A\nNEW-B" {
		t.Errorf("multi-hunk halves = (%q, %q, %v)", old, new_, ok)
	}
}

// TestHalves_DeletedLineThatLooksLikeAHeader: a removed line whose own
// text starts with "-- " serialises as "--- …". Position-keyed header
// skipping keeps it in the pair; prefix matching would have dropped it.
func TestHalves_DeletedLineThatLooksLikeAHeader(t *testing.T) {
	old, new_, ok := Halves(Unified("-- keep me\n", "-- changed\n", "f.go"))
	if !ok || old != "-- keep me" || new_ != "-- changed" {
		t.Errorf("header-lookalike halves = (%q, %q, %v)", old, new_, ok)
	}
}

func TestHalves_NoChangeLines(t *testing.T) {
	for _, body := range []string{"", "--- a/f.go\n+++ b/f.go\n", "@@ -1,1 +1,1 @@\n keep\n"} {
		if _, _, ok := Halves(body); ok {
			t.Errorf("body %q reported a change", body)
		}
	}
}

// A blank line added or removed is a change whose halves are both empty.
func TestHalves_BlankLineChangeIsOKWithEmptyHalves(t *testing.T) {
	for _, body := range []string{Unified("a\nb\n", "a\n\nb\n", "f.go"), Unified("a\n\nb\n", "a\nb\n", "f.go")} {
		if old, new_, ok := Halves(body); !ok || old != "" || new_ != "" {
			t.Errorf("Halves(%q) = (%q, %q, %v), want two empty halves and ok", body, old, new_, ok)
		}
	}
}
