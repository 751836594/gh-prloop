package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func TestInboxSnapshotSaveLoadAndScopes(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	if _, found, err := LoadInboxSnapshot(dir, "repos=|limit=0"); err != nil || found {
		t.Fatalf("expected missing snapshot (found=%v, err=%v)", found, err)
	}

	snap1 := InboxSnapshot{
		Viewer:  "me",
		SavedAt: now,
		PRs: map[string]triage.PRSnapshot{
			"org/a#1": {Repo: "org/a", Number: 1, Bucket: triage.BucketWaitingReview},
		},
	}
	snap2 := InboxSnapshot{
		Viewer:  "me",
		SavedAt: now.Add(time.Minute),
		PRs: map[string]triage.PRSnapshot{
			"org/b#2": {Repo: "org/b", Number: 2, Bucket: triage.BucketApproved},
		},
	}
	if err := SaveInboxSnapshot(dir, "repos=|limit=0", snap1); err != nil {
		t.Fatalf("save snap1: %v", err)
	}
	if err := SaveInboxSnapshot(dir, "repos=org/b|limit=0", snap2); err != nil {
		t.Fatalf("save snap2: %v", err)
	}

	info, err := os.Stat(filepath.Join(dir, snapshotFileName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 snapshot file, err=%v perm=%o", err, info.Mode().Perm())
	}

	got1, found1, err := LoadInboxSnapshot(dir, "repos=|limit=0")
	if err != nil || !found1 || got1.PRs["org/a#1"].Bucket != triage.BucketWaitingReview {
		t.Fatalf("unexpected snap1: found=%v err=%v snap=%+v", found1, err, got1)
	}
	got2, found2, err := LoadInboxSnapshot(dir, "repos=org/b|limit=0")
	if err != nil || !found2 || got2.PRs["org/b#2"].Bucket != triage.BucketApproved {
		t.Fatalf("unexpected snap2: found=%v err=%v snap=%+v", found2, err, got2)
	}
}

func TestInboxSnapshotErrorsAndCorruptRecovery(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	if err := SaveInboxSnapshot("", "k", InboxSnapshot{SavedAt: now}); err == nil {
		t.Fatal("expected error for empty dir")
	}
	if err := SaveInboxSnapshot(dir, "", InboxSnapshot{SavedAt: now}); err == nil {
		t.Fatal("expected error for empty scope key")
	}
	if err := os.WriteFile(filepath.Join(dir, snapshotFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatalf("write corrupt snapshot: %v", err)
	}
	if _, _, err := LoadInboxSnapshot(dir, "k"); err == nil {
		t.Fatal("expected error on corrupt snapshot")
	}
	if err := SaveInboxSnapshot(dir, "k", InboxSnapshot{Viewer: "me", SavedAt: now}); err != nil {
		t.Fatalf("save should recover from corrupt snapshot: %v", err)
	}
	if got, found, err := LoadInboxSnapshot(dir, "k"); err != nil || !found || got.Viewer != "me" {
		t.Fatalf("expected valid snapshot after recovery: found=%v err=%v got=%+v", found, err, got)
	}
}

func TestSaveInboxSnapshotEnforcesEncodedSize(t *testing.T) {
	dir := t.TempDir()
	snap := InboxSnapshot{SavedAt: time.Unix(1, 0).UTC(), PRs: map[string]triage.PRSnapshot{}}
	store := SnapshotStore{Scopes: map[string]InboxSnapshot{"first": snap, "second": snap}}
	encoded, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	first := snap
	first.Viewer = strings.Repeat("x", maxSnapshotFileSize-len(encoded)-1)
	if err := SaveInboxSnapshot(dir, "first", first); err != nil {
		t.Fatal(err)
	}

	// The merged store fits exactly with an empty second viewer. One more byte
	// must be rejected, counting indentation and the trailing newline.
	tooLarge := snap
	tooLarge.Viewer = "x"
	if err := SaveInboxSnapshot(dir, "second", tooLarge); err == nil {
		t.Fatal("saved a merged store too large to reload")
	}
	got, err := readSnapshotStore(dir)
	if err != nil || len(got.Scopes) != 1 || got.Scopes["first"].Viewer != first.Viewer {
		t.Fatalf("original scope lost or changed: %d scopes, %v", len(got.Scopes), err)
	}
	if err := SaveInboxSnapshot(dir, "second", snap); err != nil {
		t.Fatalf("save at the size limit: %v", err)
	}
	if _, found, err := LoadInboxSnapshot(dir, "second"); err != nil || !found {
		t.Fatalf("reload at the size limit: found=%v, err=%v", found, err)
	}
}

func TestSaveInboxSnapshotPreservesOversizedStore(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, snapshotFileName)
	original := bytes.Repeat([]byte{' '}, maxSnapshotFileSize+1)
	copy(original, `{"scopes":{}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveInboxSnapshot(dir, "new", InboxSnapshot{SavedAt: time.Unix(1, 0)}); err == nil {
		t.Fatal("replaced an oversized snapshot store")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("oversized store lost or changed: %d bytes, %v", len(got), err)
	}
}

func TestSaveInboxSnapshotPropagatesReadError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, snapshotFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	_, _, readErr := LoadInboxSnapshot(dir, "new")
	if readErr == nil {
		t.Fatal("expected an error reading a directory as a snapshot file")
	}
	if err := SaveInboxSnapshot(dir, "new", InboxSnapshot{SavedAt: time.Unix(1, 0)}); err == nil || err.Error() != readErr.Error() {
		t.Fatalf("save error = %v, want %v", err, readErr)
	}
}
