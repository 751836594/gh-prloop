//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || windows

package config

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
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
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestUpdateStateSerializesProcesses$")
	cmd.Env = []string{childDir + "=" + dir, "GORACE=atexit_sleep_ms=0"}
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	err = UpdateState(dir, func(st *State) bool {
		st.SetAckWithMeta("o/r#1", at, "parent", time.Time{})
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(stdout)
		if !scanner.Scan() || scanner.Text() != "ready" {
			t.Fatalf("child failed to start: %v", cmd.Wait())
		}
		go func() { done <- cmd.Wait() }()
		// The child has started but cannot finish until this update commits.
		select {
		case err := <-done:
			t.Fatalf("child exited while parent held lock: %v", err)
		case <-time.After(200 * time.Millisecond):
		}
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
