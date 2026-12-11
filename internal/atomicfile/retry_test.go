package atomicfile

import (
	"errors"
	"testing"
	"time"
)

var (
	errFlaky = errors.New("flaky")
	errHard  = errors.New("hard")
)

func isFlaky(err error) bool { return errors.Is(err, errFlaky) }

func TestRetry_TransientThenSuccess(t *testing.T) {
	calls := 0
	err := retry(time.Second, isFlaky, func() error {
		if calls++; calls < 4 {
			return errFlaky
		}
		return nil
	})
	if err != nil || calls != 4 {
		t.Fatalf("err = %v after %d calls, want nil after 4", err, calls)
	}
}

func TestRetry_NonTransientReturnsAtOnce(t *testing.T) {
	calls := 0
	err := retry(time.Hour, isFlaky, func() error { calls++; return errHard })
	if !errors.Is(err, errHard) || calls != 1 {
		t.Fatalf("err = %v after %d calls, want errHard after 1", err, calls)
	}
}

// A permanent error that looks transient (a real ACCESS_DENIED) must
// surface once the bound elapses, not hang.
func TestRetry_PermanentTransientSurfacesAfterBound(t *testing.T) {
	const bound = 150 * time.Millisecond
	calls := 0
	start := time.Now()
	err := retry(bound, isFlaky, func() error { calls++; return errFlaky })
	d := time.Since(start)
	if !errors.Is(err, errFlaky) {
		t.Fatalf("err = %v, want errFlaky", err)
	}
	if calls < 2 {
		t.Errorf("calls = %d, want retries", calls)
	}
	if d < bound/2 || d > bound+2*time.Second {
		t.Errorf("gave up after %v, want ~%v", d, bound)
	}
}
