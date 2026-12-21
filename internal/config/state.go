package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	appDirName       = "gh-prloop"
	stateFileName    = "state.json"
	maxStateFileSize = 2 << 20 // 2 MiB
)

// State stores local-only CLI state such as acknowledged PR timestamps.
type State struct {
	Acks map[string]time.Time `json:"acks,omitempty"`
}

// Dir resolves the configuration/state directory for gh-prloop.
func Dir() (string, error) {
	if custom := strings.TrimSpace(os.Getenv("GH_PRLOOP_CONFIG_DIR")); custom != "" {
		return custom, nil
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, appDirName), nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", appDirName), nil
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("determine config directory: %w", err)
	}
	return filepath.Join(cfgDir, appDirName), nil
}

// AckKey returns the canonical lowercase map key for a PR ("owner/repo#number").
func AckKey(repo string, number int) string {
	return strings.ToLower(strings.TrimSpace(repo)) + "#" + strconv.Itoa(number)
}

// LoadState reads local state from dir/state.json. Missing files return an empty State.
func LoadState(dir string) (State, error) {
	st := State{Acks: make(map[string]time.Time)}
	if strings.TrimSpace(dir) == "" {
		return st, nil
	}
	path := filepath.Join(dir, stateFileName)
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return st, fmt.Errorf("open state file: %w", err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxStateFileSize+1))
	if err != nil {
		return st, fmt.Errorf("read state file: %w", err)
	}
	if len(data) > maxStateFileSize {
		return st, fmt.Errorf("state file exceeds %d bytes", maxStateFileSize)
	}
	if strings.TrimSpace(string(data)) == "" {
		return st, nil
	}

	var raw State
	if err := json.Unmarshal(data, &raw); err != nil {
		return st, fmt.Errorf("parse state file: %w", err)
	}
	for k, v := range raw.Acks {
		norm := strings.ToLower(strings.TrimSpace(k))
		if norm != "" && !v.IsZero() {
			st.Acks[norm] = v.UTC()
		}
	}
	return st, nil
}

// SaveState atomically writes local state to dir/state.json with 0600 permissions.
func SaveState(dir string, st State) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("empty config directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}

	out := State{Acks: make(map[string]time.Time, len(st.Acks))}
	for k, v := range st.Acks {
		norm := strings.ToLower(strings.TrimSpace(k))
		if norm != "" && !v.IsZero() {
			out.Acks[norm] = v.UTC()
		}
	}

	encoded, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	encoded = append(encoded, '\n')

	return writeFileAtomic(filepath.Join(dir, stateFileName), encoded)
}

func writeFileAtomic(dest string, data []byte) error {
	dir := filepath.Dir(dest)
	tmp, err := os.CreateTemp(dir, ".gh-prloop-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return fmt.Errorf("replace file: %w", err)
	}
	cleanup = false
	return nil
}

// SetAck records an acknowledgment timestamp for the canonical PR key.
func (s *State) SetAck(key string, at time.Time) {
	if s.Acks == nil {
		s.Acks = make(map[string]time.Time)
	}
	s.Acks[strings.ToLower(strings.TrimSpace(key))] = at.UTC()
}

// DeleteAck removes an acknowledgment entry and reports whether it existed.
func (s *State) DeleteAck(key string) bool {
	if s.Acks == nil {
		return false
	}
	norm := strings.ToLower(strings.TrimSpace(key))
	if _, ok := s.Acks[norm]; !ok {
		return false
	}
	delete(s.Acks, norm)
	return true
}

// ClearAcks removes all acknowledgment entries.
func (s *State) ClearAcks() {
	s.Acks = make(map[string]time.Time)
}

// PruneAcks removes any acknowledgment whose canonical key is absent from openKeys
// and returns the number of stale entries removed.
func (s *State) PruneAcks(openKeys map[string]struct{}) int {
	if len(s.Acks) == 0 {
		return 0
	}
	removed := 0
	for k := range s.Acks {
		if _, ok := openKeys[k]; !ok {
			delete(s.Acks, k)
			removed++
		}
	}
	return removed
}
