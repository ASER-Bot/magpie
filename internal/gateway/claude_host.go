package gateway

import (
	"log"
	"os"
	"strconv"
	"time"

	"github.com/yetone/magpie/internal/claudetui"
)

func claudeInitTimeout(tui bool) time.Duration {
	if tui {
		return tuiInitWait + claudetui.ReadyExtension()
	}
	if d, e := time.ParseDuration(os.Getenv("MAGPIE_CLAUDE_PRINT_INIT")); e == nil && d > controlWait && d <= 5*time.Minute {
		return d
	}
	return controlWait
}
func claudeIdleCount() int {
	n, _ := strconv.Atoi(os.Getenv("MAGPIE_CLAUDE_IDLE_COUNT"))
	if n > 0 && n < idleMost {
		return n
	}
	return idleMost
}
func claudeIdleRSS(budget, share int64) (int64, bool) {
	n, e := strconv.ParseInt(os.Getenv("MAGPIE_CLAUDE_IDLE_MIB"), 10, 32)
	if e == nil && share == 2 && n > 0 && n<<20 < budget {
		return n << 20, true
	}
	return budget, false
}

// claudeParkRoomWait optionally shortens roomParkLongest when a queued
// request waits for room held by a run parked on tool results.
func claudeParkRoomWait() time.Duration {
	d, e := time.ParseDuration(os.Getenv("MAGPIE_CLAUDE_PARK_WAIT"))
	if e == nil && d > 0 && d < roomParkLongest {
		return d
	}
	return roomParkLongest
}

// Use a separate timer for the process. Shortening the session timer
// would discard the transcript and defeat resume. Called with b.mu held.
func (b *subscriptionBridge) expireIdleCLI(r *subscriptionRun, key string) {
	if r.idleAlarm != nil {
		r.idleAlarm.Stop()
	}
	d, e := time.ParseDuration(os.Getenv("MAGPIE_CLAUDE_IDLE_TIMEOUT"))
	if e != nil || d <= 0 || d >= idleLongest {
		return
	}
	at := r.idleAt
	r.idleAlarm = time.AfterFunc(d, func() {
		defer contained("Claude idle timeout")
		b.releaseIdleCLI(r, key, "idle timeout", at)
	})
}

func claudeStats() bool { return os.Getenv("MAGPIE_CLAUDE_STATS") == "1" }
func logClaudeTurn(req *Request, run *subscriptionRun, usage *Usage, code int) {
	if !claudeStats() {
		return
	}
	claudeRoom.mu.Lock()
	live, waiting := claudeRoom.live, claudeRoom.waiting
	claudeRoom.mu.Unlock()
	log.Printf("claude_policy event=turn tui=%t path=%s images=%d code=%d cache_read=%d cache_creation=%d live=%d waiting=%d", run.tui, req.claudePath, countImages(req.Messages), code, usage.CacheRead, usage.CacheWrite, live, waiting)
}
