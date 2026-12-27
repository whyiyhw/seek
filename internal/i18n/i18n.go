// Package i18n is seek's view-layer message catalogue. LLM-visible strings and
// the status bar stay English: the prefix cache keys on exact bytes, so only
// view-layer strings may read /lang.
package i18n

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"
)

// Supported language codes. "en" is the source language: every key
// MUST exist in messagesEn (TestCatalogueParity enforces that the
// other catalogues neither miss nor invent keys).
const (
	LangEn = "en"
	LangZh = "zh"
)

func Normalize(tag string) string {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if tag == "" {
		return ""
	}
	if i := strings.IndexAny(tag, "_-."); i > 0 {
		tag = tag[:i]
	}
	switch tag {
	case LangEn:
		return LangEn
	case LangZh:
		return LangZh
	}
	return ""
}

func Resolve(configLang string) string {
	if code := Normalize(os.Getenv("SEEK_LANG")); code != "" {
		return code
	}
	if code := Normalize(configLang); code != "" {
		return code
	}
	if code := Normalize(os.Getenv("LC_ALL")); code != "" {
		return code
	}
	if code := Normalize(os.Getenv("LANG")); code != "" {
		return code
	}
	return LangEn
}

// Bundle is an immutable, concurrency-safe message catalogue for one
// language. Construct via New; never mutate the maps after (they are
// package-level and shared).
type Bundle struct {
	lang string
	msgs map[string]string
}

// New returns the bundle for lang. Unknown / unsupported languages
// resolve to English rather than an error — a typo in config.json
// should cost the user a translation, not a working CLI.
func New(lang string) *Bundle {
	if Normalize(lang) == LangZh {
		return &Bundle{lang: LangZh, msgs: messagesZh}
	}
	return &Bundle{lang: LangEn, msgs: messagesEn}
}

// Lang reports the bundle's resolved language code.
func (b *Bundle) Lang() string { return b.lang }

// A missing key falls back to English, then the key itself; with args the
// string is a fmt format, whose placeholders must stay stable across
// translations.
func (b *Bundle) T(key string, args ...any) string {
	s, ok := b.msgs[key]
	if !ok {
		s = messagesEn[key]
	}
	if s == "" {
		return key
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}

// Atomic so the /lang swap is race-free mid-render.
var defaultBundle atomic.Pointer[Bundle]

func init() {
	defaultBundle.Store(&Bundle{lang: LangEn, msgs: messagesEn})
}

// SetDefault installs b as the process-wide bundle. Nil resets to
// English (also the state before any SetDefault call — tests rely on
// that to run hermetically without startup wiring).
func SetDefault(b *Bundle) {
	if b == nil {
		b = &Bundle{lang: LangEn, msgs: messagesEn}
	}
	defaultBundle.Store(b)
}

func Default() *Bundle { return defaultBundle.Load() }

// T translates key through the process-wide bundle. See Bundle.T.
func T(key string, args ...any) string { return Default().T(key, args...) }

// Lang reports the process-wide bundle's language code.
func Lang() string { return Default().Lang() }
