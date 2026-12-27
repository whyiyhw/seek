package routines

import "context"

// Implementations must be best-effort: a dispatch failure returns an error but
// never affects the cron run.
type Notifier func(title, body string) error

// nil means no speech; the adapter owns its own throttling. routines never
// imports the synth stack.
type SpeakerDispatcher func(ctx context.Context, event, title, body string)

// An empty Notify defaults to "always".
func shouldNotify(job Job, status string) bool {
	policy := job.Notify
	if policy == "" {
		policy = NotifyAlways
	}
	switch policy {
	case NotifyAlways:
		return true
	case NotifyOnFailure:
		return status != StatusCompleted
	default:
		return false
	}
}

func noopNotifier(title, body string) error { return nil }
