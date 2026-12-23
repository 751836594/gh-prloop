package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func (h testHarness) unifiedJSON(t *testing.T, wantCode int, flags ...string) unifiedInbox {
	t.Helper()
	h.stdout.Reset()
	h.stderr.Reset()
	args := append([]string{"inbox", "--unified", "--json"}, flags...)
	if code := h.app.run(context.Background(), args); code != wantCode {
		t.Fatalf("%v: exit %d, want %d: %s", args, code, wantCode, h.stderr)
	}
	var report unifiedInbox
	if err := json.Unmarshal(h.stdout.Bytes(), &report); err != nil || report.SchemaVersion != 1 || report.Items == nil {
		t.Fatalf("invalid unified report: %v %s", err, h.stdout)
	}
	return report
}

func TestUnifiedInboxKeepsBothRoles(t *testing.T) {
	pr := review.Change{Repo: "Org/Demo", Number: 9, Author: "me", Title: "Earlier title",
		URL: "https://github.com/Org/Demo/pull/9", UpdatedAt: time.Unix(10, 0)}
	newer := pr
	newer.Repo, newer.Title, newer.UpdatedAt = "org/demo", "New title", time.Unix(15, 0)
	gh := &fakeService{viewer: "me", openPRs: []review.Change{pr}, reviewPRs: []review.Change{newer}}
	h := newTestHarness(gh, nil)
	report := h.unifiedJSON(t, 0, "--platform=github", "--compact")
	if len(report.Items) != 1 || len(report.Sources) != 2 || strings.Count(h.stdout.String(), "\n") != 1 {
		t.Fatalf("expected one change and two sources: %s", h.stdout)
	}
	item := report.Items[0]
	if item.Ref != "org/demo#9" || item.Title != newer.Title || item.PR != nil || len(item.Roles) != 2 {
		t.Fatalf("wrong shared fields or roles: %+v", item)
	}
	author, reviewer := item.Roles[0], item.Roles[1]
	if author.Role != "author" || author.NextAction != "wait_for_review" || author.Bucket != "WAITING_REVIEW" ||
		reviewer.Role != "reviewer" || reviewer.NextAction != "review" || reviewer.Bucket != "ACTION_REQUIRED" ||
		author.Reason == "" || reviewer.Reason == "" || author.Reason == reviewer.Reason {
		t.Fatalf("lost a role's evidence: %+v", item.Roles)
	}
}

func TestUnifiedInboxKeepsReviewEvidence(t *testing.T) {
	approvedAt := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	requestAt, commentAt := approvedAt.Add(time.Hour), approvedAt.Add(2*time.Hour)
	author, peer := &review.Author{Login: "me"}, &review.Author{Login: "sam"}
	approved := review.Change{
		Repo: "org/demo", Number: 9, State: "OPEN", Author: author.Login, UpdatedAt: approvedAt,
		Reviews: []review.Review{{Author: peer, State: "APPROVED", SubmittedAt: approvedAt}},
	}
	requested := approved
	requested.UpdatedAt = commentAt
	requested.Reviews = []review.Review{{Author: peer, State: "CHANGES_REQUESTED", SubmittedAt: requestAt}}
	requested.Comments = []review.Comment{{Author: author, CreatedAt: commentAt, Body: "I checked this."}}
	h := newTestHarness(&fakeService{viewer: author.Login, openPRs: []review.Change{approved}, reviewPRs: []review.Change{requested}}, nil)
	want := map[triage.Role]reviewEvidence{
		triage.RoleAuthor:   {EffectiveReview: "APPROVED"},
		triage.RoleReviewer: {EffectiveReview: "NONE", ChangesRequestedAt: &requestAt, AuthorCommentAt: &commentAt},
	}
	for role, evidence := range want {
		single := h.compactInbox(t, "--platform=github", "--all", "--role="+string(role))
		if len(single.Items) != 1 || !reflect.DeepEqual(single.Items[0].reviewEvidence, evidence) {
			t.Fatalf("unexpected %s evidence in single queue: %+v", role, single.Items)
		}
	}
	for _, flags := range [][]string{nil, {"--compact"}} {
		args := []string{"inbox", "--platform=github", "--unified", "--json", "--all"}
		out := h.followUp(t, append(args, flags...)...)
		var report struct {
			Items []struct {
				State          string
				ReviewDecision *string // Distinguish an empty platform decision from a missing field.
				Roles          []unifiedRole
			}
		}
		if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Items) != 1 {
			t.Fatalf("expected one unified item: %v %s", err, out)
		}
		item := report.Items[0]
		if item.State != "OPEN" || item.ReviewDecision == nil || *item.ReviewDecision != "" {
			t.Fatalf("lost shared state or empty review decision: %s", out)
		}
		got := make(map[triage.Role]reviewEvidence)
		for _, role := range item.Roles {
			got[role.Role] = role.reviewEvidence
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("review evidence %v: got %+v, want %+v", flags, got, want)
		}
	}
}

func TestUnifiedInboxRendering(t *testing.T) {
	pr := review.Change{Repo: "org/demo", Number: 9, Title: "One change", URL: "https://github.com/org/demo/pull/9"}
	h := newTestHarness(&fakeService{viewer: "me", openPRs: []review.Change{pr}, reviewPRs: []review.Change{pr}}, nil)
	for _, format := range []string{"text", "md"} {
		out := h.followUp(t, "inbox", "--unified", "--platform=github", "--lang=zh", "--format", format, "--no-color")
		assertContainsAll(t, out, "统一收件箱", "作者", "评审人", pr.URL, pr.Title)
		if strings.Count(out, pr.Ref()) != 1 || strings.Contains(out, "\x1b") {
			t.Errorf("expected one plain %s entry: %s", format, out)
		}
	}
}

func TestUnifiedInboxScope(t *testing.T) {
	h, gl := gitLabFollowUp(t, t.TempDir())
	gl.viewer = "dev"
	gl.openPRs = []review.Change{
		{Platform: review.GitLab, Repo: "org/sub/api", Number: 8, Author: "dev", Title: "Fix retries"},
		{Platform: review.GitLab, Repo: "org/sub/api", Number: 9, Title: "Other"},
	}
	compact := h.unifiedJSON(t, 0, "--platform=gitlab", "--role=author", "--repo=org/sub/api", "--limit=2", "--match=RETRIES", "--compact", "--all")
	if len(compact.Items) != 1 || len(compact.Sources) != 1 || gl.reviewCalls != 0 {
		t.Fatalf("unexpected queues: %s", h.stdout)
	}
	s := compact.Sources[0]
	if s.Host != "lab.test" || s.Viewer != "dev" || s.Role != "author" || s.CheckedScope == nil ||
		s.CheckedScope.Fetched != 2 || s.CheckedScope.Matched != 1 || s.CheckedScope.Returned != 1 || s.CheckedScope.Limit != 2 {
		t.Fatalf("wrong scope: %+v", s)
	}
}

func TestUnifiedInboxFeedbackContext(t *testing.T) {
	h, gl := gitLabFollowUp(t, t.TempDir())
	gl.viewer = "dev"
	const question = "Can you explain what happens after a timeout?"
	retest := strings.Repeat("Test results. ", 20) + "The retry works now, thanks!"
	gl.openPRs = []review.Change{{
		Platform: review.GitLab, Repo: "org/sub/api", Number: 8, Author: "dev",
		Comments: []review.Comment{
			{Author: &review.Author{Login: "kim"}, CreatedAt: time.Unix(5, 0), Body: question},
			{Author: &review.Author{Login: "sam"}, CreatedAt: time.Unix(10, 0), Body: retest},
		},
	}}
	args := []string{"--platform=gitlab", "--role=author"}
	compact := h.unifiedJSON(t, 0, append(args, "--compact")...)
	role := compact.Items[0].Roles[0]
	if role.NextAction != "inspect_feedback" || role.FeedbackCount != 2 || role.LatestFeedback == nil ||
		!role.LatestFeedback.Truncated || len(role.UnaddressedFeedback) != 0 {
		t.Fatalf("wrong feedback summary: %+v", role)
	}
	full := h.unifiedJSON(t, 0, args...)
	feedback := full.Items[0].Roles[0].UnaddressedFeedback
	if full.Items[0].PR == nil || len(feedback) != 2 || feedback[0].Body != question || feedback[1].Body != retest {
		t.Fatalf("full JSON missing change or feedback: %s", h.stdout)
	}
}

type failingReviewQueue struct{ *fakeService }

func (f failingReviewQueue) ListReviewRequestedPRs(context.Context, string, int, func(int)) (review.Viewer, []review.Change, error) {
	return review.Viewer{}, nil, errors.New("review query failed")
}

func TestUnifiedInboxPartialFailure(t *testing.T) {
	h, gl := gitLabFollowUp(t, t.TempDir())
	gh := failingReviewQueue{&fakeService{viewer: "octo", openPRs: []review.Change{{Repo: "org/api", Number: 1, CIState: "FAILURE"}}}}
	h.app.service = func(context.Context) (githubService, error) { return gh, nil }
	gl.openPRs = []review.Change{{Platform: review.GitLab, Repo: "org/api", Number: 1, Mergeable: "CONFLICTING"}}
	r := h.unifiedJSON(t, 1, "--compact")
	if len(r.Items) != 2 || r.Items[0].Ref != "org/api!1" || r.Items[1].Ref != "org/api#1" ||
		len(r.Sources) != 4 || r.Sources[0].Viewer != "octo" || r.Sources[2].Viewer != "me" {
		t.Fatalf("lost a platform or wrong priority: %s", h.stdout)
	}
	if s := r.Sources[1]; s.Platform != "github" || s.Role != "reviewer" || s.Error != "fetch_failed" || s.CheckedScope != nil {
		t.Fatalf("failed query looked like an empty queue: %+v", s)
	}
	if r.Sources[3].Error != "" || r.Sources[3].CheckedScope.Returned != 0 || gl.reviewCalls != 1 {
		t.Fatalf("empty queue looked like a failure: %+v", r.Sources[3])
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--unified", "--lang=en"}); code != 1 {
		t.Fatalf("expected partial text results, exit %d", code)
	}
	assertContainsAll(t, h.stdout.String(), "Could not check · github.com · reviewer", "org/api!1", "org/api#1")
}

func TestUnifiedInboxUnavailablePlatform(t *testing.T) {
	h, gl := gitLabFollowUp(t, t.TempDir())
	gl.reviewPRs = []review.Change{{Platform: review.GitLab, Repo: "org/api", Number: 1, Author: "dev"}}
	r := h.unifiedJSON(t, 1, "--role=reviewer")
	if len(r.Sources) != 2 || r.Sources[0].Error != "source_unavailable" || r.Sources[1].Error != "" ||
		len(r.Items) != 1 || r.Items[0].Host != "lab.test" || gl.listCalls != 0 || gl.reviewCalls != 1 {
		t.Fatalf("wanted only requested reviews, retaining GitLab: %s", h.stdout)
	}
}

func TestUnifiedInboxUnreadableConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.gitlabInbox = func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error) {
		t.Fatal("unknown GitLab destination should not be contacted")
		return nil, nil
	}
	r := h.unifiedJSON(t, 1, "--role=author")
	if len(r.Sources) != 2 || len(r.Sources[0].Warnings) == 0 || r.Sources[1].Error != "config_unavailable" ||
		r.Sources[1].Host != "" || len(r.Items) != 0 {
		t.Fatalf("expected explicit partial coverage: %s", h.stdout)
	}
}

func TestUnifiedInboxCacheKeys(t *testing.T) {
	h, gl := gitLabFollowUp(t, t.TempDir())
	gh := &fakeService{viewer: "me"}
	h.app.service = func(context.Context) (githubService, error) { return gh, nil }
	for _, svc := range []*fakeService{gh, gl.fakeService} {
		platform := ""
		if svc == gl.fakeService {
			platform = review.GitLab
		}
		svc.openPRs = []review.Change{{Platform: platform, Repo: "org/demo", Number: 1, CIState: "FAILURE"}}
		svc.reviewPRs = []review.Change{{Platform: platform, Repo: "org/demo", Number: 2, Author: "dev"}}
	}
	for _, cached := range []bool{false, true} {
		r := h.unifiedJSON(t, 0, "--cache=1h", "--compact")
		if len(r.Items) != 4 || len(r.Sources) != 4 {
			t.Fatalf("cache mixed platforms or roles: %s", h.stdout)
		}
		for _, source := range r.Sources {
			if source.CheckedScope.FromCache != cached {
				t.Fatalf("expected cache=%v: %+v", cached, source)
			}
		}
	}
	if gh.listCalls != 1 || gh.reviewCalls != 1 || gl.listCalls != 1 || gl.reviewCalls != 1 {
		t.Fatal("expected just one fetch of each queue")
	}
}

func TestUnifiedInboxInvalidFlagsBeforeAuth(t *testing.T) {
	h := newTestHarness(nil, nil)
	h.app.service = func(context.Context) (githubService, error) {
		t.Fatal("invalid options reached GitHub authentication")
		return nil, nil
	}
	h.app.gitlabInbox = func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error) {
		t.Fatal("invalid options reached GitLab authentication")
		return nil, nil
	}
	for _, flags := range [][]string{
		{"--repo=org/demo"}, {"--changes"}, {"--group-by=repo"}, {"--verbose"}, {"--platform=unknown"},
		{"--platform=github", "--repo=org/sub/project"}, {"--platform=gitlab", "--repo=invalid"},
	} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), append([]string{"inbox", "--unified"}, flags...)); code != 2 || h.stderr.Len() == 0 {
			t.Errorf("expected invalid flags %v, exit %d: %s", flags, code, h.stderr)
		}
	}
}
