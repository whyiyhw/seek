package main

import (
	"fmt"
	"strings"
)

// memoryMode is how much of the memory chain a session may touch; orthogonal
// to --no-save, which owns only the transcript.
type memoryMode int

const (
	// memoryOff: no M, no L, no memory tools, no memory hooks. Nothing
	// about memory reaches the prompt or the registry.
	memoryOff memoryMode = iota
	// memoryReadOnly injects memory and exposes memory_recall, but never
	// writes a byte back (no recall-count touch, GC, dream or observer
	// writes).
	memoryReadOnly
	// memoryReadWrite: the historical behaviour, and the default.
	memoryReadWrite
)

// String renders the canonical flag token (used in error messages).
func (m memoryMode) String() string {
	switch m {
	case memoryOff:
		return "off"
	case memoryReadOnly:
		return "ro"
	default:
		return "rw"
	}
}

// An absent or explicitly empty value means the default (rw), so a shell
// interpolating an unset variable cannot silently strip the user's memory.
func parseMemoryFlag(v string) (memoryMode, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "rw":
		return memoryReadWrite, nil
	case "ro":
		return memoryReadOnly, nil
	case "off":
		return memoryOff, nil
	}
	return memoryReadWrite, fmt.Errorf("--memory: unknown mode %q — try off|ro|rw", v)
}

// --isolated implies memory off and cannot be combined with ro|rw (exit 2), so
// no environment state bleeds into the prompt. An explicit empty --memory
// counts as absent.
func resolveMemoryMode(raw string, memoryGiven, isolated bool) (memoryMode, error) {
	mode, err := parseMemoryFlag(raw)
	if err != nil {
		return mode, err
	}
	// An explicitly empty value is "absent" — the same contract
	// `-tools ""` keeps, so a shell interpolating an unset variable
	// can't turn --isolated into a conflict.
	if strings.TrimSpace(raw) == "" {
		memoryGiven = false
	}
	if !isolated {
		return mode, nil
	}
	if memoryGiven && mode != memoryOff {
		return mode, fmt.Errorf("--isolated conflicts with --memory=%s: --isolated implies --memory=off", mode)
	}
	return memoryOff, nil
}
