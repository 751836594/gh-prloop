package prloop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/i18n"
)

const legacyAckTestJSON = `{
  "acks": {" Owner/Repo#1 ": "2024-01-01T00:00:00Z"},
  "ackMeta": {"owner/repo#1": {
    "note": "private fixture note", "until": "2024-01-02T00:00:00Z",
    "ciHeadSha": "fixture-sha", "ciFailingChecks": ["test suite"]
  }}
}`

func TestLegacyAckImportMerge(t *testing.T) {
	root := t.TempDir()
	dir := testGitHubDir(t, root)
	legacy := `{
  "acks": {
    "owner/repo#2": "2024-01-01T00:00:00Z",
    "group/project!3": "2024-01-01T00:00:00Z",
    "owner/repo#0": "2024-01-01T00:00:00Z",
    "https://github.com/owner/repo/pull/4": "2024-01-01T00:00:00Z",
    "owner/repo#1": "2024-01-01T00:00:00Z"
  },
  "ackMeta": {"owner/repo#2": {"note": "legacy duplicate"}}
}`
	existing := `{"acks":{"owner/repo#2":"2024-02-01T00:00:00Z","owner/repo#3":"2024-02-02T00:00:00Z"},"ackMeta":{"owner/repo#2":{"note":"target note"}}}`
	rootFiles := map[string]string{"state.json": legacy, "inbox-cache.json": "legacy cache", "snapshot.json": "legacy snapshot"}
	for name, contents := range rootFiles {
		writeStateTestFile(t, filepath.Join(root, name), contents)
	}
	dest := filepath.Join(dir, "state.json")
	writeStateTestFile(t, dest, existing)
	if legacyAcksPending(root, dir) {
		t.Fatal("an existing account state should suppress the import hint")
	}

	h := newTestHarness(nil, nil)
	tr := i18n.For(i18n.LangEN)
	if code := h.app.importLegacyAcks(root, dir, "github.com", 42, "octocat", ackOptions{confirmAccount: "github.com/42"}, tr); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), "Imported 1", "github.com @octocat (ID 42)", "Skipped 4")
	state, err := config.LoadState(dir)
	if err != nil || len(state.Acks) != 3 || state.Acks["owner/repo#1"].IsZero() || state.Acks["owner/repo#3"].IsZero() {
		t.Fatalf("unexpected target state %+v, error %v", state, err)
	}
	if !state.Acks["owner/repo#2"].Equal(time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)) || state.AckNote("owner/repo#2") != "target note" {
		t.Fatal("import updated an existing ACK")
	}
	for name, contents := range rootFiles {
		if readStateTestFile(t, filepath.Join(root, name)) != contents {
			t.Fatalf("import modified root %s", name)
		}
		if name != "state.json" {
			assertStatePathMissing(t, filepath.Join(dir, name))
		}
	}

	t.Run("repeat", func(t *testing.T) {
		before := statStateTestFile(t, dest)
		h.stdout.Reset()
		if code := h.app.importLegacyAcks(root, dir, "github.com", 42, "octocat", ackOptions{confirmAccount: "github.com/42"}, tr); code != 0 {
			t.Fatalf("repeat import exit %d, stderr %q", code, h.stderr)
		}
		assertContainsAll(t, h.stdout.String(), "Imported 0", "Skipped 5")
		if !os.SameFile(before, statStateTestFile(t, dest)) {
			t.Fatal("repeat import replaced account state")
		}
	})
}

func TestLegacyAckImportDryRunAndMetadata(t *testing.T) {
	root := t.TempDir()
	dir := testGitHubDir(t, root)
	src := filepath.Join(root, "state.json")
	writeStateTestFile(t, src, legacyAckTestJSON)
	h := newTestHarness(nil, nil)
	tr := i18n.For(i18n.LangZH)
	if code := h.app.importLegacyAcks(root, dir, "github.com", 42, "octocat", ackOptions{dryRun: true, jsonOut: true}, tr); code != 0 {
		t.Fatalf("dry-run exit %d, stderr %q", code, h.stderr)
	}
	want := map[string]any{"host": "github.com", "login": "octocat", "userId": float64(42), "dryRun": true, "imported": float64(1), "skipped": float64(0)}
	var report map[string]any
	if err := json.Unmarshal(h.stdout.Bytes(), &report); err != nil || !reflect.DeepEqual(report, want) {
		t.Fatalf("unexpected dry-run JSON %q, error %v", h.stdout, err)
	}
	if !legacyAcksPending(root, dir) {
		t.Fatal("valid legacy ACKs should still be pending after a dry run")
	}
	assertStatePathMissing(t, filepath.Join(root, "github"))

	h.stdout.Reset()
	if code := h.app.importLegacyAcks(root, dir, "github.com", 42, "octocat", ackOptions{dryRun: true}, tr); code != 0 {
		t.Fatalf("Chinese dry-run exit %d, stderr %q", code, h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), "github.com @octocat（ID 42）", "预计导入 1", "跳过 0", "--confirm-account github.com/42")
	assertStatePathMissing(t, filepath.Join(root, "github"))

	h.stdout.Reset()
	if code := h.app.importLegacyAcks(root, dir, "github.com", 42, "octocat", ackOptions{confirmAccount: "github.com/42"}, tr); code != 0 {
		t.Fatalf("import exit %d, stderr %q", code, h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), "已导入 1")
	if strings.Contains(h.stdout.String(), "private fixture note") || strings.Contains(h.stdout.String(), "fixture-sha") {
		t.Fatal("terminal output disclosed ACK metadata")
	}
	source, err := config.LoadState(root)
	if err != nil {
		t.Fatal(err)
	}
	state, err := config.LoadState(dir)
	if err != nil || !reflect.DeepEqual(state, source) {
		t.Fatalf("metadata or timestamp lost during import, load error %v", err)
	}
}

func TestLegacyAckImportWithoutCandidates(t *testing.T) {
	for _, tc := range []struct {
		name, source string
	}{
		{name: "missing source"},
		{name: "empty source", source: `{"acks":{}}`},
		{name: "GitLab only", source: `{"acks":{"group/team/repo!4":"2024-01-01T00:00:00Z"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := testGitHubDir(t, root)
			if tc.source != "" {
				writeStateTestFile(t, filepath.Join(root, "state.json"), tc.source)
			}
			if legacyAcksPending(root, dir) {
				t.Fatal("hint found an ACK that cannot be imported")
			}
			h := newTestHarness(nil, nil)
			if code := h.app.importLegacyAcks(root, dir, "github.com", 42, "octocat", ackOptions{confirmAccount: "github.com/42"}, i18n.For(i18n.LangEN)); code != 0 {
				t.Fatalf("exit %d, stderr %q", code, h.stderr)
			}
			assertContainsAll(t, h.stdout.String(), "Imported 0")
			assertStatePathMissing(t, filepath.Join(root, "github"))
		})
	}
}

func TestLegacyAckImportRejectsInvalidFiles(t *testing.T) {
	for _, role := range []string{"legacy", "target"} {
		for _, kind := range []string{"corrupt", "directory", "symlink"} {
			t.Run(role+"/"+kind, func(t *testing.T) {
				root := t.TempDir()
				dir := testGitHubDir(t, root)
				path := filepath.Join(root, "state.json")
				if role == "target" {
					writeStateTestFile(t, path, legacyAckTestJSON)
					path = filepath.Join(dir, "state.json")
				}
				makeInvalidLegacyAckTestFile(t, path, kind)
				before := statStateTestFile(t, path)
				if legacyAcksPending(root, dir) {
					t.Fatal("showed an import hint with an invalid state file")
				}
				h := newTestHarness(nil, nil)
				code := h.app.importLegacyAcks(root, dir, "github.com", 42, "octocat", ackOptions{confirmAccount: "github.com/42", jsonOut: true}, i18n.For(i18n.LangEN))
				if code != 1 || h.stdout.Len() != 0 || !strings.Contains(h.stderr.String(), role+" state.json") || strings.Contains(h.stderr.String(), "private timestamp fixture") {
					t.Fatalf("unexpected failure exit %d, stdout %q, stderr %q", code, h.stdout, h.stderr)
				}
				if !os.SameFile(before, statStateTestFile(t, path)) {
					t.Fatal("replaced an invalid state file")
				}
				if role == "legacy" {
					assertStatePathMissing(t, filepath.Join(root, "github"))
				}
			})
		}
	}
}

func TestLegacyAckImportRejectsOversizedMerge(t *testing.T) {
	root := t.TempDir()
	dir := testGitHubDir(t, root)
	note := strings.Repeat("a", 1<<20)
	for d, key := range map[string]string{root: "owner/repo#1", dir: "owner/repo#2"} {
		var state config.State
		state.SetAckWithMeta(key, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), note, time.Time{})
		if err := config.SaveState(d, state); err != nil {
			t.Fatal(err)
		}
	}
	dest := filepath.Join(dir, "state.json")
	before := readStateTestFile(t, dest)
	for _, opts := range []ackOptions{{dryRun: true}, {confirmAccount: "github.com/42"}} {
		h := newTestHarness(nil, nil)
		code := h.app.importLegacyAcks(root, dir, "github.com", 42, "octocat", opts, i18n.For(i18n.LangEN))
		if code != 1 || h.stdout.Len() != 0 || !strings.Contains(h.stderr.String(), "exceeds") {
			t.Fatalf("oversized merge (dry run %t): exit %d, stderr %q", opts.dryRun, code, h.stderr)
		}
		if got := readStateTestFile(t, dest); got != before {
			t.Fatal("oversized merge modified target state")
		}
		if opts.dryRun {
			assertStatePathMissing(t, filepath.Join(dir, "state.lock"))
		}
	}
}

func makeInvalidLegacyAckTestFile(t *testing.T, path, kind string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	switch kind {
	case "corrupt":
		writeStateTestFile(t, path, `{"acks":{"owner/repo#1":"private timestamp fixture"}}`)
	case "directory":
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	case "symlink":
		link := filepath.Join(t.TempDir(), "state.json")
		writeStateTestFile(t, link, legacyAckTestJSON)
		if err := os.Symlink(link, path); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
}

func readStateTestFile(t *testing.T, path string) string {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(contents)
}

func statStateTestFile(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func assertStatePathMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to be missing, stat error %v", path, err)
	}
}
