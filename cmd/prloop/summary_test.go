package prloop

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

func (h testHarness) compactInbox(t *testing.T, flags ...string) inboxSummary {
	t.Helper()
	out := h.followUp(t, append([]string{"inbox", "--json", "--compact"}, flags...)...)
	var res inboxSummary
	if err := json.Unmarshal([]byte(out), &res); err != nil || strings.Count(out, "\n") != 1 {
		t.Fatalf("expected single-line JSON: %v (%d bytes)", err, len(out))
	}
	if res.SchemaVersion != 1 || res.Items == nil || res.Warnings == nil || res.CheckedScope.Returned != len(res.Items) {
		t.Fatalf("invalid summary for %v: %+v", flags, res.CheckedScope)
	}
	return res
}

func TestInboxCompactScope(t *testing.T) {
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	svc := &fakeService{viewer: "me", openPRs: []review.Change{
		{Repo: "org/a", Number: 1, UpdatedAt: at, ReviewDecision: "APPROVED"},
		{Repo: "org/a", Number: 2, UpdatedAt: at.Add(time.Hour), CIState: "FAILURE", ReviewDecision: "APPROVED"},
		{Repo: "org/a", Number: 3, UpdatedAt: at, Mergeable: "CONFLICTING"},
		{Repo: "org/a", Number: 4, IsDraft: true},
		{Repo: "org/b", Number: 5},
		{Repo: "org/c", Number: 6, HeadRef: "org/a"},
	}}
	h := newTestHarness(svc, nil)
	opts := []string{"--no-drafts", "--exclude-repo", "org/c", "--match", " ORG/A ", "--limit", "6"}
	res := h.compactInbox(t, opts...)
	wantScope := inboxScope{
		Source: "authored_open", Role: "author", Match: "ORG/A", Fetched: 6, Limit: 6,
		Returned: 2, NoDrafts: true, Buckets: allBucketsOrdered[:4],
	}
	if res.Platform != "github" || res.Host != "github.com" || res.Viewer != "me" || !reflect.DeepEqual(res.CheckedScope, wantScope) {
		t.Fatalf("unexpected source or scope: %+v %+v", res.summarySource, res.CheckedScope)
	}
	want := map[triage.Bucket]int{
		"CONFLICTING": 1, "APPROVED_CI_FAIL": 1, "APPROVED": 1, "CI_FAILED": 0,
		"ACTION_REQUIRED": 0, "AWAITING_RE_REVIEW": 0, "WAITING_REVIEW": 0,
	}
	if !maps.Equal(res.BucketCounts, want) || res.Items[0].NextAction != "resolve_conflicts" ||
		res.Items[1].Ref != "org/a#2" || res.Items[1].NextAction != "inspect_ci" {
		t.Fatalf("incorrect counts or default selection: %+v", res)
	}
	selected := h.compactInbox(t, append(opts, "--all", "--bucket=approved")...)
	if !maps.Equal(selected.BucketCounts, want) || len(selected.Items) != 1 || selected.Items[0].Ref != "org/a#1" {
		t.Fatalf("bucket selection changed counts: %+v", selected)
	}
	if stale := h.compactInbox(t, append(opts, "--stale=1d")...); len(stale.Items) != 3 {
		t.Errorf("--stale should show all buckets by default: %+v", stale.CheckedScope)
	}
	empty := h.compactInbox(t, "--match=missing")
	if empty.CheckedScope.Returned != 0 || len(empty.BucketCounts) != 7 || empty.BucketCounts["APPROVED"] != 0 {
		t.Errorf("empty selection: %+v", empty)
	}
}

func TestInboxCompactGitLabReviewer(t *testing.T) {
	h, svc := gitLabFollowUp(t, t.TempDir())
	mr := review.Change{Platform: review.GitLab, Repo: "group/sub/p", Number: 7, State: "OPEN", Author: "dev"}
	svc.reviewPRs = []review.Change{mr}
	res := h.compactInbox(t, "--role=reviewer", "--match=SUB/P!7")
	if res.Platform != "gitlab" || res.Host != "lab.test" || res.Viewer != "me" || len(res.Items) != 1 ||
		res.CheckedScope.Source != "review_requested" || res.CheckedScope.Role != "reviewer" ||
		!slices.Contains(res.Limitations, "historical_reviews_not_included") {
		t.Fatalf("unexpected reviewer scope: %+v", res)
	}
	if item := res.Items[0]; item.Ref != "group/sub/p!7" || item.Author != "dev" || item.NextAction != "review" {
		t.Fatalf("wrong reviewer action: %+v", item)
	}
	if svc.reviewCalls != 1 || svc.listCalls != 0 || svc.identityCalls != 0 {
		t.Error("compact reviewer inbox used additional requests")
	}
}

func TestInboxCompactGitLabAuthor(t *testing.T) {
	h, svc := gitLabFollowUp(t, t.TempDir())
	svc.openPRs = []review.Change{{
		Platform: review.GitLab, Repo: "group/sub/p", Number: 7, State: "OPEN", Author: "me", ReviewDecision: "CHANGES_REQUESTED",
	}}
	res := h.compactInbox(t)
	if len(res.Items) != 1 || res.Items[0].NextAction != "inspect_feedback" || res.Items[0].LatestFeedback != nil {
		t.Fatalf("undated change request: %+v", res)
	}
	if svc.listCalls != 1 || svc.reviewCalls != 0 || svc.identityCalls != 0 {
		t.Error("compact inbox used additional requests")
	}
	cached := h.compactInbox(t, "--cache=1h")
	again := h.compactInbox(t, "--cache=1h", "--match=SUB/P!7")
	if !again.CheckedScope.FromCache || svc.listCalls != 2 || len(again.Items) != 1 || again.Items[0].Ref != cached.Items[0].Ref {
		t.Errorf("lost GitLab reference in cache: %+v", again)
	}
}

func TestInboxCompactAndMatchPreserveState(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	pr := review.Change{Repo: "org/p", Number: 1, Author: "me", HeadSHA: "abc", CIState: "FAILURE", ReviewDecision: "APPROVED"}
	pr.Comments = []review.Comment{{Author: &review.Author{Login: "dev"}, CreatedAt: now, Body: "old feedback"}}
	var st config.State
	st.SetAckWithMetaEntry(pr.Key(), now.Add(time.Hour), config.AckMeta{CIHeadSHA: "abc", Note: "local only"})
	st.SetAck("other/project#2", now)
	if err := config.SaveState(dir, st); err != nil {
		t.Fatal(err)
	}
	h := newTestHarness(&fakeService{viewer: "me", openPRs: []review.Change{pr}}, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	res := h.compactInbox(t, "--all")
	if len(res.Items) != 1 || res.Items[0].Bucket != "APPROVED" || res.Items[0].NextAction != "none" ||
		!res.Items[0].CIAckedLocally || res.Items[0].AuthorCommentAt != nil || res.Items[0].LatestFeedback != nil ||
		strings.Contains(h.stdout.String(), "local only") {
		t.Fatalf("unexpected acknowledged item: %+v", res)
	}
	if fresh := h.compactInbox(t, "--no-acks"); len(fresh.Items) != 1 || fresh.Items[0].LatestFeedback == nil {
		t.Fatalf("expected unacknowledged feedback: %+v", fresh)
	}
	h.followUp(t, "inbox", "--match=org/p", "--json")
	got, err := config.LoadState(dir)
	if err != nil || !maps.Equal(got.Acks, st.Acks) || got.AckNote(pr.Key()) != "local only" {
		t.Fatalf("inbox changed local acknowledgments: %+v, %v", got, err)
	}
}

func TestInboxCompactReviewEvidence(t *testing.T) {
	at := time.Unix(100, 0).UTC()
	dev := &review.Author{Login: "dev"}
	pr := review.Change{Repo: "org/p", Number: 1, Author: "me", State: "OPEN"}
	pr.Reviews = []review.Review{{Author: dev, State: "CHANGES_REQUESTED", SubmittedAt: at, Body: "Please update"}}
	reply := at.Add(time.Minute)
	pr.Comments = []review.Comment{{Author: &review.Author{Login: "me"}, CreatedAt: reply, Body: "Updated"}}
	svc := &fakeService{viewer: "me", openPRs: []review.Change{pr}}
	h := newTestHarness(svc, nil)
	got := h.compactInbox(t, "--all").Items[0]
	if got.ChangesRequestedAt == nil || !got.ChangesRequestedAt.Equal(at) ||
		got.AuthorCommentAt == nil || !got.AuthorCommentAt.Equal(reply) ||
		got.NextAction != "wait_for_review" || got.LatestFeedback != nil {
		t.Fatalf("wrong evidence after reply: %+v", got)
	}
	pr.Reviews = append(pr.Reviews, review.Review{Author: dev, State: "APPROVED", SubmittedAt: reply.Add(time.Minute)})
	svc.openPRs[0] = pr
	got = h.compactInbox(t, "--all").Items[0]
	if got.ReviewDecision != "" || got.EffectiveReview != "APPROVED" || got.ChangesRequestedAt != nil {
		t.Fatalf("lost individual approval or retained stale request: %+v", got)
	}
}

func TestInboxSummaryFlagErrors(t *testing.T) {
	h := newTestHarness(nil, nil)
	h.app.configDir = func() (string, error) {
		t.Fatal("invalid flags reached config or snapshot handling")
		return "", nil
	}
	for _, flags := range [][]string{
		{"--compact"}, {"--compact", "--format=md"}, {"--match=  "},
		{"--compact", "--changes", "--json"}, {"--match=term", "--changes"},
	} {
		h.stderr.Reset()
		code := h.app.run(context.Background(), append([]string{"inbox"}, flags...))
		if code != 2 || !strings.Contains(h.stderr.String(), strings.Split(flags[0], "=")[0]) || h.stdout.Len() != 0 {
			t.Errorf("%v: exit %d, stderr %q", flags, code, h.stderr.String())
		}
	}
}

func inboxQueue135() []review.Change {
	prs := make([]review.Change, 135)
	for i := range prs {
		pr := &prs[i]
		*pr = review.Change{
			Repo: "example/project", Number: i + 100, Title: strings.Repeat("abcdefgh", 8), Author: "me",
			URL:   fmt.Sprintf("https://github.com/example/project/pull/%d", i+100),
			State: "OPEN", CIState: "SUCCESS", UpdatedAt: time.Unix(int64(1000+i), 0).UTC(),
			Body: "full description", ChangedFiles: []string{"private.go"},
		}
		switch {
		case i < 8:
			pr.Comments = []review.Comment{{Author: &review.Author{Login: "maintainer"}, CreatedAt: pr.UpdatedAt, Body: strings.Repeat("x", 160)}}
		case i < 10:
			pr.CIState = "FAILURE"
			pr.Checks = []review.Check{{Name: "test build", Conclusion: "FAILURE"}}
			if i == 9 {
				pr.ReviewDecision = "APPROVED"
			}
		case i < 24:
			pr.ReviewDecision = "APPROVED"
		}
	}
	return prs
}

func TestInboxCompactBudget(t *testing.T) {
	svc := &fakeService{viewer: "me", openPRs: inboxQueue135()}
	h := newTestHarness(svc, nil)
	res := h.compactInbox(t)
	t.Logf("default %d bytes", h.stdout.Len())
	if h.stdout.Len() > 10<<10 || len(res.Items) != 10 || svc.listCalls != 1 || len(svc.statusCalls) != 0 {
		t.Fatalf("unexpected size, item count or requests: %d bytes, %d items, %d lists", h.stdout.Len(), len(res.Items), svc.listCalls)
	}
	for _, item := range res.Items[:8] {
		if item.LatestFeedback == nil || item.LatestFeedback.Excerpt != strings.Repeat("x", 160) {
			t.Errorf("missing excerpt for %s", item.Ref)
		}
	}
	if !slices.Equal(res.Items[9].FailingChecks, []string{"test build"}) || res.Items[9].Bucket != "APPROVED_CI_FAIL" {
		t.Error("missing approved check failure")
	}
	all := h.followUp(t, "inbox", "--format=json", "--compact", "--all")
	t.Logf("all %d bytes", len(all))
	if err := json.Unmarshal([]byte(all), &res); err != nil || len(res.Items) != 135 || len(all) > 50<<10 {
		t.Fatalf("compact queue: %v, %d items, %d bytes", err, len(res.Items), len(all))
	}
	for _, forbidden := range []string{`"pr":`, "full description", "private.go", `"comments":`, `"checks":`, "requiresCodeChange"} {
		if strings.Contains(all, forbidden) {
			t.Errorf("unexpected field or detail: %q", forbidden)
		}
	}
}

func TestInboxLegacyJSONIncludesAllBuckets(t *testing.T) {
	h := newTestHarness(&fakeService{viewer: "me", openPRs: inboxQueue135()}, nil)
	legacy := h.followUp(t, "inbox", "--json")
	if legacy != h.followUp(t, "inbox", "--json", "--all") || !strings.HasPrefix(legacy, "[\n") ||
		strings.Count(legacy, `"pr":`) != 135 || !strings.Contains(legacy, "full description") {
		t.Fatal("legacy JSON no longer returns all detailed entries")
	}
}

func BenchmarkInboxCompact135(b *testing.B) {
	prs := inboxQueue135()
	fetched := inboxFetchResult{viewer: "me", prs: prs, triaged: triage.TriageAll(prs, "me", nil)}
	opts := inboxOptions{role: triage.RoleAuthor, platform: platformGitHub}
	for _, all := range []bool{false, true} {
		b.Run(fmt.Sprintf("all=%t", all), func(b *testing.B) {
			h := newTestHarness(nil, nil)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				h.stdout.Reset()
				if code := h.app.writeJSONLine(summarizeInbox(opts, fetched, all)); code != 0 {
					b.Fatal(code)
				}
			}
			b.ReportMetric(float64(h.stdout.Len()), "bytes/output")
		})
	}
}
