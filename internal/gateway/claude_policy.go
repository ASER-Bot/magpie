package gateway

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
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

// allowClaudeUsageRead permits Claude Code's read-only `-p /usage`
// quota query under strict interactive mode. Chat turns, warm-ups and
// probes remain blocked from using Print mode.
func allowClaudeUsageRead() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MAGPIE_CLAUDE_ALLOW_USAGE_READ"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func allowClaudePrint(reason string) error {
	if strictInteractiveClaude() {
		if reason == "usage" && allowClaudeUsageRead() {
			return nil
		}
		return claudeStop("strict interactive: " + reason)
	}
	return nil
}

// Each serve has its own latch, shared across account attempts. Never
// deduplicate by prompt: two agents can legitimately ask the same thing.
type claudeAttempt struct{ started atomic.Bool }
type claudeAttemptKey struct{}

func claudeTry(ctx context.Context) *claudeAttempt {
	a, _ := ctx.Value(claudeAttemptKey{}).(*claudeAttempt)
	return a
}
func (a *claudeAttempt) repeated() bool { return a != nil && a.started.Swap(true) }

func withClaudeAttempt(r *http.Request) *http.Request {
	if !strictInteractiveClaude() {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), claudeAttemptKey{}, new(claudeAttempt)))
}

// Before the first response byte a lost reply would otherwise become a
// retryable 502. Preserve explicit service limits and suppress SDK retry.
func claudeReplyFailure(w http.ResponseWriter, name string, code int, msg string) (int, string) {
	if name != "Claude Code" || !strictInteractiveClaude() {
		return code, msg
	}
	w.Header().Set("X-Should-Retry", "false")
	// A local start diagnostic and explicit unavailability/overload
	// carry useful status. Neither is evidence of a lost answer.
	if strings.Contains(msg, claudeTUIErrLead) || code == http.StatusServiceUnavailable || code == 529 {
		return code, msg
	}
	if code >= 500 || code == 408 {
		return 400, claudeStop(fmt.Sprintf("reply uncertain after CLI submission, status %d", code)).Error()
	}
	return code, msg
}
