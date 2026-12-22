package gitlab

import (
	"strings"
	"testing"
)

func TestParseMRRef(t *testing.T) {
	tests := []struct {
		name, input, host string
		aliases           []string
		want              MRRef
	}{
		{name: "short reference", input: "  group/project!12  ", want: MRRef{Project: "group/project", IID: 12}},
		{name: "nested short reference", input: "group.x/sub_group/project-1!32", want: MRRef{Project: "group.x/sub_group/project-1", IID: 32}},
		{name: "default host", input: "https://gitlab.com/group/project/-/merge_requests/12", want: MRRef{Project: "group/project", IID: 12}},
		{name: "default HTTPS port", input: "https://gitlab.com:443/group/project/-/merge_requests/12", want: MRRef{Project: "group/project", IID: 12}},
		{
			name:  "configured host and diffs tab",
			input: "https://GitLab.example.test:8443/group.x/sub_group/project-1/-/merge_requests/32/diffs/?view=parallel#file",
			host:  "gitlab.example.test:8443",
			want:  MRRef{Project: "group.x/sub_group/project-1", IID: 32},
		},
		{
			name:    "explicit alias",
			input:   "https://review.example.test/group/project/-/merge_requests/12?tab=overview#note_1",
			host:    "gitlab.example.test",
			aliases: []string{"another.example.test", "review.example.test"},
			want:    MRRef{Project: "group/project", IID: 12},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseMRRef(tt.input, tt.host, tt.aliases...)
			if err != nil || got != tt.want {
				t.Fatalf("ParseMRRef(%q) = %+v, %v, want %+v", tt.input, got, err, tt.want)
			}
		})
	}
}

func TestMRRefString(t *testing.T) {
	ref := MRRef{Project: "group/subgroup/project", IID: 123}
	if got := ref.String(); got != "group/subgroup/project!123" {
		t.Fatalf("String() = %q", got)
	}
}

func TestParseMRRefRejectsInvalidReferences(t *testing.T) {
	const sensitive = "synthetic-secret"
	tests := []struct{ name, input string }{
		{"empty", ""},
		{"missing IID", "group/project"},
		{"zero IID", "group/project!0"},
		{"signed IID", "group/project!+12"},
		{"overflow IID", "group/project!99999999999999999999"},
		{"unqualified path", "project!12"},
		{"short reference traversal", "group/../project!12"},
		{"HTTP URL", "http://gitlab.example.test/group/project/-/merge_requests/12"},
		{"missing host", "https:///group/project/-/merge_requests/12"},
		{"other host", "https://gitlab.com/group/project/-/merge_requests/12"},
		{"other port", "https://gitlab.example.test:8443/group/project/-/merge_requests/12"},
		{"non-MR URL", "https://gitlab.example.test/group/project/-/issues/12"},
		{"invalid IID in URL", "https://gitlab.example.test/group/project/-/merge_requests/text"},
		{"unsupported route", "https://gitlab.example.test/group/project/-/merge_requests/12/diffs/extra"},
		{"empty project segment", "https://gitlab.example.test/group//project/-/merge_requests/12"},
		{"encoded slash", "https://gitlab.example.test/group%2Fproject/-/merge_requests/12"},
		{"encoded traversal", "https://gitlab.example.test/group/%2e%2e/project/-/merge_requests/12"},
		{"user info", "https://sample:" + sensitive + "@gitlab.example.test/group/project/-/merge_requests/12"},
		{"malformed URL with query", "https://gitlab.example.test/group/%zz/-/merge_requests/12?private_token=" + sensitive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ref, err := ParseMRRef(tt.input, "gitlab.example.test")
			if err == nil || ref != (MRRef{}) {
				t.Fatalf("ParseMRRef() = %+v, %v, want an error and zero reference", ref, err)
			}
			if strings.Contains(err.Error(), sensitive) {
				t.Fatal("ParseMRRef error exposed sensitive URL input")
			}
		})
	}
}

func TestValidProject(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"group/project", true},
		{"group.dev/team-1/My_Project", true},
		{"", false},
		{"project", false},
		{"/group/project", false},
		{"group/project/", false},
		{"group//project", false},
		{"group/./project", false},
		{"group/../project", false},
		{"group/-/project", false},
		{"group/my project", false},
		{"group/project?x", false},
		{"group/p%2Froject", false},
		{"group/project.git", false},
		{"group/project.atom", false},
	}
	for _, tt := range tests {
		if got := validProject(tt.path); got != tt.want {
			t.Errorf("validProject(%q) = %t, want %t", tt.path, got, tt.want)
		}
	}
}
