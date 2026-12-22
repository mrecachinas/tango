package documents

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/mrecachinas/tango/internal/mjson"
	"github.com/mrecachinas/tango/internal/state"
)

// CopyToClipboard copies the content of the detail view (the expanded
// document, in re-parseable shell syntax) to the system clipboard.
func CopyToClipboard() {
	s := state.S
	if len(s.DetailTokens) == 0 {
		return
	}
	text := mjson.Join(s.DetailTokens)
	state.Async("", func(ctx context.Context) func() {
		err := copyText(ctx, text)
		return func() {
			if err != nil {
				state.FlashError("Clipboard error: " + err.Error())
				return
			}
			state.FlashStatus("Copied to clipboard")
		}
	})
}

func clipboardCommands() [][]string {
	switch runtime.GOOS {
	case "darwin":
		return [][]string{{"pbcopy"}}
	case "windows":
		return [][]string{{"clip"}}
	}
	var cmds [][]string
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		cmds = append(cmds, []string{"wl-copy"})
	}
	return append(cmds,
		[]string{"xclip", "-selection", "clipboard"},
		[]string{"xsel", "--clipboard", "--input"},
		[]string{"clip.exe"},
	)
}

// pipeTo runs a command with text on stdin. xclip and wl-copy leave a child
// behind that serves the selection and keeps stderr open, so don't wait for
// stderr to close once the command itself has exited.
func pipeTo(ctx context.Context, argv []string, text string) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader(text)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = 100 * time.Millisecond
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("%s: %v %s", argv[0], err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func copyText(ctx context.Context, text string) error {
	for _, c := range clipboardCommands() {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		return pipeTo(ctx, c, text)
	}
	// Fall back to the OSC 52 terminal escape (works over SSH in most terminals).
	tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("no clipboard tool found (install pbcopy, wl-copy, xclip or xsel)")
	}
	defer func() { _ = tty.Close() }()
	_, err = fmt.Fprintf(tty, "\x1b]52;c;%s\a", base64.StdEncoding.EncodeToString([]byte(text)))
	return err
}
