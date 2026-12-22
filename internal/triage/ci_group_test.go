package triage

import (
	"testing"

	"github.com/751836594/gh-prloop/internal/review"
)

func TestFailureSignatureExtraction(t *testing.T) {
	cases := []struct {
		name string
		diag JobDiagnosis
		want string
	}{
		{
			name: "extracts Go failing test name",
			diag: JobDiagnosis{
				CheckName:  "Test Builds (windows-latest)",
				ErrorLines: []string{"--- FAIL: TestFormFillSatisfiesFieldConstraints (31.76s)", "FAIL\tgithub.com/org/repo/pkg/crawler\t175s"},
			},
			want: "TestFormFillSatisfiesFieldConstraints",
		},
		{
			name: "extracts pytest failing node id",
			diag: JobDiagnosis{
				CheckName:  "pytest",
				ErrorLines: []string{"FAILED tests/test_oauth.py::test_token68 - AssertionError"},
			},
			want: "tests/test_oauth.py::test_token68",
		},
		{
			name: "extracts Jest failing test file",
			diag: JobDiagnosis{
				CheckName:  "unit",
				ErrorLines: []string{"FAIL tests/services/oauth.test.ts"},
			},
			want: "tests/services/oauth.test.ts",
		},
		{
			name: "extracts Rust failing test name",
			diag: JobDiagnosis{
				CheckName:  "cargo test",
				ErrorLines: []string{"test parser::handles_slash ... FAILED"},
			},
			want: "parser::handles_slash",
		},
		{
			name: "falls back to Go package fail when no --- FAIL line",
			diag: JobDiagnosis{
				CheckName:  "test",
				ErrorLines: []string{"FAIL\tgithub.com/org/repo/internal/net [build failed]"},
			},
			want: "github.com/org/repo/internal/net",
		},
		{
			name: "extracts non-generic GitHub Actions error line",
			diag: JobDiagnosis{
				CheckName:  "lint",
				ErrorLines: []string{"##[error]cmd/app.go:10:1: unnamedResult (gocritic)", "##[error]Process completed with exit code 1."},
			},
			want: "cmd/app.go:10:1: unnamedResult (gocritic)",
		},
		{
			name: "falls back to informative reason then check name",
			diag: JobDiagnosis{
				CheckName:  "deploy-preview",
				Reason:     "external HTTP 429 rate-limit",
				ErrorLines: []string{"##[error]Process completed with exit code 1."},
			},
			want: "external HTTP 429 rate-limit",
		},
		{
			name: "falls back to check name when reason is generic or external status check",
			diag: JobDiagnosis{
				CheckName: "codecov/project",
				Reason:    "external status check (no GitHub Actions job log available)",
			},
			want: "codecov/project",
		},
		{
			name: "falls back to check name when reason is generic",
			diag: JobDiagnosis{
				CheckName: "custom-check",
				Reason:    "inspect extracted failure lines",
			},
			want: "custom-check",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FailureSignature(tc.diag); got != tc.want {
				t.Fatalf("FailureSignature() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGroupCIDiagnosesClusteringAndOrder(t *testing.T) {
	entries := []CIFailureEntry{
		{
			PR: "org/katana#2", Review: "APPROVED",
			Diagnosis: JobDiagnosis{
				CheckName: "Test Builds (windows-latest)", Classification: CILikelyExternalFlake,
				Reason: "timeout", Signature: "TestFormFill",
			},
		},
		{
			PR: "org/katana#1", Review: "APPROVED",
			Diagnosis: JobDiagnosis{
				CheckName: "Test Builds (macOS-latest)", Classification: CILikelyExternalFlake,
				Reason: "timeout", Signature: "TestFormFill",
			},
		},
		{
			// Duplicate (PR, CheckName) is deduplicated.
			PR: "org/katana#1", Review: "APPROVED",
			Diagnosis: JobDiagnosis{
				CheckName: "Test Builds (macOS-latest)", Classification: CILikelyExternalFlake,
				Reason: "timeout", Signature: "TestFormFill",
			},
		},
		{
			PR: "org/app#9", Review: "NONE",
			Diagnosis: JobDiagnosis{
				CheckName: "unit", Classification: CILikelyPRRegression,
				Reason: "failure references modified file auth.go", Signature: "TestAuthSlash",
			},
		},
		{
			PR: "org/other#3", Review: "NONE",
			Diagnosis: JobDiagnosis{
				CheckName: "gate", Classification: CIUnknown,
				Reason: "inspect extracted failure lines", Signature: "test-not-red-on-base",
			},
		},
	}

	groups := GroupCIDiagnoses(entries)
	if len(groups) != 3 {
		t.Fatalf("got %d groups (%+v), want 3", len(groups), groups)
	}
	if groups[0].Classification != CILikelyPRRegression || groups[0].Signature != "TestAuthSlash" {
		t.Fatalf("expected regression first, got %+v", groups[0])
	}
	if groups[1].Classification != CIUnknown || groups[1].Signature != "test-not-red-on-base" {
		t.Fatalf("expected unknown second, got %+v", groups[1])
	}
	if groups[2].Classification != CILikelyExternalFlake || groups[2].Count != 2 || groups[2].Items[0].PR != "org/katana#1" {
		t.Fatalf("expected clustered flake third with 2 deduped items, got %+v", groups[2])
	}
}

func TestGroupCIDiagnosesDeduplicatesChecksByPlatform(t *testing.T) {
	const signature = "TestBuild"
	cases := []struct {
		name     string
		platform string
		pr       string
		jobIDs   []int64
		want     int
	}{
		{"gitlab job IDs", review.GitLab, "org/app!1", []int64{101, 102, 101}, 2},
		{"gitlab without job IDs", review.GitLab, "org/app!1", []int64{0, 0}, 1},
		{"github check names", "", "org/app#1", []int64{101, 102, 101}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var entries []CIFailureEntry
			for _, id := range tc.jobIDs {
				entries = append(entries, CIFailureEntry{
					Platform: tc.platform,
					PR:       tc.pr,
					Diagnosis: JobDiagnosis{
						CheckName: "build", JobID: id, Classification: CIUnknown, Signature: signature,
					},
				})
			}
			groups := GroupCIDiagnoses(entries)
			if len(groups) != 1 || groups[0].Signature != signature ||
				groups[0].Count != tc.want || len(groups[0].Items) != tc.want {
				t.Fatalf("expected one group with signature %q and %d items, got %+v", signature, tc.want, groups)
			}
		})
	}
}
