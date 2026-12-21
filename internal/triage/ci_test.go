package triage

import (
	"strings"
	"testing"
)

func TestDiagnoseJob(t *testing.T) {
	t.Run("detects external HTTP 429 flake", func(t *testing.T) {
		log := `2026-12-20T03:55:54.8246148Z error: command failed: fmt: Documentation/proposals/accepted/202405-agent-daemonset.md:179: "https://www.youtube.com/watch?v=yk2aaAyxgKw" not accessible, status code 429 after 3 retries: Too Many Requests
2026-12-20T03:55:54.8268272Z make: *** [Makefile:406: check-docs] Error 1`
		diag := DiagnoseJob("Check Docs", 123, "https://example/job/123", log, []string{"pkg/assets/tls.go", "pkg/assets/store_test.go"})
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyExternalFlake)
		}
	})

	t.Run("detects pytest worker crash", func(t *testing.T) {
		log := `2026-12-19T17:51:32.7340075Z FAILED tests/test_install_all.py::test_x - worker 'gw1' crashed while running 'tests/test_install_all.py::test_x'`
		diag := DiagnoseJob("test 3.15 - windows-2025", 456, "", log, []string{"src/pipx/commands/run_uv.py", "tests/test_run_uv.py"})
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyExternalFlake)
		}
	})

	t.Run("detects regression in modified file", func(t *testing.T) {
		log := `2026-12-21T00:01:18Z pkg/js/libs/bytes/buffer.go:65:22: error strings should not be capitalized (ST1005) (staticcheck)`
		diag := DiagnoseJob("Lint", 789, "", log, []string{"pkg/js/libs/bytes/buffer.go", "pkg/js/libs/bytes/buffer_test.go"})
		if diag.Classification != CILikelyPRRegression {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyPRRegression)
		}
	})

	t.Run("detects regression in modified package directory and captures context lines", func(t *testing.T) {
		log := `2026-12-21T00:01:18Z --- FAIL: TestTokenParse (0.01s)
2026-12-21T00:01:18Z [command]/usr/bin/go test
2026-12-21T00:01:18Z     token_extra_test.go:42: expected nil error
2026-12-21T00:01:19Z FAIL	github.com/org/repo/pkg/oauth	0.12s`
		diag := DiagnoseJob("Unit Tests", 901, "", log, []string{"pkg/oauth/header.go"})
		if diag.Classification != CILikelyPRRegression {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyPRRegression)
		}
		if len(diag.ErrorLines) < 3 {
			t.Fatalf("expected context lines captured, got %v", diag.ErrorLines)
		}
	})

	t.Run("classifies unrelated test file failure as external flake", func(t *testing.T) {
		log := `2026-12-21T00:01:18Z --- FAIL: TestOther (0.01s)
2026-12-21T00:01:18Z     other_unrelated_test.go:99: unexpected state`
		diag := DiagnoseJob("Unit Tests", 902, "", log, []string{"pkg/oauth/header.go"})
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyExternalFlake)
		}
	})

	t.Run("returns UNKNOWN when no matching signal is found", func(t *testing.T) {
		diag := DiagnoseJob("Mystery", 903, "", "2026-12-21T00:00:00Z all quiet\n", nil)
		if diag.Classification != CIUnknown {
			t.Fatalf("got %s, want %s", diag.Classification, CIUnknown)
		}
	})
}

func TestExtractErrorLinesLimitsAndTruncation(t *testing.T) {
	longErr := "##[error]" + strings.Repeat("x", 300)
	raw := strings.Join([]string{
		longErr,
		longErr, // duplicate
		"Error: first",
		"Error: second",
		"Error: third",
	}, "\n")

	lines := ExtractErrorLines(raw, 2)
	if len(lines) != 2 {
		t.Fatalf("expected capped 2 lines, got %d: %v", len(lines), lines)
	}
	all := ExtractErrorLines(raw, 0)
	if len(all) == 0 || !strings.HasSuffix(all[0], "...") || len(all[0]) > maxLogLineLen+3 {
		t.Fatalf("expected truncated long line, got %q", all[0])
	}
}
