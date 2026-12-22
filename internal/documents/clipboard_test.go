package documents

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPipeToDoesNotWaitForBackgroundChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	// Like xclip: exit at once, leaving a child that holds stderr open.
	if err := pipeTo(ctx, []string{"sh", "-c", "cat >/dev/null; sleep 10 & exit 0"}, "text"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("waited %s for the background child", d)
	}
	err := pipeTo(ctx, []string{"sh", "-c", "echo no display >&2; exit 1"}, "text")
	if err == nil || !strings.Contains(err.Error(), "no display") {
		t.Errorf("err = %v", err)
	}
}
