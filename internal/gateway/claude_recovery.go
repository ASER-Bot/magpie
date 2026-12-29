package gateway

import (
	"errors"
	"log"
	"os"
	"strconv"
	"strings"
)

// claudeAgentSummaryMode controls how Claude Code's sub-agent progress
// summaries behave:
//   - "": upstream default
//   - "branch_only": reuse a live/shelved/branched session; reject cold
//     multi-turn history starts before taking a room slot
//   - "block_all": reject all agent progress summaries (full-context
//     live/branched/cold and short notes-only) before matching or claiming
//     a room slot
//   - "5m": allow cold starts but force 5m cache TTL instead of 1h
func claudeAgentSummaryMode() string {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MAGPIE_CLAUDE_AGENT_SUMMARY"))) {
	case "", "0", "false", "default", "allow":
		return ""
	case "5m":
		return "5m"
	case "block_all", "block-all", "block", "off", "deny", "all":
		return "block_all"
	default:
		return "branch_only"
	}
}

const claudeShortSummarySystemPrefix = "You write a 3-5 word progress label for a background agent"

// claudeAgentSummaryAsk matches both Claude Code's full-context progress
// summary fork ("Describe your ... in 3-5 words") and its short notes-only
// progress summary ("Describe the agent's most recent action in 3-5 words"
// paired with the built-in progress-label system prompt).
func claudeAgentSummaryAsk(req *Request) bool {
	if req == nil {
		return false
	}
	if agentSummaryReq(req) {
		return true
	}
	if len(req.Tools) > 0 || len(req.Messages) == 0 {
		return false
	}
	if !strings.HasPrefix(strings.TrimSpace(req.System), claudeShortSummarySystemPrefix) {
		return false
	}
	last := req.Messages[len(req.Messages)-1]
	if last.Role != "user" || len(last.Parts) == 0 {
		return false
	}
	for i := len(last.Parts) - 1; i >= 0; i-- {
		if last.Parts[i].Kind == Text {
			return strings.Contains(last.Parts[i].Text, "Describe the agent's most recent action in 3-5 words")
		}
	}
	return false
}

func (r *Request) checkClaudeAgentSummaryBlocked() error {
	if claudeAgentSummaryMode() != "block_all" || !claudeAgentSummaryAsk(r) {
		return nil
	}
	log.Printf("claude_policy event=history reason=agent_summary_blocked messages=%d images=%d request_bytes=%d uncertain=false blocked=true", len(r.Messages), countImages(r.Messages), r.historyBytes)
	return claudeStop("agent summary blocked")
}

func (r *Request) checkClaudeAgentSummaryCold() error {
	mode := claudeAgentSummaryMode()
	if mode == "block_all" {
		return r.checkClaudeAgentSummaryBlocked()
	}
	if mode != "branch_only" || !agentSummaryReq(r) || !hasReply(r.Messages) {
		return nil
	}
	log.Printf("claude_policy event=history reason=agent_summary_cold messages=%d images=%d request_bytes=%d uncertain=false blocked=true", len(r.Messages), countImages(r.Messages), r.historyBytes)
	return claudeStop("agent summary cold start blocked")
}

// A fresh client history has no recovery reason. The optional byte
// ceiling also covers cold histories (including branches and compact).
func (r *Request) checkClaudeReplay(reason string, uncertain bool) error {
	if reason == "" {
		if err := r.checkClaudeAgentSummaryCold(); err != nil {
			return err
		}
	}
	limit := os.Getenv("MAGPIE_CLAUDE_MAX_HISTORY_BYTES")
	block := reason != "" && blockClaudeRecovery()
	if reason != "" && !block && claudeAgentSummaryMode() == "branch_only" && agentSummaryReq(r) && hasReply(r.Messages) {
		block = true
	}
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
