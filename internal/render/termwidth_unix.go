//go:build darwin || linux || freebsd || netbsd || openbsd

package render

import (
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

type termWinsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

func detectTerminalWidth(w io.Writer) int {
	if f, ok := w.(*os.File); ok {
		var ws termWinsize
		_, _, errno := syscall.Syscall(
			syscall.SYS_IOCTL,
			f.Fd(),
			uintptr(syscall.TIOCGWINSZ),
			uintptr(unsafe.Pointer(&ws)),
		)
		if errno == 0 && ws.Col > 0 {
			return int(ws.Col)
		}
	}
	return parseColumnsEnv()
}

func parseColumnsEnv() int {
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
