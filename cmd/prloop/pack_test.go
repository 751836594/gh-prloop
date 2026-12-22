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
