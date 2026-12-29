package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

func TestClaudeAgentSummaryPolicy(t *testing.T) {
	for input, want := range map[string]string{
		"":            "",
		"0":           "",
		"false":       "",
		"allow":       "",
		"5m":          "5m",
		"5M":          "5m",
		"block_all":   "block_all",
		"block-all":   "block_all",
		"block":       "block_all",
		"off":         "block_all",
		"deny":        "block_all",
		"all":         "block_all",
		"branch_only": "branch_only",
		"branch-only": "branch_only",
		"typo":        "branch_only",
	} {
		t.Setenv("MAGPIE_CLAUDE_AGENT_SUMMARY", input)
		if got := claudeAgentSummaryMode(); got != want {
			t.Fatalf("mode(%q) = %q, want %q", input, got, want)
		}
	}

	summaryReq := &Request{
		askedTTL: "1h",
		Messages: []Message{
			{Role: "user", Parts: []Part{{Kind: Text, Text: "task"}}},
			{Role: "assistant", Parts: []Part{{Kind: Text, Text: "working"}}},
			{Role: "user", Parts: []Part{{Kind: Text, Text: "Describe your most recent action in 3-5 words."}}},
		},
	}
	normalReq := &Request{
		askedTTL: "1h",
		Messages: []Message{
			{Role: "user", Parts: []Part{{Kind: Text, Text: "task"}}},
			{Role: "assistant", Parts: []Part{{Kind: Text, Text: "working"}}},
			{Role: "user", Parts: []Part{{Kind: Text, Text: "continue"}}},
		},
	}

	t.Run("5m_mode_forces_5m_ttl_for_summary_only", func(t *testing.T) {
		t.Setenv("MAGPIE_CLAUDE_AGENT_SUMMARY", "5m")
		if got := runTTLForAccount(summaryReq, nil, ""); got != "5m" {
			t.Fatalf("summary ttl = %q, want 5m", got)
		}
		if got := runTTLForAccount(normalReq, nil, ""); got != "1h" {
			t.Fatalf("normal ttl = %q, want 1h", got)
		}
	})

	const coldSummaryBody = `{"model":"claude-sonnet-5","max_tokens":100,"system":"rules B","messages":[{"role":"user","content":"task"},{"role":"assistant","content":"working"},{"role":"user","content":"Describe your most recent action in 3-5 words."}]}`
	const normalColdBody = `{"model":"claude-sonnet-5","max_tokens":100,"system":"rules C","messages":[{"role":"user","content":"task"},{"role":"assistant","content":"working"},{"role":"user","content":"continue"}]}`

	t.Run("branch_only_blocks_cold_without_claiming_room_and_allows_live_reuse", func(t *testing.T) {
		logs := keepLog(t)
		t.Setenv("MAGPIE_CLAUDE_AGENT_SUMMARY", "branch_only")
		t.Setenv("MAGPIE_CLAUDE_STATS", "1")
		h := newResumeHarness(t)
		// Establish one live idle run for "rules A" with ("task" -> "ok").
		h.ask("rules A", "task")
		before := len(h.runs())

		// Fill claudeRoom completely so any attempt to take a slot would block/503.
		freshRoom(t, 1)
		oldWait := claudeRoomWait
		claudeRoomWait = 50 * time.Millisecond
		t.Cleanup(func() { claudeRoomWait = oldWait })
		release, err := claudeRoom.take(t.Context(), "busy parent")
		if err != nil {
			t.Fatal(err)
		}
		defer release(false)

		w := httptest.NewRecorder()
		code, msg := h.s.serveClaudeSubscription(w, httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, h.p, "claude-sonnet-5", []byte(coldSummaryBody), &Usage{})
		if code != 400 || !strings.Contains(msg, "agent summary cold start blocked") || w.Header().Get("X-Should-Retry") != "false" {
			t.Fatalf("cold summary: code=%d retry=%q msg=%q", code, w.Header().Get("X-Should-Retry"), msg)
		}
		if len(h.runs()) != before {
			t.Fatalf("cold summary started a CLI: before=%d after=%d", before, len(h.runs()))
		}
		if !strings.Contains(logs.String(), "claude_policy event=history reason=agent_summary_cold") {
			t.Fatalf("missing history policy log: %s", logs.String())
		}

		// A summary continuing the live idle run ("rules A") still succeeds and reuses it.
		liveSummaryBody := `{"model":"claude-sonnet-5","max_tokens":100,"system":"rules A","tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"task"},{"role":"assistant","content":"ok"},{"role":"user","content":"Describe your most recent action in 3-5 words."}]}`
		code, msg = h.s.serveClaudeSubscription(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, h.p, "claude-sonnet-5", []byte(liveSummaryBody), &Usage{})
		if code != 200 || len(h.runs()) != before {
			t.Fatalf("live summary reuse failed: code=%d msg=%q starts=%d", code, msg, len(h.runs())-before)
		}
	})

	t.Run("block_all_blocks_live_branched_cold_and_short_without_touching_live_run", func(t *testing.T) {
		logs := keepLog(t)
		t.Setenv("MAGPIE_CLAUDE_AGENT_SUMMARY", "block_all")
		t.Setenv("MAGPIE_CLAUDE_STATS", "1")
		h := newResumeHarness(t)
		// Establish one live idle run for "rules A" with ("task" -> "ok").
		h.ask("rules A", "task")
		before := len(h.runs())

		// Fill claudeRoom completely so any attempt to take a slot or branch would fail/503.
		freshRoom(t, 1)
		oldWait := claudeRoomWait
		claudeRoomWait = 50 * time.Millisecond
		t.Cleanup(func() { claudeRoomWait = oldWait })
		release, err := claudeRoom.take(t.Context(), "busy parent")
		if err != nil {
			t.Fatal(err)
		}
		released := false
		releaseOnce := func() {
			if !released {
				released = true
				release(false)
			}
		}
		defer releaseOnce()

		liveSummaryBody := `{"model":"claude-sonnet-5","max_tokens":100,"system":"rules A","tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"task"},{"role":"assistant","content":"ok"},{"role":"user","content":"Describe your most recent action in 3-5 words."}]}`
		shortSummaryBody := `{"model":"claude-haiku-5-5","max_tokens":100,"system":"You write a 3-5 word progress label for a background agent, from short notes about what it is doing.","messages":[{"role":"user","content":"<task>\ncheck logs\n</task>\nDescribe the agent's most recent action in 3-5 words using present tense (-ing)."}]}`

		for _, tc := range []struct {
			name string
			body string
		}{
			{"live_full_summary", liveSummaryBody},
			{"cold_full_summary", coldSummaryBody},
			{"short_notes_summary", shortSummaryBody},
		} {
			w := httptest.NewRecorder()
			code, msg := h.s.serveClaudeSubscription(w, httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, h.p, "claude-sonnet-5", []byte(tc.body), &Usage{})
			if code != 400 || !strings.Contains(msg, "agent summary blocked") || w.Header().Get("X-Should-Retry") != "false" {
				t.Fatalf("%s: code=%d retry=%q msg=%q", tc.name, code, w.Header().Get("X-Should-Retry"), msg)
			}
			if len(h.runs()) != before {
				t.Fatalf("%s started a CLI: before=%d after=%d", tc.name, before, len(h.runs()))
			}
		}
		if !strings.Contains(logs.String(), "claude_policy event=history reason=agent_summary_blocked") {
			t.Fatalf("missing block_all policy log: %s", logs.String())
		}

		// The existing live idle run must remain intact and still serve normal turns.
		liveNormalBody := `{"model":"claude-sonnet-5","max_tokens":100,"system":"rules A","tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"task"},{"role":"assistant","content":"ok"},{"role":"user","content":"continue work"}]}`
		code, msg := h.s.serveClaudeSubscription(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, h.p, "claude-sonnet-5", []byte(liveNormalBody), &Usage{})
		if code != 200 || len(h.runs()) != before {
			t.Fatalf("live normal turn after block_all failed: code=%d msg=%q starts=%d", code, msg, len(h.runs())-before)
		}

		// A normal toolless message whose system prompt is unrelated must not be blocked.
		releaseOnce()
		normalOneOff := `{"model":"claude-haiku-5-5","max_tokens":100,"system":"You are helpful.","messages":[{"role":"user","content":"Describe the agent's most recent action in 3-5 words"}]}`
		code, msg = h.s.serveClaudeSubscription(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, h.p, "claude-haiku-5-5", []byte(normalOneOff), &Usage{})
		if code != 200 {
			t.Fatalf("unrelated user turn wrongly blocked: code=%d msg=%q", code, msg)
		}
	})

	t.Run("branch_only_keeps_normal_cold_and_default_keeps_upstream", func(t *testing.T) {
		h := newResumeHarness(t)
		t.Setenv("MAGPIE_CLAUDE_AGENT_SUMMARY", "branch_only")
		code, msg := h.s.serveClaudeSubscription(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, h.p, "claude-sonnet-5", []byte(normalColdBody), &Usage{})
		if code != 200 {
			t.Fatalf("normal cold turn blocked: code=%d msg=%q", code, msg)
		}
		t.Setenv("MAGPIE_CLAUDE_AGENT_SUMMARY", "")
		code, msg = h.s.serveClaudeSubscription(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/messages", nil), provider.Anthropic, h.p, "claude-sonnet-5", []byte(coldSummaryBody), &Usage{})
		if code != 200 {
			t.Fatalf("default mode blocked cold summary: code=%d msg=%q", code, msg)
		}
	})
}
