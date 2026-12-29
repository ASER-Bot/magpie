package claudetui

import (
	"os"
	"time"
)

const ReadyEnv = "MAGPIE_CLAUDE_TUI_READY"

// ReadyExtension grows the helper and gateway deadlines by the same amount.
func ReadyExtension() time.Duration {
	d, e := time.ParseDuration(os.Getenv(ReadyEnv))
	if e == nil && d > ReadyWait && d <= 5*time.Minute {
		return d - ReadyWait
	}
	return 0
}
