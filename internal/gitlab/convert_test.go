package gitlab

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func TestApprovalDecision(t *testing.T) {
	const alice = `{"nodes":[{"username":"alice"}]}`
	const requested = `{"nodes":[{"username":"bob","mergeRequestInteraction":{"reviewState":"REQUESTED_CHANGES"}}]}`
	for _, tc := range []struct {
		name, fields, decision string
		reviews                int
	}{
		{"no approvals required", `"approved":true,"approvedBy":{"nodes":[]}`, "REVIEW_REQUIRED", 0},
		{"no approver data", `"approved":true,"approvedBy":null`, "REVIEW_REQUIRED", 0},
		{"hidden approver", `"approved":true,"approvedBy":{"nodes":[null]}`, "REVIEW_REQUIRED", 0},
		{"approved", `"approved":true,"approvedBy":` + alice, "APPROVED", 1},
		{"more approvals needed", `"approved":false,"approvedBy":` + alice, "REVIEW_REQUIRED", 1},
		{"revoked approval", `"activity":{"nodes":[{"author":{"username":"alice"},"systemNoteMetadata":{"action":"approved"}}]}`, "REVIEW_REQUIRED", 0},
		{"changes requested", `"approved":true,"approvedBy":` + alice + `,"reviewers":` + requested, "CHANGES_REQUESTED", 2},
		{"merge blocked by review", `"detailedMergeStatus":"REQUESTED_CHANGES"`, "CHANGES_REQUESTED", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mr mergeRequest
			if err := json.Unmarshal([]byte("{"+tc.fields+"}"), &mr); err != nil {
				t.Fatal(err)
			}
			pr, err := mr.toChange()
			if err != nil || pr.ReviewDecision != tc.decision || len(pr.Reviews) != tc.reviews {
				t.Fatalf("decision %q, reviews %+v, error %v", pr.ReviewDecision, pr.Reviews, err)
			}
		})
	}
}

func TestBotApprovalRespectsTriageFilter(t *testing.T) {
	mr := mergeRequest{Approved: true, ApprovedBy: connection[user]{Nodes: []user{{Username: "ci", Bot: true}}}}
	pr, err := mr.toChange()
	if err != nil {
		t.Fatal(err)
	}
	if got := triage.Classify(pr, "owner", nil); got.EffectiveReview != "REVIEW_REQUIRED" || got.Bucket != triage.BucketWaitingReview {
		t.Fatalf("bot-only approval counted by default: %s (%s)", got.Bucket, got.EffectiveReview)
	}
	if got := triage.Classify(pr, "owner", triage.NewBotFilter(true, nil)); got.Bucket != triage.BucketApproved {
		t.Fatalf("explicitly included approval ignored: %s", got.Bucket)
	}
}

func TestReviewerDecisionTimeline(t *testing.T) {
	const raw = `{
		"iid":"1","targetProject":{"fullPath":"org/p"},"state":"opened","author":{"username":"owner"},"approved":true,
		"approvedBy":{"nodes":[{"username":"Dev"}]},
		"reviewers":{"nodes":[{"username":"dev","mergeRequestInteraction":{"reviewState":"APPROVED"}}]},
		"activity":{"nodes":[
			{"system":true,"author":{"username":"dev"},"createdAt":"2026-01-01T12:00:00Z","systemNoteMetadata":{"action":"approved"}},
			{"system":true,"author":{"username":"dev"},"createdAt":"2026-01-01T11:00:00Z","systemNoteMetadata":{"action":"unapproved"}},
			{"system":true,"author":{"username":"dev"},"createdAt":"2026-01-01T10:00:00Z","systemNoteMetadata":{"action":"approved"}},
			{"system":true,"author":{"username":"dev"},"createdAt":"2026-01-01T09:00:00Z","systemNoteMetadata":{"action":"requested_changes"}}
		]}
	}`
	var mr mergeRequest
	if err := json.Unmarshal([]byte(raw), &mr); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		state, decision string
		event, commit   int
		want            triage.Bucket
	}{
		{"APPROVED", "APPROVED", 12, 11, triage.BucketApproved},
		{"APPROVED", "APPROVED", 12, 13, triage.BucketActionRequired},
		{"REQUESTED_CHANGES", "CHANGES_REQUESTED", 9, 8, triage.BucketAwaitingReReview},
		{"REQUESTED_CHANGES", "CHANGES_REQUESTED", 9, 13, triage.BucketActionRequired},
	} {
		mr.Reviewers.Nodes[0].MergeRequestInteraction.ReviewState = tc.state
		pr, err := (&Client{}).change(context.Background(), &mr, false)
		if err != nil || len(pr.Reviews) != 1 || pr.Reviews[0].State != tc.decision ||
			pr.Reviews[0].SubmittedAt.Hour() != tc.event || len(pr.Comments) != 0 {
			t.Fatalf("%s: unexpected review data %+v, %v", tc.state, pr, err)
		}
		pr.HeadCommitDate = time.Date(2026, 1, 1, tc.commit, 0, 0, 0, time.UTC)
		pr.HeadCommitAuthor = pr.Author
		if got := triage.ClassifyReviewer(pr, "dev", nil); got.Bucket != tc.want {
			t.Errorf("%s, commit at %d: got %s, want %s", tc.state, tc.commit, got.Bucket, tc.want)
		}
	}
}

func TestUnnamedDiscussionsKeepSeparateFilePositions(t *testing.T) {
	const raw = `{"notes":{"nodes":[
		{"id":"gid://gitlab/Note/1","position":{"oldPath":"gone.go"}},
		{"id":"gid://gitlab/Note/2","position":{"newPath":"added.go","newLine":8}}
	]}}`
	var mr mergeRequest
	if err := json.Unmarshal([]byte(raw), &mr); err != nil {
		t.Fatal(err)
	}
	pr, err := mr.toChange()
	th := pr.ReviewThreads
	if err != nil || len(th) != 2 || th[0].Path != "gone.go" || th[0].DiffSide != "old" ||
		th[0].Line != nil || th[1].Path != "added.go" || th[1].DiffSide != "new" {
		t.Fatalf("incorrect file positions: %+v, %v", th, err)
	}
}

func TestPipelineState(t *testing.T) {
	for _, tc := range []struct {
		pipeline *pipeline
		want     string
	}{
		{nil, "NO_CI"},
		{&pipeline{SHA: "older", Status: "FAILED"}, "UNKNOWN"},
		{&pipeline{SHA: "", Status: "FAILED"}, "UNKNOWN"},
		{&pipeline{SHA: "head", Status: "SUCCESS"}, "SUCCESS"},
		{&pipeline{SHA: "head", Status: "FAILED"}, "FAILURE"},
		{&pipeline{SHA: "head", Status: "RUNNING"}, "PENDING"},
		{&pipeline{SHA: "head", Status: "MANUAL"}, "MANUAL"},
		{&pipeline{SHA: "head", Status: "CANCELED"}, "CANCELED"},
		{&pipeline{SHA: "head", Status: "SKIPPED"}, "SKIPPED"},
		{&pipeline{SHA: "head", Status: "UNRECOGNIZED"}, "UNKNOWN"},
	} {
		mr := mergeRequest{DiffHeadSHA: "head", HeadPipeline: tc.pipeline}
		if got := mr.ciState(); got != tc.want {
			t.Errorf("pipeline %+v: got %s, want %s", tc.pipeline, got, tc.want)
		}
	}
}

func TestNotesAcrossDiscussions(t *testing.T) {
	const raw = `{
		"state":"merged","conflicts":true,"diffHeadSha":"new",
		"notes":{"nodes":[
			{"id":"gid://gitlab/Note/1","system":true},
			{"id":"gid://gitlab/Note/2","body":"general","author":{"username":"ci","bot":true}},
			{"id":"gid://gitlab/DiffNote/5000000003","url":"https://example.org/g/p/-/merge_requests/1#note_5000000003",
			 "author":{"username":"dev"},"body":"rename","createdAt":"2026-01-01T12:00:00Z",
			 "discussion":{"id":"a","resolvable":true},
			 "position":{"newPath":"new.go","newLine":4,"diffRefs":{"headSha":"new"}}},
			{"id":"gid://gitlab/DiffNote/4","discussion":{"id":"b","resolvable":true,"resolved":true},
			 "position":{"oldPath":"old.go","oldLine":7,"diffRefs":{"headSha":"older"}}},
			{"id":"gid://gitlab/DiscussionNote/5","discussion":{"id":"a","resolvable":true},"body":"reply"},
			{"id":"gid://gitlab/DiscussionNote/5","discussion":{"id":"a","resolvable":true},"body":"duplicate"}
		]}
	}`
	var mr mergeRequest
	if err := json.Unmarshal([]byte(raw), &mr); err != nil {
		t.Fatal(err)
	}
	pr, err := mr.toChange()
	if err != nil || pr.State != "MERGED" || pr.Mergeable != "CONFLICTING" || len(pr.ReviewThreads) != 2 ||
		len(pr.Comments) != 1 || pr.Comments[0].Author.TypeName != "Bot" {
		t.Fatalf("unexpected change: %+v, %v", pr, err)
	}
	newLine, oldLine := 4, 7
	want := []review.Thread{
		{DiscussionID: "a", Path: "new.go", Line: &newLine, DiffSide: "new", Comments: []review.Comment{
			{DatabaseID: 5000000003, Author: &review.Author{Login: "dev", TypeName: "User"},
				URL:       "https://example.org/g/p/-/merge_requests/1#note_5000000003",
				CreatedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC), Body: "rename"},
			{DatabaseID: 5, Body: "reply"},
		}},
		{DiscussionID: "b", Path: "old.go", Line: &oldLine, DiffSide: "old", IsResolved: true, IsOutdated: true, Comments: []review.Comment{{DatabaseID: 4}}},
	}
	if !reflect.DeepEqual(pr.ReviewThreads, want) {
		t.Fatalf("threads = %+v, want %+v", pr.ReviewThreads, want)
	}
}

func TestInvalidNoteID(t *testing.T) {
	var mr mergeRequest
	mr.Notes.Nodes = []note{{ID: "gid://gitlab/Note/invalid"}}
	if _, err := mr.toChange(); err == nil {
		t.Fatal("missing note ID should not silently merge unrelated notes")
	}
}
