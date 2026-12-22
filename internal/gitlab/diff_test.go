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
