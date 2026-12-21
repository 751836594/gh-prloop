package render

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// Style renders optional ANSI formatting based on terminal capabilities.
type Style struct {
	Color bool
	Width int
}

// NewStyle detects color support for stdout unless disabled.
func NewStyle(noColor bool) Style {
	return NewStyleFor(os.Stdout, noColor)
}

// IsTerminal reports whether w is backed by an interactive terminal device.
func IsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

// NewStyleFor detects color support and terminal width for the given writer unless disabled.
func NewStyleFor(w io.Writer, noColor bool) Style {
	if !IsTerminal(w) {
		return Style{Color: false}
	}
	width := detectTerminalWidth(w)
	if noColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return Style{Color: false, Width: width}
	}
	return Style{Color: true, Width: width}
}

// StatusLine renders transient single-line progress updates to a TTY writer.
type StatusLine struct {
	w       io.Writer
	enabled bool
	active  bool
}

// NewStatusLine creates a StatusLine enabled only when w is an interactive terminal.
func NewStatusLine(w io.Writer) *StatusLine {
	return &StatusLine{
		w:       w,
		enabled: os.Getenv("TERM") != "dumb" && IsTerminal(w),
	}
}

// Update overwrites the current terminal line with msg when enabled.
func (s *StatusLine) Update(msg string) {
	if s == nil || !s.enabled {
		return
	}
	_, _ = fmt.Fprintf(s.w, "\r\x1b[2K%s", msg)
	s.active = true
}

// Clear erases the transient status line if anything was written.
func (s *StatusLine) Clear() {
	if s == nil || !s.enabled || !s.active {
		return
	}
	_, _ = fmt.Fprint(s.w, "\r\x1b[2K")
	s.active = false
}

func (s Style) wrap(code, text string) string {
	if !s.Color {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s Style) Bold(t string) string    { return s.wrap("1", t) }
func (s Style) Dim(t string) string     { return s.wrap("2", t) }
func (s Style) Red(t string) string     { return s.wrap("31;1", t) }
func (s Style) Green(t string) string   { return s.wrap("32;1", t) }
func (s Style) Yellow(t string) string  { return s.wrap("33;1", t) }
func (s Style) Blue(t string) string    { return s.wrap("34;1", t) }
func (s Style) Magenta(t string) string { return s.wrap("35;1", t) }
func (s Style) Cyan(t string) string    { return s.wrap("36;1", t) }

// Fallback returns s if non-blank, otherwise fallback.
func Fallback(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// Truncate collapses whitespace and truncates s to at most maxLen runes.
func Truncate(s string, maxLen int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxLen || maxLen <= 3 {
		return s
	}
	return string(r[:maxLen-1]) + "…"
}

// ProgressBar renders an ASCII progress bar for current out of target.
func ProgressBar(current, target, width int) string {
	if width <= 0 {
		width = 20
	}
	if target <= 0 {
		return strings.Repeat("░", width)
	}
	filled := min(max(current*width/target, 0), width)
	pct := min(max(float64(current)*100/float64(target), 0), 100)
	return fmt.Sprintf("[%s%s] %.1f%% (%d/%d)",
		strings.Repeat("█", filled),
		strings.Repeat("░", width-filled),
		pct, current, target)
}
