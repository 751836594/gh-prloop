package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
)

const (
	inboxCacheFileName = "inbox-cache.json"
	maxCacheFileSize   = 16 << 20 // 16 MiB
	maxCacheRetention  = 24 * time.Hour
)

// InboxCacheEntry stores a single cached open-PR snapshot for a query key.
type InboxCacheEntry struct {
	Viewer    string               `json:"viewer"`
	PRs       []github.PullRequest `json:"prs"`
	FetchedAt time.Time            `json:"fetchedAt"`
}

// InboxCache stores keyed inbox snapshots on disk in dir/inbox-cache.json.
type InboxCache struct {
	Entries map[string]InboxCacheEntry `json:"entries,omitempty"`
}

// InboxCacheKey returns a canonical cache key for an author-role repoFilter + limit inbox query.
func InboxCacheKey(repoFilter string, limit int) string {
	return InboxCacheKeyForRole("author", repoFilter, limit)
}

// InboxCacheKeyForRole returns a canonical cache/snapshot scope key partitioned by inbox role.
// Author keys omit a role prefix to remain backward-compatible with existing cache/snapshot files.
func InboxCacheKeyForRole(role, repoFilter string, limit int) string {
	var repos []string
	if strings.TrimSpace(repoFilter) != "" {
		seen := make(map[string]struct{})
		for _, part := range strings.Split(repoFilter, ",") {
			norm := strings.ToLower(strings.TrimSpace(part))
			if norm == "" {
				continue
			}
			if _, dup := seen[norm]; dup {
				continue
			}
			seen[norm] = struct{}{}
			repos = append(repos, norm)
		}
		sort.Strings(repos)
	}
	base := "repos=" + strings.Join(repos, ",") + "|limit=" + strconv.Itoa(limit)
	normRole := strings.ToLower(strings.TrimSpace(role))
	if normRole == "" || normRole == "author" {
		return base
	}
	return "role=" + normRole + "|" + base
}

// LoadInboxCache returns a cached inbox snapshot if it exists and is within ttl of now.
func LoadInboxCache(dir, key string, ttl time.Duration, now time.Time) (InboxCacheEntry, bool) {
	if strings.TrimSpace(dir) == "" || key == "" || ttl <= 0 {
		return InboxCacheEntry{}, false
	}
	cache, err := readInboxCacheFile(dir)
	if err != nil {
		return InboxCacheEntry{}, false
	}
	entry, ok := cache.Entries[key]
	if !ok || entry.FetchedAt.IsZero() {
		return InboxCacheEntry{}, false
	}
	age := now.UTC().Sub(entry.FetchedAt.UTC())
	if age < 0 || age > ttl {
		return InboxCacheEntry{}, false
	}
	return entry, true
}

// SaveInboxCache atomically updates dir/inbox-cache.json with a fresh snapshot and
// prunes entries older than maxCacheRetention.
func SaveInboxCache(dir, key string, entry InboxCacheEntry) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("empty config directory")
	}
	if key == "" {
		return errors.New("empty cache key")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}

	cache, err := readInboxCacheFile(dir)
	if err != nil || cache.Entries == nil {
		cache = InboxCache{Entries: make(map[string]InboxCacheEntry)}
	}

	fetchedAt := entry.FetchedAt.UTC()
	entry.FetchedAt = fetchedAt
	for k, existing := range cache.Entries {
		if existing.FetchedAt.IsZero() || fetchedAt.Sub(existing.FetchedAt.UTC()) > maxCacheRetention {
			delete(cache.Entries, k)
		}
	}
	cache.Entries[key] = entry

	encoded, err := json.Marshal(cache)
	if err != nil {
		return fmt.Errorf("encode inbox cache: %w", err)
	}
	return writeFileAtomic(filepath.Join(dir, inboxCacheFileName), encoded)
}

func readInboxCacheFile(dir string) (InboxCache, error) {
	f, err := os.Open(filepath.Join(dir, inboxCacheFileName))
	if err != nil {
		return InboxCache{}, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxCacheFileSize+1))
	if err != nil {
		return InboxCache{}, err
	}
	if len(data) > maxCacheFileSize {
		return InboxCache{}, fmt.Errorf("inbox cache exceeds %d bytes", maxCacheFileSize)
	}
	if strings.TrimSpace(string(data)) == "" {
		return InboxCache{}, nil
	}
	var cache InboxCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return InboxCache{}, err
	}
	return cache, nil
}
