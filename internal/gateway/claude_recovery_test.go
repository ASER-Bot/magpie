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

func TestClaudeProtectedCacheTransition(t *testing.T) {
	t.Setenv("MAGPIE_CLAUDE_BLOCK_RECOVERY_REPLAY", "1")
	checkClaudeClientCachePrefixRestart(t)
}

func TestClaudeProtectedShelfFailures(t *testing.T) {
	t.Setenv("MAGPIE_CLAUDE_BLOCK_RECOVERY_REPLAY", "1")
	for _, kind := range []string{"session_missing", "shelf_write_incomplete", "shelf_cut_failed", "session_directory_changed"} {
		t.Run(kind, func(t *testing.T) {
			logs := keepLog(t)
			h := newResumeHarness(t)
			h.ask("s", "one")
			b := h.s.subscription
			b.mu.Lock()
			var r *subscriptionRun
			for _, run := range b.idle {
				r = run
				break
			}
			if r == nil {
				b.mu.Unlock()
				t.Fatal("no idle run")
			}
			key := r.idleKey
			b.shelve(r, false)
			delete(b.idle, key)
			r.idleKey = ""
			s := b.shelf[key]
			switch kind {
			case "session_directory_changed":
				// The file is still available, but the lookup paths changed.
				s.sessions = append(s.sessions, t.TempDir())
			case "session_missing":
				s.session = "absent"
			case "shelf_write_incomplete":
				s.written = make(chan struct{})
				close(s.written)
				s.whole = false
			case "shelf_cut_failed":
				delete(b.shelf, key)
				s.key = "side"
				s.loose = nil // bypass rewritten-turn matching and exercise cutBehind
				s.behind = key
				s.behindLine = "absent"
				b.shelf[s.key] = s
			}
			b.mu.Unlock()
			<-r.abort()
			code, msg := h.askCode("s", "one", "two")
			if kind == "session_directory_changed" {
				if code != 200 || len(h.runs()) != 2 || !strings.Contains(logs.String(), "event=context_changed reason="+kind) {
					t.Fatalf("status %d reason %.160s starts %d", code, msg, len(h.runs()))
				}
				return
			}
			if code != 400 || !strings.Contains(msg, kind) || len(h.runs()) != 1 {
				t.Fatalf("status %d reason %.160s starts %d", code, msg, len(h.runs()))
			}
		})
	}
}
