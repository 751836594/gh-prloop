package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	t.Setenv("GITLAB_TOKEN", "dummy")
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(context.Background(), strings.TrimPrefix(server.URL, "https://"))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.httpClient.Transport = server.Client().Transport
	return client
}

func TestNewClientHost(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", "dummy")
	for _, tt := range []struct{ host, want string }{
		{host: "", want: "https://gitlab.com"},
		{host: "gitlab.example.invalid:8443", want: "https://gitlab.example.invalid:8443"},
		{host: "[::1]:8443", want: "https://[::1]:8443"},
		{host: "https://gitlab.example.invalid"},
		{host: "synthetic-secret@gitlab.example.invalid"},
		{host: "gitlab.example.invalid/path"},
		{host: "gitlab.example.invalid?private_token=synthetic-secret"},
		{host: "gitlab.example.invalid#synthetic-secret"},
		{host: "gitlab.example.invalid:"},
	} {
		client, err := NewClient(context.Background(), tt.host)
		if tt.want == "" {
			if err == nil || strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatalf("NewClient accepted malformed host or disclosed host input: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("NewClient(%q): %v", tt.host, err)
		}
		if client.baseURL != tt.want {
			t.Errorf("base URL = %q, want %q", client.baseURL, tt.want)
		}
	}
}

func TestCurrentUser(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/v4/user" {
			t.Errorf("unexpected current user request: %s %s", r.Method, r.URL.RequestURI())
		}
		if r.Header.Get("Authorization") != "Bearer dummy" {
			t.Error("missing authorization for current user request")
		}
		fmt.Fprint(w, `{"id":9007199254740993,"username":"viewer","name":"Test Viewer"}`)
	})
	id, username, err := client.CurrentUser(context.Background())
	if err != nil || id != 9007199254740993 || username != "viewer" {
		t.Fatalf("CurrentUser = (%d, %q, %v), want (9007199254740993, viewer, nil)", id, username, err)
	}
}

func TestCurrentUserRejectsInvalidIdentity(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		status     int
	}{
		{name: "absent ID", body: `{"username":"viewer"}`},
		{name: "negative ID", body: `{"id":-1,"username":"viewer"}`},
		{name: "quoted ID", body: `{"id":"1","username":"synthetic-secret"}`},
		{name: "absent username", body: `{"id":1}`},
		{name: "blank username", body: `{"id":1,"username":" \t"}`},
		{name: "username with whitespace", body: `{"id":1,"username":"two words"}`},
		{name: "unauthorized", status: http.StatusUnauthorized, body: `{"id":1,"username":"synthetic-secret"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}
				fmt.Fprint(w, tt.body)
			})
			id, username, err := client.CurrentUser(context.Background())
			if err == nil || id != 0 || username != "" {
				t.Fatalf("CurrentUser = (%d, %q, %v), want an error without identity", id, username, err)
			}
			if strings.Contains(err.Error(), "synthetic-secret") {
				t.Errorf("CurrentUser error includes response details: %v", err)
			}
		})
	}
}

func TestGitLabQuery(t *testing.T) {
	const query = `query Project($path: ID!) { project(fullPath: $path) { name } }`
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RequestURI() != "/api/graphql" {
			t.Errorf("unexpected GraphQL request: %s %s", r.Method, r.URL.RequestURI())
		}
		if r.Header.Get("Authorization") != "Bearer dummy" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("missing GraphQL request headers")
		}
		var payload graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode GraphQL request: %v", err)
		}
		if payload.Query != query || payload.Variables["path"] != "group/project" {
			t.Errorf("unexpected GraphQL payload: %+v", payload)
		}
		fmt.Fprint(w, `{"data":{"project":{"name":"Example"}}}`)
	})
	var result struct{ Project struct{ Name string } }
	if err := client.query(context.Background(), query, map[string]any{"path": "group/project"}, &result); err != nil {
		t.Fatal(err)
	}
	if result.Project.Name != "Example" {
		t.Errorf("project name = %q, want Example", result.Project.Name)
	}
}

func TestGitLabQueryErrors(t *testing.T) {
	tests := []struct {
		name, body, want string
		complexity       bool
	}{
		{name: "partial data", body: `{"data":{"name":"partial"},"errors":[{"message":"synthetic-secret"}]}`, want: "returned errors"},
		{name: "null data", body: `{"data": null}`, want: "returned no data"},
		{name: "missing data", body: `{}`, want: "returned no data"},
		{name: "invalid envelope", body: `synthetic-secret`, want: "decode GitLab GraphQL response"},
		{name: "invalid data type", body: `{"data":{"name":{"synthetic-secret":true}}}`, want: "decode GitLab GraphQL data"},
		{name: "complexity", body: `{"errors":[{"message":"Query has complexity of 301, which exceeds max complexity of 300. synthetic-secret"}]}`,
			want: "complexity limit", complexity: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, tt.body) })
			var result struct{ Name string }
			err := client.query(context.Background(), `{ project { name } }`, nil, &result)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("query error = %v, want %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "synthetic-secret") || errors.Is(err, errQueryComplexity) != tt.complexity {
				t.Errorf("query mishandled server error: %v", err)
			}
			if result.Name != "" {
				t.Errorf("query returned incomplete data: %+v", result)
			}
		})
	}
}

func TestGitLabGetErrors(t *testing.T) {
	for _, tt := range []struct {
		name, body, want string
		status           int
	}{
		{name: "HTTP status", status: http.StatusUnauthorized, body: `{"message":"synthetic-secret"}`, want: "HTTP 401"},
		{name: "invalid JSON", status: http.StatusOK, body: `synthetic-secret`, want: "decode GitLab merge request diff"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			})
			_, err := client.FetchMRDiff(context.Background(), MRRef{Project: "group/project", IID: 1})
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatalf("get error = %v, want %q without server body", err, tt.want)
			}
		})
	}
}

func TestGitLabResponseSizeLimit(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `[]`)
		chunk := strings.Repeat(" ", 64<<10)
		for remaining := maxResponseBytes; remaining > 0; remaining -= len(chunk) {
			if _, err := fmt.Fprint(w, chunk); err != nil {
				return
			}
		}
	})
	_, _, err := client.request(context.Background(), http.MethodGet, "/api/v4/projects/group%2Fproject", nil)
	if err == nil || !strings.Contains(err.Error(), "response exceeds") {
		t.Fatalf("get error = %v, want response size limit error", err)
	}
}

func TestGitLabRejectsRedirects(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("GitLab client followed a redirect to a different host")
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(other.Close)
	for _, tt := range []struct{ name, location, want string }{
		{name: "cross-host", location: other.URL + "/redirected?token=synthetic-secret", want: "HTTP 302"},
		{name: "same host", location: "/redirected?token=synthetic-secret", want: "HTTP 302"},
		{name: "malformed Location", location: "https://%zz/?token=synthetic-secret", want: "send GitLab API request"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v4/projects/group/project" {
					t.Error("GitLab client followed a same-host redirect")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Location", tt.location)
				w.WriteHeader(http.StatusFound)
			})
			_, _, err := client.request(context.Background(), http.MethodGet, "/api/v4/projects/group%2Fproject", nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatalf("get error = %v, want %q without redirect details", err, tt.want)
			}
		})
	}
}

func TestGitLabCancelsResponseRead(t *testing.T) {
	started := make(chan struct{})
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := client.request(ctx, http.MethodGet, "/api/v4/projects/group%2Fproject", nil)
		done <- err
	}()
	select {
	case <-started:
		cancel()
	case <-ctx.Done():
		t.Fatal("local GitLab server did not start a response")
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("get error = %v, want context cancellation", err)
	}
}
