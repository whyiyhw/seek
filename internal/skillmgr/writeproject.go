// What deliberately does NOT happen here (feature-memory-skill-bridge.md §2.3):
//   - No cross-layer same-name check — that's the CALLER's contract:
//     the TUI queries skills.Get on the project>user>builtin cascade
//     before offering `s` (lands with M-B2). This entry's own defence
//     is narrower: never overwrite an occupied project slot.

package skillmgr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/whyiyhw/seek/internal/skill"
)

// MD must be a complete, already-rendered SKILL.md whose frontmatter name
// equals Name. Now is carried by the approved §2.3 signature but currently
// unread: this path writes no timestamped artifact (no sidecar), so there is
// nothing to stamp.
type WriteProjectOptions struct {
	ProjectDir string
	Name       string // kebab-case; MUST equal MD's frontmatter name
	MD         []byte // complete SKILL.md bytes, rendered by the caller
	Now        func() time.Time
}

// WriteProjectSkill writes <ProjectDir>/.seek/skills/<Name>/SKILL.md and
// returns the skill directory. That file is the sole filesystem effect: no
// sidecar, no stats, no memory.
func WriteProjectSkill(opts WriteProjectOptions) (string, error) {
	sk, err := skill.Parse(opts.MD, "project-skill")
	if err != nil {
		return "", fmt.Errorf("skillmgr: write-project: SKILL.md invalid: %w", err)
	}
	if opts.Name == "" {
		return "", errors.New("skillmgr: write-project: Name is required")
	}
	// Parse enforced the kebab regex on the frontmatter name, so this equality
	// is also the path-escape defence for opts.Name.
	if opts.Name != sk.Name {
		return "", fmt.Errorf("skillmgr: write-project: Name %q does not match SKILL.md frontmatter name %q", opts.Name, sk.Name)
	}

	targetParent, err := resolveTargetParent(InstallOptions{Project: true, ProjectDir: opts.ProjectDir})
	if err != nil {
		return "", err
	}
	dir := filepath.Join(targetParent, opts.Name)

	// Self-defence: an occupied name slot is refused, never
	// overwritten — same contract as WriteDraft. "Occupied" means the
	// directory exists at all, even as garbage; the fix path is git,
	// not a silent replace.
	if _, err := os.Stat(dir); err == nil {
		return "", fmt.Errorf("skillmgr: write-project: %q already exists at %s (edit the existing skill or remove it via git; never overwrite)", opts.Name, dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("skillmgr: write-project: stat target: %w", err)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("skillmgr: write-project: mkdir skill dir: %w", err)
	}
	if err := atomicWriteFile(filepath.Join(dir, "SKILL.md"), opts.MD); err != nil {
		// Best-effort rollback so a failed write doesn't leave a half-occupied
		// name slot: atomicWriteFile already dropped its temp, so only the
		// now-empty dir remains.
		_ = os.Remove(dir)
		return "", fmt.Errorf("skillmgr: write-project: write SKILL.md: %w", err)
	}
	return dir, nil
}
