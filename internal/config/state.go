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
)

const (
	appDirName       = "gh-prloop"
	stateFileName    = "state.json"
	maxStateFileSize = 2 << 20 // 2 MiB
)

// AckMeta stores optional user-supplied metadata for a locally acknowledged PR,
// including an optional (CIHeadSHA, CIFailingChecks) fingerprint for snoozing known CI flakes.
type AckMeta struct {
	Note            string     `json:"note,omitempty"`
	Until           *time.Time `json:"until,omitempty"`
	CIHeadSHA       string     `json:"ciHeadSha,omitempty"`
	CIFailingChecks []string   `json:"ciFailingChecks,omitempty"`
}

// State stores local-only CLI state such as acknowledged PR timestamps and optional metadata.
type State struct {
	Acks    map[string]time.Time `json:"acks,omitempty"`
	AckMeta map[string]AckMeta   `json:"ackMeta,omitempty"`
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
	st := State{
		Acks:    make(map[string]time.Time),
		AckMeta: make(map[string]AckMeta),
	}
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
	for k, m := range raw.AckMeta {
		norm := strings.ToLower(strings.TrimSpace(k))
		if _, ok := st.Acks[norm]; !ok {
			continue
		}
		if cleaned, keep := normalizeAckMeta(m); keep {
			st.AckMeta[norm] = cleaned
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
	for k, m := range st.AckMeta {
		norm := strings.ToLower(strings.TrimSpace(k))
		if _, ok := out.Acks[norm]; !ok {
			continue
		}
		if cleaned, keep := normalizeAckMeta(m); keep {
			if out.AckMeta == nil {
				out.AckMeta = make(map[string]AckMeta)
			}
			out.AckMeta[norm] = cleaned
		}
	}

	encoded, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	encoded = append(encoded, '\n')

	if len(encoded) > maxStateFileSize {
		return fmt.Errorf("state file exceeds %d bytes", maxStateFileSize)
	}
	return writeFileAtomic(filepath.Join(dir, stateFileName), encoded)
}

func normalizeAckMeta(m AckMeta) (AckMeta, bool) {
	out := AckMeta{
		Note:      strings.TrimSpace(m.Note),
		CIHeadSHA: strings.TrimSpace(m.CIHeadSHA),
	}
	if m.Until != nil && !m.Until.IsZero() {
		u := m.Until.UTC()
		out.Until = &u
	}
	if out.CIHeadSHA != "" {
		out.CIFailingChecks = normalizeCheckNames(m.CIFailingChecks)
	}
	return out, out.Note != "" || out.Until != nil || out.CIHeadSHA != ""
}

func normalizeCheckNames(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		s := strings.TrimSpace(entry)
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil
	}
	return out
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
	s.SetAckWithMeta(key, at, "", time.Time{})
}

// SetAckWithMeta records an acknowledgment timestamp alongside optional note and expiry time.
func (s *State) SetAckWithMeta(key string, at time.Time, note string, until time.Time) {
	var untilPtr *time.Time
	if !until.IsZero() {
		u := until.UTC()
		untilPtr = &u
	}
	s.SetAckWithMetaEntry(key, at, AckMeta{Note: note, Until: untilPtr})
}

// SetAckWithMetaEntry records an acknowledgment timestamp alongside structured AckMeta.
func (s *State) SetAckWithMetaEntry(key string, at time.Time, meta AckMeta) {
	norm := strings.ToLower(strings.TrimSpace(key))
	if s.Acks == nil {
		s.Acks = make(map[string]time.Time)
	}
	s.Acks[norm] = at.UTC()
	if cleaned, keep := normalizeAckMeta(meta); keep {
		if s.AckMeta == nil {
			s.AckMeta = make(map[string]AckMeta)
		}
		s.AckMeta[norm] = cleaned
	} else if s.AckMeta != nil {
		delete(s.AckMeta, norm)
	}
}

// ActiveAcks returns non-expired acknowledgment timestamps relative to now.
func (s State) ActiveAcks(now time.Time) map[string]time.Time {
	if len(s.Acks) == 0 {
		return nil
	}
	out := make(map[string]time.Time, len(s.Acks))
	for k, ts := range s.Acks {
		if s.IsAckExpired(k, now) {
			continue
		}
		out[k] = ts
	}
	return out
}

// IsAckExpired reports whether an acknowledgment has an expiry time at or before now.
func (s State) IsAckExpired(key string, now time.Time) bool {
	if s.AckMeta == nil {
		return false
	}
	m, ok := s.AckMeta[strings.ToLower(strings.TrimSpace(key))]
	return ok && m.Until != nil && !now.UTC().Before(m.Until.UTC())
}

// AckNote returns the optional note saved for key, or empty if none.
func (s State) AckNote(key string) string {
	if s.AckMeta == nil {
		return ""
	}
	return s.AckMeta[strings.ToLower(strings.TrimSpace(key))].Note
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
	delete(s.AckMeta, norm)
	return true
}

// ClearAcks removes all acknowledgment entries and metadata.
func (s *State) ClearAcks() {
	s.Acks = make(map[string]time.Time)
	s.AckMeta = make(map[string]AckMeta)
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
			delete(s.AckMeta, k)
			removed++
		}
	}
	return removed
}

// ParseUntil parses an --until expiry expression (e.g. "3d", "1w", "12h", "2026-12-27", or RFC3339)
// relative to now and ensures the resulting UTC timestamp is strictly in the future.
func ParseUntil(raw string, now time.Time) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, nil
	}
	nowUTC := now.UTC()
	if ts, err := time.Parse(time.RFC3339, s); err == nil {
		if !ts.UTC().After(nowUTC) {
			return time.Time{}, fmt.Errorf("--until %q must be in the future", raw)
		}
		return ts.UTC(), nil
	}
	if ts, err := time.Parse("2006-01-02", s); err == nil {
		if !ts.UTC().After(nowUTC) {
			return time.Time{}, fmt.Errorf("--until %q must be in the future", raw)
		}
		return ts.UTC(), nil
	}
	dur, err := parseRelativeDuration(s)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid --until %q (use duration like 3d, 12h, 1w or date YYYY-MM-DD): %w", raw, err)
	}
	return nowUTC.Add(dur), nil
}

// ParseDuration parses a positive duration string supporting Go units (h, m, s)
// as well as days (d) and weeks (w), e.g. "14d", "2w", "72h".
func ParseDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	return parseRelativeDuration(s)
}

func parseRelativeDuration(s string) (time.Duration, error) {
	lower := strings.ToLower(s)
	if !strings.ContainsAny(lower, "dw") {
		d, err := time.ParseDuration(lower)
		if err != nil {
			return 0, err
		}
		if d <= 0 {
			return 0, errors.New("duration must be positive")
		}
		return d, nil
	}
	var total time.Duration
	rest := lower
	for rest != "" {
		numEnd := 0
		for numEnd < len(rest) && rest[numEnd] >= '0' && rest[numEnd] <= '9' {
			numEnd++
		}
		if numEnd == 0 || numEnd >= len(rest) {
			return 0, fmt.Errorf("unexpected token %q", rest)
		}
		val, err := strconv.Atoi(rest[:numEnd])
		if err != nil || val <= 0 {
			return 0, fmt.Errorf("invalid duration value %q", rest[:numEnd])
		}
		unit, err := durationUnit(rest[numEnd])
		if err != nil {
			return 0, err
		}
		total += time.Duration(val) * unit
		rest = rest[numEnd+1:]
	}
	if total <= 0 {
		return 0, errors.New("duration must be positive")
	}
	return total, nil
}

func durationUnit(u byte) (time.Duration, error) {
	switch u {
	case 'w':
		return 7 * 24 * time.Hour, nil
	case 'd':
		return 24 * time.Hour, nil
	case 'h':
		return time.Hour, nil
	case 'm':
		return time.Minute, nil
	case 's':
		return time.Second, nil
	default:
		return 0, fmt.Errorf("unsupported unit %q", string(u))
	}
}
