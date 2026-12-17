# internal/glamour — trimmed fork of charm.land/glamour/v2

Copied from `charm.land/glamour/v2` **v2.0.1** (MIT, see `LICENSE`) on
2026-12-13 for card c_izrhl3. Only the TUI renders markdown through it.

Why a fork: upstream's dependency tree cost seek ~9MB of binary
(gate build; ~7MB stripped release) and ~13ms of startup init. A `replace`
directive was not an option — it breaks `go install …@latest`.

What changed (everything else is upstream code, import paths rewritten):

| File | Change | Dropped |
|---|---|---|
| `ansi/codeblock.go` | code blocks render unhighlighted, in the style's `Chroma.Text` colour (else the block primitive) | chroma, regexp2, encoding/xml |
| `ansi/baseelement.go` | `Format` supports only `{{.text}}`; other template actions print verbatim | text/template (its reflect method lookup disabled linker dead-method elimination, ~2.4MB) |
| `ansi/templatehelper.go` | deleted (`TemplateFuncMap`) | — |
| `ansi/context.go` | `SanitizeHTML` keeps text via the `x/net/html` tokenizer, skips script/style bodies | bluemonday + gorilla/css |
| `glamour.go`, `ansi/renderer.go` | `WithChromaFormatter` / `Options.ChromaFormatter` removed | — |
| `glamour.go`, `ansi/renderer.go` | shrink pass (c_l3xhi3): `Render`/`RenderBytes`/`RenderWithEnvironmentConfig` package funcs, `WithBaseURL`/`WithStyles`/`WithStylesFromJSON{File,Bytes}`/`WithTableWrap`/`WithInlineTableLinks`/`WithPreservedNewLines`/`WithOptions`/`WithEnvironmentConfig`, `getEnvironmentStyle` (the `GLAMOUR_STYLE` env) and the `InlineTableLinks` option all removed — nothing outside this tree called them | dead API surface only; table footer links (the `InlineTableLinks` default) stay, that code path is live |
| `ansi/{renderer,elements,link,image,table,paragraph}.go` | follow-up (c_ahdsc6): the three `Options` fields those setters fed were never written either, and are gone with what read them — tables always wrap, paragraphs always fold newlines into spaces, and `resolveRelativeURL` takes no base. Its rewrite stays: against an empty base it still prints a document-relative href root-absolute (`docs/x.md` → `/docs/x.md`) | dead branches only; a render diff over every markdown file in this repo came back byte-identical before and after, and `TestRelativeHref_RootAbsolute` pins the rewrite that stays |
| `styles/styles.go` | only `dark`/`light`/`notty`/`ascii`/`pink` remain; `dracula.go`, `tokyo-night.go` deleted | two unbuilt themes the TUI never passed |

Not copied: upstream tests, `internal/generate-style-json`, style
gallery/examples. `internal/guards/heavydeps_test.go` fails if any of the
dropped packages (or upstream glamour) is linked into `./cmd/seek` again.

Upgrading: diff upstream's new tag against v2.0.1 and port the hunks;
do not re-copy wholesale.
