package prloop

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGitHubSnapshotSaveFailure(t *testing.T) {
	watchPattern := filepath.Join("watch", "*", "snapshot.json")
	for _, tc := range []struct {
		name            string
		command, option string
		pattern         string
		retry           bool
	}{
		{"inbox changes", "inbox", "--changes", "snapshot.json", false},
		{"watch final poll", "watch", "--count=1", watchPattern, false},
		{"watch retries", "watch", "--count=2", watchPattern, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			h, _ := githubFollowUp(root)
			h.app.sleep = func(context.Context, time.Duration) error { return nil }
			args := []string{tc.command, tc.option, "--json", "--no-acks"}
			h.followUp(t, args...)
			paths, err := filepath.Glob(filepath.Join(testGitHubDir(t, root), tc.pattern))
			if err != nil || len(paths) != 1 {
				t.Fatalf("expected one snapshot file, got %v, error %v", paths, err)
			}
			path := paths[0]
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			clock := h.app.now
			h.app.now = func() time.Time {
				// With ACKs and cache disabled, this runs after the snapshot check and load.
				// The directory prevents reloading the store under the write lock.
				h.app.now = clock
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
				return clock()
			}
			h.stdout.Reset()
			if tc.retry {
				h.app.sleep = func(context.Context, time.Duration) error {
					if h.stdout.Len() != 0 {
						t.Fatalf("failed poll emitted %q before retry", h.stdout)
					}
					return os.Remove(path)
				}
			}
			code := h.app.run(context.Background(), args)
			if tc.retry {
				if code != 0 {
					t.Fatalf("retry exit %d, stderr %q", code, h.stderr)
				}
				assertContainsAll(t, h.stderr.String(), "will retry next interval")
				assertContainsAll(t, h.stdout.String(), `"baseline":true`)
			} else if code != 1 || h.stdout.Len() != 0 {
				t.Fatalf("failed save: exit %d, stdout %q, stderr %q", code, h.stdout, h.stderr)
			}
			assertContainsAll(t, h.stderr.String(), "error: could not save inbox snapshot:", "snapshot.json")
		})
	}
}
