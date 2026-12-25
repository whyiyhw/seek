### Docs HTML pages copied the `.md` guide filenames — 12 `href="guide-*.html"` 404ed
- **Saw**: 6 `examples/docs/*.html` pages linked `guide-goal.html`, `guide-cron.html`, … but the pages are `goal.html`, `cron.html`, … — 147 404s/week (7.8% of the site's), crawlers only; the `.md` GitHub links were right.
- **Why**: guides are `docs/guide-*.md`; the HTML "See also" copied the `.md` stem (`guide-*.html` never existed), and `gendocssearch` read headings but checked no href.
- **Fix**: dropped the `guide-` prefix (12 hrefs, en+zh, c_fokbpm); `gendocssearch` exits 1 naming every relative href with no target file (skips schemes, `//`, `#`, `/…`); `web-gate` runs it + `git diff --exit-code examples/docs/search-index.js`.
- **Lesson**: the docs tool already opens every page — put the assertion there. Broken local `.html` beside correct external `.md` links = a stem copied from a source filename.
- **Refs**: `scripts/gendocssearch/main.go` `checkLinks`, `.github/workflows/ci.yml` web-gate, c_fokbpm
