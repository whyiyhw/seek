package redact

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/childenv"
)

// Secret used across the tests. Long enough to clear MinValueLen.
const testKey = "sk-aaaa1111bbbb2222cccc3333"

func TestRedact_ReplacesCredentialValue(t *testing.T) {
	r := New([]string{"DEEPSEEK_API_KEY=" + testKey, "PATH=/usr/bin"})
	line := "error: got " + testKey + " from env"
	got := r.String(line)
	if strings.Contains(got, testKey) {
		t.Fatalf("value survived: %q", got)
	}
	if !strings.Contains(got, Marker) {
		t.Fatalf("marker missing: %q", got)
	}
	want := "error: got " + Marker + " from env"
	if got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestRedact_MasksEveryOccurrence(t *testing.T) {
	r := New([]string{"GH_TOKEN=" + testKey})
	in := testKey + " and again " + testKey
	got := r.String(in)
	if strings.Contains(got, testKey) {
		t.Fatalf("a value occurrence survived: %q", got)
	}
	got = r.String(in)
	if strings.Count(got, Marker) != 2 {
		t.Errorf("want 2 markers, got %q", got)
	}
}

// The prefix of a credential is not the credential: only the exact value
// is masked, so a tool that prints sk- (a scheme prefix) keeps printing it.
func TestRedact_PrefixOfValueSurvives(t *testing.T) {
	r := New([]string{"DEEPSEEK_API_KEY=" + testKey})
	const prefix = "sk-"
	if got := r.String("using prefix " + prefix + " now"); got != "using prefix "+prefix+" now" {
		t.Errorf("a prefix of the credential was masked: %q", got)
	}
	// And the full value IS masked — the pair above is the whole point.
	if got := r.String(prefix + testKey); strings.Contains(got, testKey) {
		t.Errorf("value inside a longer string survived: %q", got)
	}
}

func TestRedact_SuperstringOfValueSurvives(t *testing.T) {
	r := New([]string{"DEEPSEEK_API_KEY=" + testKey})
	in := testKey + "-extra-suffix"
	got := r.String(in)
	// Substring match masks the known span and leaves the surrounding
	// text; the value itself must be gone.
	if strings.Contains(got, testKey) {
		t.Fatalf("value survived: %q", got)
	}
	if !strings.Contains(got, "-extra-suffix") {
		t.Errorf("surrounding text was eaten: %q", got)
	}
}

// A value shorter than MinValueLen must never be masked: masking "true"
// or a bare "test" would rewrite arbitrary tool output.
func TestRedact_ShortValuesUntouched(t *testing.T) {
	r := New([]string{
		"DEEPSEEK_API_KEY=1234567", // 7 chars, under the floor
		"OPENAI_API_KEY=",
		"GEMINI_API_KEY=true",
	})
	if r != nil {
		t.Fatalf("New() returned a Redactor for only short/empty values: %+v", r)
	}
	var nilNoOp *Redactor
	if got := nilNoOp.String("1234567 true"); got != "1234567 true" {
		t.Errorf("nil Redactor rewrote text: %q", got)
	}
}

func TestRedact_MinValueLenBoundary(t *testing.T) {
	short := strings.Repeat("a", MinValueLen-1)
	atFloor := strings.Repeat("b", MinValueLen)
	r := New([]string{"DEEPSEEK_API_KEY=" + short, "GLM_API_KEY=" + atFloor})
	if r == nil {
		t.Fatalf("the at-floor value should have built a Redactor")
	}
	in := short + " " + atFloor
	got := r.String(in)
	if !strings.Contains(got, short) {
		t.Errorf("value below MinValueLen was masked: %q", got)
	}
	if strings.Contains(got, atFloor) {
		t.Errorf("value at MinValueLen was not masked: %q", got)
	}
}

// Only childenv.Credential names contribute. SEEK_* is scrubbed from
// children but is not secret (paths, flags) — masking its value would
// corrupt every path a tool prints.
func TestRedact_IgnoresSeekNamespaceAndBenignNames(t *testing.T) {
	r := New([]string{
		"SEEK_HOME=" + testKey,
		"PATH=" + testKey,
		"NODE_ENV=" + testKey,
	})
	if r != nil {
		t.Fatalf("non-credential names built a Redactor: %+v", r)
	}
}

// The two predicates must not drift: a name internal/redact masks must be
// a name internal/childenv withholds from children, and vice versa for
// the credential half.
func TestRedact_CredentialSetMatchesChildenv(t *testing.T) {
	names := []string{
		"DEEPSEEK_API_KEY",
		"GH_TOKEN",
		"AWS_SECRET_ACCESS_KEY",
		"PGPASSWORD",
		"MY_SERVICE_CREDENTIALS",
	}
	for _, n := range names {
		r := New([]string{n + "=" + testKey})
		if r == nil {
			t.Errorf("%s is withheld by childenv but not masked by redact", n)
		}
		if !childenv.IsSensitive(n) {
			t.Errorf("IsSensitive(%q) = false — the two readers disagree", n)
		}
	}
	for _, n := range []string{"HOME", "PATH", "LANG", "NODE_ENV"} {
		if r := New([]string{n + "=" + testKey}); r != nil {
			t.Errorf("%q is not credential-bearing but built a Redactor", n)
		}
	}
}

// Longest-first: when one credential value is a prefix of another, the
// longer one must win or its tail leaks.
func TestRedact_LongerValueWins(t *testing.T) {
	long := testKey + "EXTRA"
	r := New([]string{"DEEPSEEK_API_KEY=" + testKey, "GLM_API_KEY=" + long})
	got := r.String("token " + long + " end")
	if strings.Contains(got, long) {
		t.Fatalf("longer value survived as a whole: %q", got)
	}
	if got != "token "+Marker+" end" {
		t.Errorf("String() = %q, want the longer value masked as one span", got)
	}
}

func TestRedact_NoValuesIsNilNoOp(t *testing.T) {
	for _, env := range [][]string{nil, {}, {"MALFORMED"}, {"=x"}} {
		if r := New(env); r != nil {
			t.Fatalf("New(%v) = %+v, want nil", env, r)
		}
	}
	var nilR *Redactor
	if got := nilR.String(""); got != "" {
		t.Errorf("nil Redactor on empty string = %q", got)
	}
}

func TestRedact_DuplicateValuesEmittedOnce(t *testing.T) {
	r := New([]string{"DEEPSEEK_API_KEY=" + testKey, "GLM_API_KEY=" + testKey})
	// Two identical pairs would make strings.Replacer panic on a
	// duplicate old value? It does not, but dedup keeps the replacer
	// small and the ordering deterministic. The observable contract is
	// simply "masked once, no panic".
	if got := r.String(testKey); got != Marker {
		t.Errorf("String() = %q, want %q", got, Marker)
	}
}

func TestRedact_EmptyInputString(t *testing.T) {
	r := New([]string{"DEEPSEEK_API_KEY=" + testKey})
	if got := r.String(""); got != "" {
		t.Errorf("String(\"\") = %q", got)
	}
}

// FromEnv reads the process environment; the pin keeps a real credential
// out of the fixture and proves the wiring end to end.
func TestRedact_FromEnv(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", testKey)
	r := FromEnv()
	if r == nil {
		t.Fatal("FromEnv() = nil with a credential in the environment")
	}
	if got := r.String("key=" + testKey); strings.Contains(got, testKey) {
		t.Errorf("FromEnv() did not mask the process credential: %q", got)
	}
}
