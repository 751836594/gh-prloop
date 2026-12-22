package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/751836594/gh-prloop/internal/review"
)

func TestHeadPipelineFork(t *testing.T) {
	const webPath = "/fork/project/-/pipelines/9007199254740993"
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		const apiPath = "/api/v4/projects/group%2Fsubgroup%2Fproject/merge_requests/123"
		if r.Method != http.MethodGet || r.URL.EscapedPath() != apiPath {
			t.Errorf("unexpected merge request call: %s %s", r.Method, r.URL.RequestURI())
		}
		fmt.Fprintf(w, `{"sha":"head","project_id":10,"source_project_id":92,"head_pipeline":{
			"id":9007199254740993,"project_id":92,"sha":"head","status":"failed","web_url":%q
		}}`, "https://"+r.Host+webPath)
	})
	got, err := client.HeadPipeline(context.Background(), MRRef{Project: "group/subgroup/project", IID: 123})
	want := Pipeline{ID: 9007199254740993, ProjectID: 92, SHA: "head", Status: "failed", WebURL: client.baseURL + webPath}
	if err != nil || got != want {
		t.Fatalf("HeadPipeline() = %+v, %v, want %+v", got, err, want)
	}
}

func TestHeadPipelineStates(t *testing.T) {
	for _, tt := range []struct {
		name, body, wantErr string
		want                Pipeline
	}{
		{name: "no pipeline", body: `{"sha":"head","head_pipeline":null}`},
		{
			name: "successful pipeline",
			body: `{"sha":"head","head_pipeline":{"id":1,"project_id":2,"sha":"head","status":"success"}}`,
			want: Pipeline{ID: 1, ProjectID: 2, SHA: "head", Status: "success"},
		},
		{
			name: "raw status and foreign URL",
			body: `{"sha":"head","head_pipeline":{"id":1,"project_id":2,"sha":"head","status":"RuNnInG","web_url":"https://other.example.invalid/pipeline"}}`,
			want: Pipeline{ID: 1, ProjectID: 2, SHA: "head", Status: "RuNnInG"},
		},
		{
			name:    "stale pipeline",
			body:    `{"sha":"head","head_pipeline":{"id":1,"project_id":2,"sha":"synthetic-secret","status":"failed"}}`,
			wantErr: "SHA does not match",
		},
		{
			name:    "missing SHA",
			body:    `{"head_pipeline":{"id":1,"project_id":2,"status":"failed"}}`,
			wantErr: "SHA does not match",
		},
		{
			name:    "missing pipeline project",
			body:    `{"sha":"head","head_pipeline":{"id":1,"sha":"head","status":"failed"}}`,
			wantErr: "incomplete GitLab head pipeline",
		},
		{name: "malformed response", body: `synthetic-secret`, wantErr: "decode GitLab merge request head pipeline"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, tt.body)
			})
			got, err := client.HeadPipeline(context.Background(), MRRef{Project: "group/project", IID: 1})
			checkCIError(t, err, tt.wantErr)
			if got != tt.want {
				t.Fatalf("HeadPipeline() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestFailedJobs(t *testing.T) {
	const jobPath = "/fork/project/-/jobs/303"
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		const apiPath = "/api/v4/projects/92/pipelines/9007199254740993/jobs"
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != apiPath || q.Get("scope[]") != "failed" ||
			q.Get("per_page") != "100" || q.Get("include_retried") != "false" {
			t.Errorf("unexpected jobs request: %s %s", r.Method, r.URL.RequestURI())
		}
		switch q.Get("page") {
		case "1":
			w.Header().Set("X-Next-Page", "2")
			fmt.Fprintf(w, `[
				{"id":303,"name":"test: linux","web_url":%q},
				{"id":302,"name":"optional lint","allow_failure":true}
			]`, "https://"+r.Host+jobPath)
		case "2":
			w.Header().Set("Link", `</different/path?page=3>; rel="next"`)
			fmt.Fprint(w, `[
				{"id":301,"name":"test: linux","retried":true},
				{"id":300,"name":"test: windows","web_url":"https://other.example.invalid/jobs/300"}
			]`)
		case "3":
			fmt.Fprintf(w, `[{"id":299,"web_url":%q}]`, "https://user:synthetic-secret@"+r.Host+"/jobs/299")
		default:
			t.Error("unexpected jobs page")
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	got, err := client.FailedJobs(context.Background(), Pipeline{ID: 9007199254740993, ProjectID: 92})
	want := []review.Check{
		{Name: "test: linux", JobID: 303, Status: "FAILURE", Conclusion: "FAILURE", DetailsURL: client.baseURL + jobPath},
		{Name: "test: windows", JobID: 300, Status: "FAILURE", Conclusion: "FAILURE"},
		{Name: "job 299", JobID: 299, Status: "FAILURE", Conclusion: "FAILURE"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("FailedJobs() = %+v, %v, want %+v", got, err, want)
	}
}

func TestFailedJobsEmptyAndInvalidPages(t *testing.T) {
	for _, tt := range []struct{ name, first, next, second, wantErr string }{
		{name: "empty", first: `[]`},
		{name: "only optional jobs", first: `[{"id":1,"allow_failure":true}]`},
		{name: "bad pagination", first: `[{"id":1}]`, next: "synthetic-secret", wantErr: "invalid GitLab pipeline jobs pagination"},
		{name: "malformed later page", first: `[{"id":1}]`, next: "2", second: `synthetic-secret`, wantErr: "decode GitLab pipeline jobs page 2"},
		{name: "missing job ID", first: `[{"name":"build"}]`, wantErr: "missing GitLab job ID"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch page := r.URL.Query().Get("page"); {
				case page == "1":
					w.Header().Set("X-Next-Page", tt.next)
					fmt.Fprint(w, tt.first)
				case page == "2" && tt.second != "":
					fmt.Fprint(w, tt.second)
				default:
					t.Error("unexpected jobs page")
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			got, err := client.FailedJobs(context.Background(), Pipeline{ID: 1, ProjectID: 2})
			checkCIError(t, err, tt.wantErr)
			if got != nil {
				t.Fatalf("FailedJobs() = %+v, want no jobs", got)
			}
		})
	}
}

func TestFetchJobTrace(t *testing.T) {
	const limit = 4 << 20
	for _, tt := range []struct{ name, body, wantErr string }{
		{name: "plain text", body: "build started\nerror: compilation failed\n"},
		{name: "at limit", body: strings.Repeat("x", limit)},
		{name: "over limit", body: strings.Repeat("x", limit) + "x", wantErr: "response exceeds 4194304 bytes"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				const apiPath = "/api/v4/projects/92/jobs/303/trace"
				if r.Method != http.MethodGet || r.URL.RequestURI() != apiPath {
					t.Errorf("unexpected trace request: %s %s", r.Method, r.URL.RequestURI())
				}
				if r.Header.Get("Accept") != "text/plain" || r.Header.Get("Authorization") != "Bearer dummy" {
					t.Error("unexpected job trace request headers")
				}
				w.Header().Set("Content-Type", "text/plain")
				fmt.Fprint(w, tt.body)
			})
			got, err := client.FetchJobTrace(context.Background(), 92, 303)
			checkCIError(t, err, tt.wantErr)
			want := tt.body
			if tt.wantErr != "" {
				want = ""
			}
			if got != want {
				t.Fatalf("FetchJobTrace() returned %d bytes, want the %d-byte trace", len(got), len(want))
			}
		})
	}
}

func TestFetchJobTraceErrors(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v4/projects/92/jobs/303/trace" {
					t.Error("job trace followed a redirect")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Location", "/redirected?token=synthetic-secret")
				w.WriteHeader(status)
				fmt.Fprint(w, "synthetic-secret")
			})
			got, err := client.FetchJobTrace(context.Background(), 92, 303)
			checkCIError(t, err, fmt.Sprintf("HTTP %d", status))
			if got != "" {
				t.Fatalf("FetchJobTrace() returned %d bytes, want an empty trace", len(got))
			}
		})
	}
}

func TestGitLabCIRejectsInvalidReferences(t *testing.T) {
	client := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("invalid input made an API request")
		w.WriteHeader(http.StatusBadRequest)
	})
	ctx := context.Background()
	if got, err := client.HeadPipeline(ctx, MRRef{Project: "group/../project", IID: 1}); got != (Pipeline{}) || err == nil {
		t.Fatalf("HeadPipeline() = %+v, %v, want an invalid-reference error", got, err)
	}
	if got, err := client.FailedJobs(ctx, Pipeline{ID: 1}); got != nil || err == nil {
		t.Fatalf("FailedJobs() = %+v, %v, want an invalid-identity error", got, err)
	}
	if got, err := client.FetchJobTrace(ctx, 2, 0); got != "" || err == nil {
		t.Fatalf("FetchJobTrace() = %q, %v, want an invalid-identity error", got, err)
	}
}

func checkCIError(t *testing.T, err error, want string) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), "synthetic-secret") {
		t.Fatal("CI error included sensitive input")
	}
	if want == "" {
		if err != nil {
			t.Fatalf("unexpected CI error: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("CI error = %v, want %q", err, want)
	}
}
