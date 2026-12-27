package memory

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"time"
)

const defaultHalfLife = 30 * 24 * time.Hour

const stalenessThreshold = 0.5

const archiveThreshold = 0.1

// archiveStalePersistence is the "must have been continuously stale for
// at least this long" gate. PRD §6 sets it at 60 days so a short cold
// spell doesn't bin an entry that just hasn't been needed lately.
const archiveStalePersistence = 60 * 24 * time.Hour

// gracePeriod blocks GC evaluation for entries younger than this. PRD §6:
// fresh entries with recall_count=0 should not be evaluated for staleness;
// they haven't had a chance to be useful yet.
const gracePeriod = 7 * 24 * time.Hour

// A grace period, not an exemption, which would grow without bound.
const autoSourcedGracePeriod = 30 * 24 * time.Hour

const autoPromoteObservations = 3

const autoPromoteRecalls = 3

func HalfLifeFromEnv() time.Duration {
	v := os.Getenv("SEEK_MEMORY_HALFLIFE_DAYS")
	if v == "" {
		return defaultHalfLife
	}
	days, err := strconv.ParseFloat(v, 64)
	if err != nil || days <= 0 {
		return defaultHalfLife
	}
	return time.Duration(days * float64(24*time.Hour))
}

// last_injected_at counts as use; the +1 keeps brand-new entries
// (recall_count=0) from scoring 0 and going stale immediately.
func Score(e Entry, now time.Time, halfLife time.Duration) float64 {
	lastActive := e.LastRecalledAt
	if e.UpdatedAt.After(lastActive) {
		lastActive = e.UpdatedAt
	}
	if e.CreatedAt.After(lastActive) {
		lastActive = e.CreatedAt
	}
	if e.LastInjectedAt.After(lastActive) {
		lastActive = e.LastInjectedAt
	}
	age := max(now.Sub(lastActive), 0)
	decay := math.Exp(-float64(age) / float64(halfLife))
	return float64(e.RecallCount+1) * decay
}

// GCReport summarises what RunGC did. Returned for telemetry (status
// bar / debug log) — callers don't need to read it to make decisions.
type GCReport struct {
	Examined      int // entries the rule was applied to
	Skipped       int // pinned + grace-period (kept untouched)
	MarkedStale   int
	UnmarkedStale int // entries that came back above threshold via recall
	Archived      int // moved from memory.jsonl → archived.jsonl
	HalfLife      time.Duration
}

// Pinned and grace-period entries are skipped. A no-op pass does not rewrite
// memory.jsonl; halfLife 0 means the default.
func (p *Project) RunGC(now time.Time) (GCReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	halfLife := HalfLifeFromEnv()
	report := GCReport{HalfLife: halfLife}

	// GC is a write path, so read-only handles skip it.
	if p.readOnly {
		report.Skipped = len(p.entries)
		return report, nil
	}

	var toArchive []Entry
	dirty := false
	for name, e := range p.entries {
		report.Examined++

		if e.Pinned {
			report.Skipped++
			continue
		}
		if e.AutoSourced && now.Sub(e.CreatedAt) < autoSourcedGracePeriod {
			report.Skipped++
			continue
		}
		if now.Sub(e.CreatedAt) < gracePeriod {
			report.Skipped++
			continue
		}

		// Legacy stale entries have no StaleSince; start their archive clock
		// now instead of archiving them immediately on upgrade.
		if e.Stale && e.StaleSince.IsZero() {
			e.StaleSince = now
			p.entries[name] = e
			dirty = true
		}

		score := Score(e, now, halfLife)
		wantStale := score < stalenessThreshold

		switch {
		case !e.Stale && wantStale:
			e.Stale = true
			e.StaleSince = now
			p.entries[name] = e
			dirty = true
			report.MarkedStale++
		case e.Stale && !wantStale:
			e.Stale = false
			e.StaleSince = time.Time{}
			p.entries[name] = e
			dirty = true
			report.UnmarkedStale++
		case e.Stale && wantStale:
			// Sustained-stale path: eligible for archive once score
			// has fallen below archiveThreshold AND the entry has
			// been continuously stale for archiveStalePersistence.
			if score < archiveThreshold && !e.StaleSince.IsZero() &&
				now.Sub(e.StaleSince) >= archiveStalePersistence {
				toArchive = append(toArchive, e)
			}
		}
	}

	// Archive happens after the iteration: appending to archived.jsonl
	// then removing from the live entries+order is a two-step write,
	// so we batch all archives + persist in one writeEntries pass.
	for _, e := range toArchive {
		if err := p.appendArchive(e); err != nil {
			// Surface the failure so callers can log it, but keep the
			// entry in active set rather than deleting without a
			// durable archive copy.
			return report, fmt.Errorf("memory: archive %q: %w", e.Name, err)
		}
		delete(p.entries, e.Name)
		for i, n := range p.order {
			if n == e.Name {
				p.order = append(p.order[:i], p.order[i+1:]...)
				break
			}
		}
		report.Archived++
		dirty = true
	}

	if !dirty {
		return report, nil
	}
	return report, p.writeEntries()
}
