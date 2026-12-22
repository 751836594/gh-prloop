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

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

func testGitHubDir(t *testing.T, root string) string {
	t.Helper()
	path, err := githubAccountDir(root, "github.com", 42)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func githubFollowUp(root string) (testHarness, *fakeService) {
	svc := &fakeService{viewer: "me", userID: 42}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return root, nil }
	return h, svc
}

func TestGitHubAccountAndHostIsolation(t *testing.T) {
	root := t.TempDir()
	h, svc := githubFollowUp(root)
	svc.openPRs = []review.Change{{Repo: "org/p", Number: 1, Title: "first account"}}
	h.followUp(t, "ack", "org/p#1", "--note", "private")
	changes := func() triage.InboxDelta {
		t.Helper()
		out := h.followUp(t, "inbox", "--changes", "--json")
		var d triage.InboxDelta
		if err := json.Unmarshal([]byte(out), &d); err != nil || d.Platform != "" {
			t.Fatalf("bad GitHub delta: %v %s", err, out)
		}
		return d
	}
	if !changes().Baseline || h.compactInbox(t, "--cache=1h", "--all").CheckedScope.FromCache {
		t.Fatal("expected a fresh account")
	}
	for _, tc := range []struct {
		host   string
		id     int64
		shared bool
	}{
		{"GITHUB.com:0443", 42, true}, {"github.com:8443", 42, false},
		{"other.test", 42, false}, {"github.com", 17, false}, {"github.com", 42, true},
	} {
		svc.host, svc.userID = tc.host, tc.id
		svc.openPRs = []review.Change{{Repo: "org/p", Number: 1, Title: "fresh"}}
		list := h.followUp(t, "ack", "--list", "--json")
		inbox := h.compactInbox(t, "--cache=1h", "--all")
		if strings.Contains(list, "private") != tc.shared || inbox.CheckedScope.FromCache != tc.shared ||
			(len(inbox.Items) != 1 || (inbox.Items[0].Title == "first account") != tc.shared) || changes().Baseline == tc.shared {
			t.Fatalf("%+v: list=%s inbox=%+v", tc, list, inbox)
		}
		if !tc.shared {
			h.followUp(t, "ack", "--clear")
		}
	}
	svc.viewer = "renamed"
	if !strings.Contains(h.followUp(t, "ack", "--list", "--json"), "private") || changes().Baseline {
		t.Fatal("rename lost ACKs or snapshot")
	}
	if got := h.compactInbox(t, "--cache=1h", "--all"); got.CheckedScope.FromCache || got.Viewer != "renamed" {
		t.Fatal("rename must refresh cached timelines")
	}
}

func TestGitHubIdentityRequests(t *testing.T) {
	h, svc := githubFollowUp(t.TempDir())
	h.followUp(t, "inbox", "--json")
	h.followUp(t, "inbox", "--role=reviewer", "--changes", "--json")
	h.followUp(t, "watch", "--count=1", "--json")
	h.followUp(t, "ci", "--failed", "--json")
	h.followUp(t, "ack", "--ci", "--all-flakes", "--dry-run", "--json")
	h.followUp(t, "doctor", "--json")
	if svc.identityCalls != 0 || svc.listCalls != 4 || svc.reviewCalls != 1 {
		t.Fatalf("unexpected identity/list/review requests: %d/%d/%d", svc.identityCalls, svc.listCalls, svc.reviewCalls)
	}
	h, svc = githubFollowUp(t.TempDir())
	svc.openPRs = []review.Change{{Repo: "org/p", Number: 1, Title: "private PR"}}
	h.compactInbox(t, "--cache=1h")
	if svc.identityCalls != 0 || !h.compactInbox(t, "--cache=1h").CheckedScope.FromCache || svc.identityCalls != 1 || svc.listCalls != 1 {
		t.Fatalf("cold/hot cache lookup: identity=%d lists=%d", svc.identityCalls, svc.listCalls)
	}
	svc.identityErr = errors.New("no identity")
	for _, args := range [][]string{
		{"inbox", "--cache=1h", "--json", "--no-acks"}, {"ci", "--failed", "--cache=1h", "--json"},
		{"ack", "--clear"}, {"ack", "--list", "--json"}, {"ack", "--import-legacy"},
	} {
		h.stdout.Reset()
		if code := h.app.run(context.Background(), args); code != 1 || h.stdout.Len() != 0 {
			t.Errorf("%v leaked state: exit=%d out=%s", args, code, h.stdout)
		}
	}
}

func TestGitHubWatchKeepsSeparateBaselines(t *testing.T) {
	root := t.TempDir()
	h, svc := githubFollowUp(root)
	h.followUp(t, "inbox", "--changes", "--json")
	manual := filepath.Join(testGitHubDir(t, root), "snapshot.json")
	before := readStateTestFile(t, manual)
	watch := []string{"watch", "--count=1", "--json"}
	for _, bucket := range []string{"ACTION_REQUIRED", "CI_FAILED"} {
		out := h.followUp(t, append(watch, "--bucket", bucket)...)
		assertContainsAll(t, out, `"baseline":true`)
	}
	svc.openPRs = []review.Change{{Repo: "org/p", Number: 1}}
	h.followUp(t, watch...)
	h.app.sleep = func(context.Context, time.Duration) error {
		svc.userID = 99
		return nil
	}
	if code := h.app.run(context.Background(), []string{"watch", "--count=2", "--json"}); code != 1 {
		t.Fatal("watch accepted an account change")
	}
	assertContainsAll(t, h.stderr.String(), "account changed")
	paths, err := filepath.Glob(filepath.Join(root, "github", "*", "*", "watch", "*", "snapshot.json"))
	if err != nil || len(paths) != 3 || readStateTestFile(t, manual) != before {
		t.Fatalf("watch overwrote a baseline: %v, %v", paths, err)
	}
}

func TestGitHubLegacyMigrationCLI(t *testing.T) {
	root := t.TempDir()
	h, svc := githubFollowUp(root)
	writeStateTestFile(t, filepath.Join(root, "state.json"), legacyAckTestJSON)
	for _, args := range [][]string{{"ack", "--list", "--json"}, {"inbox", "--json"}} {
		h.stderr.Reset()
		h.stdout.Reset()
		if code := h.app.run(context.Background(), args); code != 0 || strings.Contains(h.stdout.String(), "owner/repo") {
			t.Fatalf("implicit import: %v %d %q", args, code, h.stdout)
		}
		assertContainsAll(t, h.stderr.String(), "--import-legacy --dry-run")
	}
	assertContainsAll(t, h.followUp(t, "doctor", "--json"), "legacy_acks", "--import-legacy")
	preview := h.followUp(t, "ack", "--import-legacy", "--dry-run", "--json")
	var report legacyAckImportReport
	if err := json.Unmarshal([]byte(preview), &report); err != nil || report.UserID != 42 || !report.DryRun || report.Imported != 1 {
		t.Fatalf("wrong preview: %s, %v", preview, err)
	}
	assertStatePathMissing(t, filepath.Join(root, "github"))
	h.followUp(t, "ack", "--platform=github", "--import-legacy")
	assertContainsAll(t, h.followUp(t, "ack", "--list", "--json"), "private fixture note", "fixture-sha")
	if strings.Contains(h.followUp(t, "doctor", "--json"), "legacy_acks") {
		t.Fatal("stale import hint")
	}
	svc.userID = 43
	assertContainsAll(t, h.followUp(t, "doctor", "--json"), "legacy_acks")
	assertStatePathMissing(t, filepath.Join(filepath.Dir(testGitHubDir(t, root)), "43"))
}

func TestGitHubLegacyMigrationRejectsOtherModes(t *testing.T) {
	h, svc := githubFollowUp(t.TempDir())
	for _, arg := range []string{
		"--platform=gitlab", "--list", "--clear", "--undo", "--ci", "--all-flakes", "--note=test",
		"--until=2h", "--repo=o/r", "--limit=2", "o/r#7", "g/p!1",
	} {
		if code := h.app.run(context.Background(), []string{"ack", "--import-legacy", arg}); code != 2 {
			t.Errorf("%s exit %d, want usage error", arg, code)
		}
	}
	if svc.identityCalls != 0 {
		t.Fatal("invalid options triggered account lookup")
	}
}

func TestGitHubRefusesLinkedState(t *testing.T) {
	for _, name := range []string{"github", "state.json", "inbox-cache.json", "snapshot.json", "watch"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			h, _ := githubFollowUp(root)
			parent, other := testGitHubDir(t, root), t.TempDir()
			if name == "github" {
				parent = root
			}
			if err := os.MkdirAll(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(name, ".json") {
				other = filepath.Join(other, name)
				writeStateTestFile(t, other, legacyAckTestJSON)
			}
			if err := os.Symlink(other, filepath.Join(parent, name)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			args := []string{"ack", "--list", "--json"}
			switch name {
			case "inbox-cache.json":
				args = []string{"inbox", "--cache=1h", "--json"}
			case "snapshot.json":
				args = []string{"inbox", "--changes", "--json"}
			case "watch":
				args = []string{"watch", "--count=1", "--json"}
			}
			if code := h.app.run(context.Background(), args); code != 1 || h.stdout.Len() != 0 {
				t.Errorf("followed %s: %d %s", name, code, h.stdout)
			}
		})
	}
}

func TestGitHubIgnoresLegacyCacheAndSnapshot(t *testing.T) {
	root := t.TempDir()
	h, svc := githubFollowUp(root)
	key := config.InboxCacheKey("", 0)
	pr := review.Change{Repo: "other/repo", Number: 9, Title: "private", CIState: "FAILURE"}
	if err := config.SaveInboxCache(root, key, config.InboxCacheEntry{
		Viewer: svc.viewer, FetchedAt: h.app.now(), PRs: []review.Change{pr},
	}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveInboxSnapshot(root, key, config.InboxSnapshot{Viewer: svc.viewer, SavedAt: h.app.now()}); err != nil {
		t.Fatal(err)
	}
	original := map[string]string{}
	for _, name := range []string{"inbox-cache.json", "snapshot.json"} {
		path := filepath.Join(root, name)
		original[path] = readStateTestFile(t, path)
	}
	if got := h.compactInbox(t, "--cache=1h", "--all"); got.CheckedScope.FromCache || len(got.Items) != 0 {
		t.Fatal("read root cache")
	}
	out := h.followUp(t, "inbox", "--changes", "--json")
	var delta triage.InboxDelta
	if err := json.Unmarshal([]byte(out), &delta); err != nil || !delta.Baseline {
		t.Fatalf("expected new baseline: %s", out)
	}
	h.followUp(t, "ack", "--import-legacy")
	h.followUp(t, "ack", "--clear")
	for path, want := range original {
		if readStateTestFile(t, path) != want {
			t.Fatalf("overwrote %s", path)
		}
	}
}
