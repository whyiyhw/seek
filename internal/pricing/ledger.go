package pricing

// PARSE CONTRACT: scripts/price-audit.sh reads this file as text, so each
// entry must stay on one line. Currency is the source page's native currency;
// diff like-for-like.
var verifiedOn = map[string]verification{
	"beam-free":               {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"claude-haiku-5.5":        {VerifiedOn: "2026-11-24", SourceURL: "https://amr-api.open-design.ai/api/v1/public/model-prices", Currency: "USD"},
	"deepseek-flash":          {VerifiedOn: "2026-11-20", SourceURL: "https://api-docs.deepseek.com/quick_start/pricing", Currency: "USD"},
	"deepseek-v4-pro":         {VerifiedOn: "2026-11-20", SourceURL: "https://api-docs.deepseek.com/quick_start/pricing", Currency: "USD"},
	"deepseek-v4.1-flash":     {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"deepseek-v4.1-flash-eco": {VerifiedOn: "2026-11-24", SourceURL: "https://amr-api.open-design.ai/api/v1/public/model-prices", Currency: "USD"},
	"glm-5.3":                 {VerifiedOn: "2026-11-20", SourceURL: "https://docs.bigmodel.cn/cn/guide/start/pricing", Currency: "CNY"},
	"glm-5.3-flash":           {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"glm-5.3-flashx":          {VerifiedOn: "2026-11-24", SourceURL: "https://amr-api.open-design.ai/api/v1/public/model-prices", Currency: "USD"},
	"gpt-6-luna":              {VerifiedOn: "2026-11-24", SourceURL: "https://amr-api.open-design.ai/api/v1/public/model-prices", Currency: "USD"},
	"hy3":                     {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"hy4":                     {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"hy4-flash":               {VerifiedOn: "2026-12-01", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"hy4-preview":             {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"iceman-contributor-free": {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"kimi-k2.7-code":          {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"kimi-k3":                 {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"kimi-k3.1-pro":           {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"longcat-2.5":             {VerifiedOn: "2026-12-01", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"minimax-m3.1-flash":      {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"mimo-v2.6-flash":         {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"mimo-v2.6-pro":           {VerifiedOn: "2026-11-20", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"step-5":                  {VerifiedOn: "2026-12-01", SourceURL: "https://opencode.ai/inference/go/v1/models", Currency: "USD"},
	"tool:asr":                {VerifiedOn: "2026-11-20", SourceURL: "https://api-docs.deepseek.com/quick_start/pricing", Currency: "USD"},
	"tool:parse":              {VerifiedOn: "2026-11-20", SourceURL: "https://api-docs.deepseek.com/quick_start/pricing", Currency: "USD"},
	"tool:search":             {VerifiedOn: "2026-11-20", SourceURL: "https://api-docs.deepseek.com/quick_start/pricing", Currency: "USD"},
	"tool:tts":                {VerifiedOn: "2026-11-20", SourceURL: "https://api-docs.deepseek.com/quick_start/pricing", Currency: "USD"},
}

// verification is one ledger row. All fields are required; the parity
// test enforces one row per priced card.
type verification struct {
	// Bump only on actual re-verification, never mechanically.
	VerifiedOn string
	SourceURL  string
	// Currency is what SourceURL lists natively: "USD" or "CNY".
	// The card's own unit stays USD regardless.
	Currency string
}
