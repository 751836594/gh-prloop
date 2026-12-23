package triage

import (
	"slices"
	"strings"
	"testing"

	"github.com/junwen-lu/gh-prloop/internal/review"
)

func TestDiagnoseGitLabJobStripsRunnerFormatting(t *testing.T) {
	check := review.Check{Name: "lint", JobID: 42, DetailsURL: "https://example.invalid/org/project/-/jobs/42"}
	const root = "Error: src/config.ts: unexpected token: }"
	log := "\x1b[0Ksection_start:1730000000:build[collapsed=true]\r\x1b[0K\x1b[?25l" + root + "\x1b[?25h\n" +
		"\x1b[0Ksection_end:1730000001:build\r\x1b[0K\n" +
		"\x1b[31;1mERROR: Job failed: exit code 1\x1b[0m\r\n"

	got := DiagnoseGitLabJob(check, log, []string{"src/config.ts"})
	if got.CheckName != check.Name || got.JobID != check.JobID || got.DetailsURL != check.DetailsURL {
		t.Fatalf("job metadata changed: %+v", got)
	}
	if !slices.Equal(got.ErrorLines, []string{root}) || got.Signature != root {
		t.Fatalf("expected only the real error in the evidence and signature, got %+v", got)
	}
	if got.Classification != CILikelyPRRegression || got.Reason != "failure references modified file src/config.ts" {
		t.Fatalf("expected regression in the modified file, got %+v", got)
	}
}

func TestDiagnoseGitLabJobUnknownWithOnlyRunnerFooter(t *testing.T) {
	check := review.Check{Name: "build"}
	for _, footer := range []string{
		"ERROR: Job failed",
		"ERROR: Job failed: exit code 1",
		"ERROR: Job failed: exit status 2",
		"ERROR: Job failed: command terminated with exit code 1",
	} {
		t.Run(footer, func(t *testing.T) {
			log := "\x1b[0Ksection_start:1730000000:cleanup_file_variables\r\x1b[0KCleaning up\n" +
				"\x1b[0Ksection_end:1730000001:cleanup_file_variables\r\x1b[0K\n" + footer
			got := DiagnoseGitLabJob(check, log, nil)
			if got.Classification != CIUnknown || len(got.ErrorLines) != 0 || got.Signature != check.Name {
				t.Fatalf("expected an unknown failure with no evidence, got %+v", got)
			}
		})
	}
}

func TestDiagnoseJobKeepsGitHubActionsBehavior(t *testing.T) {
	const root = "src/auth.go: missing argument"
	const footer = "ERROR: Job failed: exit code 1"
	log := "2026-12-21T00:00:00Z \x1b[31m##[error]" + root + "\x1b[0m\n" +
		"2026-12-21T00:00:01Z " + footer

	got := DiagnoseJob(review.Check{Name: "build", JobID: 42}, log, nil, false)
	if got.Signature != root || !slices.Equal(got.ErrorLines, []string{"##[error]" + root, footer}) {
		t.Fatalf("expected the existing Actions signature and evidence, got %+v", got)
	}

	got = DiagnoseJob(review.Check{Name: "build", JobID: 42}, "Error: "+root, []string{"src/auth.go"}, false)
	const reason = "failure references modified file src/auth.go"
	if got.Classification != CILikelyPRRegression || got.Reason != reason || got.Signature != reason {
		t.Fatalf("expected the classification reason as the fallback Actions signature, got %+v", got)
	}
}

func TestDiagnoseGitLabJobGroupsByActualFailure(t *testing.T) {
	const missingTarget = "ERROR: no rule to make target build"
	const missingCompiler = "ERROR: compiler not found"
	const footer = "\nERROR: Job failed: exit code 1\n"
	check := review.Check{Name: "build"}
	groups := GroupCIDiagnoses([]CIFailureEntry{
		{PR: "org/project!1", Diagnosis: DiagnoseGitLabJob(check, missingTarget+footer, nil)},
		{PR: "org/project!2", Diagnosis: DiagnoseGitLabJob(check, missingCompiler+footer, nil)},
		{PR: "org/project!3", Diagnosis: DiagnoseGitLabJob(check, missingTarget+footer, nil)},
	})
	if len(groups) != 2 {
		t.Fatalf("expected two root-cause groups, got %+v", groups)
	}
	if groups[0].Count != 2 || groups[0].Signature != missingTarget ||
		groups[1].Count != 1 || groups[1].Signature != missingCompiler {
		t.Fatalf("expected identical failures to group together, got %+v", groups)
	}
}

func TestDiagnoseGitLabJobReusesCIClassification(t *testing.T) {
	cases := []struct {
		name      string
		log       string
		wantClass CIClassification
		wantSig   string
	}{
		{
			name:      "modified test preserves named signature",
			log:       "pkg/auth/auth_test.go:42: Error: result mismatch\n--- FAIL: TestAuth (0.01s)",
			wantClass: CILikelyPRRegression,
			wantSig:   "TestAuth",
		},
		{
			name:      "runner system failure preserves transient reason",
			log:       "ERROR: Job failed (system failure): prepare environment: context deadline exceeded",
			wantClass: CILikelyExternalFlake,
			wantSig:   "timeout / context deadline exceeded",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DiagnoseGitLabJob(review.Check{Name: "unit"}, tc.log+"\nERROR: Job failed: exit code 1", []string{"pkg/auth/auth_test.go"})
			if got.Classification != tc.wantClass || got.Signature != tc.wantSig {
				t.Fatalf("want %s with signature %q, got %+v", tc.wantClass, tc.wantSig, got)
			}
		})
	}
}

func TestDiagnoseGitLabJobRedactsCredentialsBeforeTriage(t *testing.T) {
	const secret = "src/synthetic-secret.go"
	const root = "Error: deployment rejected"
	cases := []struct {
		name string
		line string
	}{
		{"authorization", "Authorization: Basic " + secret},
		{"bearer", "curl -H 'Bearer " + secret + "'"},
		{"bare access token", "Error: glpat-synthetic-" + secret},
		{"GitHub classic PAT", "Error: ghp_fake " + secret},
		{"GitHub OAuth token", "gho_fake " + secret},
		{"GitHub App user token", "ghu_fake " + secret},
		{"GitHub App installation token", "ghs_fake " + secret},
		{"GitHub refresh token", "ghr_fake " + secret},
		{"GitHub fine-grained PAT", "github_pat_fake_fixture " + secret},
		{"private token", "\x1b[?25lPRIVATE-\x1b[0mTOKEN: " + secret},
		{"job token", "export CI_JOB_TOKEN='" + secret + "'"},
		{"environment password", "DB_PASSWORD='" + secret + "'"},
		{"json password", `{"password":"` + secret + `"}`},
		{"flag password", "command --password " + secret},
		{"query token", "GET /example?token=" + secret},
		{"HTTP password", "Error: clone http://fixture-user:not%40a%3Apassword@example.invalid/repo " + secret},
		{"HTTPS username only", "git fetch HTTPS://fixture-user@example.invalid/repo " + secret},
		{"access key", "access_key='" + secret + "'"},
		{"AWS access key ID", "export AWS_ACCESS_KEY_ID='" + secret + "'"},
		{"AWS secret access key", "AWS_SECRET_ACCESS_KEY=" + secret},
		{"API key header", "X-API-Key: " + secret},
		{"JSON client secret", `{"clientSecret":"` + secret + `"}`},
		{"private key flag", "command --private-key " + secret},
		{"label beyond clipping boundary", "Error: " + secret + strings.Repeat("x", maxLogLineLen) + " token=" + secret},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log := root + "\n" + tc.line + "\nERROR: Job failed: exit code 1"
			got := DiagnoseGitLabJob(review.Check{Name: "deploy"}, log, []string{secret})
			if strings.Contains(got.Reason, secret) || strings.Contains(got.Signature, secret) ||
				strings.Contains(strings.Join(got.ErrorLines, "\n"), secret) {
				t.Fatal("credential escaped GitLab log redaction")
			}
			if got.Classification != CIUnknown || got.Signature != root || !slices.Equal(got.ErrorLines, []string{root, "[redacted credential]"}) {
				t.Fatalf("expected redaction before extraction and classification, got %+v", got)
			}
		})
	}
}

func TestDiagnoseGitLabJobPreservesOrdinaryErrorContext(t *testing.T) {
	const credential = "git fetch https://fixture-user@example.invalid/repo"
	const fail = "--- FAIL: TestCheckout (0.01s)"
	const path = "GET https://api-key:8443/packages/@scope/fixture"
	const query = "GET https://example.invalid?owner=dev@example.invalid"
	const fragment = "Error: missing key: https://example.invalid#contact=dev@example.invalid"
	log := strings.Join([]string{credential, fail, path, query, fragment}, "\n")

	got := DiagnoseGitLabJob(review.Check{Name: "unit"}, log, nil)
	want := []string{"[redacted credential]", fail, path, query, fragment}
	if !slices.Equal(got.ErrorLines, want) || got.Signature != "TestCheckout" || got.Classification != CIUnknown {
		t.Fatalf("expected ordinary context and error lines around the named failure, got %+v", got)
	}
}
