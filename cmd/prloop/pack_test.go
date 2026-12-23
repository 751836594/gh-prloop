package prloop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/review"
)

func TestPackCopyAndJSONBundle(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	line := 177
	svc := &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo:           "wader/fq",
			Number:         1492,
			State:          "OPEN",
			Title:          "asn1: Fix high tag numbers",
			URL:            "https://github.com/wader/fq/pull/1492",
			HeadRepo:       "me/fq",
			HeadRef:        "fix/asn1",
			BaseRef:        "master",
			HeadSHA:        "8df931ef",
			HeadCommitDate: t0,
			Mergeable:      "MERGEABLE",
			CIState:        "SUCCESS",
			ChangedFiles:   []string{"format/asn1/asn1_ber.go"},
			ReviewThreads: []github.ReviewThread{
				{
					Path: "format/asn1/asn1_ber.go",
					Line: &line,
					Comments: []github.Comment{
						{
							DatabaseID: 5000322897,
							URL:        "https://github.com/wader/fq/pull/1492#discussion_r5000322897",
							Author:     &github.Author{Login: "wader", TypeName: "User"},
							CreatedAt:  t0.Add(time.Hour),
							Body:       "Maybe rename to decodeVLQ128?",
						},
					},
				},
			},
		},
	}

	var copied string
	h := newTestHarness(svc, nil)
	h.app.styleFor = func(_ io.Writer, noColor bool) render.Style { return render.Style{Color: !noColor} }
	h.app.copyClipboard = func(_ context.Context, text string) error {
		copied = text
		return nil
	}

	// 1. --copy copies pure canonical raw Markdown (zero ANSI) even in a color TTY.
	if code := h.app.run(context.Background(), []string{"pack", "wader/fq#1492", "--copy", "--ci=false"}); code != 0 {
		t.Fatalf("pack --copy failed (code=%d): %s", code, h.stderr.String())
	}
	if strings.Contains(copied, "\x1b[") {
		t.Fatalf("clipboard text must be pure raw Markdown without ANSI:\n%q", copied)
	}
	if !strings.Contains(copied, "id=`5000322897`") || !strings.Contains(copied, "#discussion_r5000322897") {
		t.Fatalf("clipboard Markdown missing comment ID or URL:\n%s", copied)
	}
	if !strings.Contains(h.stdout.String(), "Copied wader/fq#1492 raw Markdown bundle to clipboard") {
		t.Fatalf("unexpected --copy confirmation:\n%s", h.stdout.String())
	}

	// 2. --json emits structured bundle containing feedback ID/URL and canonical Markdown.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"pack", "wader/fq#1492", "--json", "--ci=false"}); code != 0 {
		t.Fatalf("pack --json failed (code=%d): %s", code, h.stderr.String())
	}
	var bundle packJSONBundle
	if err := json.Unmarshal(h.stdout.Bytes(), &bundle); err != nil {
		t.Fatalf("unmarshal pack JSON: %v\n%s", err, h.stdout.String())
	}
	if bundle.State != "OPEN" || len(bundle.UnaddressedFeedback) != 1 || bundle.UnaddressedFeedback[0].ID != 5000322897 {
		t.Fatalf("unexpected pack JSON feedback: %+v", bundle.UnaddressedFeedback)
	}
	if !strings.Contains(bundle.Markdown, "# PR Follow-up Context: wader/fq#1492") {
		t.Fatalf("pack JSON missing canonical Markdown:\n%s", bundle.Markdown)
	}

	// 3. --raw + --json is rejected, and clipboard error surfaces cleanly.
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"pack", "wader/fq#1492", "--raw", "--json"}); code != 2 {
		t.Fatalf("expected exit 2 for --raw --json, got %d", code)
	}
	h.app.copyClipboard = func(_ context.Context, _ string) error { return errors.New("no clipboard") }
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"pack", "wader/fq#1492", "--copy", "--ci=false"}); code != 1 {
		t.Fatalf("expected exit 1 on clipboard failure, got %d", code)
	}
}

func TestGitHubReviewJSONCompatibility(t *testing.T) {
	// Use the wire format directly so a renamed JSON tag can't change both sides of the test.
	const threads = `[{"isResolved":false,"isOutdated":false,"path":"file.go","line":7,"comments":[` +
		`{"databaseId":5000322897,"author":{"login":"reviewer","__typename":"User"},` +
		`"createdAt":"2026-12-20T11:00:00Z","body":"Please rename","diffHunk":"@@ -7 +7 @@"},` +
		`{"databaseId":98,"author":{"login":"checker","__typename":"Bot"},` +
		`"createdAt":"2026-12-20T12:00:00Z","body":"Automated feedback"}]}]`
	const feedback = `[{"id":5000322897,"time":"2026-12-20T11:00:00Z","author":"reviewer",` +
		`"kind":"thread","path":"file.go","line":7,"body":"Please rename","diffHunk":"@@ -7 +7 @@"}]`

	pr := github.PullRequest{Repo: "org/project", Number: 42, Author: "me", State: "OPEN"}
	if err := json.Unmarshal([]byte(threads), &pr.ReviewThreads); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"inbox", "--json"},
		{"pack", "org/project#42", "--json"},
	} {
		t.Run(args[0], func(t *testing.T) {
			h := newTestHarness(&fakeService{viewer: "me", openPRs: []github.PullRequest{pr}, pr: pr}, nil)
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("exit code %d: %s", code, h.stderr.String())
			}

			var out bytes.Buffer
			if err := json.Compact(&out, h.stdout.Bytes()); err != nil {
				t.Fatal(err)
			}
			assertContainsAll(t, out.String(),
				`"pr":{"repo":"org/project","repoStars":0,"number":42,`,
				`"reviewThreads":`+threads,
				`"bucket":"ACTION_REQUIRED"`,
				`"unaddressedFeedback":`+feedback,
			)
		})
	}
}

func TestPackLatestChangeRequestForBothRoles(t *testing.T) {
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	pr := github.PullRequest{
		Repo: "org/project", Number: 42, Author: "alice", State: "OPEN", ReviewDecision: "CHANGES_REQUESTED",
		Reviews: []github.Review{
			{Author: &github.Author{Login: "dev"}, State: "CHANGES_REQUESTED", SubmittedAt: at},
			{Author: &github.Author{Login: "me"}, State: "CHANGES_REQUESTED", SubmittedAt: at.Add(2 * time.Hour)},
		},
		Comments: []github.Comment{{
			Author: &github.Author{Login: "alice"}, CreatedAt: at.Add(time.Hour), Body: "I'll update the tests.",
		}},
	}
	for _, role := range []string{"author", "reviewer"} {
		t.Run(role, func(t *testing.T) {
			h := newTestHarness(&fakeService{viewer: "me", pr: pr}, nil)
			args := []string{"pack", pr.Ref(), "--json", "--ci=false", "--diff=false"}
			if role == "reviewer" {
				args = append(args, "--role", "reviewer")
			}
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("pack exit %d: %s", code, h.stderr)
			}
			var got packJSONBundle
			if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.State != "OPEN" || string(got.Role) != role || got.EffectiveReview != "CHANGES_REQUESTED" {
				t.Errorf("state/role/effectiveReview = %s/%s/%s, want OPEN/%s/CHANGES_REQUESTED", got.State, got.Role, got.EffectiveReview, role)
			}
			if strings.Contains(got.Markdown, "**Author comment after request**:") {
				t.Error("pack treated the earlier 11:00 author comment as a reply to the latest change request")
			}
			assertContainsAll(t, got.Markdown, "**Changes requested**: 2026-12-21 12:00 UTC")
		})
	}
}

func TestPackTerminalJSON(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	platforms := []struct{ name, url, commentAnchor string }{
		{platformGitHub, "https://github.com/example/widgets/pull/42", "#issuecomment-17"},
		{review.GitLab, "https://gitlab.example.test/example/widgets/-/merge_requests/42", "#note_17"},
	}
	cases := []struct {
		role, state, bucket string
		withFeedback        bool
	}{
		{"author", "MERGED", "WAITING_REVIEW", false},
		{"author", "CLOSED", "ACTION_REQUIRED", true},
		{"reviewer", "MERGED", "ACTION_REQUIRED", true},
		{"reviewer", "CLOSED", "AWAITING_RE_REVIEW", false},
	}
	for _, platform := range platforms {
		for _, tc := range cases {
			t.Run(platform.name+"/"+tc.role+"/"+tc.state, func(t *testing.T) {
				change := review.Change{
					Repo: "example/widgets", Number: 42, State: tc.state, URL: platform.url,
					Author: "me", HeadCommitDate: at, HeadCommitAuthor: "me", CIState: "SUCCESS",
					ChangedFiles: []string{"widget.go"},
				}
				commenter := "dev"
				if tc.role == "reviewer" {
					change.Author, change.HeadCommitAuthor = "alice", "alice"
					commenter = change.Author
					change.Reviews = []review.Review{{
						Author: &review.Author{Login: "me"}, State: "CHANGES_REQUESTED", SubmittedAt: at.Add(time.Minute),
					}}
				}
				if tc.withFeedback {
					change.Comments = []review.Comment{{
						DatabaseID: 17, Author: &review.Author{Login: commenter, TypeName: "User"},
						CreatedAt: at.Add(time.Hour), URL: change.URL + platform.commentAnchor, Body: "Let's cover the empty input next time.",
					}}
				}
				var h testHarness
				if platform.name == review.GitLab {
					change.Platform = review.GitLab
					h = gitLabPackHarness(&fakeGitLabPack{mr: change})
				} else {
					h = newTestHarness(&fakeService{viewer: "me", pr: change}, nil)
				}
				assertTerminalPackJSON(t, h, change, tc.role, tc.bucket)
			})
		}
	}
}

func assertTerminalPackJSON(t *testing.T, h testHarness, change review.Change, role, bucket string) {
	t.Helper()
	args := []string{"pack", change.Ref(), "--role=" + role, "--json", "--ci=false", "--diff=false"}
	if code := h.app.run(context.Background(), args); code != 0 {
		t.Fatalf("pack exit %d: %s", code, h.stderr)
	}
	var got packJSONBundle
	if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.State != change.State || string(got.Role) != role || string(got.Bucket) != bucket {
		t.Errorf("state/role/bucket = %s/%s/%s, want %s/%s/%s", got.State, got.Role, got.Bucket, change.State, role, bucket)
	}
	state := strings.ToLower(change.State)
	if !strings.Contains(got.Reason, state) {
		t.Errorf("reason %q does not describe %s", got.Reason, change.State)
	}
	assertContainsAll(t, got.Markdown, "**Status**: `"+change.State+"`", "**Triage Summary**: "+got.Reason)
	_, nextSteps, _ := strings.Cut(got.Markdown, "## Recommended Next Steps")
	assertContainsAll(t, nextSteps, state)
	if len(got.UnaddressedFeedback) != len(change.Comments) {
		t.Fatalf("got %d comments, want %d", len(got.UnaddressedFeedback), len(change.Comments))
	}
	for i, comment := range change.Comments {
		if ev := got.UnaddressedFeedback[i]; ev.ID != comment.DatabaseID || ev.Body != comment.Body || ev.URL != comment.URL {
			t.Errorf("feedback[%d] = %+v, want %+v", i, ev, comment)
		}
		assertContainsAll(t, got.Markdown, comment.Body, comment.URL)
	}
}
