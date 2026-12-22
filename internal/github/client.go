package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// UserAgent identifies gh-prloop in outbound GitHub API requests.
var UserAgent = "gh-prloop/0.1.0"

const (
	defaultHost       = "github.com"
	defaultRESTBase   = "https://api." + defaultHost
	defaultGraphQLURL = defaultRESTBase + "/graphql"
	maxGraphQLBytes   = 16 << 20 // 16 MiB safety cap for GraphQL responses
	maxLogBytes       = 4 << 20  // 4 MiB safety cap for Actions job logs
	maxDiffBytes      = 2 << 20  // 2 MiB safety cap for PR unified diffs
	maxErrorBodyBytes = 1024
)

type Client struct {
	httpClient *http.Client
	token      string
	graphqlURL string
	restBase   string
}

func defaultHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			// Strip Authorization header on cross-host redirects (e.g. Azure blob logs)
			// or protocol downgrades.
			if len(via) > 0 && (req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme) {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
}

// NewClient constructs a GitHub API client targeting github.com.
func NewClient(token string) *Client {
	return NewClientWithEndpoints(token, defaultGraphQLURL, defaultRESTBase, nil)
}

// NewClientWithEndpoints allows overriding API endpoints and HTTP client (primarily for tests).
func NewClientWithEndpoints(token, graphqlURL, restBase string, hc *http.Client) *Client {
	if hc == nil {
		hc = defaultHTTPClient()
	}
	return &Client{
		httpClient: hc,
		token:      token,
		graphqlURL: strings.TrimRight(graphqlURL, "/"),
		restBase:   strings.TrimRight(restBase, "/"),
	}
}

// Host returns the web authority for the client's GraphQL endpoint.
func (c *Client) Host() string {
	u, err := url.Parse(c.graphqlURL)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Host)
	if port := u.Port(); (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		host = strings.TrimSuffix(host, ":"+port)
	}
	if host == "api."+defaultHost {
		return defaultHost
	}
	return host
}

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type graphQLError struct {
	Message string `json:"message"`
}

type graphQLResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []graphQLError  `json:"errors"`
}

func (c *Client) DoGraphQL(ctx context.Context, query string, vars map[string]any, dst any) error {
	payload, err := json.Marshal(graphQLRequest{Query: query, Variables: vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.graphqlURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	c.applyHeaders(req, "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxGraphQLBytes))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := body
		if len(msg) > maxErrorBodyBytes {
			msg = msg[:maxErrorBodyBytes]
		}
		return fmt.Errorf("GitHub GraphQL HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	var gqlResp graphQLResponse
	if err := json.Unmarshal(body, &gqlResp); err != nil {
		return fmt.Errorf("decode GraphQL response: %w", err)
	}
	if len(gqlResp.Errors) > 0 {
		msgs := make([]string, 0, len(gqlResp.Errors))
		for _, e := range gqlResp.Errors {
			msgs = append(msgs, e.Message)
		}
		return fmt.Errorf("GitHub GraphQL error: %s", strings.Join(msgs, "; "))
	}
	if dst != nil && len(gqlResp.Data) > 0 {
		if err := json.Unmarshal(gqlResp.Data, dst); err != nil {
			return fmt.Errorf("decode GraphQL data: %w", err)
		}
	}
	return nil
}

func (c *Client) FetchJobLog(ctx context.Context, owner, repo string, jobID int64) (string, error) {
	u := fmt.Sprintf("%s/repos/%s/%s/actions/jobs/%d/logs",
		c.restBase, url.PathEscape(owner), url.PathEscape(repo), jobID)
	return c.doAuthenticatedGET(ctx, u, "application/vnd.github+json", maxLogBytes, fmt.Sprintf("job %d log", jobID))
}

// HTTPError represents a non-2xx HTTP status returned by a GitHub REST API endpoint.
type HTTPError struct {
	StatusCode int
	Action     string
	Message    string
}

func (e *HTTPError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s HTTP %d", e.Action, e.StatusCode)
	}
	return fmt.Sprintf("%s HTTP %d: %s", e.Action, e.StatusCode, e.Message)
}

func (c *Client) FetchPRDiff(ctx context.Context, owner, repo string, number int) (string, error) {
	u := fmt.Sprintf("%s/repos/%s/%s/pulls/%d",
		c.restBase, url.PathEscape(owner), url.PathEscape(repo), number)
	return c.doAuthenticatedGET(ctx, u, "application/vnd.github.v3.diff", maxDiffBytes, "PR diff")
}

// RerunJob requests GitHub Actions to re-run a single failed job.
func (c *Client) RerunJob(ctx context.Context, owner, repo string, jobID int64) error {
	if jobID <= 0 {
		return fmt.Errorf("invalid GitHub Actions job ID %d", jobID)
	}
	u := fmt.Sprintf("%s/repos/%s/%s/actions/jobs/%d/rerun",
		c.restBase, url.PathEscape(owner), url.PathEscape(repo), jobID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader([]byte("{}")))
	if err != nil {
		return err
	}
	c.applyHeaders(req, "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
	return &HTTPError{
		StatusCode: resp.StatusCode,
		Action:     fmt.Sprintf("rerun job %d", jobID),
		Message:    extractRESTErrorMessage(b),
	}
}

func extractRESTErrorMessage(body []byte) string {
	var parsed struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil && strings.TrimSpace(parsed.Message) != "" {
		return strings.TrimSpace(parsed.Message)
	}
	return strings.TrimSpace(string(body))
}

func (c *Client) doAuthenticatedGET(ctx context.Context, rawURL, accept string, limit int64, label string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, http.NoBody)
	if err != nil {
		return "", err
	}
	c.applyHeaders(req, accept)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return "", fmt.Errorf("fetch %s HTTP %d: %s", label, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (c *Client) applyHeaders(req *http.Request, accept string) {
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", UserAgent)
}
