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
}

// NewStyle detects color support for stdout unless disabled.
func NewStyle(noColor bool) Style {
	return NewStyleFor(os.Stdout, noColor)
}

// NewStyleFor detects color support for the given writer unless disabled.
func NewStyleFor(w io.Writer, noColor bool) Style {
	if noColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return Style{Color: false}
	}
	f, ok := w.(*os.File)
	if !ok {
		return Style{Color: false}
	}
	fi, err := f.Stat()
	if err != nil {
		return Style{Color: false}
	}
	return Style{Color: (fi.Mode() & os.ModeCharDevice) != 0}
}

func (s Style) wrap(code, text string) string {
	if !s.Color {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s Style) Bold(t string) string   { return s.wrap("1", t) }
func (s Style) Dim(t string) string    { return s.wrap("2", t) }
func (s Style) Red(t string) string    { return s.wrap("31;1", t) }
func (s Style) Green(t string) string  { return s.wrap("32;1", t) }
func (s Style) Yellow(t string) string { return s.wrap("33;1", t) }
func (s Style) Blue(t string) string   { return s.wrap("34;1", t) }
func (s Style) Cyan(t string) string   { return s.wrap("36;1", t) }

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
