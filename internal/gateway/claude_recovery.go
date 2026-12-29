package gateway

import (
	"errors"
	"log"
	"os"
	"strconv"
)

// A fresh client history has no recovery reason. The optional byte
// ceiling also covers cold histories (including branches and compact).
func (r *Request) checkClaudeReplay(reason string, uncertain bool) error {
	limit := os.Getenv("MAGPIE_CLAUDE_MAX_HISTORY_BYTES")
	block := reason != "" && blockClaudeRecovery()
	if limit != "" && hasReply(r.Messages) {
		n, err := strconv.Atoi(limit)
		block = block || err != nil || n < 0 || r.historyBytes <= 0 || r.historyBytes > n
	}
	if reason == "" {
		reason = "cold"
	}
	if block || limit != "" || os.Getenv("MAGPIE_CLAUDE_STATS") == "1" {
		log.Printf("claude_policy event=history reason=%s messages=%d images=%d request_bytes=%d uncertain=%t blocked=%t", reason, len(r.Messages), countImages(r.Messages), r.historyBytes, uncertain, block)
	}
	if block {
		return claudeStop("history replay blocked: " + reason)
	}
	return nil
}

func blockClaudeRecovery() bool {
	return strictInteractiveClaude() || os.Getenv("MAGPIE_CLAUDE_BLOCK_RECOVERY_REPLAY") == "1"
}

var errClaudeCacheChange = errors.New("client cache marks changed; restart Claude Code")

// A known configuration transition is a cold start, subject to the
// optional history limit. Never clear evidence of a failed restoration.
func (r *Request) changedClaudeContext(reason string) {
	if r.recovery == "live_unavailable" && !r.resumeUncertain {
		r.recovery = ""
	}
	if blockClaudeRecovery() || claudeStats() {
		log.Printf("claude_policy event=context_changed reason=%s", reason)
	}
}
