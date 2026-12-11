package atomicfile

import (
	"math/rand/v2"
	"time"
)

// retryBound caps how long a Windows rename / read keeps retrying a
// transient sharing error (cmd/go's robustio uses the same 2s). A var
// so tests can shrink it.
var retryBound = 2 * time.Second

// retry runs op until it succeeds, fails with an error transient
// rejects, or bound has elapsed; it then returns op's last error, so a
// permanent condition that merely looks transient (a real
// ACCESS_DENIED) still surfaces instead of hanging. Randomised,
// capped backoff keeps racing writers from retrying in lockstep.
func retry(bound time.Duration, transient func(error) bool, op func() error) error {
	start := time.Now()
	sleep := time.Millisecond
	for {
		err := op()
		if err == nil || !transient(err) || time.Since(start)+sleep >= bound {
			return err
		}
		time.Sleep(sleep)
		if sleep += time.Duration(rand.Int64N(int64(sleep))); sleep > 50*time.Millisecond {
			sleep = 50 * time.Millisecond
		}
	}
}
