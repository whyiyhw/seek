package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/whyiyhw/seek/internal/clipimage"
)

// M-imgpaste.2: Ctrl+V image paste.

func TestTryClipboardPaste_Image(t *testing.T) {
	m := testModel().BuildPtr()
	m.opts.Ctx = context.Background()
	m.opts.GrabImage = func(context.Context) (string, error) { return "/tmp/clip-xyz.png", nil }

	nm, ok := m.tryClipboardPaste()
	if !ok {
		t.Fatal("a clipboard image should be handled")
	}
	if nm.pastedImagePath != "/tmp/clip-xyz.png" {
		t.Fatalf("pastedImagePath = %q", nm.pastedImagePath)
	}
	if !strings.Contains(nm.input.Value(), imagePasteMarker) {
		t.Fatalf("input should show the image fold marker: %q", nm.input.Value())
	}
}

func TestResolvePasteInInput_Image(t *testing.T) {
	m := testModel().BuildPtr()
	m.pastedImagePath = "/tmp/clip-xyz.png"
	m.input.SetValue("what is in " + imagePasteMarker)

	m.resolvePasteInInput()

	if got := m.input.Value(); got != "what is in @/tmp/clip-xyz.png" {
		t.Fatalf("marker should resolve to @<path>, got %q", got)
	}
	if m.pastedImagePath != "" {
		t.Fatal("pastedImagePath must be cleared after resolve")
	}
}

func TestTryClipboardPaste_NoImageFallsThrough(t *testing.T) {
	m := testModel().BuildPtr()
	m.opts.Ctx = context.Background()
	m.opts.GrabImage = func(context.Context) (string, error) { return "", clipimage.ErrNoImage }

	// The text fallback hits the real OS clipboard, so assert only what the
	// image branch owns, never the input value.
	nm, _ := m.tryClipboardPaste()
	if nm.pastedImagePath != "" {
		t.Fatal("no image → pastedImagePath must stay empty")
	}
}

// A terminal-level paste of an image-only clipboard arrives as an empty
// PasteMsg, never a keypress (verified on Windows Terminal).
func TestUpdate_EmptyPasteGrabsImage(t *testing.T) {
	m := testModel().BuildPtr()
	m.opts.Ctx = context.Background()
	m.opts.GrabImage = func(context.Context) (string, error) { return "/tmp/clip-xyz.png", nil }

	out, _ := m.Update(tea.PasteMsg{Content: ""})
	nm, ok := out.(Model)
	if !ok {
		t.Fatalf("Update returned %T, want Model", out)
	}
	if nm.pastedImagePath != "/tmp/clip-xyz.png" {
		t.Errorf("empty paste must trigger the image grab; pastedImagePath = %q", nm.pastedImagePath)
	}
	if !strings.Contains(nm.input.Value(), imagePasteMarker) {
		t.Errorf("input should show the image fold marker: %q", nm.input.Value())
	}
}

func TestBackspace_DeletesImageMarkerAtomically(t *testing.T) {
	m := testModel().BuildPtr()
	m.pastedImagePath = "/tmp/clip-xyz.png"
	m.input.SetValue("look " + imagePasteMarker)

	out, _ := m.handleKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	nm, ok := out.(Model)
	if !ok {
		t.Fatalf("handleKey returned %T, want Model", out)
	}
	if got := nm.input.Value(); got != "look " {
		t.Fatalf("one Backspace should drop the WHOLE marker, got %q", got)
	}
	if nm.pastedImagePath != "" {
		t.Fatal("cancelling the marker must clear pastedImagePath")
	}
}

// With the caret not at the end, cancelling the pending image because its
// marker ends the value would be data loss.
func TestBackspace_MidEditLeavesMarkerAtomicityOff(t *testing.T) {
	m := testModel().BuildPtr()
	m.pastedImagePath = "/tmp/clip-xyz.png"
	m.input.SetValue("look " + imagePasteMarker)

	// Move the caret one rune left (between the marker's last two chars)
	// first: Backspace then deletes the rune BEFORE the caret, proving
	// the atomic path stayed off.
	out, _ := m.handleKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	out, _ = out.(Model).handleKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
	nm := out.(Model)

	want, got := []rune("look "+imagePasteMarker), []rune(nm.input.Value())
	if len(got) != len(want)-1 {
		t.Fatalf("mid-edit Backspace should delete exactly ONE rune, got %d runes (was %d): %q",
			len(got), len(want), nm.input.Value())
	}
	if nm.pastedImagePath != "/tmp/clip-xyz.png" {
		t.Fatal("mid-edit Backspace must NOT cancel the pending image")
	}
}

func TestResolvePasteInInput_NoPendingNoop(t *testing.T) {
	m := testModel().BuildPtr()
	m.input.SetValue("just text")
	m.resolvePasteInInput()
	if m.input.Value() != "just text" {
		t.Fatalf("resolve with nothing pending must be a no-op, got %q", m.input.Value())
	}
}

// Windows terminals eat either ctrl+v or ctrl+shift+v by default, and paste
// events carry only text, so both keys must reach the image grab.
func TestHandleKey_PasteKeys_ReachImageGrab(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{
		{Code: 'v', Mod: tea.ModCtrl},
		{Code: 'v', Mod: tea.ModCtrl | tea.ModShift},
		// Windows console input capitalises the rune under Shift — the
		// same physical chord can arrive as 'V'. Must still match.
		{Code: 'V', Mod: tea.ModCtrl | tea.ModShift},
	} {
		m := testModel().BuildPtr()
		m.opts.Ctx = context.Background()
		m.opts.GrabImage = func(context.Context) (string, error) { return "/tmp/clip-xyz.png", nil }

		out, _ := m.handleKey(key)
		nm, ok := out.(Model)
		if !ok {
			t.Fatalf("%s: handleKey returned %T, want Model", key.String(), out)
		}
		if nm.pastedImagePath != "/tmp/clip-xyz.png" {
			t.Errorf("%s: key must reach the image grab; pastedImagePath = %q", key.String(), nm.pastedImagePath)
		}
		if !strings.Contains(nm.input.Value(), imagePasteMarker) {
			t.Errorf("%s: input should show the image fold marker: %q", key.String(), nm.input.Value())
		}
	}
}
