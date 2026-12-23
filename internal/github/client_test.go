package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientHost(t *testing.T) {
	if got := NewClient("tok").Host(); got != "github.com" {
		t.Fatalf("default Host() = %q, want github.com", got)
	}
	for _, tc := range []struct{ endpoint, want string }{
		{"https://API.GITHUB.COM:443/graphql", "github.com"},
		{"https://api.github.com:8443/graphql", "api.github.com:8443"},
		{"http://127.0.0.1:40111/graphql", "127.0.0.1:40111"},
		{"http://127.0.0.1:40112/graphql", "127.0.0.1:40112"},
		{"http://[::1]:40111/graphql", "[::1]:40111"},
		{"http://localhost:80/graphql", "localhost"},
		{"https://[::1/graphql", ""},
	} {
		client := NewClientWithEndpoints("tok", tc.endpoint, defaultRESTBase, nil)
		if got := client.Host(); got != tc.want {
			t.Errorf("Host() for %q = %q, want %q", tc.endpoint, got, tc.want)
		}
	}
}

func TestClientGraphQL(t *testing.T) {
	t.Run("decodes valid response and sends bearer token", func(t *testing.T) {
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`{"data":{"viewer":{"login":"junwen-lu"}}}`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("test-tok", srv.URL, srv.URL, srv.Client())
		var dst struct {
			Viewer struct{ Login string } `json:"viewer"`
		}
		if err := c.DoGraphQL(context.Background(), "{ viewer { login } }", nil, &dst); err != nil {
			t.Fatalf("DoGraphQL error: %v", err)
		}
		if gotAuth != "Bearer test-tok" {
			t.Fatalf("Authorization = %q, want Bearer test-tok", gotAuth)
		}
		if dst.Viewer.Login != "junwen-lu" {
			t.Fatalf("login = %q", dst.Viewer.Login)
		}
	})

	t.Run("returns GraphQL error messages", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"errors":[{"message":"bad query"}]}`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		err := c.DoGraphQL(context.Background(), "{ bad }", nil, nil)
		if err == nil || !strings.Contains(err.Error(), "bad query") {
			t.Fatalf("expected GraphQL error, got %v", err)
		}
	})

	t.Run("truncates oversized HTTP error bodies", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, strings.Repeat("<html>err</html>", 200), http.StatusBadGateway)
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		err := c.DoGraphQL(context.Background(), "{ viewer { login } }", nil, nil)
		if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
			t.Fatalf("expected HTTP 502 error, got %v", err)
		}
		if len(err.Error()) > maxErrorBodyBytes+64 {
			t.Fatalf("error message not truncated: len=%d", len(err.Error()))
		}
	})

	t.Run("returns decode error on invalid JSON", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`not-json`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		err := c.DoGraphQL(context.Background(), "{ viewer { login } }", nil, nil)
		if err == nil || !strings.Contains(err.Error(), "decode GraphQL response") {
			t.Fatalf("expected decode error, got %v", err)
		}
	})
}

func TestFetchJobLogStripsAuthOnCrossHostRedirect(t *testing.T) {
	var blobAuth string
	blobSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		blobAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte("2026-12-20T01:00:00Z --- FAIL: TestFoo\n"))
	}))
	defer blobSrv.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-tok" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, blobSrv.URL+"/logs.txt", http.StatusFound)
	}))
	defer apiSrv.Close()

	// Use defaultHTTPClient (which implements cross-host Authorization stripping).
	c := NewClientWithEndpoints("secret-tok", apiSrv.URL, apiSrv.URL, nil)
	logText, err := c.FetchJobLog(context.Background(), "owner", "repo", 999)
	if err != nil {
		t.Fatalf("FetchJobLog error: %v", err)
	}
	if !strings.Contains(logText, "TestFoo") {
		t.Fatalf("unexpected log: %q", logText)
	}
	if blobAuth != "" {
		t.Fatalf("expected Authorization header stripped on cross-host redirect, got %q", blobAuth)
	}
}

func TestFetchPRDiffAndExtractJobID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/vnd.github.v3.diff" {
			http.Error(w, "wrong accept", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte("diff --git a/a.go b/a.go\n+hello\n"))
	}))
	defer srv.Close()

	c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
	diff, err := c.FetchPRDiff(context.Background(), "owner", "repo", 12)
	if err != nil || !strings.Contains(diff, "+hello") {
		t.Fatalf("FetchPRDiff = %q, err=%v", diff, err)
	}

	if got := extractJobID("https://github.com/o/r/actions/runs/50514802041/job/155958110005"); got != 155958110005 {
		t.Fatalf("extractJobID = %d, want 155958110005", got)
	}
	if got := extractJobID("https://app.codecov.io/gh/o/r/pull/1"); got != 0 {
		t.Fatalf("extractJobID non-actions = %d, want 0", got)
	}

	// Verify NewClient default construction and error status path on GET.
	defaultClient := NewClient("tok")
	if defaultClient.graphqlURL != defaultGraphQLURL || defaultClient.restBase != defaultRESTBase {
		t.Fatalf("unexpected default endpoints: %+v", defaultClient)
	}

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "log expired", http.StatusGone)
	}))
	defer errSrv.Close()
	cErr := NewClientWithEndpoints("tok", errSrv.URL, errSrv.URL, errSrv.Client())
	if _, err := cErr.FetchJobLog(context.Background(), "o", "r", 1); err == nil || !strings.Contains(err.Error(), "HTTP 410") {
		t.Fatalf("expected HTTP 410 error, got %v", err)
	}
}

func TestRerunJob(t *testing.T) {
	t.Run("triggers rerun via POST with bearer auth", func(t *testing.T) {
		var gotMethod, gotPath, gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("secret-tok", srv.URL, srv.URL, srv.Client())
		if err := c.RerunJob(context.Background(), "owner", "repo", 12345); err != nil {
			t.Fatalf("RerunJob error: %v", err)
		}
		if gotMethod != http.MethodPost || gotPath != "/repos/owner/repo/actions/jobs/12345/rerun" || gotAuth != "Bearer secret-tok" {
			t.Fatalf("unexpected request: method=%q path=%q auth=%q", gotMethod, gotPath, gotAuth)
		}
	})

	t.Run("returns typed HTTPError on 403 with JSON message", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"Must have admin rights to Repository."}`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		err := c.RerunJob(context.Background(), "ext", "repo", 42)
		var httpErr *HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 HTTPError, got %v", err)
		}
		if httpErr.Message != "Must have admin rights to Repository." {
			t.Fatalf("unexpected message: %q", httpErr.Message)
		}
	})

	t.Run("falls back to raw body and rejects non-positive job ID", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "run too old", http.StatusUnprocessableEntity)
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		err := c.RerunJob(context.Background(), "o", "r", 99)
		var httpErr *HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(httpErr.Error(), "run too old") {
			t.Fatalf("expected 422 HTTPError, got %v", err)
		}
		if err := c.RerunJob(context.Background(), "o", "r", 0); err == nil {
			t.Fatal("expected error for zero job ID")
		}
	})
}
