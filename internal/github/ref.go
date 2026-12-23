package github

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ErrUnsupportedPRHost identifies a GitHub-style link that cannot be queried on GitHub.com.
var ErrUnsupportedPRHost = errors.New("unsupported GitHub PR URL host or port (expected github.com)")

// PRRef identifies a GitHub pull request by owner, repo, and number.
type PRRef struct {
	Owner  string
	Repo   string
	Number int
}

func (r PRRef) String() string {
	return fmt.Sprintf("%s/%s#%d", r.Owner, r.Repo, r.Number)
}

// ParsePRRef accepts "owner/repo#123" or "https://github.com/owner/repo/pull/123".
func ParsePRRef(input string) (PRRef, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return PRRef{}, errors.New("empty PR reference")
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return parsePRURL(s)
	}
	return parsePRShortRef(s)
}

func parsePRURL(s string) (PRRef, error) {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return PRRef{}, errors.New("invalid PR URL")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 || !isValidRepoSegment(parts[0]) || !isValidRepoSegment(parts[1]) || (parts[2] != "pull" && parts[2] != "pulls") {
		return PRRef{}, errors.New("invalid GitHub PR URL")
	}
	num, err := strconv.Atoi(parts[3])
	if err != nil || num <= 0 {
		return PRRef{}, errors.New("invalid PR number in GitHub PR URL")
	}
	host, port, hasPort := strings.Cut(u.Host, ":")
	defaultPort := "443"
	if u.Scheme == "http" {
		defaultPort = "80"
	}
	if !strings.EqualFold(host, "github.com") || (hasPort && strings.TrimLeft(port, "0") != defaultPort) {
		return PRRef{}, ErrUnsupportedPRHost
	}
	return PRRef{Owner: parts[0], Repo: parts[1], Number: num}, nil
}

func parsePRShortRef(s string) (PRRef, error) {
	repoPart, numPart, ok := strings.Cut(s, "#")
	if !ok {
		return PRRef{}, errors.New("invalid PR reference (expected owner/repo#123 or GitHub URL)")
	}
	owner, repo, ok := strings.Cut(repoPart, "/")
	if !ok || !isValidRepoSegment(owner) || !isValidRepoSegment(repo) {
		return PRRef{}, errors.New("invalid repo (expected owner/repo#123)")
	}
	num, err := strconv.Atoi(numPart)
	if err != nil || num <= 0 {
		return PRRef{}, errors.New("invalid PR number in reference")
	}
	return PRRef{Owner: owner, Repo: repo, Number: num}, nil
}

func isValidRepoSegment(s string) bool {
	return s != "" && !strings.ContainsAny(s, "/ \t\r\n")
}
