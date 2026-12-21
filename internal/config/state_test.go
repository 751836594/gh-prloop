package config

import (
	"os"
	"path/filepath"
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
	if removed := reloaded.PruneAcks(map[string]struct{}{"a/b#1": {}}); removed != 1 {
		t.Fatalf("PruneAcks removed=%d, want 1", removed)
	}
	if _, ok := reloaded.Acks["a/b#2"]; ok {
		t.Fatalf("expected stale ack a/b#2 to be pruned: %+v", reloaded.Acks)
	}
	if _, ok := reloaded.Acks["a/b#1"]; !ok {
		t.Fatalf("expected active ack a/b#1 to remain: %+v", reloaded.Acks)
	}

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
