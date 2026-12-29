package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestClaudeRecoveryDoesNotReissue(t *testing.T) {
	t.Setenv("MAGPIE_CLAUDE_BLOCK_RECOVERY_REPLAY", "1")
	h := newScriptHarness(t, "ok", `case " $* " in *" --resume "*) exit 1;; esac`)
	h.ask("rules A", "a1")
	for i := range idleMost {
		h.ask(strings.Repeat("b", i+1), "x")
	}
	before := len(h.runs())
	body := []byte(`{"model":"claude-sonnet-5","max_tokens":100,"system":"rules A","tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"a1"},{"role":"assistant","content":"ok"},{"role":"user","content":"a2"}]}`)
	ask := func() (int, string) {
		return h.s.serveClaudeSubscription(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, h.p, "claude-sonnet-5", body, &Usage{})
	}
	code, msg := ask()
	if code != 400 || !strings.Contains(msg, "resume_failed") || len(h.runs()) != before+1 {
		t.Fatalf("code %d, %q, starts %d", code, msg, len(h.runs())-before)
	}
	t.Setenv("MAGPIE_CLAUDE_MAX_HISTORY_BYTES", "100")
	if code, msg := ask(); code != 400 || !strings.Contains(msg, "cold") || len(h.runs()) != before+1 {
		t.Fatalf("cold history %d %q", code, msg)
	}
	t.Setenv("MAGPIE_CLAUDE_MAX_HISTORY_BYTES", "")
	if code, msg := ask(); code != 200 {
		t.Fatalf("legitimate fresh history %d %q", code, msg)
	}
}
