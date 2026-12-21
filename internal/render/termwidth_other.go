//go:build !(darwin || linux || freebsd || netbsd || openbsd)

package render

import (
	"io"
	"os"
	"strconv"
	"strings"
)

func detectTerminalWidth(_ io.Writer) int {
	raw := strings.TrimSpace(os.Getenv("COLUMNS"))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
