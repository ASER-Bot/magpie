package gateway

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
)

// This policy belongs to the host running the CLI. A synced setting or
// a provider edit must not silently relax it while a run is alive.
func strictInteractiveClaude() bool {
	switch os.Getenv("MAGPIE_CLAUDE_STRICT_INTERACTIVE") {
	case "", "0", "false":
		return false
	default:
		return true
	}
}

func claudeStop(reason string) error {
	return &tuiRefusal{fmt.Errorf("Claude Code bridge stopped (%s). No automatic resubmission", reason)}
}

func allowClaudePrint(reason string) error {
	if strictInteractiveClaude() {
		return claudeStop("strict interactive: " + reason)
	}
	return nil
}

// Each serve has its own latch, shared across account attempts. Never
// deduplicate by prompt: two agents can legitimately ask the same thing.
type claudeAttempt struct{}

func withClaudeAttempt(r *http.Request) *http.Request {
	if !strictInteractiveClaude() {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), claudeAttempt{}, new(atomic.Bool)))
}
func repeatedClaude(ctx context.Context) bool {
	seen, _ := ctx.Value(claudeAttempt{}).(*atomic.Bool)
	return seen != nil && seen.Swap(true)
}

// Before the first response byte a lost reply would otherwise become a
// retryable 502. Preserve explicit service limits and suppress SDK retry.
func claudeReplyFailure(w http.ResponseWriter, name string, code int, msg string) (int, string) {
	if name != "Claude Code" || !strictInteractiveClaude() {
		return code, msg
	}
	w.Header().Set("X-Should-Retry", "false")
	if code >= 500 || code == 408 {
		return 400, claudeStop(fmt.Sprintf("reply uncertain after CLI submission, status %d", code)).Error()
	}
	return code, msg
}
