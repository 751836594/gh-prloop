package triage

import (
	"slices"
	"strings"
	"testing"

	"github.com/junwen-lu/gh-prloop/internal/review"
)

func TestCompactDiagnosis(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  []string
	}{
		{"empty", nil, []string{}},
		{"external check", []string{"a", "b", "c", "d"}, []string{"a", "b", "c"}},
		{"test context", []string{"a", "b", "expected 1", "--- FAIL: TestFeed", "got 2", "more"}, []string{"expected 1", "--- FAIL: TestFeed", "got 2"}},
		{"last line", []string{"a", "b", "c", "Error: failed"}, []string{"b", "c", "Error: failed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := JobDiagnosis{CheckName: "test", Classification: CILikelyPRRegression, ErrorLines: tc.lines}
			got := job.Compact()
			if got.Signature != FailureSignature(job) || got.Classification != job.Classification ||
				got.ErrorLines == nil || !slices.Equal(got.ErrorLines, tc.want) {
				t.Fatalf("unexpected compact diagnosis: %+v", got)
			}
		})
	}
}

func TestCompactDiagnosisRedactsCredentialsWithoutMutatingInput(t *testing.T) {
	const secret = "token=fixture"
	job := JobDiagnosis{
		Reason: secret, Signature: secret, DetailsURL: "https://example.org/log?" + secret,
		ErrorLines: []string{"Error: " + secret, "test failed"},
	}
	got := job.Compact()
	for _, text := range []string{got.Reason, got.Signature, got.DetailsURL, strings.Join(got.ErrorLines, " ")} {
		if strings.Contains(text, secret) {
			t.Fatal("credential in compact diagnosis")
		}
	}
	if got.ErrorLines[1] != "test failed" || job.ErrorLines[0] != "Error: "+secret {
		t.Fatal("lost useful evidence or changed the full diagnosis")
	}
}

func TestDiagnoseJob(t *testing.T) {
	t.Run("detects external HTTP 429 flake", func(t *testing.T) {
		log := `2026-12-20T03:55:54.8246148Z error: command failed: fmt: Documentation/proposals/accepted/202405-agent-daemonset.md:179: "https://www.youtube.com/watch?v=yk2aaAyxgKw" not accessible, status code 429 after 3 retries: Too Many Requests
2026-12-20T03:55:54.8268272Z make: *** [Makefile:406: check-docs] Error 1`
		diag := DiagnoseJob(review.Check{Name: "Check Docs", JobID: 123, DetailsURL: "https://example/job/123"}, log, []string{"pkg/assets/tls.go", "pkg/assets/store_test.go"}, false)
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyExternalFlake)
		}
	})

	t.Run("detects pytest worker crash", func(t *testing.T) {
		log := `2026-12-19T17:51:32.7340075Z FAILED tests/test_install_all.py::test_x - worker 'gw1' crashed while running 'tests/test_install_all.py::test_x'`
		diag := DiagnoseJob(review.Check{Name: "test 3.15 - windows-2025", JobID: 456}, log, []string{"src/pipx/commands/run_uv.py", "tests/test_run_uv.py"}, false)
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyExternalFlake)
		}
	})

	t.Run("detects regression in modified file", func(t *testing.T) {
		log := `2026-12-21T00:01:18Z pkg/js/libs/bytes/buffer.go:65:22: error strings should not be capitalized (ST1005) (staticcheck)`
		diag := DiagnoseJob(review.Check{Name: "Lint", JobID: 789}, log, []string{"pkg/js/libs/bytes/buffer.go", "pkg/js/libs/bytes/buffer_test.go"}, false)
		if diag.Classification != CILikelyPRRegression {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyPRRegression)
		}
	})

	t.Run("detects regression in modified package directory and captures context lines", func(t *testing.T) {
		log := `2026-12-21T00:01:18Z --- FAIL: TestTokenParse (0.01s)
2026-12-21T00:01:18Z [command]/usr/bin/go test
2026-12-21T00:01:18Z     token_extra_test.go:42: expected nil error
2026-12-21T00:01:19Z FAIL	github.com/org/repo/pkg/oauth	0.12s`
		diag := DiagnoseJob(review.Check{Name: "Unit Tests", JobID: 901}, log, []string{"pkg/oauth/header.go"}, false)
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
		diag := DiagnoseJob(review.Check{Name: "Unit Tests", JobID: 902}, log, []string{"pkg/oauth/header.go"}, false)
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyExternalFlake)
		}
	})

	t.Run("returns UNKNOWN when no matching signal is found", func(t *testing.T) {
		diag := DiagnoseJob(review.Check{Name: "Mystery", JobID: 903}, "2026-12-21T00:00:00Z all quiet\n", nil, false)
		if diag.Classification != CIUnknown {
			t.Fatalf("got %s, want %s", diag.Classification, CIUnknown)
		}
	})
}

func TestDiagnoseJobWithIncompleteChangedFiles(t *testing.T) {
	changedFiles := []string{"src/billing/total.go"}
	for _, tc := range []struct {
		name string
		log  string
		want CIClassification
	}{
		{"unlisted test", "--- FAIL: TestCart\n    legacy/cart_test.go:42: unexpected result", CIUnknown},
		{"modified file", "Error: src/billing/total.go:42: undefined variable", CILikelyPRRegression},
		{"modified directory", "Error: src/billing/tax_test.go:42: unexpected result", CILikelyPRRegression},
		{"timeout in unlisted test", "Error: legacy/cart_test.go:42: context deadline exceeded", CILikelyExternalFlake},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diag := DiagnoseJob(review.Check{Name: "Unit Tests", JobID: 42}, tc.log, changedFiles, true)
			if diag.Classification != tc.want {
				t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, tc.want)
			}
			if len(diag.ErrorLines) == 0 {
				t.Fatal("missing extracted failure lines")
			}
		})
	}
}

func TestDiagnoseJobExtractionAndPatterns(t *testing.T) {
	t.Run("captures Go failure lines before --- FAIL and skips trailing --- PASS subtests", func(t *testing.T) {
		log := strings.Join([]string{
			"2026-12-20T04:39:20Z go: downloading github.com/example/mod v1.0.0",
			"2026-12-20T04:39:20Z ok  \tgithub.com/org/repo/pkg/other\t(cached)",
			"2026-12-20T04:39:21Z === RUN   TestIntegrationSuites/http",
			"2026-12-20T04:39:24Z     runner_test.go:97: integration failures remaining after reruns:",
			"2026-12-20T04:39:24Z === NAME  TestIntegrationSuites",
			"2026-12-20T04:39:24Z         - [javascript] protocols/javascript/grpc-health.yaml: failed after 3 attempts: exit status 4",
			"2026-12-20T04:39:24Z --- FAIL: TestIntegrationSuites (234.28s)",
			"2026-12-20T04:39:24Z     --- PASS: TestIntegrationSuites/http (0.01s)",
			"2026-12-20T04:39:24Z     --- PASS: TestIntegrationSuites/fuzz/fuzz-cookie-error-sqli (0.97s)",
			"2026-12-20T04:39:34Z FAIL\tgithub.com/org/repo/internal/tests/integration\t388.920s",
		}, "\n")

		diag := DiagnoseJob(review.Check{Name: "Integration tests (windows-latest)", JobID: 904}, log, []string{"pkg/utils/http_probe.go", "pkg/utils/http_probe_test.go"}, false)
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s (lines=%v)", diag.Classification, diag.Reason, CILikelyExternalFlake, diag.ErrorLines)
		}
		joined := strings.Join(diag.ErrorLines, "\n")
		if !strings.Contains(joined, "runner_test.go:97") || !strings.Contains(joined, "grpc-health.yaml") {
			t.Fatalf("expected pre-FAIL failure details in ErrorLines, got %v", diag.ErrorLines)
		}
		for _, noise := range []string{"--- PASS:", "=== NAME", "go: downloading", "ok  \t"} {
			if strings.Contains(joined, noise) {
				t.Fatalf("did not expect %q in ErrorLines, got %v", noise, diag.ErrorLines)
			}
		}
	})

	t.Run("respects explicit upstream staleness note even when modified test file appears in log", func(t *testing.T) {
		log := strings.Join([]string{
			"2026-12-20T04:00:00Z --- FAIL: TestFeedFreshness (0.00s)",
			"2026-12-20T04:00:00Z     index_test.go:163:",
			"2026-12-20T04:00:00Z     Error: feed is stale; wait for an upstream update",
		}, "\n")
		diag := DiagnoseJob(review.Check{Name: "feed-check", JobID: 905}, log, []string{"pkg/feed/index_test.go"}, false)
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyExternalFlake)
		}
	})

	t.Run("extracts TypeScript and Rust errors while ignoring passing tests and linter setup chatter", func(t *testing.T) {
		log := strings.Join([]string{
			"2026-12-20T04:00:00Z Installing golangci-lint binary v2.16.0...",
			"2026-12-20T04:00:00Z === RUN   TestErrorHandling",
			"2026-12-20T04:00:00Z     helper_test.go:12: starting test fixture",
			"2026-12-20T04:00:00Z --- PASS: TestErrorHandling (0.01s)",
			"2026-12-20T04:00:01Z src/auth.ts(42,5): error TS2322: Type 'string' is not assignable to type 'number'",
			"2026-12-20T04:00:02Z error[E0308]: mismatched types",
		}, "\n")
		diag := DiagnoseJob(review.Check{Name: "Typecheck", JobID: 906}, log, []string{"src/auth.ts"}, false)
		if diag.Classification != CILikelyPRRegression {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyPRRegression)
		}
		joined := strings.Join(diag.ErrorLines, "\n")
		if strings.Contains(joined, "TestErrorHandling") || strings.Contains(joined, "starting test fixture") || strings.Contains(joined, "Installing golangci-lint") {
			t.Fatalf("unexpected non-error lines captured: %v", diag.ErrorLines)
		}
		if !strings.Contains(joined, "error TS2322") || !strings.Contains(joined, "error[E0308]") {
			t.Fatalf("missing compiler error lines: %v", diag.ErrorLines)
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
