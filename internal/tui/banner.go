package tui

import (
	"image/color"
	"runtime/debug"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/whyiyhw/seek/internal/buildinfo"
)

type seekRow struct {
	text string // 23-char content row, blocks (█) on coloured tier
	tier int    // 0 = lightest (top), 1 = mid, 2 = deepest (bottom)
}

var seekRows = []seekRow{
	{" ████ █████ █████ █   █", 0},
	{"█     █     █     █  █ ", 0},
	{"█     █     █     █ █  ", 0},
	{" ███  ████  ████  ██   ", 1},
	{"    █ █     █     █ █  ", 2},
	{"    █ █     █     █  █ ", 2},
	{"████  █████ █████ █   █", 2},
}

var gradientCyan = [3]color.Color{
	lipgloss.Color("117"), // top
	lipgloss.Color("80"),  // middle
	lipgloss.Color("38"),  // bottom
}

// bannerIndent is the 2-col left margin applied to every wordmark row.
// Pinned as a const so animation-frame math and tests can rely on
// "letter cell i starts at column = bannerIndent + i*(5+1)".
const bannerIndent = "  "

// letterEndCols are the last column of each letter cell in the indented row,
// 0-indexed in runes.
var letterEndCols = [4]int{6, 12, 18, 24}

// renderBanner is the workhorse — `n` letters visible (clamped to
// the wordmark's letter count). Per-rune styling because each row
// uses a different colour tier and only the █ runes need colouring.
func renderBanner(n int) string {
	if n > len(letterEndCols) {
		n = len(letterEndCols)
	}
	cutoff := -1
	if n > 0 {
		cutoff = letterEndCols[n-1]
	}

	var out strings.Builder
	for i, row := range seekRows {
		if i > 0 {
			out.WriteByte('\n')
		}
		style := lipgloss.NewStyle().Foreground(gradientCyan[row.tier])
		// Convert to []rune so the loop index matches letterEndCols
		// (which counts runes, not bytes — █ is 3 UTF-8 bytes, so
		// a string-range loop would give byte indices that drift
		// out of sync with the cutoff after the first letter).
		runes := []rune(bannerIndent + row.text)
		for j, r := range runes {
			if r == '█' && j <= cutoff {
				out.WriteString(style.Render(string(r)))
			} else {
				out.WriteByte(' ')
			}
		}
	}
	return out.String()
}

func bannerWithLettersRevealed(n int) string {
	if n > len(letterEndCols) {
		n = len(letterEndCols)
	}
	cutoff := -1
	if n > 0 {
		cutoff = letterEndCols[n-1]
	}

	var lines []string
	for _, row := range seekRows {
		runes := []rune(bannerIndent + row.text)
		for j, r := range runes {
			if r == '█' && j <= cutoff {
				continue // keep
			}
			runes[j] = ' '
		}
		lines = append(lines, string(runes))
	}
	return strings.Join(lines, "\n")
}

// Creator is the human-readable author credit shown in the welcome banner.
const Creator = "whyiyhw"

// VersionString returns the build identity for the running binary as a single
// human-readable string ("v0.1.0 · abc1234", "dev · abc1234+", "dev",
// "unknown").
func VersionString() string { return buildinfo.Version() }

// formatVersion is the pure-function core of VersionString, kept as a
// thin alias for the tests that construct synthetic BuildInfo
// (banner_test's four shapes).
func formatVersion(info *debug.BuildInfo) string { return buildinfo.Format(info) }

// pixelBannerMinWidth is the minimum terminal width (in cells) at which the
// 5×7 pixel wordmark renders cleanly. The full banner is ~30 cells of glyph +
// 2 of indent; below this width View() falls back to a one-line text banner.
const pixelBannerMinWidth = 30
