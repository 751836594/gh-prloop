package triage

import (
	"testing"

	"github.com/751836594/gh-prloop/internal/github"
)

func TestBotFilter(t *testing.T) {
	f := NewBotFilter(false, []string{"custom-reviewer"})
	cases := []struct {
		author *github.Author
		want   bool
	}{
		{nil, true},
		{&github.Author{Login: "coderabbitai", TypeName: "Bot"}, true},
		{&github.Author{Login: "github-actions[bot]", TypeName: "User"}, true},
		{&github.Author{Login: "codecov", TypeName: "User"}, true},
		{&github.Author{Login: "custom-reviewer", TypeName: "User"}, true},
		{&github.Author{Login: "samanhappy", TypeName: "User"}, false},
		{&github.Author{Login: "dwisiswant0", TypeName: "User"}, false},
	}
	for _, tc := range cases {
		if got := f.IsBot(tc.author); got != tc.want {
			t.Errorf("IsBot(%+v) = %v, want %v", tc.author, got, tc.want)
		}
	}

	includeAll := NewBotFilter(true, nil)
	if includeAll.IsBot(&github.Author{Login: "coderabbitai", TypeName: "Bot"}) {
		t.Fatal("expected IncludeBots=true to treat bot as non-filtered")
	}
}
