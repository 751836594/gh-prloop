package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/github"
)

func TestInboxCacheKeyNormalization(t *testing.T) {
	k1 := InboxCacheKey("Org/B, org/a, ORG/B", 50)
	k2 := InboxCacheKey("org/a,org/b", 50)
	if k1 != k2 || k1 != "repos=org/a,org/b|limit=50" {
		t.Fatalf("keys mismatch: k1=%q k2=%q", k1, k2)
	}
	if got := InboxCacheKey("", 0); got != "repos=|limit=0" {
		t.Fatalf("empty key = %q", got)
	}
	if got := InboxCacheKeyForRole("author", "org/a", 10); got != "repos=org/a|limit=10" {
		t.Fatalf("author key = %q", got)
	}
	if got := InboxCacheKeyForRole("reviewer", "org/a", 10); got != "role=reviewer|repos=org/a|limit=10" {
		t.Fatalf("reviewer key = %q", got)
	}
}

func TestInboxCacheSaveLoadAndPrune(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	key := InboxCacheKey("", 0)

	// Missing cache returns miss.
	if _, ok := LoadInboxCache(dir, key, time.Minute, now); ok {
		t.Fatal("expected cache miss when file does not exist")
	}

	entry := InboxCacheEntry{
		Viewer:    "me",
		PRs:       []github.PullRequest{{Repo: "org/app", Number: 7, Title: "cached"}},
		FetchedAt: now,
	}
	if err := SaveInboxCache(dir, key, entry); err != nil {
		t.Fatalf("SaveInboxCache error: %v", err)
	}

	// File permissions are 0600.
	info, err := os.Stat(filepath.Join(dir, inboxCacheFileName))
	if err != nil {
		t.Fatalf("stat cache file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("cache perm = %o, want 0600", perm)
	}

	// Hit within TTL.
	got, ok := LoadInboxCache(dir, key, time.Minute, now.Add(30*time.Second))
	if !ok || got.Viewer != "me" || len(got.PRs) != 1 || got.PRs[0].Number != 7 {
		t.Fatalf("unexpected cache hit: ok=%v entry=%+v", ok, got)
	}

	// Miss when TTL expired, disabled (<= 0), or clock skewed backward.
	if _, ok := LoadInboxCache(dir, key, time.Minute, now.Add(2*time.Minute)); ok {
		t.Fatal("expected miss after TTL expiration")
	}
	if _, ok := LoadInboxCache(dir, key, 0, now.Add(5*time.Second)); ok {
		t.Fatal("expected miss when ttl == 0")
	}
	if _, ok := LoadInboxCache(dir, key, time.Minute, now.Add(-5*time.Second)); ok {
		t.Fatal("expected miss when now < fetchedAt")
	}

	// Saving a much newer entry prunes stale keys older than maxCacheRetention.
	freshKey := InboxCacheKey("org/app", 10)
	later := now.Add(maxCacheRetention + time.Hour)
	if err := SaveInboxCache(dir, freshKey, InboxCacheEntry{Viewer: "me", FetchedAt: later}); err != nil {
		t.Fatalf("SaveInboxCache fresh error: %v", err)
	}
	if _, ok := LoadInboxCache(dir, key, 48*time.Hour, later); ok {
		t.Fatal("expected stale entry to be pruned")
	}
	if _, ok := LoadInboxCache(dir, freshKey, time.Minute, later.Add(10*time.Second)); !ok {
		t.Fatal("expected fresh entry to remain cached")
	}
}

func TestInboxCacheErrorsAndCorruptRecovery(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	if err := SaveInboxCache("", "k", InboxCacheEntry{FetchedAt: now}); err == nil {
		t.Fatal("expected error for empty dir")
	}
	if err := SaveInboxCache(dir, "", InboxCacheEntry{FetchedAt: now}); err == nil {
		t.Fatal("expected error for empty key")
	}

	// Corrupt cache file gracefully misses on Load and is overwritten cleanly on Save.
	if err := os.WriteFile(filepath.Join(dir, inboxCacheFileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatalf("write corrupt cache: %v", err)
	}
	if _, ok := LoadInboxCache(dir, "k", time.Minute, now); ok {
		t.Fatal("expected miss on corrupt cache")
	}
	if err := SaveInboxCache(dir, "k", InboxCacheEntry{Viewer: "me", FetchedAt: now}); err != nil {
		t.Fatalf("SaveInboxCache should recover from corrupt cache: %v", err)
	}
	if got, ok := LoadInboxCache(dir, "k", time.Minute, now); !ok || got.Viewer != "me" {
		t.Fatalf("expected valid cache after recovery: ok=%v entry=%+v", ok, got)
	}
}
