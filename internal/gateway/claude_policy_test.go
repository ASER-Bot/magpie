package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
)

const strictEnv = "MAGPIE_CLAUDE_STRICT_INTERACTIVE"

func TestClaudeStrictStopsAtFirstAttempt(t *testing.T) {
	for _, img := range []bool{true, false} {
		for _, stream := range []bool{true, false} {
			t.Run(map[bool]string{true: "image", false: "refusal"}[img], func(t *testing.T) {
				t.Setenv(strictEnv, "1")
				var h *resumeHarness
				var started string
				if img {
					h, started = unpastedHarness(t)
				} else {
					h, started = tuiThirdPartyHarness(t, "", "")
				}
				code, msg, body, _ := askImage(t, h, img, stream)
				if code != 400 || retryable(code, []byte(body)) || !strings.Contains(msg, "No automatic") || helperStarts(started) != 1 || len(h.runs()) != 1 {
					t.Fatalf("code %d msg %q body %.200s starts %d", code, msg, body, len(h.runs()))
				}
			})
		}
	}
}
func TestClaudeStrictNoPrint(t *testing.T) {
	t.Setenv(strictEnv, "1")
	h := newResumeHarness(t)
	if code, _, _, _ := askImage(t, h, false, false); code != 400 {
		t.Fatal(code)
	}
	if _, err := claudeUsage(t.Context(), ""); err == nil {
		t.Fatal("usage allowed")
	}
	if err := askClaudeOn(t.Context(), claudeCLI{path: "claude"}, "", "haiku"); err == nil {
		t.Fatal("probe allowed")
	}
	if len(h.runs()) != 0 {
		t.Fatal("launched Print")
	}
	for _, reason := range []string{"off", "no-shim", "image", "third-party", "unpasted", "auto-mode", "cache-marks", "unknown"} {
		if cmd, err := (claudeCLI{path: "claude"}).printCommand(t.Context(), reason, "-p"); err == nil || cmd != nil {
			t.Fatal(reason)
		}
	}
	ctx := withClaudeAttempt(httptest.NewRequest("POST", "/", nil)).Context()
	if repeatedClaude(ctx) || !repeatedClaude(ctx) {
		t.Fatal("attempt guard")
	}
}
