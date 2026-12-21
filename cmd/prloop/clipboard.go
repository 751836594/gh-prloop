package prloop

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

func writeSystemClipboard(ctx context.Context, text string) error {
	name, args, err := findClipboardCommand()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(text)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("%s failed: %w: %s", name, err, msg)
		}
		return fmt.Errorf("%s failed: %w", name, err)
	}
	return nil
}

func findClipboardCommand() (name string, args []string, err error) {
	switch runtime.GOOS {
	case "darwin":
		if path, err := exec.LookPath("pbcopy"); err == nil {
			return path, nil, nil
		}
		return "", nil, errors.New("pbcopy not found on PATH")
	case "windows":
		if path, err := exec.LookPath("clip.exe"); err == nil {
			return path, nil, nil
		}
		return "", nil, errors.New("clip.exe not found on PATH")
	default:
		candidates := []struct {
			bin  string
			args []string
		}{
			{bin: "wl-copy"},
			{bin: "xclip", args: []string{"-selection", "clipboard"}},
			{bin: "xsel", args: []string{"--clipboard", "--input"}},
		}
		for _, c := range candidates {
			if path, err := exec.LookPath(c.bin); err == nil {
				return path, c.args, nil
			}
		}
		return "", nil, errors.New("no clipboard utility found (tried wl-copy, xclip, xsel)")
	}
}

// estimateTokens provides a fast, zero-dependency rough LLM token estimate (~4 bytes/token).
func estimateTokens(text string) int {
	if len(text) == 0 {
		return 0
	}
	return (len(text) + 3) / 4
}
