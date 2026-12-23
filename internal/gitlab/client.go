// Package gitlab reads merge requests, file diffs, and CI results from a configured GitLab instance.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/751836594/gh-prloop/internal/review"
)

const (
	// DefaultHost is used when no self-managed instance is configured.
	DefaultHost      = "gitlab.com"
	maxResponseBytes = 16 << 20
	restPageSize     = 100
	maxRESTPages     = 100
	requestTimeout   = 30 * time.Second
)

var (
	errQueryComplexity        = errors.New("GitLab GraphQL query exceeds the complexity limit")
	errUnsupportedStatusDates = errors.New("GitLab does not expose merge or close metadata")
)

// Client reads the GitLab API on a single configured host over HTTPS.
type Client struct {
	IncludeStars   bool                      // Only fetch project stars when sorting the inbox by popularity.
	SkipReviewTime func(*review.Author) bool // Do not page back solely to date a filtered review.
	httpClient     *http.Client
	baseURL        string
	token          string
	authSource     string
}

// NewClient resolves credentials once for the configured host or host:port.
// An empty host selects gitlab.com.
func NewClient(ctx context.Context, host string) (*Client, error) {
	if host == "" {
		host = DefaultHost
	}
	baseURL := "https://" + host
	u, err := url.Parse(baseURL)
	if err != nil || u.Host != host || u.Hostname() == "" || strings.HasSuffix(host, ":") {
		return nil, errors.New("invalid GitLab host (expected host or host:port)")
	}
	token, source, err := resolveToken(ctx, host)
	if err != nil {
		return nil, err
	}
	return &Client{
		httpClient: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		baseURL:    baseURL,
		token:      token,
		authSource: source,
	}, nil
}

// AuthSource reports whether the client took its credentials from GITLAB_TOKEN or glab.
func (c *Client) AuthSource() string {
	return c.authSource
}

// CurrentUser returns the authenticated GitLab user's numeric ID and username.
func (c *Client) CurrentUser(ctx context.Context) (id int64, username string, err error) {
	body, _, err := c.request(ctx, http.MethodGet, "/api/v4/user", nil)
	if err != nil {
		return 0, "", err
	}
	var user struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(body, &user); err != nil {
		return 0, "", errors.New("decode current GitLab user")
	}
	if user.ID <= 0 || user.Username == "" || strings.ContainsFunc(user.Username, unicode.IsSpace) {
		return 0, "", errors.New("cannot identify the current GitLab user")
	}
	return user.ID, user.Username, nil
}

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type graphQLResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message    string `json:"message"`
		Extensions struct{ Code, FieldName string }
	} `json:"errors"`
}

func (c *Client) query(ctx context.Context, query string, vars map[string]any, dst any) error {
	payload, err := json.Marshal(graphQLRequest{Query: query, Variables: vars})
	if err != nil {
		return errors.New("encode GitLab GraphQL request")
	}
	body, _, err := c.request(ctx, http.MethodPost, "/api/graphql", payload)
	if err != nil {
		return err
	}
	var resp graphQLResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return errors.New("decode GitLab GraphQL response")
	}
	for _, entry := range resp.Errors {
		if entry.Extensions.Code == "undefinedField" {
			switch entry.Extensions.FieldName {
			case "mergedAt", "closedAt", "mergeUser":
				return errUnsupportedStatusDates
			}
		}
		if strings.Contains(entry.Message, "exceeds max complexity") {
			return errQueryComplexity
		}
	}
	if len(resp.Errors) > 0 {
		return errors.New("GitLab GraphQL returned errors")
	}
	if len(resp.Data) == 0 || bytes.Equal(resp.Data, []byte("null")) {
		return errors.New("GitLab GraphQL returned no data")
	}
	if dst != nil && json.Unmarshal(resp.Data, dst) != nil {
		return errors.New("decode GitLab GraphQL data")
	}
	return nil
}

func (c *Client) request(ctx context.Context, method, path string, payload []byte) ([]byte, http.Header, error) {
	return c.requestWithLimit(ctx, method, path, payload, "application/json", maxResponseBytes)
}

func (c *Client) requestWithLimit(ctx context.Context, method, path string, payload []byte, accept string, maxBytes int) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return nil, nil, errors.New("create GitLab API request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "gh-prloop")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, apiIOError("send GitLab API request", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("GitLab API HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
	if err != nil {
		return nil, nil, apiIOError("read GitLab API response", err)
	}
	if len(body) > maxBytes {
		return nil, nil, fmt.Errorf("GitLab API response exceeds %d bytes", maxBytes)
	}
	return body, resp.Header, nil
}

// Keep URL, header, and server-provided details out of request errors.
func apiIOError(action string, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: %w", action, context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: %w", action, context.DeadlineExceeded)
	default:
		return errors.New(action)
	}
}

// fetchPages keeps paginated REST reads on the original endpoint and limits
// the entire result, even when each individual page is small.
func fetchPages[T any](ctx context.Context, c *Client, path, resource string) ([]T, error) {
	var all []T
	remaining := maxResponseBytes
	for page := 1; page <= maxRESTPages; page++ {
		body, headers, err := c.request(ctx, http.MethodGet, path+"&page="+strconv.Itoa(page), nil)
		if err != nil {
			return nil, fmt.Errorf("fetch GitLab %s page %d: %w", resource, page, err)
		}
		remaining -= len(body)
		if remaining < 0 {
			return nil, fmt.Errorf("GitLab %s response exceeds %d bytes", resource, maxResponseBytes)
		}
		var batch []T
		if err := json.Unmarshal(body, &batch); err != nil {
			return nil, fmt.Errorf("decode GitLab %s page %d", resource, page)
		}
		all = append(all, batch...)
		next, err := nextPage(headers)
		if err != nil {
			return nil, fmt.Errorf("read GitLab %s pagination after page %d: %w", resource, page, err)
		}
		if next == "" {
			return all, nil
		}
		if next != strconv.Itoa(page+1) {
			return nil, fmt.Errorf("invalid GitLab %s pagination after page %d", resource, page)
		}
	}
	return nil, fmt.Errorf("GitLab %s response exceeds the %d-page limit", resource, maxRESTPages)
}

var nextPageLink = regexp.MustCompile(`(?:^|,)\s*<([^>]+)>\s*;\s*rel\s*=\s*(?:"next"|next)\s*(?:[,;]|$)`)

func nextPage(headers http.Header) (string, error) {
	if next := headers.Get("X-Next-Page"); next != "" {
		return next, nil
	}
	for _, link := range headers.Values("Link") {
		match := nextPageLink.FindStringSubmatch(link)
		if match == nil {
			continue
		}
		u, err := url.Parse(match[1])
		if err != nil {
			return "", errors.New("invalid GitLab pagination link")
		}
		// Keep the URL and credentials pinned to the configured API endpoint.
		if page := u.Query().Get("page"); page != "" {
			return page, nil
		}
		return "", errors.New("missing page in GitLab pagination link")
	}
	return "", nil
}
