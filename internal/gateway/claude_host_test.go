package gateway

import (
	"strings"
	"testing"
	"time"
)

func TestClaudeIdleLimits(t *testing.T) {
	t.Setenv("MAGPIE_CLAUDE_STATS", "1")
	t.Setenv("MAGPIE_CLAUDE_IDLE_COUNT", "1")
	t.Setenv("MAGPIE_CLAUDE_IDLE_MIB", "384")
	if n, ok := claudeIdleRSS(950<<20, 2); !ok || n != 384<<20 {
		t.Fatal(n)
	}
	if _, ok := claudeIdleRSS(1424<<20, 3); ok {
		t.Fatal("parked run capped")
	}
	h := newResumeHarness(t)
	h.ask("A", "one")
	h.ask("B", "two")
	b := h.s.subscription
	eventually(t, "idle limit", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.idle) == 1 && len(b.shelf) == 1 })
	t.Setenv("MAGPIE_CLAUDE_IDLE_TIMEOUT", "200ms")
	h.ask("A", "one", "three")
	eventually(t, "idle timeout", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.idle) == 0 && len(b.shelf) == 2 })
	h.ask("A", "one", "three", "four")
	resumes := 0
	for _, log := range h.runs() {
		if strings.Contains(log, "--resume ") {
			resumes++
		}
	}
	if resumes != 2 {
		t.Fatal(resumes)
	}
}
func TestClaudeSeparateInitBudgets(t *testing.T) {
	t.Setenv("MAGPIE_CLAUDE_PRINT_INIT", "30s")
	t.Setenv("MAGPIE_CLAUDE_TUI_READY", "75s")
	if claudeInitTimeout(false) != 30*time.Second || claudeInitTimeout(true) != 95*time.Second || controlWait != 10*time.Second {
		t.Fatal("init timeout scopes")
	}
}
