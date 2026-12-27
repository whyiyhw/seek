package controlplane

// SSE `hooks` topic of /events. The audit file is machine-global, so one follow
// serves every subscriber and an unbound conv may subscribe. Each audit line is
// pushed verbatim: it is already the public wire format.

import (
	"time"

	"github.com/whyiyhw/seek/internal/hooksconfig"
)

// topicHooks names the hooks audit topic — the SSE `event:` field. A
// constant alongside topicSubagents so the topic set extends
// deliberately (handleEvents validates against both).
const topicHooks = "hooks"

// A var so tests can tighten it, but read it only in subscribeHooksTopic: a
// follower goroutine reading it would race a test's cleanup restore.
var hooksTopicPoll = time.Second

func (f *WebFrontend) subscribeHooksTopic(conv ConvID, auditPath string) (ch chan sseFrame, tch chan string, unsub func()) {
	// Anchor at SUBSCRIBE time, not first tick — an entry appended
	// between the two would otherwise be anchored past and missed.
	fo := hooksconfig.NewAuditFollower(auditPath)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.subs == nil {
		f.subs = make(map[ConvID]map[int]chan sseFrame)
	}
	if f.subs[conv] == nil {
		f.subs[conv] = make(map[int]chan sseFrame)
	}
	if f.follows == nil {
		f.follows = make(map[string]*topicFollow)
	}
	f.next++
	id := f.next // capture NOW: the closure must drop THIS subscriber (W1.3 pitfall)
	ch = make(chan sseFrame, 16)
	tch = make(chan string, topicChanBuf)
	f.subs[conv][id] = ch

	fl := f.follows[auditPath]
	if fl == nil {
		fl = &topicFollow{stop: make(chan struct{}), subs: make(map[int]chan string)}
		f.follows[auditPath] = fl
		// Read the interval HERE, not in the loop: this runs on the
		// handler goroutine (joined by httptest.Server.Close before
		// t.Cleanup restores the var), so both of a test's swap and
		// restore are happens-before-ordered against this read. The
		// spawned goroutine itself may outlive the handler with no
		// ordering edge to the cleanup write.
		poll := hooksTopicPoll
		go f.hooksFollowLoop(fo, fl, poll)
	}
	fl.subs[id] = tch

	return ch, tch, func() { f.dropTopicSub(conv, id, auditPath) }
}

// Each poll's lines go out verbatim (see file header). poll arrives as a
// parameter (captured by the handler goroutine at spawn time) — this goroutine
// never reads the package var.
func (f *WebFrontend) hooksFollowLoop(fo *hooksconfig.AuditFollower, fl *topicFollow, poll time.Duration) {
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		select {
		case <-fl.stop:
			return
		case <-tick.C:
			for _, line := range fo.Poll() {
				f.pushFollow(fl, line)
			}
		}
	}
}
