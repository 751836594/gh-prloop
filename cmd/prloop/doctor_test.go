package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/github"
)

func TestDoctorHealthyAndJSON(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"lang":"zh","cacheTTL":"60s","ignoreRepos":["org/noisy"]}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	st := config.State{}
	st.SetAckWithMetaEntry("org/app#1", now, config.AckMeta{
		Note:            "flake",
		CIHeadSHA:       "deadbeef",
		CIFailingChecks: []string{"test"},
	})
	if err := config.SaveState(testGitHubDir(t, dir), st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	svc := &fakeService{
		viewer: "octocat",
		health: github.APIHealth{
			Viewer:  "octocat",
			GraphQL: github.RateLimitBucket{Limit: 5000, Remaining: 4820, ResetAt: now.Add(42 * time.Minute)},
			REST:    &github.RateLimitBucket{Limit: 5000, Remaining: 4990, ResetAt: now.Add(55 * time.Minute)},
		},
	}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }

	// ZH text output.
	if code := h.app.run(context.Background(), []string{"doctor", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatalf("doctor zh code=%d err=%q", code, h.stderr.String())
	}
	out := h.stdout.String()
	for _, want := range []string{"gh-prloop doctor", "@octocat", "Token 来源: GH_TOKEN", "GraphQL 配额: 剩余 4,820 / 5,000", "REST 配额: 剩余 4,990 / 5,000", "生效静默 1 项（含 1 项 CI 静默）"} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor zh missing %q:\n%s", want, out)
		}
	}

	// JSON output never leaks tokens and marks healthy=true.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"doctor", "--json"}); code != 0 {
		t.Fatalf("doctor json code=%d", code)
	}
	var rep doctorReport
	if err := json.Unmarshal(h.stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v\n%s", err, h.stdout.String())
	}
	if !rep.Healthy || rep.Viewer != "octocat" || rep.AuthSource != "GH_TOKEN" || rep.APIHealth == nil || rep.APIHealth.REST == nil {
		t.Fatalf("unexpected doctor report: %+v", rep)
	}
	if strings.Contains(h.stdout.String(), `"platform":`) {
		t.Fatalf("GitHub doctor JSON changed shape: %s", h.stdout)
	}
}

func TestDoctorGitHubIgnoresInactiveGitLabHost(t *testing.T) {
	dir := t.TempDir()
	writeStateTestFile(t, filepath.Join(dir, "config.json"), `{"defaultPlatform":"gitlab","gitlabHost":"https://lab.test"}`)
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	rep := runDoctorJSON(t, h, 0, "--platform", "github")
	if !rep.Healthy || rep.Viewer != "me" || rep.Platform != "" {
		t.Fatalf("unrelated GitLab settings affected GitHub: %+v", rep)
	}
}

func TestDoctorGitHubChecksOnlyCurrentAccount(t *testing.T) {
	dir := t.TempDir()
	account := testGitHubDir(t, dir)
	other := filepath.Join(filepath.Dir(account), "43")
	const state, cache, snapshot = `{}`, `{"entries":{}}`, `{"scopes":{}}`
	writeStateTestFile(t, filepath.Join(account, "state.json"), state)
	writeStateTestFile(t, filepath.Join(account, "inbox-cache.json"), cache)
	writeStateTestFile(t, filepath.Join(account, "snapshot.json"), snapshot)
	writeStateTestFile(t, filepath.Join(account, "watch", "scope", "snapshot.json"), snapshot)
	writeStateTestFile(t, filepath.Join(dir, "snapshot.json"), `{invalid`)
	writeStateTestFile(t, filepath.Join(other, "inbox-cache.json"), `{invalid`)
	writeStateTestFile(t, filepath.Join(other, "watch", "scope", "snapshot.json"), `{invalid`)

	h, _ := githubFollowUp(dir)
	rep := runDoctorJSON(t, h, 0, "--platform", "github")
	var names []string
	for _, check := range rep.Checks {
		names = append(names, check.Name)
	}
	wantNames := []string{"cli", "auth", "github_api", "graphql_rate_limit", "config",
		"state", "inbox_cache", "snapshot", "watch_snapshots"}
	if !rep.Healthy || !slices.Equal(names, wantNames) {
		t.Fatalf("healthy = %t, checks = %v, want healthy with %v", rep.Healthy, names, wantNames)
	}
	totalBytes := len(state) + len(cache) + len(snapshot)
	wantFiles := []doctorCheck{
		{Name: "state", Status: doctorOK, Summary: fmt.Sprintf("Local state OK: 0 active ack(s) · local files %d B", totalBytes)},
		{Name: "inbox_cache", Status: doctorOK, Summary: "inbox-cache.json readable"},
		{Name: "snapshot", Status: doctorOK, Summary: "snapshot.json readable"},
		{Name: "watch_snapshots", Status: doctorOK, Summary: "Watch snapshots readable (1)"},
	}
	if got := rep.Checks[5:]; !slices.Equal(got, wantFiles) {
		t.Fatalf("local checks = %+v, want %+v", got, wantFiles)
	}
}

func TestDoctorGitHubStateErrors(t *testing.T) {
	const secret = "synthetic-private-state-value"
	for _, tc := range []struct {
		name, path, data string
	}{
		{"state", "state.json", `{"acks":{"org/app#1":"` + secret + `"}}`},
		{"inbox_cache", "inbox-cache.json", `{"entries":{"scope":{"fetchedAt":"` + secret + `"}}}`},
		{"snapshot", "snapshot.json", `{"scopes":{"scope":{"savedAt":"` + secret + `"}}}`},
		{"watch_snapshots", "watch/scope/snapshot.json", `{"scopes":{"scope":{"savedAt":"` + secret + `"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h, _ := githubFollowUp(dir)
			writeStateTestFile(t, filepath.Join(testGitHubDir(t, dir), tc.path), tc.data)
			rep := runDoctorJSON(t, h, 1, "--platform", "github")
			if rep.Healthy || doctorStatusFor(t, rep, tc.name) != doctorError {
				t.Fatalf("expected a state check failure for %s", tc.path)
			}
			if strings.Contains(h.stdout.String()+h.stderr.String(), secret) {
				t.Fatal("doctor disclosed file contents")
			}
		})
	}
}

func TestDoctorGitHubRejectsStateSymlinks(t *testing.T) {
	const targetName = "synthetic-private-link-target"
	for _, tc := range []struct {
		name, link, targetFile string
	}{
		{"inbox_cache", "inbox-cache.json", ""},
		{"snapshot", "snapshot.json", ""},
		{"watch_snapshots", "watch", "scope/snapshot.json"},
		{"watch_snapshots", "watch/scope", "snapshot.json"},
		{"watch_snapshots", "watch/scope/snapshot.json", ""},
	} {
		t.Run(tc.link, func(t *testing.T) {
			dir := t.TempDir()
			h, _ := githubFollowUp(dir)
			link := filepath.Join(testGitHubDir(t, dir), tc.link)
			target := filepath.Join(t.TempDir(), targetName)
			writeStateTestFile(t, filepath.Join(target, tc.targetFile), `{}`)
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}

			rep := runDoctorJSON(t, h, 1, "--platform", "github")
			if rep.Healthy || doctorStatusFor(t, rep, tc.name) != doctorError {
				t.Fatalf("expected a state check failure for linked %s", tc.link)
			}
			if strings.Contains(h.stdout.String()+h.stderr.String(), targetName) {
				t.Fatal("doctor disclosed the symlink target")
			}
		})
	}
}

func TestDoctorConfigDetails(t *testing.T) {
	for _, tc := range []struct {
		name, raw, detail string
		flags             []string
	}{
		{
			name:   "GitLab with custom host and aliases",
			raw:    `{"defaultPlatform":"GitLab","gitlabHost":"` + doctorTestHost + `","gitlabRemoteHosts":["mirror.example.test","backup.example.test"],"ignoreBots":["noisy-bot"]}`,
			detail: "ignoreBots=1 · gitlabHost=" + doctorTestHost + " · defaultPlatform=gitlab · gitlabRemoteHosts=2",
		},
		{
			name:   "GitLab with default host and platform override",
			raw:    `{"defaultPlatform":"auto"}`,
			flags:  []string{"--platform", "gitlab"},
			detail: "gitlabHost=gitlab.com · defaultPlatform=auto",
		},
		{
			name:   "GitLab without config",
			flags:  []string{"--platform", "gitlab"},
			detail: " · gitlabHost=gitlab.com",
		},
		{
			name:   "GitLab with unvalidated default",
			raw:    `{"defaultPlatform":"synthetic-secret"}`,
			flags:  []string{"--platform", "gitlab"},
			detail: "gitlabHost=gitlab.com",
		},
		{
			name:   "GitHub with GitLab settings",
			raw:    `{"defaultPlatform":"gitlab","gitlabHost":"lab.test","gitlabRemoteHosts":["mirror.example.test"],"ignoreBots":["noisy-bot"]}`,
			flags:  []string{"--platform", "github"},
			detail: "ignoreBots=1",
		},
		{name: "GitHub without config"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.json")
			want := doctorCheck{Name: "config", Status: doctorOK, Summary: "Config loaded: " + path, Detail: tc.detail}
			if tc.raw == "" {
				want.Summary = "Config OK (config.json not present; using defaults)"
				want.Detail = path + tc.detail
			} else {
				writeStateTestFile(t, path, tc.raw)
			}
			h := newTestHarness(&fakeService{viewer: "me"}, nil)
			h.app.configDir = func() (string, error) { return dir, nil }
			h.app.gitlabDoctor = func(context.Context, string) (gitlabDoctorReader, error) { return &fakeGitLabDoctor{}, nil }
			rep := runDoctorJSON(t, h, 0, tc.flags...)
			if !slices.Contains(rep.Checks, want) {
				t.Fatalf("want config check %+v, got checks %+v", want, rep.Checks)
			}
		})
	}
}

func TestDoctorFailuresAndWarnings(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{invalid`), 0o600); err != nil {
		t.Fatalf("write broken config: %v", err)
	}
	st := config.State{}
	st.SetAckWithMeta("org/app#9", now.Add(-2*time.Hour), "old", now.Add(-time.Hour))
	if err := config.SaveState(testGitHubDir(t, dir), st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	// Low rate-limit triggers warn, broken config triggers error -> exit code 1.
	svc := &fakeService{
		viewer: "me",
		health: github.APIHealth{
			Viewer:  "me",
			GraphQL: github.RateLimitBucket{Limit: 5000, Remaining: 100, ResetAt: now.Add(10 * time.Minute)},
		},
	}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }
	if code := h.app.run(context.Background(), []string{"doctor", "--platform", "github", "--no-color"}); code != 1 {
		t.Fatalf("expected exit 1 on broken config, got %d", code)
	}
	if !strings.Contains(h.stdout.String(), "Configuration error") || !strings.Contains(h.stdout.String(), "1 expired") {
		t.Fatalf("unexpected unhealthy doctor output:\n%s", h.stdout.String())
	}

	// Missing auth returns exit 1 cleanly.
	hAuth := newTestHarness(svc, errors.New("no token"))
	hAuth.app.configDir = func() (string, error) { return t.TempDir(), nil }
	if code := hAuth.app.run(context.Background(), []string{"doctor", "--no-color"}); code != 1 {
		t.Fatalf("expected exit 1 on missing auth, got %d", code)
	}
	if !strings.Contains(hAuth.stdout.String(), "GitHub authentication missing") {
		t.Fatalf("expected missing auth message:\n%s", hAuth.stdout.String())
	}
}

type doctorTransport func(*http.Request) (*http.Response, error)

func (f doctorTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

const doctorTestHost, doctorTestToken = "gitlab.example.test:8443", "synthetic-doctor-token"

func TestDoctorGitLabProbes(t *testing.T) {
	for _, graphOK := range []bool{true, false} {
		name := "healthy"
		if !graphOK {
			name = "GraphQL rejected"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("GITLAB_TOKEN", doctorTestToken)
			oldTransport := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = oldTransport })
			calls := map[string]int{}
			http.DefaultTransport = doctorTransport(func(r *http.Request) (*http.Response, error) {
				return doctorTestAPIResponse(t, r, graphOK, calls)
			})
			dir := t.TempDir()
			if err := config.SaveConfig(dir, config.Config{DefaultPlatform: "gitlab", GitLabHost: doctorTestHost}); err != nil {
				t.Fatal(err)
			}
			h := newTestHarness(nil, nil)
			h.app.configDir = func() (string, error) { return dir, nil }
			h.app.gitlabDoctor = defaultApp().gitlabDoctor
			wantExit := 0
			if !graphOK {
				wantExit = 1
			}
			rep := runDoctorJSON(t, h, wantExit)
			if rep.Platform != "gitlab" || rep.AuthSource != "GITLAB_TOKEN" || rep.Viewer != "me" || rep.Healthy != graphOK || rep.APIHealth != nil {
				t.Fatalf("unexpected GitLab doctor report: %+v", rep)
			}
			if calls["/api/v4/user"] != 1 || calls["/api/graphql"] != 1 || len(calls) != 2 {
				t.Fatalf("unexpected request counts: %v", calls)
			}
			if strings.Contains(h.stdout.String()+h.stderr.String(), doctorTestToken) {
				t.Fatal("doctor disclosed the token")
			}
			if _, err := os.Stat(filepath.Join(dir, "gitlab")); !os.IsNotExist(err) {
				t.Fatalf("doctor should not create a GitLab state directory, stat error = %v", err)
			}
		})
	}
}

func doctorTestAPIResponse(t *testing.T, r *http.Request, graphOK bool, calls map[string]int) (*http.Response, error) {
	t.Helper()
	if r.Body != nil {
		defer r.Body.Close()
	}
	if r.URL.Scheme != "https" || r.URL.Host != doctorTestHost || r.Header.Get("Authorization") != "Bearer "+doctorTestToken {
		t.Fatal("doctor probe used the wrong origin or credentials")
	}
	calls[r.URL.Path]++
	var response string
	switch r.Method + " " + r.URL.RequestURI() {
	case "GET /api/v4/user":
		response = `{"id":42,"username":"me"}`
	case "POST /api/graphql":
		var body struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !strings.Contains(body.Query, "currentUser { username }") ||
			strings.Contains(body.Query, "mutation") {
			t.Fatal("doctor should send a read-only currentUser query")
		}
		response = `{"data":{"currentUser":{"username":"me"}}}`
		if !graphOK {
			response = `{"errors":[{"message":"Bearer ` + doctorTestToken + `"}]}`
		}
	default:
		t.Fatalf("unexpected doctor API request: %s %s", r.Method, r.URL.Path)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(response))}, nil
}

type fakeGitLabDoctor struct {
	restErr   error
	graphUses int
}

func (d *fakeGitLabDoctor) CurrentUser(context.Context) (id int64, login string, err error) {
	return 42, "me", d.restErr
}

func (d *fakeGitLabDoctor) AuthSource() string { return "glab" }

func (d *fakeGitLabDoctor) CheckHealth(context.Context) error { d.graphUses++; return nil }

func TestDoctorGitLabChecksOnlyCurrentAccount(t *testing.T) {
	dir := t.TempDir()
	h := newDoctorTestHarness(dir, &fakeGitLabDoctor{})
	instance, err := gitlabInstanceDir(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	account := filepath.Join(instance, "42")
	seedDoctorAccount(t, account, h.app.now())
	for _, path := range []string{filepath.Join(dir, "state.json"), filepath.Join(instance, "43", "state.json")} {
		writeStateTestFile(t, path, `{invalid`)
	}
	statePath := filepath.Join(account, "state.json")
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}

	rep := runDoctorJSON(t, h, 0, "--platform", "gitlab")
	want := map[string]doctorStatus{
		"state": doctorWarn, "ci_state": doctorOK, "inbox_cache": doctorOK,
		"snapshot": doctorOK, "watch_snapshots": doctorOK,
	}
	for _, check := range rep.Checks {
		if status, ok := want[check.Name]; ok {
			if check.Status != status || strings.Contains(check.Summary, "not present") {
				t.Fatalf("wrong check for existing file: %+v", check)
			}
			delete(want, check.Name)
		}
	}
	if !rep.Healthy || rep.AuthSource != "glab" || len(want) != 0 {
		t.Fatalf("unexpected report %+v, missing checks %v", rep, want)
	}
	after, err := os.ReadFile(statePath)
	if err != nil || string(before) != string(after) {
		t.Fatalf("doctor changed account state, read error = %v", err)
	}
}

func seedDoctorAccount(t *testing.T, account string, now time.Time) {
	t.Helper()
	state := config.State{}
	state.SetAckWithMeta("group/project!1", now.Add(-2*time.Hour), "old", now.Add(-time.Hour))
	if err := config.SaveState(account, state); err != nil {
		t.Fatal(err)
	}
	ci := config.State{}
	ci.SetAckWithMetaEntry("group/project!2", now, config.AckMeta{CIHeadSHA: "abc123", CIFailingChecks: []string{"test"}})
	if err := config.SaveState(filepath.Join(account, "ci"), ci); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveInboxCache(account, "scope", config.InboxCacheEntry{Viewer: "me", FetchedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, snapshotDir := range []string{account, filepath.Join(account, "watch", "one"), filepath.Join(account, "watch", "two")} {
		if err := config.SaveInboxSnapshot(snapshotDir, "scope", config.InboxSnapshot{Viewer: "me", SavedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDoctorGitLabStateErrors(t *testing.T) {
	const secret = "synthetic-secret"
	for _, tc := range []struct {
		name, path, data string
	}{
		{"state", "state.json", `{"acks":{"g/p!1":"` + secret + `"}}`},
		{"ci_state", "ci/state.json", `{"acks":{"g/p!1":"` + secret + `"}}`},
		{"inbox_cache", "inbox-cache.json", `{"entries":{"scope":{"fetchedAt":"` + secret + `"}}}`},
		{"snapshot", "snapshot.json", `{"scopes":{"scope":{"savedAt":"` + secret + `"}}}`},
		{"watch_snapshots", "watch/test/snapshot.json", `{"scopes":{"scope":{"savedAt":"` + secret + `"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h := newDoctorTestHarness(dir, &fakeGitLabDoctor{})
			instance, err := gitlabInstanceDir(dir, "")
			if err != nil {
				t.Fatal(err)
			}
			writeStateTestFile(t, filepath.Join(instance, "42", tc.path), tc.data)
			rep := runDoctorJSON(t, h, 1, "--platform", "gitlab")
			if rep.Healthy || doctorStatusFor(t, rep, tc.name) != doctorError || strings.Contains(h.stdout.String()+h.stderr.String(), secret) {
				t.Fatalf("expected a safe failure report for %s", tc.path)
			}
		})
	}
}

func TestDoctorGitLabRESTFailureSkipsAccountState(t *testing.T) {
	svc := &fakeGitLabDoctor{restErr: errors.New("GitLab API HTTP 401")}
	h := newDoctorTestHarness(t.TempDir(), svc)
	rep := runDoctorJSON(t, h, 1, "--platform", "gitlab")
	if rep.Healthy || rep.Viewer != "" || svc.graphUses != 1 || doctorStatusFor(t, rep, "gitlab_rest") != doctorError {
		t.Fatalf("unexpected report when identity lookup failed: %+v", rep)
	}
	for _, check := range rep.Checks {
		if check.Name == "state" || check.Name == "ci_state" || check.Name == "watch_snapshots" {
			t.Fatalf("checked account state without a REST identity: %+v", check)
		}
	}
}

func TestDoctorGitLabRejectsAccountSymlink(t *testing.T) {
	dir := t.TempDir()
	instance, err := gitlabInstanceDir(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(instance, "43")
	writeStateTestFile(t, filepath.Join(other, "state.json"), `{}`)
	if err := os.Symlink(other, filepath.Join(instance, "42")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	h := newDoctorTestHarness(dir, &fakeGitLabDoctor{})
	rep := runDoctorJSON(t, h, 1, "--platform", "gitlab")
	if doctorStatusFor(t, rep, "state") != doctorError {
		t.Fatalf("expected a state error for the linked account, got %+v", rep)
	}
}

func TestDoctorInvalidConfigDoesNotProbeAnotherPlatform(t *testing.T) {
	const secret = "synthetic-secret"
	for _, tc := range []struct {
		name, raw string
		flags     []string
	}{
		{name: "malformed default", raw: `{"defaultPlatform":"gitlab",`},
		{name: "invalid TTL", raw: `{"cacheTTL":"` + secret + `","defaultPlatform":"gitlab"}`},
		{name: "invalid platform", raw: `{"defaultPlatform":"` + secret + `"}`},
		{name: "invalid explicit GitLab host", raw: `{"gitlabHost":"https://user:` + secret + `@gitlab.example.test"}`, flags: []string{"--platform", "gitlab"}},
		{name: "invalid aliases with auto", raw: `{"defaultPlatform":"auto","gitlabRemoteHosts":["gitlab.example.test:65536"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeStateTestFile(t, filepath.Join(dir, "config.json"), tc.raw)
			h := newDoctorTestHarness(dir, nil)
			h.app.gitlabDoctor = func(context.Context, string) (gitlabDoctorReader, error) {
				t.Fatal("doctor probed GitLab with invalid config")
				return nil, nil
			}
			h.app.tokenSource = func(context.Context) (string, error) {
				t.Fatal("doctor probed GitHub with invalid config")
				return "", nil
			}
			rep := runDoctorJSON(t, h, 1, tc.flags...)
			if rep.Healthy || doctorStatusFor(t, rep, "config") != doctorError || strings.Contains(h.stdout.String()+h.stderr.String(), secret) {
				t.Fatal("invalid config did not produce a safe failure report")
			}
		})
	}
}

func newDoctorTestHarness(dir string, svc gitlabDoctorReader) testHarness {
	h := newTestHarness(nil, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.gitlabDoctor = func(context.Context, string) (gitlabDoctorReader, error) { return svc, nil }
	return h
}

func runDoctorJSON(t *testing.T, h testHarness, wantExit int, flags ...string) doctorReport {
	t.Helper()
	if code := h.app.run(context.Background(), append([]string{"doctor", "--json", "--lang", "en"}, flags...)); code != wantExit {
		t.Fatalf("doctor exit %d, want %d (stderr: %q)", code, wantExit, h.stderr.String())
	}
	var rep doctorReport
	if err := json.Unmarshal(h.stdout.Bytes(), &rep); err != nil {
		t.Fatalf("parse doctor output: %v", err)
	}
	return rep
}

func doctorStatusFor(t *testing.T, rep doctorReport, name string) doctorStatus {
	t.Helper()
	for _, chk := range rep.Checks {
		if chk.Name == name {
			return chk.Status
		}
	}
	t.Fatalf("missing doctor check %s", name)
	return ""
}

func writeStateTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}
