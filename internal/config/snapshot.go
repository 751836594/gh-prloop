package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/triage"
)

const (
	snapshotFileName    = "snapshot.json"
	maxSnapshotFileSize = 4 << 20 // 4 MiB
)

var errParseSnapshotFile = errors.New("parse snapshot file")

// InboxSnapshot stores the triaged fingerprint of open PRs for a single query scope.
type InboxSnapshot struct {
	Viewer  string                       `json:"viewer"`
	SavedAt time.Time                    `json:"savedAt"`
	PRs     map[string]triage.PRSnapshot `json:"prs"`
}

// SnapshotStore stores keyed inbox snapshots on disk in dir/snapshot.json.
type SnapshotStore struct {
	Scopes map[string]InboxSnapshot `json:"scopes,omitempty"`
}

// LoadInboxSnapshot reads the saved snapshot for scopeKey from dir/snapshot.json.
func LoadInboxSnapshot(dir, scopeKey string) (snap InboxSnapshot, found bool, err error) {
	if strings.TrimSpace(dir) == "" || scopeKey == "" {
		return InboxSnapshot{}, false, nil
	}
	store, err := readSnapshotStore(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return InboxSnapshot{}, false, nil
		}
		return InboxSnapshot{}, false, err
	}
	s, ok := store.Scopes[scopeKey]
	if !ok || s.SavedAt.IsZero() {
		return InboxSnapshot{}, false, nil
	}
	if s.PRs == nil {
		s.PRs = make(map[string]triage.PRSnapshot)
	}
	return s, true, nil
}

// SaveInboxSnapshot atomically updates scopeKey inside dir/snapshot.json with 0600 permissions.
func SaveInboxSnapshot(dir, scopeKey string, snap InboxSnapshot) error {
	if scopeKey == "" {
		return errors.New("empty snapshot scope key")
	}
	return withStateFileLock(dir, "snapshot", func() error {
		store, err := readSnapshotStore(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errParseSnapshotFile) {
			return err
		}
		if store.Scopes == nil {
			store.Scopes = make(map[string]InboxSnapshot)
		}
		snap.SavedAt = snap.SavedAt.UTC()
		if snap.PRs == nil {
			snap.PRs = make(map[string]triage.PRSnapshot)
		}
		store.Scopes[scopeKey] = snap

		encoded, err := json.MarshalIndent(store, "", "  ")
		if err != nil {
			return fmt.Errorf("encode snapshot store: %w", err)
		}
		encoded = append(encoded, '\n')
		if len(encoded) > maxSnapshotFileSize {
			return fmt.Errorf("snapshot file exceeds %d bytes", maxSnapshotFileSize)
		}
		return writeFileAtomic(filepath.Join(dir, snapshotFileName), encoded)
	})
}

func readSnapshotStore(dir string) (SnapshotStore, error) {
	f, err := os.Open(filepath.Join(dir, snapshotFileName))
	if err != nil {
		return SnapshotStore{}, err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxSnapshotFileSize+1))
	if err != nil {
		return SnapshotStore{}, fmt.Errorf("read snapshot file: %w", err)
	}
	if len(data) > maxSnapshotFileSize {
		return SnapshotStore{}, fmt.Errorf("snapshot file exceeds %d bytes", maxSnapshotFileSize)
	}
	if strings.TrimSpace(string(data)) == "" {
		return SnapshotStore{}, nil
	}
	var store SnapshotStore
	if err := json.Unmarshal(data, &store); err != nil {
		return SnapshotStore{}, fmt.Errorf("%w: %w", errParseSnapshotFile, err)
	}
	return store, nil
}
