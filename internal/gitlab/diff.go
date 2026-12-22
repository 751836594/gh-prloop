package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

const (
	mrDiffPageSize = 100
	maxMRDiffPages = 100
)

// Diff is a single changed file as returned by the GitLab merge request diffs API.
type Diff struct {
	OldPath       string `json:"old_path"`
	NewPath       string `json:"new_path"`
	AMode         string `json:"a_mode"`
	BMode         string `json:"b_mode"`
	Patch         string `json:"diff"`
	NewFile       bool   `json:"new_file"`
	DeletedFile   bool   `json:"deleted_file"`
	RenamedFile   bool   `json:"renamed_file"`
	GeneratedFile bool   `json:"generated_file"`
	Collapsed     bool   `json:"collapsed"`
	TooLarge      bool   `json:"too_large"`
}

// FetchMRDiff retrieves the available file diffs for a merge request in page order.
func (c *Client) FetchMRDiff(ctx context.Context, ref MRRef) ([]Diff, error) {
	if !validProject(ref.Project) || ref.IID <= 0 {
		return nil, errors.New("invalid GitLab merge request reference")
	}
	path := fmt.Sprintf("/api/v4/projects/%s/merge_requests/%d/diffs?unidiff=true&per_page=%d",
		url.PathEscape(ref.Project), ref.IID, mrDiffPageSize)
	var diffs []Diff
	remaining := maxResponseBytes
	for page := 1; page <= maxMRDiffPages; page++ {
		body, headers, err := c.request(ctx, http.MethodGet, path+"&page="+strconv.Itoa(page), nil)
		if err != nil {
			return nil, fmt.Errorf("fetch GitLab merge request diff page %d: %w", page, err)
		}
		remaining -= len(body)
		if remaining < 0 {
			return nil, fmt.Errorf("GitLab merge request diff exceeds %d bytes", maxResponseBytes)
		}
		var batch []Diff
		if err := json.Unmarshal(body, &batch); err != nil {
			return nil, fmt.Errorf("decode GitLab merge request diff page %d", page)
		}
		diffs = append(diffs, batch...)
		next, err := mrDiffNextPage(headers)
		if err != nil {
			return nil, fmt.Errorf("read GitLab merge request diff pagination after page %d: %w", page, err)
		}
		if next == "" {
			return diffs, nil
		}
		if next != strconv.Itoa(page+1) {
			return nil, fmt.Errorf("invalid GitLab merge request diff pagination after page %d", page)
		}
	}
	return nil, fmt.Errorf("GitLab merge request diff exceeds the %d-page limit", maxMRDiffPages)
}

var mrDiffNextLink = regexp.MustCompile(`(?:^|,)\s*<([^>]+)>\s*;\s*rel\s*=\s*(?:"next"|next)\s*(?:[,;]|$)`)

func mrDiffNextPage(headers http.Header) (string, error) {
	if next := headers.Get("X-Next-Page"); next != "" {
		return next, nil
	}
	for _, link := range headers.Values("Link") {
		match := mrDiffNextLink.FindStringSubmatch(link)
		if match == nil {
			continue
		}
		u, err := url.Parse(match[1])
		if err != nil {
			return "", errors.New("invalid GitLab diff pagination link")
		}
		// Keep the URL and credentials pinned to the configured API endpoint.
		if page := u.Query().Get("page"); page != "" {
			return page, nil
		}
		return "", errors.New("missing page in GitLab diff pagination link")
	}
	return "", nil
}
