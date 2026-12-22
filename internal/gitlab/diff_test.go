package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUnifiedDiffCompletesFileHeaders(t *testing.T) {
	const hunk = "@@ -1 +1 @@\n--- old text\n+++ new text\n"
	tests := []struct {
		name string
		diff Diff
		want string
	}{
		{
			name: "headerless hunk",
			diff: Diff{OldPath: "src/my file.go", NewPath: "src/my file.go", Patch: strings.TrimSuffix(hunk, "\n")},
			want: "diff --git a/src/my file.go b/src/my file.go\n--- a/src/my file.go\n+++ b/src/my file.go\n" + hunk,
		},
		{
			name: "file headers only",
			diff: Diff{OldPath: "main.go", NewPath: "main.go", Patch: "--- a/main.go\n+++ b/main.go\n" + hunk},
			want: "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n" + hunk,
		},
		{
			name: "complete patch",
			diff: Diff{OldPath: "main.go", NewPath: "main.go", Patch: "diff --git a/main.go b/main.go\nindex 123..456 100644\n--- a/main.go\n+++ b/main.go\n" + hunk},
			want: "diff --git a/main.go b/main.go\nindex 123..456 100644\n--- a/main.go\n+++ b/main.go\n" + hunk,
		},
		{
			name: "complete patch without separate paths",
			diff: Diff{Patch: "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n" + hunk},
			want: "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n" + hunk,
		},
		{
			name: "old header with git header and metadata",
			diff: Diff{OldPath: "main.go", NewPath: "main.go", Patch: "diff --git a/main.go b/main.go\nindex 123..456 100644\n--- a/main.go\n" + hunk},
			want: "diff --git a/main.go b/main.go\nindex 123..456 100644\n--- a/main.go\n+++ b/main.go\n" + hunk,
		},
		{
			name: "new file with only destination header",
			diff: Diff{NewPath: "new.txt", NewFile: true, Patch: "new file mode 100644\n+++ b/new.txt\n@@ -0,0 +1 @@\n+added\n"},
			want: "diff --git a/new.txt b/new.txt\nnew file mode 100644\n--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1 @@\n+added\n",
		},
		{
			name: "deleted file",
			diff: Diff{OldPath: "gone.txt", DeletedFile: true, Patch: "@@ -1 +0,0 @@\n-deleted\n"},
			want: "diff --git a/gone.txt b/gone.txt\n--- a/gone.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-deleted\n",
		},
		{
			name: "complete rename patch with ambiguous Git header",
			diff: Diff{
				OldPath: "src b/old.txt", NewPath: "src/new name.txt", RenamedFile: true,
				Patch: "diff --git a/src b/old.txt b/src/new name.txt\n--- a/src b/old.txt\t\n+++ b/src/new name.txt\t\n" + hunk,
			},
			want: "diff --git \"a/src b/old.txt\" b/src/new name.txt\n--- a/src b/old.txt\t\n+++ b/src/new name.txt\t\n" + hunk,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, warnings := UnifiedDiff([]Diff{tt.diff})
			if got != tt.want || len(warnings) != 0 {
				t.Fatalf("UnifiedDiff() = %q, %v; want %q and no warnings", got, warnings, tt.want)
			}
		})
	}
}

func TestUnifiedDiffMetadataAndWarnings(t *testing.T) {
	diffs := []Diff{
		{OldPath: "old.txt", NewPath: "new.txt", RenamedFile: true},
		{NewPath: "hidden.go", Collapsed: true},
		{NewPath: "icon.png", Patch: "Binary files a/icon.png and b/icon.png differ\n"},
		{OldPath: "large.bin", DeletedFile: true, TooLarge: true},
		{NewPath: "empty-new", NewFile: true, BMode: "100644"},
		{OldPath: "empty-deleted", DeletedFile: true, AMode: "100644"},
		{NewPath: "script.sh", AMode: "100644", BMode: "100755"},
		{NewPath: "opaque.bin", Patch: "\n"},
		{NewPath: "partial.txt", Patch: "--- a/partial.txt"},
	}
	want := "diff --git a/old.txt b/new.txt\nrename from old.txt\nrename to new.txt\n" +
		"diff --git a/icon.png b/icon.png\nBinary files a/icon.png and b/icon.png differ\n" +
		"diff --git a/empty-new b/empty-new\nnew file mode 100644\n" +
		"diff --git a/empty-deleted b/empty-deleted\ndeleted file mode 100644\n" +
		"diff --git a/script.sh b/script.sh\nold mode 100644\nnew mode 100755\n" +
		"diff --git a/opaque.bin b/opaque.bin\n" +
		"diff --git a/partial.txt b/partial.txt\n--- a/partial.txt\n+++ b/partial.txt\n"
	wantWarnings := []string{
		`GitLab omitted the diff for "hidden.go" (collapsed)`,
		`GitLab omitted the diff for "large.bin" (too large)`,
	}
	got, warnings := UnifiedDiff(diffs)
	if got != want || !slices.Equal(warnings, wantWarnings) {
		t.Fatalf("UnifiedDiff() = %q, %v; want %q, %v", got, warnings, want, wantWarnings)
	}
}

func TestFetchMRDiffPaginates(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("pagination requested the server named in the Link header")
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(other.Close)
	pages := []struct{ next, link, body string }{
		{
			next: "2",
			body: `[{"old_path":"new.txt","new_path":"new.txt","b_mode":"100644","new_file":true,"generated_file":true,"diff":"@@ -0,0 +1 @@\n+added"}]`,
		},
		{
			link: `<?page=1>; rel="prev", <` + other.URL + `/elsewhere?unidiff=false&page=3>; rel="next"`,
			body: `[{"old_path":"old.txt","new_path":"renamed.txt","a_mode":"100644","b_mode":"100755","renamed_file":true,"collapsed":true}]`,
		},
		{
			link: `<?page=2>; rel="prev"`,
			body: `[{"old_path":"deleted.txt","new_path":"deleted.txt","a_mode":"100644","deleted_file":true,"too_large":true}]`,
		},
	}
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		const path = "/api/v4/projects/group%2Fsubgroup%2Fproject/merge_requests/123/diffs"
		query := r.URL.Query()
		if r.Header.Get("Authorization") != "Bearer dummy" || r.Header.Get("Accept") != "application/json" {
			t.Error("missing REST request headers")
		}
		if r.Method != http.MethodGet || r.URL.EscapedPath() != path ||
			query.Get("unidiff") != "true" || query.Get("per_page") != strconv.Itoa(mrDiffPageSize) {
			t.Errorf("unexpected diff request: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		page, err := strconv.Atoi(query.Get("page"))
		if err != nil || page < 1 || page > len(pages) {
			t.Errorf("unexpected page %q", query.Get("page"))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		p := pages[page-1]
		w.Header().Set("X-Next-Page", p.next)
		w.Header().Set("Link", p.link)
		fmt.Fprint(w, p.body)
	})
	t.Setenv("GITLAB_TOKEN", "different-dummy")
	got, err := client.FetchMRDiff(context.Background(), MRRef{Project: "group/subgroup/project", IID: 123})
	want := []Diff{
		{OldPath: "new.txt", NewPath: "new.txt", BMode: "100644", NewFile: true, GeneratedFile: true, Patch: "@@ -0,0 +1 @@\n+added"},
		{OldPath: "old.txt", NewPath: "renamed.txt", AMode: "100644", BMode: "100755", RenamedFile: true, Collapsed: true},
		{OldPath: "deleted.txt", NewPath: "deleted.txt", AMode: "100644", DeletedFile: true, TooLarge: true},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("FetchMRDiff() = %+v, %v, want %+v", got, err, want)
	}
}

func TestFetchMRDiffRejectsInvalidReference(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("invalid reference made an API request")
		w.WriteHeader(http.StatusBadRequest)
	})
	for _, ref := range []MRRef{{Project: "group/../project", IID: 12}, {Project: "group/project", IID: 0}} {
		if got, err := client.FetchMRDiff(context.Background(), ref); got != nil || err == nil {
			t.Fatalf("FetchMRDiff(%+v) = %+v, %v, want an error", ref, got, err)
		}
	}
}

func TestFetchMRDiffRejectsInvalidPagination(t *testing.T) {
	const sensitive = "synthetic-secret"
	tests := []struct{ name, next, link string }{
		{name: "repeated page", next: "1"},
		{name: "skipped page", next: "3"},
		{name: "invalid page", next: sensitive},
		{name: "link without page", link: `<?private_token=` + sensitive + `>; rel="next"`},
		{name: "malformed link", link: `<https://%zz/?page=2&private_token=` + sensitive + `>; rel="next"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("page") != "1" {
					t.Error("invalid pagination triggered another API request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("X-Next-Page", tt.next)
				w.Header().Set("Link", tt.link)
				fmt.Fprint(w, `[{"diff":"partial"}]`)
			})
			got, err := client.FetchMRDiff(context.Background(), MRRef{Project: "group/project", IID: 12})
			if got != nil || err == nil || !strings.Contains(err.Error(), "pagination") {
				t.Fatalf("FetchMRDiff() returned %d files, %v, want a pagination error", len(got), err)
			}
			if strings.Contains(err.Error(), sensitive) {
				t.Fatal("FetchMRDiff error exposed sensitive pagination input")
			}
		})
	}
}

func TestFetchMRDiffLaterPageError(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "1" {
			w.Header().Set("X-Next-Page", "2")
			fmt.Fprint(w, `[{"diff":"partial"}]`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	got, err := client.FetchMRDiff(context.Background(), MRRef{Project: "group/project", IID: 12})
	if got != nil || err == nil || !strings.Contains(err.Error(), "page 2") || !strings.Contains(err.Error(), "503") {
		t.Fatalf("FetchMRDiff() = %+v, %v, want a page 2 HTTP 503 error", got, err)
	}
}

func TestFetchMRDiffPageLimit(t *testing.T) {
	var requests atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		page := int(requests.Add(1))
		if page <= maxMRDiffPages {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		}
		fmt.Fprint(w, `[]`)
	})
	got, err := client.FetchMRDiff(context.Background(), MRRef{Project: "group/project", IID: 12})
	if got != nil || err == nil || !strings.Contains(err.Error(), "page limit") {
		t.Fatalf("FetchMRDiff() = %+v, %v, want a page limit error", got, err)
	}
	if count := int(requests.Load()); count != maxMRDiffPages {
		t.Fatalf("requests = %d, want %d", count, maxMRDiffPages)
	}
}

func TestFetchMRDiffByteLimit(t *testing.T) {
	const chunkSize = 1 << 20
	body := `[{"diff":"` + strings.Repeat("x", chunkSize) + `"}]`
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		page, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil || page < 1 {
			t.Error("invalid diff page request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if page <= maxResponseBytes/chunkSize {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		}
		fmt.Fprint(w, body)
	})
	got, err := client.FetchMRDiff(context.Background(), MRRef{Project: "group/project", IID: 12})
	if got != nil || err == nil || !strings.Contains(err.Error(), fmt.Sprintf("exceeds %d bytes", maxResponseBytes)) {
		t.Fatalf("FetchMRDiff() returned %d files, %v, want an aggregate byte limit error", len(got), err)
	}
}
