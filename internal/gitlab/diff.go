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
	"strings"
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

// UnifiedDiff joins the available file diffs in order and reports files GitLab omitted.
func UnifiedDiff(diffs []Diff) (text string, warnings []string) {
	var b strings.Builder
	for _, diff := range diffs {
		if diff.OldPath == "" {
			diff.OldPath = diff.NewPath
		}
		if diff.NewPath == "" {
			diff.NewPath = diff.OldPath
		}
		if diff.Collapsed || diff.TooLarge {
			reason := "collapsed"
			if diff.TooLarge {
				reason = "too large"
			}
			warnings = append(warnings, fmt.Sprintf("GitLab omitted the diff for %q (%s)", diff.NewPath, reason))
			continue
		}
		writeUnifiedFile(&b, diff)
	}
	return b.String(), warnings
}

func writeUnifiedFile(b *strings.Builder, diff Diff) {
	oldPath, newPath := quoteDiffPath("a/"+diff.OldPath), quoteDiffPath("b/"+diff.NewPath)
	patch := strings.TrimLeft(diff.Patch, "\r\n")
	header, rest, _ := strings.Cut(patch, "\n")
	hasHeader := strings.HasPrefix(header, "diff --git ")
	if hasHeader {
		patch = rest
	}
	if hasHeader && diff.OldPath == "" {
		fmt.Fprintln(b, header)
	} else {
		// The API's separate paths let us disambiguate the two names in a Git header.
		fmt.Fprintln(b, "diff --git", oldPath, newPath)
	}
	if patch == "" {
		writeDiffMetadata(b, diff)
		return
	}
	if diff.NewFile {
		oldPath = "/dev/null"
	}
	if diff.DeletedFile {
		newPath = "/dev/null"
	}
	writeUnifiedPatch(b, patch, oldPath, newPath)
}

func writeDiffMetadata(b *strings.Builder, diff Diff) {
	switch {
	case diff.NewFile && diff.BMode != "":
		fmt.Fprintln(b, "new file mode", diff.BMode)
	case diff.DeletedFile && diff.AMode != "":
		fmt.Fprintln(b, "deleted file mode", diff.AMode)
	case diff.RenamedFile:
		fmt.Fprintln(b, "rename from", quoteDiffPath(diff.OldPath))
		fmt.Fprintln(b, "rename to", quoteDiffPath(diff.NewPath))
	case diff.AMode != "" && diff.BMode != "" && diff.AMode != diff.BMode:
		fmt.Fprintln(b, "old mode", diff.AMode)
		fmt.Fprintln(b, "new mode", diff.BMode)
	}
}

func quoteDiffPath(path string) string {
	// Spaces are allowed in Git headers. Quote paths that could be mistaken for the next path.
	if strings.Contains(path, " b/") || strings.ContainsAny(path, "\"\\\t\r\n") {
		return strconv.Quote(path)
	}
	return path
}

func writeUnifiedPatch(b *strings.Builder, patch, oldPath, newPath string) {
	var hasOld, hasNew bool
	for patch != "" {
		line, rest, _ := strings.Cut(patch, "\n")
		switch {
		case strings.HasPrefix(line, "@@ "):
			if !hasOld {
				fmt.Fprintln(b, "---", oldPath)
			}
			if !hasNew {
				fmt.Fprintln(b, "+++", newPath)
			}
			b.WriteString(patch)
			if !strings.HasSuffix(patch, "\n") {
				b.WriteByte('\n')
			}
			return
		case strings.HasPrefix(line, "--- "):
			hasOld = true
		case strings.HasPrefix(line, "+++ "):
			if !hasOld {
				fmt.Fprintln(b, "---", oldPath)
				hasOld = true
			}
			hasNew = true
		}
		fmt.Fprintln(b, line)
		patch = rest
	}
	if hasOld && !hasNew {
		fmt.Fprintln(b, "+++", newPath)
	}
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
