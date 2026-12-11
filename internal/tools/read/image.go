package read

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/whyiyhw/seek/internal/imgfit"
	"github.com/whyiyhw/seek/internal/tools"
)

// fitSlots caps concurrent image decodes process-wide.
var fitSlots = make(chan struct{}, 2)

// offerImage hands the image read just described to the agent's sink
// (docs/prd/feature-read-vision.md §4.1). It reads the SAME open file
// that the permission check and Resolve already vetted — no second path
// lookup, so the boundary cannot drift. read's own output does not
// change: the status line is the agent's, written after it adjudicates
// the whole batch in call order.
func offerImage(ctx context.Context, sink *tools.ImageSink, f *os.File, path string, info os.FileInfo) {
	c := tools.ImageCandidate{Path: path}
	defer func() { sink.Put(c) }()
	switch {
	case sink.Decline != "":
		c.Reason = sink.Decline
		return
	case !info.Mode().IsRegular():
		c.Reason = "not a regular file"
		return
	case info.Size() > imgfit.Default.MaxFileBytes:
		c.Reason = "image file over 20 MiB"
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		c.Reason = "image could not be re-read: " + err.Error()
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, imgfit.Default.MaxFileBytes+1))
	if err != nil {
		c.Reason = "image could not be read: " + err.Error()
		return
	}
	// Bound peak memory: a 40 MP decode is ~160 MB, and read-only calls
	// in a batch run concurrently. Results do not depend on the order.
	select {
	case fitSlots <- struct{}{}:
	case <-ctx.Done():
		c.Reason = "cancelled"
		return
	}
	img, err := imgfit.Fit(ctx, data, imgfit.Default)
	<-fitSlots
	if err != nil {
		var fe *imgfit.Error
		switch {
		case errors.As(err, &fe):
			c.Reason = fe.Reason
		case ctx.Err() != nil:
			c.Reason = "cancelled"
		default:
			c.Reason = err.Error()
		}
		return
	}
	c.Data, c.Ext = img.Data, img.Ext
	c.Width, c.Height, c.OrigW, c.OrigH = img.Width, img.Height, img.OrigW, img.OrigH
}
