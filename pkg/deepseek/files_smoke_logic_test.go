package deepseek_test

// Hermetic tests for the parse-gap retry harness in files_smoke_test.go.
// The real-API test itself skips without DEEPSEEK_API_KEY; the decision
// logic — when a miss is the known parse gap and when it is a hard
// failure — is pure and pinned here with fake answers.

import (
	"errors"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
)

func fakeAsk(part string, prompt int, reply string, err error) func() (launchAsk, error) {
	return func() (launchAsk, error) {
		if err != nil {
			return launchAsk{}, err
		}
		return launchAsk{
			part:  deepseek.FilePart{FileID: part},
			reply: reply,
			usage: deepseek.Usage{PromptTokens: prompt},
		}, nil
	}
}

// scripted returns an ask function that plays the scripted answers in
// order and records how many attempts were made.
func scripted(calls *int, answers ...func() (launchAsk, error)) func() (launchAsk, error) {
	return func() (launchAsk, error) {
		i := *calls
		*calls++
		if i >= len(answers) {
			panic("askLaunchCode asked more times than scripted")
		}
		return answers[i]()
	}
}

func TestAskLaunchCode_FirstAnswerWinsWithoutRetry(t *testing.T) {
	calls := 0
	cur, attempts, err := askLaunchCode(scripted(&calls,
		fakeAsk("file-a", 1941, "KESTREL-7781", nil),
	))
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if calls != 1 || len(attempts) != 1 {
		t.Fatalf("calls=%d attempts=%d, want 1/1", calls, len(attempts))
	}
	if cur.part.FileID != "file-a" || cur.reply != "KESTREL-7781" {
		t.Fatalf("cur = %+v", cur)
	}
}

// The live 2026-12-20 failure: the lazily-uploaded document came back at
// half weight (1031 prompt tokens, NOT IN DOCUMENT); a fresh upload
// weighed 1941 and answered. That is the parse gap and the retry passes.
func TestAskLaunchCode_ParseGapThenFullerUploadSucceeds(t *testing.T) {
	calls := 0
	cur, attempts, err := askLaunchCode(scripted(&calls,
		fakeAsk("file-short", 1031, "NOT IN DOCUMENT", nil),
		fakeAsk("file-full", 1941, "KESTREL-7781", nil),
	))
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if calls != 2 || len(attempts) != 2 {
		t.Fatalf("calls=%d attempts=%d, want 2/2", calls, len(attempts))
	}
	if cur.part.FileID != "file-full" {
		t.Fatalf("cur.part = %q, want the fresh upload", cur.part.FileID)
	}
	if attempts[0].part.FileID != "file-short" {
		t.Fatalf("attempts[0] = %q, want the failed first upload (kept for logging)", attempts[0].part.FileID)
	}
}

// Anything that is NOT the parse gap fails hard — no second upload
// beyond the one re-ask: a miss at the same document weight (the model
// had the whole document and still did not answer), a fuller upload
// that still misses, or a transport error on the re-ask.
func TestAskLaunchCode_NotParseGapFailsHard(t *testing.T) {
	for _, tc := range []struct {
		name      string
		second    func() (launchAsk, error)
		wantInErr string
		wantCalls int
	}{
		{
			name:      "a full-weight miss retried at the same weight is still a miss",
			second:    fakeAsk("file-2", 1950, "NOT IN DOCUMENT", nil),
			wantInErr: "no heavier",
			wantCalls: 2,
		},
		{
			name:      "a full-weight miss retried at the same weight that answers is still hard",
			second:    fakeAsk("file-2", 1950, "KESTREL-7781", nil),
			wantInErr: "no heavier",
			wantCalls: 2,
		},
		{
			name:      "second attempt misses at heavier weight",
			second:    fakeAsk("file-2", 1941, "NOT IN DOCUMENT", nil),
			wantInErr: "still lacks",
			wantCalls: 2,
		},
		{
			name:      "second attempt errors",
			second:    fakeAsk("", 0, "", errors.New("upstream 500")),
			wantInErr: "re-ask after the parse gap",
			wantCalls: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			first := fakeAsk("file-1", 1031, "NOT IN DOCUMENT", nil)
			if tc.wantInErr == "no heavier" {
				// same-weight cases need a first attempt at full weight
				first = fakeAsk("file-1", 1941, "NOT IN DOCUMENT", nil)
			}
			cur, attempts, err := askLaunchCode(scripted(&calls,
				first,
				tc.second,
			))
			if err == nil {
				t.Fatalf("err = nil (cur %+v), want a hard failure", cur)
			}
			if calls != tc.wantCalls {
				t.Fatalf("calls=%d, want %d — retries must stay bounded", calls, tc.wantCalls)
			}
			if !strings.Contains(err.Error(), tc.wantInErr) {
				t.Fatalf("err = %q, want it to mention %q", err, tc.wantInErr)
			}
			// Every failure names the first attempt, and the two-answer
			// failures name both, so the log is self-contained.
			if !strings.Contains(err.Error(), "attempt 1:") {
				t.Fatalf("err = %q, want the attempt readings", err)
			}
			if tc.wantInErr != "re-ask after the parse gap" && !strings.Contains(err.Error(), "attempt 2:") {
				t.Fatalf("err = %q, want both attempt readings", err)
			}
			wantAttempts := 2
			if tc.wantInErr == "re-ask after the parse gap" {
				// the re-ask errored: only the first attempt is a reading
				wantAttempts = 1
			}
			if len(attempts) != wantAttempts {
				t.Fatalf("attempts = %d, want %d (so the caller can log the readings)", len(attempts), wantAttempts)
			}
		})
	}
}

func TestAskLaunchCode_FirstAttemptErrorIsFatalWithoutRetry(t *testing.T) {
	calls := 0
	_, attempts, err := askLaunchCode(scripted(&calls,
		fakeAsk("", 0, "", errors.New("chat with document: status 500")),
	))
	if err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Fatalf("err = %v, want the transport error wrapped", err)
	}
	if calls != 1 || len(attempts) != 0 {
		t.Fatalf("calls=%d attempts=%d, want 1/0 — a transport error is not the parse gap", calls, len(attempts))
	}
}

func TestPromptGotFuller(t *testing.T) {
	cases := []struct {
		prev, next int
		want       bool
	}{
		{1031, 1941, true},  // live 2026-12-20 parse gap: ~half the document missing
		{1079, 1941, true},  // live 2026-11-18 parse gap
		{1941, 1941, false}, // unchanged weight → not the gap
		{1941, 1964, false}, // tiny growth is tokenizer/rounding noise
		{1941, 2426, true},  // exactly a quarter more counts
		{1941, 2425, false}, // just under the bar
		{0, 1941, false},    // no reading to compare against
		{1941, 0, false},    // the retry reported no tokens
	}
	for _, tc := range cases {
		if got := promptGotFuller(tc.prev, tc.next); got != tc.want {
			t.Errorf("promptGotFuller(%d, %d) = %v, want %v", tc.prev, tc.next, got, tc.want)
		}
	}
}
