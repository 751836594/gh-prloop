package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirResolution(t *testing.T) {
	t.Run("prefers GH_PRLOOP_CONFIG_DIR", func(t *testing.T) {
		customDir := t.TempDir()
		t.Setenv("GH_PRLOOP_CONFIG_DIR", customDir)
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		got, err := Dir()
		if err != nil || got != customDir {
			t.Fatalf("Dir() = (%q, %v), want %q", got, err, customDir)
		}
	})

	t.Run("uses XDG_CONFIG_HOME when set", func(t *testing.T) {
		xdgRoot := t.TempDir()
		t.Setenv("GH_PRLOOP_CONFIG_DIR", "")
		t.Setenv("XDG_CONFIG_HOME", xdgRoot)
		got, err := Dir()
		want := filepath.Join(xdgRoot, "gh-prloop")
		if err != nil || got != want {
			t.Fatalf("Dir() = (%q, %v), want %q", got, err, want)
		}
	})

	t.Run("falls back to ~/.config/gh-prloop", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("GH_PRLOOP_CONFIG_DIR", "")
		t.Setenv("XDG_CONFIG_HOME", "")
		t.Setenv("HOME", home)
		got, err := Dir()
		want := filepath.Join(home, ".config", "gh-prloop")
		if err != nil || got != want {
			t.Fatalf("Dir() = (%q, %v), want %q", got, err, want)
		}
	})
}

func TestStateLoadSaveAndMutations(t *testing.T) {
	dir := t.TempDir()

	// Missing state file returns empty map without error.
	st, err := LoadState(dir)
	if err != nil || len(st.Acks) != 0 {
		t.Fatalf("LoadState missing = (%+v, %v)", st, err)
	}

	at := time.Date(2026, 12, 21, 4, 15, 0, 0, time.UTC)
	st.SetAck("Owner/Repo#42", at)
	if err := SaveState(dir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	reloaded, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState after save: %v", err)
	}
	gotAt, ok := reloaded.Acks[AckKey("owner/repo", 42)]
	if !ok || !gotAt.Equal(at) {
		t.Fatalf("reloaded ack = (%v, %v), want %v", gotAt, ok, at)
	}

	if !reloaded.DeleteAck("OWNER/REPO#42") || reloaded.DeleteAck("owner/repo#42") {
		t.Fatal("unexpected DeleteAck return values")
	}

	reloaded.SetAck("a/b#1", at)
	reloaded.SetAck("a/b#2", at)
	reloaded.ClearAcks()
	if len(reloaded.Acks) != 0 {
		t.Fatalf("expected empty acks after ClearAcks, got %+v", reloaded.Acks)
	}
}

func TestLoadStateErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, stateFileName), []byte("   \n"), 0o600); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	if st, err := LoadState(dir); err != nil || len(st.Acks) != 0 {
		t.Fatalf("expected empty state for whitespace file, got (%+v, %v)", st, err)
	}
	if st, err := LoadState(""); err != nil || len(st.Acks) != 0 {
		t.Fatalf("expected empty state for empty dir, got (%+v, %v)", st, err)
	}

	var nilState State
	if nilState.DeleteAck("a/b#1") {
		t.Fatal("DeleteAck on nil map should return false")
	}

	if err := os.WriteFile(filepath.Join(dir, stateFileName), []byte("{bad-json"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	if _, err := LoadState(dir); err == nil {
		t.Fatal("expected error for corrupt state JSON")
	}
	if err := SaveState("", State{}); err == nil {
		t.Fatal("expected error for empty config dir")
	}
}

func TestUpdateStateRejectsLinkedFiles(t *testing.T) {
	for _, name := range []string{stateFileName, "state.lock"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			other := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(other, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, filepath.Join(dir, name)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			err := UpdateState(dir, func(*State) bool {
				t.Error("update reached a linked file")
				return true
			})
			if err == nil {
				t.Fatalf("accepted linked %s", name)
			}
		})
	}
}

func TestParseUntil(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		raw  string
		want time.Time
	}{
		{"3d", now.Add(72 * time.Hour)},
		{"1w2d", now.Add(9 * 24 * time.Hour)},
		{"12h", now.Add(12 * time.Hour)},
		{"2026-12-27", time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)},
		{"2026-12-27T12:00:00Z", time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)},
	}
	for _, tc := range cases {
		got, err := ParseUntil(tc.raw, now)
		if err != nil || !got.Equal(tc.want) {
			t.Errorf("ParseUntil(%q) = (%v, %v), want %v", tc.raw, got, err, tc.want)
		}
	}
	for _, bad := range []string{"0d", "-2h", "2026-12-20", "2026-12-21T08:00:00Z", "abc", "3x"} {
		if _, err := ParseUntil(bad, now); err == nil {
			t.Errorf("expected error for ParseUntil(%q)", bad)
		}
	}
}

func TestAckMetaStatePersistence(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	st := State{}
	st.SetAckWithMeta("Owner/Repo#1", now, "Saturday merge", now.Add(72*time.Hour))
	st.SetAckWithMeta("Owner/Repo#2", now, "short", now.Add(time.Hour))
	if err := SaveState(dir, st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	loaded, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if loaded.AckNote("owner/repo#1") != "Saturday merge" {
		t.Fatalf("AckNote = %q", loaded.AckNote("owner/repo#1"))
	}
	later := now.Add(2 * time.Hour)
	if active := loaded.ActiveAcks(later); len(active) != 1 || active["owner/repo#1"].IsZero() {
		t.Fatalf("expected #2 expired and #1 active: %+v", active)
	}
	if !loaded.IsAckExpired("owner/repo#2", later) {
		t.Fatal("expected #2 expired")
	}
	loaded.DeleteAck("owner/repo#1")
	if loaded.AckNote("owner/repo#1") != "" {
		t.Fatal("expected DeleteAck to remove AckMeta")
	}

	// CI flake fingerprint persists sorted/deduplicated checks and drops checks if SHA is empty.
	st.SetAckWithMetaEntry("Owner/Repo#3", now, AckMeta{
		Note:            "flake",
		CIHeadSHA:       "deadbeef1234",
		CIFailingChecks: []string{"Test (win)", "lint", "Test (win)", " "},
	})
	st.SetAckWithMetaEntry("Owner/Repo#4", now, AckMeta{
		CIFailingChecks: []string{"orphan"},
	})
	if err := SaveState(dir, st); err != nil {
		t.Fatalf("SaveState CI meta: %v", err)
	}
	reloaded, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState CI meta: %v", err)
	}
	m3 := reloaded.AckMeta["owner/repo#3"]
	if m3.CIHeadSHA != "deadbeef1234" || len(m3.CIFailingChecks) != 2 || m3.CIFailingChecks[0] != "Test (win)" || m3.CIFailingChecks[1] != "lint" {
		t.Fatalf("unexpected normalized CI AckMeta: %+v", m3)
	}
	if _, ok := reloaded.AckMeta["owner/repo#4"]; ok {
		t.Fatalf("expected empty-SHA CI metadata to be omitted, got %+v", reloaded.AckMeta["owner/repo#4"])
	}
}

func TestSaveStateRejectsOversizeBeforeReplacingFile(t *testing.T) {
	dir := t.TempDir()
	var state State
	state.SetAck("org/repo#1", time.Unix(10, 0))
	if err := SaveState(dir, state); err != nil {
		t.Fatal(err)
	}
	state.SetAckWithMeta("org/repo#2", time.Unix(20, 0), strings.Repeat("x", maxStateFileSize), time.Time{})
	if err := SaveState(dir, state); err == nil {
		t.Fatal("saved a file too large to reload")
	}
	got, err := LoadState(dir)
	if err != nil || len(got.Acks) != 1 || got.Acks["org/repo#1"].IsZero() {
		t.Fatalf("original state lost: %v, %v", got.Acks, err)
	}
}
