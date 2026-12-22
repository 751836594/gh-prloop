package triage

import (
	"strings"
	"testing"

	"github.com/751836594/gh-prloop/internal/github"
)

func TestDiagnoseExternalCheck(t *testing.T) {
	t.Run("classifies CheckRun failure annotation on modified file as PR regression", func(t *testing.T) {
		check := github.CheckContext{
			Name:       "CodeQL",
			Conclusion: "FAILURE",
			DetailsURL: "https://github.com/org/repo/runs/42",
			Title:      "CodeQL found 1 alert",
			Summary:    "## Security Scan\n**1 high-severity issue** detected in [auth.go](https://example.com)",
			Annotations: []github.CheckAnnotation{
				{Path: "pkg/other.go", Line: 10, Level: "NOTICE", Message: "info note"},
				{Path: "pkg/auth.go", Line: 42, Level: "FAILURE", Title: "SQL injection", Message: "unsanitized query input"},
			},
		}
		diag := DiagnoseExternalCheck(check, []string{"pkg/auth.go"}, false)
		if diag.Classification != CILikelyPRRegression {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyPRRegression)
		}
		if !strings.Contains(diag.Reason, "pkg/auth.go") {
			t.Fatalf("expected modified file in reason, got %q", diag.Reason)
		}
		if len(diag.ErrorLines) == 0 || !strings.Contains(diag.ErrorLines[0], "pkg/auth.go:42: SQL injection: unsanitized query input") {
			t.Fatalf("expected prioritized failure annotation first, got %v", diag.ErrorLines)
		}
	})

	t.Run("classifies StatusContext description with readable reason", func(t *testing.T) {
		check := github.CheckContext{
			Name:        "codecov/project",
			Conclusion:  "FAILURE",
			DetailsURL:  "https://codecov.io/gh/org/repo/pull/1",
			Description: "50.00% of diff hit (target 80.00%)",
		}
		diag := DiagnoseExternalCheck(check, []string{"pkg/auth.go"}, false)
		if diag.Classification != CIUnknown {
			t.Fatalf("got %s, want UNKNOWN", diag.Classification)
		}
		if diag.Reason != "50.00% of diff hit (target 80.00%)" {
			t.Fatalf("unexpected reason: %q", diag.Reason)
		}
		if len(diag.ErrorLines) != 1 || diag.ErrorLines[0] != "50.00% of diff hit (target 80.00%)" {
			t.Fatalf("unexpected error lines: %v", diag.ErrorLines)
		}
	})

	t.Run("classifies transient network failure in external summary as flake", func(t *testing.T) {
		check := github.CheckContext{
			Name:       "Vercel",
			Conclusion: "FAILURE",
			Title:      "Deployment failed",
			Summary:    "<p>Build failed: <b>503 Service Unavailable</b> while fetching registry</p>\n![badge](https://img.shields.io/badge/x)\n---",
		}
		diag := DiagnoseExternalCheck(check, []string{"src/app.tsx"}, false)
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyExternalFlake)
		}
		joined := strings.Join(diag.ErrorLines, "\n")
		if strings.Contains(joined, "![badge]") || strings.Contains(joined, "<p>") {
			t.Fatalf("expected markdown/html stripped, got %v", diag.ErrorLines)
		}
	})

	t.Run("classifies annotations solely outside PR diff as external flake", func(t *testing.T) {
		check := github.CheckContext{
			Name:       "SonarCloud",
			Conclusion: "FAILURE",
			Annotations: []github.CheckAnnotation{
				{Path: "legacy/unrelated.go", Line: 88, Level: "FAILURE", Message: "duplicate block"},
			},
		}
		diag := DiagnoseExternalCheck(check, []string{"internal/new.go"}, false)
		if diag.Classification != CILikelyExternalFlake {
			t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, CILikelyExternalFlake)
		}
	})

	t.Run("falls back cleanly when external check provides no metadata", func(t *testing.T) {
		check := github.CheckContext{Name: "cla/linuxfoundation", Conclusion: "FAILURE"}
		if HasExternalDetails(check) {
			t.Fatal("expected HasExternalDetails=false")
		}
		diag := DiagnoseExternalCheck(check, nil, false)
		if diag.Classification != CIUnknown || !strings.Contains(diag.Reason, "external status check") || diag.Signature != "cla/linuxfoundation" {
			t.Fatalf("unexpected fallback diagnosis: %+v", diag)
		}
	})
}

func TestDiagnoseExternalCheckWithIncompleteChangedFiles(t *testing.T) {
	changedFiles := []string{"src/billing/total.go"}
	for _, tc := range []struct {
		name  string
		check github.CheckContext
		want  CIClassification
	}{
		{
			name: "unlisted annotation path",
			check: github.CheckContext{Annotations: []github.CheckAnnotation{
				{Path: "legacy/cart.go", Level: "FAILURE", Message: "unexpected result"},
			}},
			want: CIUnknown,
		},
		{
			name:  "unlisted test path in summary",
			check: github.CheckContext{Summary: "legacy/cart_test.go:42: unexpected result"},
			want:  CIUnknown,
		},
		{
			name: "annotation in modified file",
			check: github.CheckContext{Annotations: []github.CheckAnnotation{
				{Path: "src/billing/total.go", Level: "FAILURE", Message: "unexpected result"},
			}},
			want: CILikelyPRRegression,
		},
		{
			name: "timeout on unlisted annotation path",
			check: github.CheckContext{Annotations: []github.CheckAnnotation{
				{Path: "legacy/cart.go", Level: "FAILURE", Message: "context deadline exceeded"},
			}},
			want: CILikelyExternalFlake,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diag := DiagnoseExternalCheck(tc.check, changedFiles, true)
			if diag.Classification != tc.want {
				t.Fatalf("got %s (%s), want %s", diag.Classification, diag.Reason, tc.want)
			}
			if len(diag.ErrorLines) == 0 {
				t.Fatal("missing check details")
			}
		})
	}
}
