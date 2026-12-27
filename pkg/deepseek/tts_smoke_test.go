package deepseek_test

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// smokeText is exactly 100 Han runes (ten groups of ten, no punctuation
// — punctuation would bill 1 and break the 200-char evidence) → 200
// billing characters.
const smokeText = "任务已经全部完成现在可以安全地合并新代码所有自动化测试都通过文档检查没有发现问题没有任何遗留的问题了顺利地交付了本次功能感谢每一位同事的付出大家都可以好好地休息期待下个版本继续加油我们继续再创好的佳绩"

func TestTTS_RealAPIStella100(t *testing.T) {
	if testing.Short() {
		t.Skip("real-API test; skipped under -short")
	}
	key := os.Getenv("DEEPSEEK_API_KEY")
	if key == "" {
		t.Skip("DEEPSEEK_API_KEY not set; see this file's header for how to run the TTS smoke")
	}

	// Billing guard BEFORE spending money: the text must count exactly
	// 200, else the console-bill comparison below is meaningless.
	chars := deepseek.TTSBillableChars(smokeText)
	if chars != 200 {
		t.Fatalf("smoke text counts %d billable chars, want exactly 200 (100 Han ×2) — edit smokeText", chars)
	}

	c := deepseek.New(deepseek.WithAPIKey(key))
	wav, err := c.TTS(context.Background(), &deepseek.TTSRequest{
		Text: smokeText, VoiceID: deepseek.TTSVoiceStella, Format: deepseek.TTSAudioWAV,
	})
	if err != nil {
		t.Fatalf("TTS: %v", err)
	}
	if len(wav) < 44 || !bytes.HasPrefix(wav, []byte("RIFF")) || !bytes.Equal(wav[8:12], []byte("WAVE")) {
		t.Fatalf("body is not RIFF/WAVE: %d bytes, head %q", len(wav), preview(wav, 12))
	}
	if len(wav) < 48_000*3 {
		t.Errorf("wav is only %d bytes (<3 s at the documented 24 kHz 16-bit mono rate) — likely not real speech", len(wav))
	}
	if len(wav) > deepseek.ASRMaxBytes {
		t.Errorf("wav %d bytes exceeds the 8 MiB ASR cap", len(wav))
	}
	// The billing evidence: locally counted chars × list rate.
	t.Logf("tts: 100 Han chars → %d billable → cost %s (list) / %s (50%% off), wav %d bytes",
		chars,
		pricing.FormatCost(pricing.TTSCost(chars)),
		pricing.FormatCost(pricing.TTSCost(chars)/2),
		len(wav))
}
