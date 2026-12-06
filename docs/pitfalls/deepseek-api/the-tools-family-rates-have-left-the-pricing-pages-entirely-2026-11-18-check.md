### The tools-family rates have LEFT the pricing pages entirely (2026-11-18 check)
- **Saw**: pricing.go's ASR/TTS comments cite "$0.116/h / $0.45 per 10k on the English pricing page (2026-11-16 check)"; on 2026-11-18 both pages list only model tokens (en keeps Search/Fetch $0.75/1K), and file-parsing (¥1.5/千页) is on neither — live source: the Files API / document-parsing guides.
- **Why**: the tools family (OCR/ASR/TTS/file parsing) lives on per-tool guides, and pricing-page coverage drifts (search/fetch stayed on en, the rest gone) — a bump reading only the pricing page calls the constants unsourced.
- **Fix**: `parsePerPageUSD` (F3) anchored on PRD ¥1.5/千页; USD derived at the search row's native ratio (¥5/1K → $0.75/1K ⇒ $0.225/1K pages).
- **Lesson**: check the tool's guide page (api-docs.deepseek.com/guides/files_api, /asr, /tts); where only CNY exists, convert at the sibling ratio.
- **Refs**: `internal/pricing/pricing.go` (`parsePerPageUSD` comment), docs/prd/archive/feature-deepseek-app-api.md §1.2/§6, api-docs.deepseek.com/quick_start/pricing (+ /zh-cn/ twin, 2026-11-18)
