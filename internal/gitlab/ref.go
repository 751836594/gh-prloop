package gitlab

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// MRRef identifies a GitLab merge request by its full project path and project-scoped IID.
type MRRef struct {
	Project string
	IID     int
}

func (r MRRef) String() string {
	return fmt.Sprintf("%s!%d", r.Project, r.IID)
}

// ParseMRRef accepts group/project!123 or an HTTPS merge request URL.
// The host and aliases are host names with optional ports and only validate the URL.
func ParseMRRef(raw, host string, aliases ...string) (MRRef, error) {
	input := strings.TrimSpace(raw)
	if strings.Contains(input, "://") {
		return parseMRURL(input, host, aliases)
	}
	project, iid, ok := strings.Cut(input, "!")
	if !ok {
		return MRRef{}, errors.New("expected a GitLab reference such as group/project!123 or an HTTPS merge request URL")
	}
	return newMRRef(project, iid)
}

func parseMRURL(input, host string, aliases []string) (MRRef, error) {
	u, err := url.Parse(input)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return MRRef{}, errors.New("invalid GitLab merge request URL")
	}
	if !MatchesHost(u, host, aliases) {
		return MRRef{}, errors.New("GitLab merge request URL host is not configured")
	}
	// Use the escaped path so encoded separators cannot become path segments.
	project, iid, ok := strings.Cut(strings.TrimPrefix(u.EscapedPath(), "/"), "/-/merge_requests/")
	if !ok {
		return MRRef{}, errors.New("invalid GitLab merge request URL path")
	}
	iid = strings.TrimSuffix(strings.TrimSuffix(iid, "/"), "/diffs")
	return newMRRef(project, iid)
}

// MatchesHost checks an MR URL or fetch remote against the configured GitLab instance.
// HTTPS ports identify the instance. Other Git transports use their own ports.
func MatchesHost(remote *url.URL, host string, aliases []string) bool {
	matches := func(authority string) bool {
		authority = strings.TrimSpace(authority)
		u, err := url.Parse("https://" + authority)
		if err != nil || u.Host != authority || u.Hostname() == "" {
			return false
		}
		return strings.EqualFold(remote.Hostname(), u.Hostname()) &&
			(remote.Scheme != "https" || httpsPort(remote) == httpsPort(u))
	}
	return matches(cmp.Or(host, DefaultHost)) || slices.ContainsFunc(aliases, matches)
}

func httpsPort(u *url.URL) string {
	return strings.TrimLeft(cmp.Or(u.Port(), "443"), "0")
}

func newMRRef(project, iid string) (MRRef, error) {
	if !validProject(project) {
		return MRRef{}, errors.New("invalid GitLab project path")
	}
	num, err := strconv.ParseUint(iid, 10, strconv.IntSize-1)
	if err != nil || num == 0 {
		return MRRef{}, errors.New("invalid GitLab merge request IID")
	}
	return MRRef{Project: project, IID: int(num)}, nil
}

var projectSegment = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)

func validProject(project string) bool {
	segments := strings.Split(project, "/")
	if len(segments) < 2 {
		return false
	}
	for _, segment := range segments {
		if !projectSegment.MatchString(segment) || strings.HasSuffix(segment, ".") ||
			strings.HasSuffix(segment, ".git") || strings.HasSuffix(segment, ".atom") {
			return false
		}
	}
	return true
}
