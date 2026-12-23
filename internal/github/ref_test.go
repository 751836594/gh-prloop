package github

import (
	"strings"
	"testing"
)

func TestParsePRRef(t *testing.T) {
	tests := []struct {
		in      string
		want    PRRef
		wantErr bool
	}{
		{in: "owner/repo#42", want: PRRef{Owner: "owner", Repo: "repo", Number: 42}},
		{in: "https://github.com/samanhappy/mcphub/pull/1913", want: PRRef{Owner: "samanhappy", Repo: "mcphub", Number: 1913}},
		{in: "https://github.com/samanhappy/mcphub/pulls/1913/files", want: PRRef{Owner: "samanhappy", Repo: "mcphub", Number: 1913}},
		{in: " https://GitHub.COM:443/owner/repo/pull/42/files?view=split#diff-1 ", want: PRRef{Owner: "owner", Repo: "repo", Number: 42}},
		{in: "https://github.com:0443/owner/repo/pull/42", want: PRRef{Owner: "owner", Repo: "repo", Number: 42}},
		{in: "http://github.com/owner/repo/pull/42", want: PRRef{Owner: "owner", Repo: "repo", Number: 42}},
		{in: "http://github.com:80/owner/repo/pull/42", want: PRRef{Owner: "owner", Repo: "repo", Number: 42}},
		{in: "owner/repo", wantErr: true},
		{in: "owner/#12", wantErr: true},
		{in: "owner/org/repo#12", wantErr: true},
		{in: "owner/my repo#12", wantErr: true},
		{in: "owner/repo#0", wantErr: true},
		{in: "https://github.com/owner/repo/pull/notanumber", wantErr: true},
		{in: "https://github.com/owner/repo/issues/12", wantErr: true},
		{in: "https://github.com//repo/pull/12", wantErr: true},
		{in: "https:///owner/repo/pull/12", wantErr: true},
		{in: "https://github.example.com/owner/repo/pull/12", wantErr: true},
		{in: "https://github.com.example.test/owner/repo/pull/12", wantErr: true},
		{in: "https://github.com:8443/owner/repo/pull/12", wantErr: true},
		{in: "https://github.com:80/owner/repo/pull/12", wantErr: true},
		{in: "http://github.com:443/owner/repo/pull/12", wantErr: true},
		{in: "https://github.com:/owner/repo/pull/12", wantErr: true},
		{in: "https://[github.com]/owner/repo/pull/12", wantErr: true},
		{in: "", wantErr: true},
	}
	for _, tt := range tests {
		got, err := ParsePRRef(tt.in)
		if (err != nil) != tt.wantErr {
			t.Fatalf("ParsePRRef(%q) err=%v, wantErr=%v", tt.in, err, tt.wantErr)
		}
		if !tt.wantErr && got != tt.want {
			t.Fatalf("ParsePRRef(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
	if s := (PRRef{Owner: "o", Repo: "r", Number: 9}).String(); s != "o/r#9" {
		t.Fatalf("PRRef.String() = %q, want o/r#9", s)
	}
}

func TestParsePRRefCredentialErrors(t *testing.T) {
	const credential = "test-url-secret"
	tests := []struct {
		name string
		in   string
	}{
		{"userinfo", "https://user:" + credential + "@github.com/owner/repo/pull/42"},
		{"malformed authority", "https://user:" + credential + "@github.com:invalid/owner/repo/pull/42"},
		{"unsupported host", "https://example.test/owner/repo/pull/42?token=" + credential},
		{"invalid path", "https://github.com/owner/repo/issues/42?token=" + credential},
		{"invalid number", "https://github.com/owner/repo/pull/invalid?token=" + credential},
		{"unsupported scheme", "ssh://user:" + credential + "@github.com/owner/repo/pull/42"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParsePRRef(tt.in)
			if err == nil {
				t.Fatal("expected a parse error")
			}
			if strings.Contains(err.Error(), credential) {
				t.Fatal("parse error exposed the credential")
			}
		})
	}
}
