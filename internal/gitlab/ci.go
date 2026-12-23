package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/junwen-lu/gh-prloop/internal/review"
)

const maxJobTraceBytes = 4 << 20

// Pipeline identifies a GitLab pipeline in the project where it ran.
type Pipeline struct {
	ID        int64  `json:"id"`
	ProjectID int64  `json:"project_id"`
	SHA       string `json:"sha"`
	Status    string `json:"status"`
	WebURL    string `json:"web_url"`
}

// CIState maps REST pipeline statuses to the same states as GraphQL.
func (p Pipeline) CIState() string {
	return pipelineState(strings.ToUpper(p.Status))
}

// HeadPipeline returns the pipeline for the MR's head SHA, or a zero Pipeline
// when no head pipeline exists. Status is the raw REST status (usually lowercase).
func (c *Client) HeadPipeline(ctx context.Context, ref MRRef) (Pipeline, error) {
	if !validProject(ref.Project) || ref.IID <= 0 {
		return Pipeline{}, errors.New("invalid GitLab merge request reference")
	}
	path := fmt.Sprintf("/api/v4/projects/%s/merge_requests/%d", url.PathEscape(ref.Project), ref.IID)
	body, _, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return Pipeline{}, fmt.Errorf("fetch GitLab merge request head pipeline: %w", err)
	}
	var mr struct {
		SHA          string    `json:"sha"`
		HeadPipeline *Pipeline `json:"head_pipeline"`
	}
	if err := json.Unmarshal(body, &mr); err != nil {
		return Pipeline{}, errors.New("decode GitLab merge request head pipeline")
	}
	p := mr.HeadPipeline
	if p == nil {
		return Pipeline{}, nil
	}
	if mr.SHA == "" || p.SHA != mr.SHA {
		return Pipeline{}, errors.New("GitLab head pipeline SHA does not match the merge request head SHA")
	}
	if p.ID <= 0 || p.ProjectID <= 0 || p.Status == "" {
		return Pipeline{}, errors.New("incomplete GitLab head pipeline")
	}
	p.WebURL = c.sameOriginWebURL(p.WebURL)
	return *p, nil
}

type pipelineJob struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	WebURL       string `json:"web_url"`
	AllowFailure bool   `json:"allow_failure"`
	Retried      bool   `json:"retried"`
}

// FailedJobs returns required failed jobs from the pipeline's project in API order.
func (c *Client) FailedJobs(ctx context.Context, p Pipeline) ([]review.Check, error) {
	if p.ProjectID <= 0 || p.ID <= 0 {
		return nil, errors.New("invalid GitLab pipeline identity")
	}
	query := url.Values{
		"scope[]":         {"failed"},
		"per_page":        {strconv.Itoa(restPageSize)},
		"include_retried": {"false"},
	}
	path := fmt.Sprintf("/api/v4/projects/%d/pipelines/%d/jobs?%s", p.ProjectID, p.ID, query.Encode())
	jobs, err := fetchPages[pipelineJob](ctx, c, path, "pipeline jobs")
	if err != nil {
		return nil, err
	}
	var checks []review.Check
	for _, job := range jobs {
		if job.AllowFailure || job.Retried {
			continue
		}
		if job.ID <= 0 {
			return nil, errors.New("missing GitLab job ID")
		}
		checks = append(checks, c.failedJobCheck(job))
	}
	return checks, nil
}

func (c *Client) failedJobCheck(job pipelineJob) review.Check {
	name := job.Name
	if name == "" {
		name = "job " + strconv.FormatInt(job.ID, 10)
	}
	return review.Check{
		Name:       name,
		JobID:      job.ID,
		Status:     "FAILURE",
		Conclusion: "FAILURE",
		DetailsURL: c.sameOriginWebURL(job.WebURL),
	}
}

func (c *Client) sameOriginWebURL(raw string) string {
	link, err := url.Parse(raw)
	if err != nil || link.User != nil {
		return ""
	}
	base, err := url.Parse(c.baseURL)
	if err != nil || !review.SameWebOrigin(link, base) {
		return ""
	}
	return link.String()
}

// FetchJobTrace returns the plain-text trace, rejecting responses over 4 MiB.
func (c *Client) FetchJobTrace(ctx context.Context, projectID, jobID int64) (string, error) {
	if projectID <= 0 || jobID <= 0 {
		return "", errors.New("invalid GitLab job identity")
	}
	path := fmt.Sprintf("/api/v4/projects/%d/jobs/%d/trace", projectID, jobID)
	body, _, err := c.requestWithLimit(ctx, http.MethodGet, path, nil, "text/plain", maxJobTraceBytes)
	if err != nil {
		return "", fmt.Errorf("fetch GitLab job trace: %w", err)
	}
	return string(body), nil
}
