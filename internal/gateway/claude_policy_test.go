package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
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
	if claudeTry(ctx).repeated() || !claudeTry(ctx).repeated() {
		t.Fatal("attempt guard")
	}
}

func TestClaudeStrictAllowUsageRead(t *testing.T) {
	t.Setenv(strictEnv, "1")
	for input, wantAllowed := range map[string]bool{
		"":      false,
		"0":     false,
		"false": false,
		"typo":  false,
		"1":     true,
		"true":  true,
		"YES":   true,
		"on":    true,
	} {
		t.Setenv("MAGPIE_CLAUDE_ALLOW_USAGE_READ", input)
		err := allowClaudePrint("usage")
		if (err == nil) != wantAllowed {
			t.Fatalf("allowClaudePrint(usage) with MAGPIE_CLAUDE_ALLOW_USAGE_READ=%q: err=%v, wantAllowed=%v", input, err, wantAllowed)
		}
	}

	t.Setenv("MAGPIE_CLAUDE_ALLOW_USAGE_READ", "1")
	if cmd, err := (claudeCLI{path: "claude"}).printCommand(t.Context(), "usage", "-p", "/usage"); err != nil || cmd == nil {
		t.Fatalf("usage printCommand blocked when allowed: cmd=%v err=%v", cmd, err)
	}
	if err := askClaudeOn(t.Context(), claudeCLI{path: "claude"}, "", "haiku"); err == nil {
		t.Fatal("warm-up/probe Print must stay blocked")
	}
	for _, reason := range []string{"", "off", "no-shim", "image", "third-party", "unpasted", "auto-mode", "cache-marks", "warm-up or probe", "unknown"} {
		if cmd, err := (claudeCLI{path: "claude"}).printCommand(t.Context(), reason, "-p"); err == nil || cmd != nil {
			t.Fatalf("reason %q must stay blocked: cmd=%v err=%v", reason, cmd, err)
		}
	}
	h := newResumeHarness(t)
	if code, _, _, _ := askImage(t, h, false, false); code != 400 || len(h.runs()) != 0 {
		t.Fatalf("chat Print fallback must stay blocked: code=%d runs=%d", code, len(h.runs()))
	}
}

func TestClaudeStrictActiveRetry(t *testing.T) {
	t.Setenv(strictEnv, "1")
	h := newBusyRetryHarness(t, "interactive")
	first := h.ask("[" + rmsg("user", "first") + "]")
	conv := "[" + rmsg("user", "first") + "," + rmsg("assistant", first) + "," + rmsg("user", "and run the tests") + "]"
	previous := h.heard()
	done := h.send(conv)
	t.Cleanup(func() { h.s.subscription.abortAll(); <-done })
	eventually(t, "busy turn", func() bool { return strings.Contains(h.read(), "and run the tests") && h.heard() != previous })
	code, msg := h.s.serveClaudeSubscription(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, h.p, "claude-sonnet-5", []byte(h.body(conv)), &Usage{})
	if code != 400 || !strings.Contains(msg, "in flight") || len(h.toldBy()) != 1 {
		t.Fatalf("code %d msg %.180s runs %d", code, msg, len(h.toldBy()))
	}
}
func TestClaudeStrictLostAnswer(t *testing.T) {
	t.Setenv(strictEnv, "1")
	w := httptest.NewRecorder()
	if code, msg := claudeReplyFailure(w, "Claude Code", 502, "private"); code != 400 || strings.Contains(msg, "private") || retryable(code, []byte(msg)) {
		t.Fatal(code, msg)
	}
	if code, _ := claudeReplyFailure(w, "Claude Code", 429, "limit"); code != 429 || w.Header().Get("X-Should-Retry") != "false" {
		t.Fatal(code)
	}
	if code, _ := claudeReplyFailure(w, "other", 502, ""); code != 502 {
		t.Fatal(code)
	}
}

func TestClaudeStrictDoesNotRememberFailures(t *testing.T) {
	t.Setenv(strictEnv, "1")
	t.Run("refusal", func(t *testing.T) {
		h, path := tuiThirdPartyHarness(t, "", "")
		const system = "same agent"
		for i := 1; i <= 2; i++ {
			code, msg, _, _ := askThirdParty(t, h, system, false)
			if code != 400 || !strings.Contains(msg, "service refused") || helperStarts(path) != i || h.s.subscription.tuiRefused(&Request{System: system}) {
				t.Fatalf("turn %d: status=%d starts=%d reason=%s", i, code, helperStarts(path), msg)
			}
		}
		h.s.subscription.refusedTUI(&Request{System: system}) // prior non-strict refusal
		askThirdParty(t, h, system, false)
		if helperStarts(path) != 3 {
			t.Fatal("used a cached Print decision")
		}
	})
	t.Run("image", func(t *testing.T) {
		h, _ := unpastedHarness(t)
		if code, _, _, _ := askImage(t, h, true, false); code != 400 || h.s.subscription.imagesUnpasted() {
			t.Fatal("recorded image failure")
		}
	})
}

func TestClaudeStrictPreflightDoesNotClaim(t *testing.T) {
	t.Setenv(strictEnv, "1")
	h, path := tuiHelperHarness(t, "")
	freshRoom(t, 1)
	old := claudeRoomWait
	claudeRoomWait = 40 * time.Millisecond
	t.Cleanup(func() { claudeRoomWait = old })
	r := withClaudeAttempt(httptest.NewRequest("POST", "/v1/messages", nil))
	candidate := h.p
	ask := func(body string) int {
		code, _ := h.s.serveClaudeSubscription(httptest.NewRecorder(), r, provider.Anthropic, candidate, "claude-sonnet-5", []byte(body), &Usage{})
		return code
	}
	const body = `{"model":"claude-sonnet-5","max_tokens":40,"messages":[{"role":"user","content":"hello"}]}`
	if ask(strings.Replace(body, `"hello"`, `[{"type":"image","source":{"type":"url","url":"http://127.0.0.1:1/image.png"}}]`, 1)) != 400 || claudeTry(r.Context()).started.Load() {
		t.Fatal("image preflight claimed turn")
	}
	// TestMain disables Claude downloads. No executable is started.
	find := claudeFind
	claudeFind = func() string { return "" }
	missing := ask(body)
	claudeFind = find
	if missing != 503 || claudeTry(r.Context()).started.Load() {
		t.Fatalf("missing CLI claimed turn: %d", missing)
	}
	release, err := claudeRoom.take(t.Context(), "test")
	if err != nil {
		t.Fatal(err)
	}
	code := ask(body)
	release(false)
	if code != 503 || claudeTry(r.Context()).started.Load() {
		t.Fatalf("capacity preflight %d", code)
	}
	candidate.Account = &provider.Account{Agent: "claude", User: "second"}
	first := ask(body)
	candidate = h.p
	if first != 200 || ask(body) != 400 || helperStarts(path) != 1 {
		t.Fatal("preflight must leave one launch available")
	}
}
func TestClaudeStrictKnownFailures(t *testing.T) {
	t.Setenv(strictEnv, "1")
	for status, reason := range map[int]string{502: claudeTUIErrLead + " failed to start", 503: "service unavailable", 529: "Overloaded"} {
		w := httptest.NewRecorder()
		if c, m := claudeReplyFailure(w, "Claude Code", status, reason); c != status || m != reason || w.Header().Get("X-Should-Retry") != "false" {
			t.Fatalf("%d %q", c, m)
		}
	}
}
