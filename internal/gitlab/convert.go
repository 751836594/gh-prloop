package gitlab

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/review"
)

// These types mirror only the fields selected by the GraphQL queries.
type user struct {
	Username string
	Bot      bool
}

func (u user) author() *review.Author {
	if u.Username == "" {
		return nil
	}
	kind := "User"
	if u.Bot {
		kind = "Bot"
	}
	return &review.Author{Login: u.Username, TypeName: kind}
}

type reviewer struct {
	user
	MergeRequestInteraction struct{ ReviewState string }
}

type mergeRequest struct {
	ID                 string
	IID                int `json:"iid,string"`
	Title, Description string
	WebURL, State      string
	Draft              bool
	UpdatedAt          time.Time
	MergedAt, ClosedAt *time.Time
	MergeUser          user
	Author             user
	TargetProject      struct {
		FullPath  string
		StarCount int
	}
	SourceProject       struct{ FullPath string }
	SourceBranch        string
	TargetBranch        string
	DiffHeadSHA         string
	Conflicts           bool
	DetailedMergeStatus string
	HeadPipeline        *pipeline
	Approved            bool
	ApprovedBy          connection[user]
	Reviewers           connection[reviewer]
	Notes               connection[note]
	Activity            activityPage
	DiffStats           []review.ChangedFile
	Commits             connection[commit]
}

type commit struct {
	SHA, Title, WebURL string
	CommittedDate      time.Time
	Author             user
}

type pipeline struct {
	SHA, Status, Path string
	Jobs              connection[pipelineJob]
}

type activityPage struct {
	Nodes []struct {
		Author             user
		CreatedAt          time.Time
		SystemNoteMetadata struct{ Action string }
	}
	PageInfo struct {
		HasPreviousPage bool
		StartCursor     string
	}
}

type note struct {
	ID, Body, URL string
	Author        user
	CreatedAt     time.Time
	System        bool
	Discussion    struct {
		ID                   string
		Resolved, Resolvable bool
	}
	Position *struct {
		NewPath, OldPath string
		NewLine, OldLine *int
		DiffRefs         struct{ HeadSHA string }
	}
}

func (mr *mergeRequest) toChange() (review.Change, error) {
	pr := review.Change{
		Platform: review.GitLab,
		Repo:     mr.TargetProject.FullPath, RepoStars: mr.TargetProject.StarCount, Number: mr.IID, State: strings.ToUpper(mr.State),
		Title: mr.Title, Body: mr.Description, URL: mr.WebURL, Author: mr.Author.Username,
		BaseRef: mr.TargetBranch, HeadRef: mr.SourceBranch, HeadRepo: mr.SourceProject.FullPath,
		HeadSHA: mr.DiffHeadSHA, IsDraft: mr.Draft, UpdatedAt: mr.UpdatedAt,
		MergedAt: mr.MergedAt, ClosedAt: mr.ClosedAt, MergedBy: mr.MergeUser.Username,
		FileStats: mr.DiffStats, ChangedFiles: mr.changedFiles(), CIState: mr.ciState(), Mergeable: "UNKNOWN",
	}
	if pr.State == "OPENED" {
		pr.State = "OPEN"
	}
	switch {
	case mr.Conflicts || mr.DetailedMergeStatus == "CONFLICT":
		pr.Mergeable = "CONFLICTING"
	case mr.DetailedMergeStatus == "MERGEABLE":
		pr.Mergeable = "MERGEABLE"
	}
	if len(mr.Commits.Nodes) > 0 && mr.Commits.Nodes[0].SHA == pr.HeadSHA {
		head := mr.Commits.Nodes[0]
		pr.HeadCommitDate = head.CommittedDate
		pr.HeadCommitTitle = head.Title
		pr.HeadCommitAuthor = head.Author.Username
	}
	if pr.CIState == "FAILURE" {
		jobs := mr.HeadPipeline.Jobs
		pr.ChecksTruncated = jobs.PageInfo.HasNextPage
		for _, job := range jobs.Nodes {
			if !job.AllowFailure {
				pr.Checks = append(pr.Checks, review.Check{Name: job.Name, Conclusion: "FAILURE"})
			}
		}
	}
	mr.applyReviews(&pr)
	if err := mr.applyNotes(&pr); err != nil {
		return review.Change{}, err
	}
	return pr, nil
}

// A null diffStats needs a REST fallback. An empty array is a known empty list.
func (mr *mergeRequest) changedFiles() []string {
	if mr.DiffStats == nil {
		return nil
	}
	files := make([]string, len(mr.DiffStats))
	for i, file := range mr.DiffStats {
		files[i] = file.Path
	}
	return files
}

func (mr *mergeRequest) ciState() string {
	p := mr.HeadPipeline
	switch {
	case p == nil:
		return "NO_CI"
	case p.SHA == "" || p.SHA != mr.DiffHeadSHA:
		return "UNKNOWN"
	}
	return pipelineState(p.Status)
}

func pipelineState(status string) string {
	switch status {
	case "SUCCESS", "MANUAL", "SKIPPED", "CANCELED":
		return status
	case "FAILED":
		return "FAILURE"
	case "CREATED", "PENDING", "RUNNING", "PREPARING", "SCHEDULED", "WAITING_FOR_RESOURCE", "WAITING_FOR_CALLBACK":
		return "PENDING"
	default:
		return "UNKNOWN"
	}
}

func (mr *mergeRequest) applyReviews(pr *review.Change) {
	pr.ReviewDecision = "REVIEW_REQUIRED"
	if mr.DetailedMergeStatus == "REQUESTED_CHANGES" {
		pr.ReviewDecision = "CHANGES_REQUESTED"
	}
	// A current change request takes precedence over a retained approval by the same user.
	seen := make(map[string]bool)
	for _, r := range mr.Reviewers.Nodes {
		if r.MergeRequestInteraction.ReviewState != "REQUESTED_CHANGES" {
			continue
		}
		seen[strings.ToLower(r.Username)] = true
		pr.Reviews = append(pr.Reviews, review.Review{Author: r.author(), State: "CHANGES_REQUESTED"})
		pr.ReviewDecision = "CHANGES_REQUESTED"
	}
	// GitLab can report approved=true when no approvals are required or given.
	for _, u := range mr.ApprovedBy.Nodes {
		key := strings.ToLower(u.Username)
		if seen[key] || key == "" {
			continue
		}
		seen[key] = true
		pr.Reviews = append(pr.Reviews, review.Review{Author: u.author(), State: "APPROVED"})
		if mr.Approved && pr.ReviewDecision != "CHANGES_REQUESTED" {
			pr.ReviewDecision = "APPROVED"
		}
	}
}

func (page *activityPage) applyReviewActivity(pending map[string]*review.Review, pr *review.Change, keepHistory bool) {
	for _, n := range page.Nodes {
		var state string
		switch n.SystemNoteMetadata.Action {
		case "approved":
			state = "APPROVED"
		case "requested_changes":
			state = "CHANGES_REQUESTED"
		default:
			continue
		}
		// Use the latest matching event to date a decision that is still active.
		r := pending[strings.ToLower(n.Author.Username)]
		if r != nil && state == r.State && n.CreatedAt.After(r.SubmittedAt) {
			r.SubmittedAt = n.CreatedAt
		}
		if keepHistory && n.Author.Username != "" {
			pr.ReviewHistory = append(pr.ReviewHistory, review.Review{
				Author: n.Author.author(), State: state, SubmittedAt: n.CreatedAt,
			})
		}
	}
}

func deduplicateReviewHistory(history, current []review.Review) []review.Review {
	if len(history) == 0 {
		return history
	}
	type decisionKey struct {
		login, state string
		at           time.Time
	}
	keyFor := func(r review.Review) decisionKey {
		return decisionKey{strings.ToLower(r.Author.Login), r.State, r.SubmittedAt.UTC()}
	}
	seen := make(map[decisionKey]bool, len(current)+len(history))
	for _, r := range current {
		if r.Author != nil {
			seen[keyFor(r)] = true
		}
	}
	return slices.DeleteFunc(history, func(r review.Review) bool {
		key := keyFor(r)
		duplicate := seen[key]
		seen[key] = true
		return duplicate
	})
}

func (mr *mergeRequest) applyNotes(pr *review.Change) error {
	seen := make(map[int64]bool, len(mr.Notes.Nodes))
	threads := make(map[string]int)
	for j := range mr.Notes.Nodes {
		n := &mr.Notes.Nodes[j]
		if n.System {
			continue
		}
		// Note, DiffNote and DiscussionNote global IDs all end in the numeric note ID.
		id, err := strconv.ParseInt(n.ID[strings.LastIndexByte(n.ID, '/')+1:], 10, 64)
		if err != nil {
			return errors.New("invalid GitLab note ID")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		comment := review.Comment{DatabaseID: id, URL: n.URL, Author: n.Author.author(), CreatedAt: n.CreatedAt, Body: n.Body}
		if comment.URL == "" && mr.WebURL != "" {
			comment.URL = mr.WebURL + "#note_" + strconv.FormatInt(id, 10)
		}
		if !n.Discussion.Resolvable && n.Position == nil {
			pr.Comments = append(pr.Comments, comment)
			continue
		}
		i, ok := threads[n.Discussion.ID]
		if !ok || n.Discussion.ID == "" {
			i = len(pr.ReviewThreads)
			threads[n.Discussion.ID] = i
			pr.ReviewThreads = append(pr.ReviewThreads, review.Thread{DiscussionID: n.Discussion.ID, IsResolved: n.Discussion.Resolved})
		}
		thread := &pr.ReviewThreads[i]
		thread.Comments = append(thread.Comments, comment)
		if pos := n.Position; pos != nil && thread.Path == "" {
			thread.Path, thread.Line, thread.DiffSide = pos.NewPath, pos.NewLine, "new"
			if pos.NewLine == nil && (pos.OldLine != nil || pos.NewPath == "") {
				thread.Path, thread.Line, thread.DiffSide = pos.OldPath, pos.OldLine, "old"
			}
			head := pos.DiffRefs.HeadSHA
			thread.IsOutdated = head != "" && pr.HeadSHA != "" && head != pr.HeadSHA
		}
	}
	return nil
}
