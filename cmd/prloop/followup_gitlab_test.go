package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/gitlab"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func gitLabFollowUp(t *testing.T, dir string) (testHarness, *fakeGitLabInbox) {
	t.Helper()
	h := newTestHarness(nil, errors.New("unexpected GitHub authentication"))
	h.app.configDir = func() (string, error) { return dir, nil }
	svc := &fakeGitLabInbox{fakeService: &fakeService{viewer: "me"}, id: 42}
	h.app.gitlabInbox = func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error) {
		return svc, nil
	}
	if err := config.SaveConfig(dir, config.Config{DefaultPlatform: "gitlab", GitLabHost: "lab.test", GitLabRemoteHosts: []string{"alias.test"}}); err != nil {
		t.Fatal(err)
	}
	return h, svc
}

func (h testHarness) followUp(t *testing.T, args ...string) string {
	t.Helper()
	h.stdout.Reset()
	h.stderr.Reset()
	if code := h.app.run(context.Background(), args); code != 0 || h.stderr.Len() > 0 {
		t.Fatalf("%v: exit %d, stderr %q", args, code, h.stderr.String())
	}
	return h.stdout.String()
}

func (h testHarness) changes(t *testing.T, flags ...string) triage.InboxDelta {
	t.Helper()
	out := h.followUp(t, append([]string{"inbox", "--changes", "--json"}, flags...)...)
	var d triage.InboxDelta
	if err := json.Unmarshal([]byte(out), &d); err != nil || d.Platform != review.GitLab || d.Changes == nil {
		t.Fatalf("invalid GitLab delta: %v %s", err, out)
	}
	return d
}

func TestGitLabAccountAndHostIsolation(t *testing.T) {
	dir := t.TempDir()
	h, svc := gitLabFollowUp(t, dir)
	svc.openPRs = []review.Change{{Platform: review.GitLab, Repo: "g/p", Number: 1, Title: "initial"}}
	h.followUp(t, "ack", "g/p!1", "--note", "private")
	if !h.changes(t, "--cache", "1h").Baseline {
		t.Fatal("missing baseline")
	}
	for _, tc := range []struct {
		host   string
		id     int64
		shared bool
	}{
		{"LAB.test:0443", 42, true}, {"lab.test:8443", 42, false},
		{"other.test", 42, false}, {"lab.test", 17, false}, {"lab.test", 42, true},
	} {
		if err := config.SaveConfig(dir, config.Config{DefaultPlatform: "gitlab", GitLabHost: tc.host}); err != nil {
			t.Fatal(err)
		}
		svc.id = tc.id
		out := h.followUp(t, "ack", "--list", "--json")
		if strings.Contains(out, "private") != tc.shared {
			t.Fatalf("%+v: wrong ACK scope: %s", tc, out)
		}
		calls := svc.listCalls
		d := h.changes(t, "--cache", "1h")
		if d.Baseline == tc.shared || (calls == svc.listCalls) != tc.shared {
			t.Fatalf("%+v: unexpected baseline %v, calls %d -> %d", tc, d.Baseline, calls, svc.listCalls)
		}
		if !tc.shared {
			h.followUp(t, "ack", "--clear")
		}
	}
	svc.viewer = "renamed"
	calls := svc.listCalls
	d := h.changes(t, "--cache", "1h")
	if d.Baseline || svc.listCalls != calls+1 {
		t.Fatal("renaming a user must retain their snapshot and refresh stale logins")
	}
	identities := svc.identityCalls
	h.followUp(t, "inbox", "--no-acks")
	if svc.identityCalls != identities {
		t.Fatal("stateless inbox queried the account")
	}
	svc.identityErr = errors.New("no current account")
	for _, args := range [][]string{{"ack", "--list"}, {"ack", "--clear"}, {"inbox", "--cache", "1h"}, {"inbox", "--changes"}, {"watch", "--count", "1"}} {
		h.stdout.Reset()
		if code := h.app.run(context.Background(), args); code != 1 || h.stdout.Len() != 0 {
			t.Fatalf("identity failure: %v returned %d and %q", args, code, h.stdout.String())
		}
	}
	svc.identityErr = nil
	assertContainsAll(t, h.followUp(t, "ack", "--list"), "private")
}

func TestGitLabCompactUnavailableAcks(t *testing.T) {
	dir := t.TempDir()
	h, svc := gitLabFollowUp(t, dir)
	h.followUp(t, "ack", "g/p!1")
	svc.identityErr = errors.New("identity unavailable")
	h.checkCompactWarning(t, "ack_state_unavailable", "ignoring GitLab acknowledgments")
	svc.identityErr = nil
	ciDir := gitLabAckCITestDir(t, dir)
	if err := os.MkdirAll(ciDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{ciDir, filepath.Dir(ciDir)} {
		if err := os.WriteFile(filepath.Join(path, "state.json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		h.checkCompactWarning(t, "ack_state_unavailable", "could not load local ack state")
	}
}

func TestGitLabAckBatchAndCurrentMR(t *testing.T) {
	dir := testFetchRemotes(t,
		[]string{"remote", "add", "origin", "git@alias.test:me/fork.git"},
		[]string{"remote", "add", "upstream", "https://lab.test/g/sub/p.git"})
	h, svc := gitLabFollowUp(t, dir)
	for _, args := range [][]string{
		{"ack", "g/p!1", "broken"}, {"ack", "g/p!1", "owner/repo#2"}, {"ack", "owner/repo#2", "g/p!1"},
		{"ack", "g/p!1", "https://wrong.test/g/p/-/merge_requests/2"},
		{"ack", "--platform", "github", "g/p!1"}, {"ack", "--platform="},
		{"ack", "--ci", "--all-flakes", "g/p!1"}, {"watch", "--platform="},
	} {
		if code := h.app.run(context.Background(), args); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
	if svc.identityCalls != 0 {
		t.Fatal("invalid flags reached authentication")
	}
	svc.find = func(target, source, branch string) (gitlab.MRRef, error) {
		if source != "me/fork" || branch != "fix/issue" {
			t.Fatalf("unexpected %s %s", source, branch)
		}
		if target == source {
			return gitlab.MRRef{}, gitlab.ErrNoMRForBranch
		}
		return gitlab.MRRef{Project: target, IID: 9}, nil
	}
	h.followUp(t, "ack", "--platform", "auto")
	out := h.followUp(t, "ack", "G/Sub/P!1", "https://alias.test/g/sub/p/-/merge_requests/1", "g/sub/p!2", "--note", "later", "--until", "1d")
	if strings.Count(out, "later") != 2 {
		t.Fatalf("batch not deduplicated: %s", out)
	}
	h.followUp(t, "ack", "--undo", "g/sub/p!2")
	out = h.followUp(t, "ack", "--list", "--json")
	assertContainsAll(t, out, "g/sub/p!9", "g/sub/p!1", "later", "until")
	if strings.Contains(out, "g/sub/p!2") {
		t.Fatal(out)
	}
	h.followUp(t, "ack", "--clear")
	if got := strings.TrimSpace(h.followUp(t, "ack", "--list", "--json")); got != "{}" {
		t.Fatal(got)
	}
}

func TestGitLabCachedInboxReappliesAckAndFilters(t *testing.T) {
	h, svc := gitLabFollowUp(t, t.TempDir())
	now := h.app.now()
	h.app.now = func() time.Time { return now }
	svc.openPRs = []review.Change{{Platform: review.GitLab, Repo: "g/p", Number: 1, Author: "me",
		Comments: []review.Comment{{Author: &review.Author{Login: "alice"}, CreatedAt: now.Add(-time.Minute), Body: "look"}}}}
	svc.reviewPRs = []review.Change{{Platform: review.GitLab, Repo: "g/p", Number: 2, Author: "alice"}}
	inbox := func(flags ...string) string {
		return h.followUp(t, append([]string{"inbox", "--cache", "1h", "--all"}, flags...)...)
	}
	assertContainsAll(t, inbox(), "g/p!1", "look")
	h.followUp(t, "ack", "g/p!1", "g/p!2", "--note", "waiting", "--until", "5m")
	assertContainsAll(t, inbox("--format", "md"), "g/p!1", "waiting")
	assertContainsAll(t, inbox("--json"), `"platform": "gitlab"`, `"ackedLocally": true`)
	assertContainsAll(t, inbox("--json", "--no-acks"), "ACTION_REQUIRED")
	assertContainsAll(t, inbox("--role", "reviewer", "--json"), `"ackedLocally": true`)
	h.followUp(t, "inbox", "--cache=0")
	assertContainsAll(t, h.followUp(t, "ack", "--list"), "g/p!2")
	now = now.Add(6 * time.Minute)
	assertContainsAll(t, inbox("--json"), "ACTION_REQUIRED")
	if svc.listCalls != 2 || svc.reviewCalls != 1 {
		t.Fatalf("calls %d and %d", svc.listCalls, svc.reviewCalls)
	}
	inbox("--sort", "stars")
	inbox("--ignore-bots", "alice,bot")
	inbox("--ignore-bots", "BOT,alice", "--lang", "zh", "--no-drafts")
	inbox("--include-bots")
	inbox("--limit", "1")
	inbox("--repo", "g/p")
	now = now.Add(2 * time.Hour)
	inbox()
	if svc.listCalls != 8 {
		t.Fatalf("expected 8 fetches, got %d", svc.listCalls)
	}
}

func TestGitLabChangesAndCacheAge(t *testing.T) {
	h, svc := gitLabFollowUp(t, t.TempDir())
	now := h.app.now()
	h.app.now = func() time.Time { return now }
	svc.openPRs = []review.Change{{Platform: review.GitLab, Repo: "g/p", Number: 1, CIState: "PENDING"}}
	h.followUp(t, "inbox", "--cache", "1h")
	now = now.Add(time.Minute)
	if !h.changes(t).Baseline {
		t.Fatal("missing baseline")
	}
	now = now.Add(time.Minute)
	svc.openPRs[0].CIState = "SUCCESS"
	d := h.changes(t, "--cache", "1h")
	if len(d.Changes) != 1 || d.Changes[0].Kind != triage.DeltaCIChanged || d.Changes[0].Key != "g/p!1" {
		t.Fatalf("stale cache: %+v", d)
	}
	for _, flags := range [][]string{{"--no-drafts"}, {"--role", "reviewer"}, {"--exclude-repo", "g/p"}, {"--no-acks"}, {"--include-bots"}, {"--ignore-bots", "alice"}} {
		if !h.changes(t, flags...).Baseline {
			t.Fatalf("shared scope %v", flags)
		}
	}
	if h.changes(t, "--bucket", "ACTION_REQUIRED").Baseline {
		t.Fatal("display flags changed the scope")
	}
	svc.openPRs[0].Comments = []review.Comment{{CreatedAt: now, Author: &review.Author{Login: "dev"}, Body: "question"}}
	if d = h.changes(t); len(d.Changes) != 1 || d.Changes[0].Kind != triage.DeltaNewFeedback {
		t.Fatalf("missing feedback: %+v", d)
	}
	h.followUp(t, "ack", "g/p!1", "--until", "1h")
	h.changes(t)
	now = now.Add(2 * time.Hour)
	if d = h.changes(t); len(d.Changes) != 1 || d.Changes[0].Kind != triage.DeltaBucketChanged {
		t.Fatalf("expired ACK should show a status change: %+v", d)
	}
}

func TestGitLabCachedChangesUseSnapshotTime(t *testing.T) {
	h, _ := gitLabFollowUp(t, t.TempDir())
	fetchedAt := h.app.now()
	now := fetchedAt
	h.app.now = func() time.Time { return now }
	h.followUp(t, "inbox", "--cache", "1h")
	now = now.Add(30 * time.Minute)
	baseline := h.changes(t, "--cache", "1h")
	cached := h.changes(t, "--cache", "1h")
	fresh := h.changes(t)
	if !baseline.CurrentAt.Equal(fetchedAt) || !cached.PreviousAt.Equal(baseline.CurrentAt) ||
		!cached.CurrentAt.Equal(fetchedAt) || !fresh.PreviousAt.Equal(cached.CurrentAt) || !fresh.CurrentAt.Equal(now) {
		t.Fatalf("inconsistent comparison windows: %+v, %+v, %+v", baseline, cached, fresh)
	}
}

func TestGitLabDisappearedMRs(t *testing.T) {
	h, svc := gitLabFollowUp(t, t.TempDir())
	for i := 1; i <= 4; i++ {
		svc.reviewPRs = append(svc.reviewPRs, review.Change{Platform: review.GitLab, Repo: "g/sub/p", Number: i})
	}
	flags := []string{"--role", "reviewer"}
	h.changes(t, flags...)
	h.changes(t, append(flags, "--limit", "4")...)
	svc.prsByRef = map[string]review.Change{"g/sub/p!1": {State: "MERGED"}, "g/sub/p!2": {State: "CLOSED"}, "g/sub/p!3": {State: "OPENED"}}
	svc.prErrByRef = map[string]error{"g/sub/p!4": errors.New("inaccessible")}
	svc.reviewPRs = nil
	d := h.changes(t, flags...)
	kinds := map[string]triage.DeltaKind{}
	for _, c := range d.Changes {
		kinds[c.Key] = c.Kind
	}
	if kinds["g/sub/p!1"] != triage.DeltaMerged || kinds["g/sub/p!2"] != triage.DeltaClosed || kinds["g/sub/p!3"] != triage.DeltaRemoved || kinds["g/sub/p!4"] != triage.DeltaRemoved {
		t.Fatalf("unexpected changes %+v", d)
	}
	out := h.followUp(t, "inbox", "--changes", "--role", "reviewer", "--limit", "4", "--format", "md")
	assertContainsAll(t, out, "g/sub/p!1", "REMOVED 4", "CLOSED 0")
}

func TestGitLabWatchIsolationAndRetry(t *testing.T) {
	dir := t.TempDir()
	h, svc := gitLabFollowUp(t, dir)
	svc.openPRs = []review.Change{{Platform: review.GitLab, Repo: "g/p", Number: 3}}
	h.changes(t, "--cache", "1h")
	identities := svc.identityCalls
	step := 0
	h.app.sleep = func(context.Context, time.Duration) error {
		step++
		switch step {
		case 1:
			svc.err = errors.New("temporary failure")
		case 2:
			svc.err = nil
			svc.openPRs = nil
		}
		return nil
	}
	var notifications []string
	h.app.notify = func(_ context.Context, title, body string) error {
		notifications = append(notifications, title+" "+body)
		return nil
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"watch", "--count", "3", "--notify"}); code != 0 {
		t.Fatal(code)
	}
	if svc.identityCalls != identities+1 || svc.listCalls != 4 || len(notifications) != 1 {
		t.Fatalf("identities %d, calls %d, notifications %v", svc.identityCalls, svc.listCalls, notifications)
	}
	assertContainsAll(t, notifications[0], "MR", "REMOVED 1")
	assertContainsAll(t, h.stdout.String(), "g/p!3", "REMOVED", "baseline")
	assertContainsAll(t, h.stderr.String(), "poll failed")
	d := h.changes(t)
	if d.Baseline || len(d.Changes) != 1 {
		t.Fatal("watch consumed manual baseline")
	}
	if out := h.followUp(t, "watch", "--count", "1", "--json"); out != "" {
		t.Fatalf("unexpected noise %q", out)
	}
}

func TestGitLabWatchBucketIsolation(t *testing.T) {
	h, svc := gitLabFollowUp(t, t.TempDir())
	svc.openPRs = []review.Change{{Platform: review.GitLab, Repo: "g/p", Number: 1, CIState: "SUCCESS"}}
	q, _, code := h.app.prepareInbox(context.Background(), inboxOptions{role: triage.RoleAuthor, changes: true})
	if code != 0 {
		t.Fatalf("prepare legacy scope: %s", h.stderr)
	}
	legacyDir := filepath.Join(q.dir, "watch", "CI_FAILED")
	savedAt := h.app.now().Add(-time.Hour)
	if err := config.SaveInboxSnapshot(legacyDir, q.scopeKey, config.InboxSnapshot{Viewer: q.login, SavedAt: savedAt}); err != nil {
		t.Fatal(err)
	}
	poll := func(buckets string) string {
		return h.followUp(t, "watch", "--count", "1", "--bucket", buckets, "--json")
	}
	assertContainsAll(t, poll("CI_FAILED"), `"baseline":true`)
	assertContainsAll(t, poll("ACTION_REQUIRED,CONFLICTING"), `"baseline":true`)
	svc.openPRs[0].CIState = "FAILURE"
	if out := poll("conflicting,action_required"); out != "" {
		t.Fatalf("equivalent filters should share a quiet baseline: %s", out)
	}
	assertContainsAll(t, poll("CI_FAILED"), `"key":"g/p!1"`, `"currBucket":"CI_FAILED"`)
	legacy, found, err := config.LoadInboxSnapshot(legacyDir, q.scopeKey)
	if err != nil || !found || !legacy.SavedAt.Equal(savedAt) {
		t.Fatalf("legacy snapshot changed: found=%t, saved at %v, error %v", found, legacy.SavedAt, err)
	}
}

func TestGitLabWatchQueryIsolation(t *testing.T) {
	dir := t.TempDir()
	h, svc := gitLabFollowUp(t, dir)
	poll := func(role, repo, ciState string) string {
		mr := review.Change{Platform: review.GitLab, Repo: repo, Number: 1, CIState: ciState}
		svc.openPRs = []review.Change{mr}
		mr.Number = 2
		svc.reviewPRs = []review.Change{mr}
		return h.followUp(t, "watch", "--count", "1", "--json", "--bucket", "CI_FAILED", "--role", role, "--repo", repo)
	}
	queries := []struct{ role, repo, key string }{
		{"author", "g/sub/one", "g/sub/one!1"},
		{"reviewer", "g/sub/one", "g/sub/one!2"},
		{"author", "g/sub/two", "g/sub/two!1"},
	}
	for _, q := range queries {
		assertContainsAll(t, poll(q.role, q.repo, "SUCCESS"), `"baseline":true`)
	}
	if files := gitLabWatchSnapshotFiles(t, dir); len(files) != len(queries) {
		t.Fatalf("got %d watch snapshot files, want %d: %v", len(files), len(queries), files)
	}
	for _, q := range queries {
		assertContainsAll(t, poll(q.role, q.repo, "FAILURE"), `"key":"`+q.key+`"`, `"kind":"BUCKET_CHANGED"`, `"currBucket":"CI_FAILED"`)
	}
}

func gitLabWatchSnapshotFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "gitlab", "*", "42", "watch", "*", "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestGitLabWatchSnapshotFailure(t *testing.T) {
	dir := t.TempDir()
	h, _ := gitLabFollowUp(t, dir)
	h.followUp(t, "watch", "--count", "1", "--json")
	files := gitLabWatchSnapshotFiles(t, dir)
	if len(files) != 1 {
		t.Fatalf("expected one watch snapshot file, got %v", files)
	}
	path := files[0]
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// A directory instead of a file makes the save fail even when running as root.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	h.stdout.Reset()
	h.app.sleep = func(context.Context, time.Duration) error { return nil }
	for _, count := range []string{"1", "2"} {
		h.stderr.Reset()
		code := h.app.run(context.Background(), []string{"watch", "--count", count, "--json"})
		if code != 1 || h.stdout.Len() != 0 {
			t.Fatalf("failed save reported success: count %s, exit %d, stdout %q", count, code, h.stdout)
		}
		assertContainsAll(t, h.stderr.String(), "could not save inbox snapshot")
	}
	h.stderr.Reset()
	h.app.sleep = func(context.Context, time.Duration) error { return os.Remove(path) }
	if code := h.app.run(context.Background(), []string{"watch", "--count", "2", "--json"}); code != 0 {
		t.Fatalf("retry failed: %s", h.stderr)
	}
	assertContainsAll(t, h.stderr.String(), "will retry")
	if strings.Count(h.stdout.String(), `"baseline":true`) != 1 {
		t.Fatalf("only the successful poll should report a baseline: %s", h.stdout)
	}
}

func TestGitLabWatchReadsAckEachTick(t *testing.T) {
	dir := t.TempDir()
	h, svc := gitLabFollowUp(t, dir)
	svc.openPRs = []review.Change{{Platform: review.GitLab, Repo: "g/p", Number: 3,
		Comments: []review.Comment{{Author: &review.Author{Login: "bob"}, CreatedAt: h.app.now().Add(-time.Minute)}}}}
	h.app.sleep = func(context.Context, time.Duration) error {
		other, _ := gitLabFollowUp(t, dir)
		other.followUp(t, "ack", "g/p!3")
		return nil
	}
	out := h.followUp(t, "watch", "--count", "2", "--json")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected two NDJSON events: %s", out)
	}
	assertContainsAll(t, lines[0], `"platform":"gitlab"`, `"baseline":true`, `"changes":[]`)
	assertContainsAll(t, lines[1], `"kind":"BUCKET_CHANGED"`, `"key":"g/p!3"`)
}

func TestGitLabBrokenConfigCannotClearGitHub(t *testing.T) {
	dir := t.TempDir()
	h, _ := gitLabFollowUp(t, dir)
	gh := &fakeService{viewer: "me"}
	h.app.service = func(context.Context) (githubService, error) { return gh, nil }
	h.followUp(t, "ack", "org/api#7", "--note", "reviewer note")
	bad := `{"defaultPlatform":"gitlab","gitlabHost":"lab.test","cacheTTL":"invalid"}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"ack", "--clear"}, {"ack", "g/p!3"}, {"watch", "--platform", "gitlab", "--count", "1"},
		{"inbox", "--changes"}, {"watch", "--count", "1"},
	} {
		if code := h.app.run(context.Background(), args); code != 1 {
			t.Errorf("%v returned %d", args, code)
		}
	}
	state, err := config.LoadState(testGitHubDir(t, dir))
	if err != nil || state.AckNote("org/api#7") != "reviewer note" || gh.listCalls != 0 {
		t.Fatalf("unexpected GitHub fallback: calls=%d, state=%+v, err=%v", gh.listCalls, state, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "snapshot.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected root snapshot")
	}
	if code := h.app.run(context.Background(), []string{"inbox", "--platform", "github", "--no-acks"}); code != 0 || gh.listCalls != 1 {
		t.Fatal("explicit GitHub selection should still work")
	}
}
