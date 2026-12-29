package claudetui

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func TestShimSingleEnter(t *testing.T) {
	env := []string{SingleEnterEnv + "=1", "FAKE_SENT_WAIT=50ms"}
	args := append([]string{fakePath(t)}, pArgs...)
	out := runShim(t, append(env, "FAKE_SWALLOW=all"), args, []string{"hello"}, 2)
	if !strings.Contains(fmt.Sprint(out[1]["result"]), "Enter pressed 1 times") {
		t.Fatalf("unexpected result %.250v", out[1])
	}
	out = runShim(t, append(env, "FAKE_BUSY_DELAY=950ms"), args, []string{"delayed"}, 3)
	if out[2]["is_error"] != false || !strings.Contains(fmt.Sprint(out[1]["message"]), "echo: delayed") {
		t.Fatal("busy transcript did not arrive")
	}
}
func TestShimSingleEnterSizes(t *testing.T) {
	for _, kb := range []int{11, 256, 377, 1024} {
		t.Run(fmt.Sprint(kb), func(t *testing.T) {
			msg := "head " + strings.Repeat("z", (kb<<10)-10) + " tail"
			out := runShim(t, []string{SingleEnterEnv + "=1", "FAKE_SENT_WAIT=250ms"}, append([]string{fakePath(t)}, pArgs...), []string{msg}, 3)
			content := out[1]["message"].(map[string]any)["content"].([]any)
			echo := content[0].(map[string]any)["text"].(string)
			plain := regexp.MustCompile(`\n?</?pasted_content id="\d+">\n?`).ReplaceAllString(echo, "")
			if out[2]["is_error"] != false || plain != "echo: "+msg {
				t.Fatalf("incomplete %d KiB turn", kb)
			}
		})
	}
}
