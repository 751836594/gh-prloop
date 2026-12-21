package github

import "testing"

func TestParsePRRef(t *testing.T) {
	tests := []struct {
		in      string
		want    PRRef
		wantErr bool
	}{
		{in: "owner/repo#42", want: PRRef{Owner: "owner", Repo: "repo", Number: 42}},
		{in: "https://github.com/samanhappy/mcphub/pull/1913", want: PRRef{Owner: "samanhappy", Repo: "mcphub", Number: 1913}},
		{in: "https://github.com/samanhappy/mcphub/pulls/1913/files", want: PRRef{Owner: "samanhappy", Repo: "mcphub", Number: 1913}},
		{in: "owner/repo", wantErr: true},
		{in: "owner/#12", wantErr: true},
		{in: "owner/org/repo#12", wantErr: true},
		{in: "owner/my repo#12", wantErr: true},
		{in: "owner/repo#0", wantErr: true},
		{in: "https://github.com/owner/repo/pull/notanumber", wantErr: true},
		{in: "https://github.com/owner/repo/issues/12", wantErr: true},
		{in: "https://github.com//repo/pull/12", wantErr: true},
		{in: "https:///owner/repo/pull/12", wantErr: true},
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
