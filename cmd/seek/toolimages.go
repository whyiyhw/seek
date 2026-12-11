package main

import (
	"fmt"
	"os"

	"github.com/whyiyhw/seek/internal/assets"
	"github.com/whyiyhw/seek/internal/paths"
	"github.com/whyiyhw/seek/pkg/agent"
)

// assetImageStore backs agent.ToolImageStore with the project asset
// library human-attached images already use (docs/prd/feature-read-vision.md
// §6): a read image is snapshotted by content, so resume re-sends the same
// bytes even after the file on disk changes or disappears.
type assetImageStore struct{ dir string }

func (s assetImageStore) Put(ext string, data []byte) (string, error) {
	return assets.Store(s.dir, "read"+ext, data)
}

func (s assetImageStore) Size(asset string) (int64, error) {
	p, err := assets.Path(s.dir, asset)
	if err != nil {
		return 0, err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// toolImageStore returns the project's store, or nil when the assets dir
// cannot be computed — the agent then declines in-band ("no image store").
// A nil interface, never a typed nil.
func toolImageStore(projectAbs string) agent.ToolImageStore {
	dir, err := paths.ProjectAssets(projectAbs)
	if err != nil {
		return nil
	}
	return assetImageStore{dir: dir}
}

// toolImageLine is the --json tool_image line for one verdict.
func toolImageLine(e agent.ToolImageAttached) jsonLine {
	l := jsonLine{Type: "tool_image", ID: e.CallID, Name: e.Name, Path: e.Path, Reason: e.Reason}
	if e.Attached {
		l.Attached, l.Asset, l.Width, l.Height, l.Bytes = true, e.Asset, e.Width, e.Height, e.Bytes
	}
	return l
}

// toolImageSummary is the print lane's one-line verdict.
func toolImageSummary(e agent.ToolImageAttached) string {
	if !e.Attached {
		return "image not attached: " + e.Reason
	}
	return fmt.Sprintf("image attached (%dx%d, %d bytes)", e.Width, e.Height, e.Bytes)
}
