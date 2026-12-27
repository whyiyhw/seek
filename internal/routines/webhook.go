package routines

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// WebhookDispatcher sends to every webhook whose events filter matches.
// Synchronous on purpose: a cron tick is short-lived and would exit before a
// background POST lands.
type WebhookDispatcher func(ctx context.Context, event, title, body string)

// WebhookTarget is one parsed push destination. cmd/seek maps the on-disk
// config.PushWebhook onto this so the routines package stays agnostic of
// the config package (no import cycle, clean layering).
type WebhookTarget struct {
	URL    string
	Format string   // ntfy | slack | discord | feishu | template | raw
	Events []string // empty = every event
	// Template is the raw JSON body for format "template": the user writes
	// their own payload with {{title}} / {{body}} / {{event}} placeholders,
	// which are substituted (JSON-escaped) at send time.
	Template string

	// URL is ignored in this mode — delivery goes through the IM API at
	// https://open.feishu.cn/open-apis/im/v1/messages, addressed by ReceiveID.
	// See docs/guide-webhooks.md §飞书.
	AppID         string
	AppSecret     string
	ReceiveID     string
	ReceiveIDType string // empty defaults to "chat_id"
}

// Webhook payload formats.
const (
	FormatNtfy     = "ntfy"
	FormatSlack    = "slack"
	FormatDiscord  = "discord"
	FormatFeishu   = "feishu"   // 企业自建应用 bot via IM API (im/v1/messages)
	FormatTemplate = "template" // user-defined JSON with {{title}}/{{body}}/{{event}}
	FormatRaw      = "raw"
)

// webhookTimeout caps each individual POST. Short: a notification that
// can't land in 5s isn't worth delaying the tick for.
const webhookTimeout = 5 * time.Second

// Private and loopback addresses are deliberately allowed: the URL is written
// by the user, not chosen by the model. Only the scheme is checked
// (http/https).
func ValidateWebhookURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid webhook URL %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("webhook URL %q: scheme must be http or https, got %q", raw, u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("webhook URL %q: missing host", raw)
	}
	return nil
}

// ValidateWebhookFormat rejects unknown format strings (empty defaults to
// raw and is accepted). Exported so `seek cron config check` can validate
// config before the user relies on it.
func ValidateWebhookFormat(format string) error {
	switch format {
	case "", FormatRaw, FormatNtfy, FormatSlack, FormatDiscord, FormatFeishu, FormatTemplate:
		return nil
	default:
		return fmt.Errorf("unknown webhook format %q (valid: ntfy, slack, discord, feishu, template, raw)", format)
	}
}

// Returns nil when no valid target remains, so callers can leave
// TickOptions.Webhook nil and skip dispatch entirely.
//
// Feishu targets share a tenant_access_token holder keyed by AppID, so two
// targets pointed at the same app (e.g. a private chat and a group) reuse one
// token instead of each minting its own (avoids needless auth calls and
// Feishu's rate limit on the token endpoint).
func NewWebhookDispatcher(targets []WebhookTarget, client *http.Client) WebhookDispatcher {
	if client == nil {
		client = &http.Client{Timeout: webhookTimeout}
	}
	valid := make([]WebhookTarget, 0, len(targets))
	// tokenHolders keyed by AppID, shared across feishu targets of the
	// same app. Lazily grown; read by the dispatcher goroutine.
	tokenHolders := map[string]*feishuTokenHolder{}
	for _, t := range targets {
		if err := ValidateWebhookFormat(t.Format); err != nil {
			fmt.Fprintf(os.Stderr, "routines: webhook %s dropped: %v\n", t.URL, err)
			continue
		}
		if t.Format == "" {
			t.Format = FormatRaw
		}
		if t.Format == FormatTemplate && strings.TrimSpace(t.Template) == "" {
			fmt.Fprintf(os.Stderr, "routines: webhook %s dropped: format \"template\" requires a non-empty template\n", t.URL)
			continue
		}
		// feishu (IM API) doesn't POST to t.URL at all — it ignores the
		// URL field entirely. Validate the app credentials instead, and
		// skip the URL gate.
		if t.Format == FormatFeishu {
			if err := validateFeishuBot(t); err != nil {
				fmt.Fprintf(os.Stderr, "routines: webhook feishu (app_id=%s) dropped: %v\n", t.AppID, err)
				continue
			}
			if _, ok := tokenHolders[t.AppID]; !ok {
				tokenHolders[t.AppID] = &feishuTokenHolder{appID: t.AppID, appSecret: t.AppSecret}
			}
			valid = append(valid, t)
			continue
		}
		if err := ValidateWebhookURL(t.URL); err != nil {
			fmt.Fprintf(os.Stderr, "routines: webhook dropped: %v\n", err)
			continue
		}
		valid = append(valid, t)
	}
	if len(valid) == 0 {
		return nil
	}
	return func(ctx context.Context, event, title, body string) {
		var wg sync.WaitGroup
		for _, t := range valid {
			if !eventMatches(t.Events, event) {
				continue
			}
			wg.Add(1)
			go func(t WebhookTarget) {
				defer wg.Done()
				if t.Format == FormatFeishu {
					postFeishuBot(ctx, client, tokenHolders[t.AppID], t, event, title, body)
					return
				}
				postWebhook(ctx, client, t, event, title, body)
			}(t)
		}
		wg.Wait()
	}
}

// eventMatches reports whether event passes the target's filter. An empty
// filter matches every event.
func eventMatches(events []string, event string) bool {
	if len(events) == 0 {
		return true
	}
	return slices.Contains(events, event)
}

// postWebhook retries once on a transport error or 5xx (per v6 §6) — a transient blip
// shouldn't lose the only push the user gets — then gives up with a WARN. 4xx
// is not retried: that's a config problem (bad token / topic), and hammering
// it won't help.
func postWebhook(ctx context.Context, client *http.Client, t WebhookTarget, event, title, body string) {
	for attempt := range 2 {
		req, err := buildWebhookRequest(t, event, title, body)
		if err != nil {
			// Build errors are deterministic — no point retrying.
			fmt.Fprintf(os.Stderr, "routines: webhook %s: build failed: %v\n", t.URL, err)
			return
		}
		resp, err := client.Do(req.WithContext(ctx))
		if err != nil {
			if attempt == 0 && ctx.Err() == nil {
				continue // transport blip — one retry
			}
			fmt.Fprintf(os.Stderr, "routines: webhook %s: %v\n", t.URL, err)
			return
		}
		status := resp.StatusCode
		_ = resp.Body.Close()
		if status >= 500 && attempt == 0 && ctx.Err() == nil {
			continue // server-side 5xx — one retry
		}
		if status >= 400 {
			fmt.Fprintf(os.Stderr, "routines: webhook %s: HTTP %d\n", t.URL, status)
		}
		return
	}
}

// Bypasses the events filter on purpose — a probe should reach every
// configured target regardless of which events it subscribes to.
func SendTestWebhook(ctx context.Context, target WebhookTarget, client *http.Client) error {
	if err := ValidateWebhookFormat(target.Format); err != nil {
		return err
	}
	if target.Format == "" {
		target.Format = FormatRaw
	}
	if client == nil {
		client = &http.Client{Timeout: webhookTimeout}
	}
	// Feishu bot takes a totally different path (IM API + token + body
	// code parse) and ignores the URL — route it there directly.
	if target.Format == FormatFeishu {
		if err := validateFeishuBot(target); err != nil {
			return err
		}
		holder := &feishuTokenHolder{appID: target.AppID, appSecret: target.AppSecret}
		return sendFeishuBot(ctx, client, holder, target,
			"seek webhook test",
			"If you can read this, your seek feishu bot push is configured correctly.")
	}
	if err := ValidateWebhookURL(target.URL); err != nil {
		return err
	}
	req, err := buildWebhookRequest(target, "test", "seek webhook test",
		"If you can read this, your seek push webhook is configured correctly.")
	if err != nil {
		return err
	}
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// buildWebhookRequest constructs the POST for one target + payload,
// per-format. See docs/prd/archive/feature-mobile-push.md §D6.
func buildWebhookRequest(t WebhookTarget, event, title, body string) (*http.Request, error) {
	switch t.Format {
	case FormatNtfy:
		// ntfy.sh: plain-text body, metadata in headers (NOT JSON body).
		req, err := http.NewRequest(http.MethodPost, t.URL, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Title", title)
		req.Header.Set("Tags", event)
		return req, nil
	case FormatSlack:
		return jsonRequest(t.URL, map[string]string{"text": title + "\n" + body})
	case FormatDiscord:
		return jsonRequest(t.URL, map[string]string{"content": "**" + title + "**\n" + body})
	case FormatTemplate:
		// User-defined JSON body. Substitute placeholders with JSON-ESCAPED
		// values so a title/body containing quotes or newlines can't break
		// the payload. The rendered result must be valid JSON.
		rendered := t.Template
		rendered = strings.ReplaceAll(rendered, "{{title}}", jsonEscape(title))
		rendered = strings.ReplaceAll(rendered, "{{body}}", jsonEscape(body))
		rendered = strings.ReplaceAll(rendered, "{{event}}", jsonEscape(event))
		if !json.Valid([]byte(rendered)) {
			return nil, fmt.Errorf("template did not render to valid JSON (check {{...}} placeholders sit inside JSON string values)")
		}
		req, err := http.NewRequest(http.MethodPost, t.URL, strings.NewReader(rendered))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		return req, nil
	case FormatRaw, "":
		return jsonRequest(t.URL, map[string]string{"event": event, "title": title, "body": body})
	default:
		return nil, fmt.Errorf("unknown webhook format %q", t.Format)
	}
}

// jsonEscape returns s escaped for insertion inside a JSON string literal
// (quotes, backslashes, newlines, control chars) WITHOUT the surrounding
// quotes — so it can be dropped into a template's "...{{title}}..." slot
// and still yield valid JSON.
func jsonEscape(s string) string {
	b, err := json.Marshal(s)
	if err != nil || len(b) < 2 {
		return ""
	}
	return string(b[1 : len(b)-1]) // strip the surrounding quotes
}

func jsonRequest(rawURL string, payload any) (*http.Request, error) {
	buf, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(buf))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}
