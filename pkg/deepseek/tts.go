// Standalone TTS API (POST /v1/tools/tts): one JSON request, raw audio bytes
// back with no envelope; billed per billing character.
package deepseek

import (
	"context"
	"errors"
	"fmt"
	"io"
	"unicode"
)

// endpointTTS is the standalone TTS API path (api-docs.deepseek.com
// /guides/tts), versioned under /v1 like the rest of the tool family.
const endpointTTS = "/v1/tools/tts"

// TTS limits: 10,000 billing characters (Han count 2) and a 64 KiB body, which
// the char cap already makes unreachable; output wav or pcm (24 kHz 16-bit
// mono).
const (
	TTSMaxBillableChars = 10_000
	TTSMaxBodyBytes     = 64 << 10
)

// Voices offered by the published reference. Empty VoiceID means "let
// the server default apply" (stella).
const (
	TTSVoiceStella = "stella"
	TTSVoiceTide   = "tide"
)

// Output formats: WAV is self-describing; PCM is headerless 24 kHz 16-bit
// mono. Empty Format takes the server default.
const (
	TTSAudioWAV = "wav"
	TTSAudioPCM = "pcm"
)

// TTSRequest is the text to synthesize.
type TTSRequest struct {
	// Text is the full text to speak. Markdown filtering happens
	// server-side and is on by default; the client sends text verbatim.
	Text string `json:"text"`
	// VoiceID is one of TTSVoiceStella / TTSVoiceTide, or "" for the
	// server default.
	VoiceID string `json:"voice_id,omitempty"`
	// Format is one of TTSAudioWAV / TTSAudioPCM, or "" for the server
	// default.
	Format string `json:"format,omitempty"`
}

// TTS synthesizes one clip and returns the raw audio bytes. Only a nil error
// is billable: price TTSBillableChars(req.Text), as the response carries no
// billing fields.
func (c *Client) TTS(ctx context.Context, req *TTSRequest) ([]byte, error) {
	if req == nil {
		return nil, errors.New("deepseek: nil tts request")
	}
	if n := TTSBillableChars(req.Text); n == 0 {
		return nil, errors.New("deepseek: tts text is empty")
	} else if n > TTSMaxBillableChars {
		return nil, fmt.Errorf("deepseek: tts text must be ≤%d billing characters (Han counts 2), got %d", TTSMaxBillableChars, n)
	}
	// No 64 KiB body gate: 10,000 billing chars marshal to at most ~60 KB, so
	// the char cap covers it.
	switch req.VoiceID {
	case "", TTSVoiceStella, TTSVoiceTide:
	default:
		return nil, fmt.Errorf("deepseek: tts voice_id must be %q or %q (or empty for the default), got %q", TTSVoiceStella, TTSVoiceTide, req.VoiceID)
	}
	switch req.Format {
	case "", TTSAudioWAV, TTSAudioPCM:
	default:
		return nil, fmt.Errorf("deepseek: tts format must be %q or %q (opus is websocket-only), got %q", TTSAudioWAV, TTSAudioPCM, req.Format)
	}

	return retryCall(ctx, func() ([]byte, error) {
		resp, err := c.do(ctx, endpointTTS, req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()

		// Read before the status check so an error body reaches parseAPIError.
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("deepseek: read tts audio: %w", err)
		}
		if resp.StatusCode/100 != 2 {
			return nil, parseAPIError(resp.StatusCode, body)
		}
		if len(body) == 0 {
			return nil, errors.New("deepseek: tts returned an empty audio body")
		}
		return body, nil
	})
}

// TTSBillableChars returns text's billing character count: every rune counts
// one, Han characters count two (汉字算 2 字符 — the published billing rule).
func TTSBillableChars(text string) int {
	n := 0
	for _, r := range text {
		n++
		if unicode.Is(unicode.Han, r) {
			n++
		}
	}
	return n
}
