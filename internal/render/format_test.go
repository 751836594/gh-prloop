package render

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestStyleAndFallback(t *testing.T) {
	plain := NewStyleFor(&bytes.Buffer{}, false)
	if plain.Color {
		t.Fatal("non-TTY buffer should disable color")
	}
	if plain.Bold("hi") != "hi" || plain.Red("err") != "err" {
		t.Fatal("plain style should not emit ANSI escapes")
	}

	if NewStyle(true).Color {
		t.Fatal("NewStyle(true) must disable color")
	}

	t.Run("honors NO_COLOR and TERM=dumb", func(t *testing.T) {
		t.Setenv("NO_COLOR", "1")
		if NewStyleFor(os.Stdout, false).Color {
			t.Fatal("NO_COLOR must disable color")
		}
		t.Setenv("NO_COLOR", "")
		t.Setenv("TERM", "dumb")
		if NewStyleFor(os.Stdout, false).Color {
			t.Fatal("TERM=dumb must disable color")
		}
	})

	t.Run("disables color on regular files", func(t *testing.T) {
		t.Setenv("NO_COLOR", "")
		t.Setenv("TERM", "xterm-256color")
		f, err := os.CreateTemp(t.TempDir(), "render-*")
		if err != nil {
			t.Fatalf("CreateTemp: %v", err)
		}
		defer f.Close()
		if NewStyleFor(f, false).Color {
			t.Fatal("regular file should not enable ANSI color")
		}
	})

	colored := Style{Color: true}
	if !strings.Contains(colored.Green("ok"), "\x1b[32;1m") {
		t.Fatalf("expected ANSI escape, got %q", colored.Green("ok"))
	}
	for _, out := range []string{colored.Bold("a"), colored.Dim("b"), colored.Red("c"), colored.Yellow("d"), colored.Blue("e"), colored.Cyan("f")} {
		if !strings.HasPrefix(out, "\x1b[") || !strings.HasSuffix(out, "\x1b[0m") {
			t.Fatalf("unexpected colored output: %q", out)
		}
	}

	if got := Fallback("   ", "NONE"); got != "NONE" {
		t.Fatalf("Fallback blank = %q, want NONE", got)
	}
	if got := Fallback("APPROVED", "NONE"); got != "APPROVED" {
		t.Fatalf("Fallback non-blank = %q, want APPROVED", got)
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("  hello   world  ", 20); got != "hello world" {
		t.Fatalf("Truncate short = %q", got)
	}
	if got := Truncate("abcdefghij", 6); got != "abcde…" {
		t.Fatalf("Truncate long = %q, want abcde…", got)
	}
	if got := Truncate("你好世界测试字符串", 5); got != "你好世界…" {
		t.Fatalf("Truncate runes = %q", got)
	}
}

func TestProgressBar(t *testing.T) {
	if got := ProgressBar(512, 1024, 10); got != "[█████░░░░░] 50.0% (512/1024)" {
		t.Fatalf("ProgressBar 50%% = %q", got)
	}
	if got := ProgressBar(2000, 1024, 10); got != "[██████████] 100.0% (2000/1024)" {
		t.Fatalf("ProgressBar >100%% = %q", got)
	}
	if got := ProgressBar(0, 0, 4); got != "░░░░" {
		t.Fatalf("ProgressBar target=0 = %q", got)
	}
	if got := ProgressBar(-5, 10, 0); !strings.Contains(got, "0.0% (-5/10)") {
		t.Fatalf("ProgressBar default width = %q", got)
	}
}
