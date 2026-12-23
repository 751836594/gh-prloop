//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || windows

package config

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdateStateSerializesProcesses(t *testing.T) {
	const childDir = "GH_PRLOOP_TEST_ACK_DIR"
	at := time.Unix(1, 0)
	if dir := os.Getenv(childDir); dir != "" {
		fmt.Println("ready")
		err := UpdateState(dir, func(st *State) bool {
			if st.AckNote("o/r#1") != "parent" {
				t.Error("child read stale state")
			}
			st.SetAckWithMeta("o/r#2", at, "child", time.Time{})
			return true
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	var done <-chan error
	err := UpdateState(dir, func(st *State) bool {
		st.SetAckWithMeta("o/r#1", at, "parent", time.Time{})
		done = startBlockedWriter(t, childDir+"="+dir)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	st, err := LoadState(dir)
	if err != nil || st.AckNote("o/r#1") != "parent" || st.AckNote("o/r#2") != "child" {
		t.Fatalf("concurrent update lost: %+v, %v", st, err)
	}
}

func TestSaveInboxSnapshotSerializesProcesses(t *testing.T) {
	const childDir = "GH_PRLOOP_TEST_SNAPSHOT_DIR"
	if dir := os.Getenv(childDir); dir != "" {
		fmt.Println("ready")
		if err := SaveInboxSnapshot(dir, "child", InboxSnapshot{Viewer: "child", SavedAt: time.Unix(1, 0)}); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	var done <-chan error
	err := withStateFileLock(dir, "snapshot", func() error {
		done = startBlockedWriter(t, childDir+"="+dir)
		// The child must see the parent scope even though it started saving first.
		const parent = `{"scopes":{"parent":{"viewer":"parent","savedAt":"1970-01-01T00:00:01Z","prs":{}}}}`
		return writeFileAtomic(filepath.Join(dir, snapshotFileName), []byte(parent))
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	store, err := readSnapshotStore(dir)
	if err != nil || store.Scopes["parent"].Viewer != "parent" || store.Scopes["child"].Viewer != "child" {
		t.Fatalf("concurrent snapshot update lost: %+v, %v", store, err)
	}
}

func startBlockedWriter(t *testing.T, env string) <-chan error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = []string{env, "GORACE=atexit_sleep_ms=0"}
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() || scanner.Text() != "ready" {
		cancel()
		t.Fatalf("child failed to start: %v", cmd.Wait())
	}
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, stdout)
		done <- errors.Join(err, cmd.Wait())
	}()
	select {
	case err := <-done:
		t.Fatalf("child exited while parent held lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	return done
}
