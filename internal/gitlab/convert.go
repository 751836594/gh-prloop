package gitlab

import (
	"errors"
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
	MergeRequestInteraction struct {
		ReviewState string
		ApprovedAt  time.Time
	}
}

type mergeRequest struct {
	ID                 string
	IID                int `json:"iid,string"`
	Title, Description string
	WebURL, State      string
	Draft              bool
	UpdatedAt          time.Time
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
	DiffStats           []review.ChangedFile
	Commits             struct {
		Nodes []struct {
			SHA, Title    string
			CommittedDate time.Time
			Author        user
		}
	}
}

type pipeline struct{ SHA, Status, Path string }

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
		FileStats: mr.DiffStats, CIState: mr.ciState(), Mergeable: "UNKNOWN",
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
	for _, file := range mr.DiffStats {
		pr.ChangedFiles = append(pr.ChangedFiles, file.Path)
	}
	mr.applyReviews(&pr)
	if err := mr.applyNotes(&pr); err != nil {
		return review.Change{}, err
	}
	return pr, nil
}

func (mr *mergeRequest) ciState() string {
	p := mr.HeadPipeline
	switch {
	case p == nil:
		return "NO_CI"
	case p.SHA == "" || p.SHA != mr.DiffHeadSHA:
		return "UNKNOWN"
	}
	switch p.Status {
	case "SUCCESS", "MANUAL", "SKIPPED", "CANCELED":
		return p.Status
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
	approvedAt := make(map[string]time.Time)
	for _, r := range mr.Reviewers.Nodes {
		switch r.MergeRequestInteraction.ReviewState {
		case "APPROVED":
			approvedAt[r.Username] = r.MergeRequestInteraction.ApprovedAt
		case "REQUESTED_CHANGES":
			pr.Reviews = append(pr.Reviews, review.Review{Author: r.author(), State: "CHANGES_REQUESTED"})
			pr.ReviewDecision = "CHANGES_REQUESTED"
		}
	}
	if mr.DetailedMergeStatus == "REQUESTED_CHANGES" {
		pr.ReviewDecision = "CHANGES_REQUESTED"
	}
	// GitLab can report approved=true when no approvals are required or given.
	for _, u := range mr.ApprovedBy.Nodes {
		author := u.author()
		if author == nil {
			continue
		}
		pr.Reviews = append(pr.Reviews, review.Review{
			Author: author, State: "APPROVED", SubmittedAt: approvedAt[u.Username],
		})
		if mr.Approved && !u.Bot && pr.ReviewDecision != "CHANGES_REQUESTED" {
			pr.ReviewDecision = "APPROVED"
		}
	}
}

func (mr *mergeRequest) applyNotes(pr *review.Change) error {
	seen := make(map[int64]bool, len(mr.Notes.Nodes))
	threads := make(map[string]int)
	for _, n := range mr.Notes.Nodes {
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
		if !ok {
			i = len(pr.ReviewThreads)
			threads[n.Discussion.ID] = i
			pr.ReviewThreads = append(pr.ReviewThreads, review.Thread{DiscussionID: n.Discussion.ID, IsResolved: n.Discussion.Resolved})
		}
		thread := &pr.ReviewThreads[i]
		thread.Comments = append(thread.Comments, comment)
		if pos := n.Position; pos != nil && thread.Path == "" {
			thread.Path, thread.Line, thread.DiffSide = pos.NewPath, pos.NewLine, "new"
			if pos.NewLine == nil && pos.OldLine != nil {
				thread.Path, thread.Line, thread.DiffSide = pos.OldPath, pos.OldLine, "old"
			}
			head := pos.DiffRefs.HeadSHA
			thread.IsOutdated = head != "" && pr.HeadSHA != "" && head != pr.HeadSHA
		}
	}
	return nil
}
