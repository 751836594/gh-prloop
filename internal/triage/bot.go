package triage

import (
	"strings"

	"github.com/junwen-lu/gh-prloop/internal/review"
)

var defaultBotSubstrings = []string{
	"coderabbit",
	"codecov",
	"dependabot",
	"renovate",
	"greptile",
	"copilot",
	"github-actions",
	"claassistant",
	"cla-bot",
	"linux-foundation-easycla",
	"easycla",
	"vercel",
	"netlify",
	"sonarcloud",
	"sonarqube",
	"snyk",
	"gitguardian",
	"cursor",
	"devin",
	"ellipsis",
	"cubic",
	"qodo",
	"codium",
	"sourcery",
	"dosu",
	"mergify",
	"kodiak",
	"bors",
	"gemini-code-assist",
	"claude",
	"codex",
	"chatgpt",
	"pre-commit-ci",
	"changeset-bot",
	"allcontributors",
	"stale",
	"k8s-ci-robot",
	"prow",
}

// BotFilter decides whether an account should be treated as an automated bot.
type BotFilter struct {
	IncludeBots bool
	ExtraBots   map[string]struct{}
}

func NewBotFilter(includeBots bool, extraLogins []string) *BotFilter {
	extra := make(map[string]struct{}, len(extraLogins))
	for _, l := range extraLogins {
		if s := strings.ToLower(strings.TrimSpace(l)); s != "" {
			extra[s] = struct{}{}
		}
	}
	return &BotFilter{IncludeBots: includeBots, ExtraBots: extra}
}

func (f *BotFilter) IsBot(a *review.Author) bool {
	return f.isBot(a, true)
}

// IsGitLabBot trusts the account type, explicit bot suffixes and configured logins.
// GitHub service names can be part of a person's GitLab username.
func (f *BotFilter) IsGitLabBot(a *review.Author) bool {
	return f.isBot(a, false)
}

func (f *BotFilter) isBot(a *review.Author, matchGitHubNames bool) bool {
	if a == nil {
		return true
	}
	if f != nil && f.IncludeBots {
		return false
	}
	login := strings.ToLower(strings.TrimSpace(a.Login))
	if login == "" {
		return true
	}
	if strings.EqualFold(a.TypeName, "Bot") || strings.EqualFold(a.TypeName, "Mannequin") {
		return true
	}
	if strings.HasSuffix(login, "[bot]") || strings.HasSuffix(login, "-bot") || strings.HasSuffix(login, "_bot") {
		return true
	}
	if f != nil {
		if _, ok := f.ExtraBots[login]; ok {
			return true
		}
	}
	if !matchGitHubNames {
		return false
	}
	for _, hint := range defaultBotSubstrings {
		if strings.Contains(login, hint) {
			return true
		}
	}
	return false
}
