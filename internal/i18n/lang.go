package i18n

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Lang identifies a supported terminal UI language.
type Lang string

const (
	// LangEN is the default English terminal UI.
	LangEN Lang = "en"
	// LangZH is the Simplified Chinese terminal UI.
	LangZH Lang = "zh"
	// LangAuto selects a language from POSIX locale environment variables.
	LangAuto Lang = "auto"
)

// Bundle provides localized terminal copy for a resolved language and inbox platform.
type Bundle struct {
	Lang   Lang
	GitLab bool
}

// For returns a Bundle for lang, defaulting to English if unrecognized.
func For(lang Lang) Bundle {
	if lang == LangZH {
		return Bundle{Lang: LangZH}
	}
	return Bundle{Lang: LangEN}
}

// IsZH reports whether the bundle renders Simplified Chinese.
func (b Bundle) IsZH() bool {
	return b.Lang == LangZH
}

// NormalizeLang validates and normalizes a raw language value (including "auto").
// Empty input returns LangEN.
func NormalizeLang(raw string) (Lang, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "_", "-")
	switch s {
	case "", "en", "en-us", "en-gb", "english":
		return LangEN, nil
	case "zh", "zh-cn", "zh-hans", "zh-tw", "zh-hant", "zh-hk", "cn", "chinese":
		return LangZH, nil
	case "auto":
		return LangAuto, nil
	default:
		return "", fmt.Errorf("unsupported language %q (supported: en, zh, auto)", raw)
	}
}

// ResolveLang determines the effective display language from CLI flag, environment variable,
// and config file values (in priority order). "auto" inspects LC_ALL / LC_MESSAGES / LANG.
func ResolveLang(flagVal, envVal, cfgVal string, getenv func(string) string) (Lang, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	raw := firstNonEmpty(flagVal, envVal, cfgVal)
	norm, err := NormalizeLang(raw)
	if err != nil {
		return "", err
	}
	if norm == LangAuto {
		return DetectEnvLang(getenv), nil
	}
	return norm, nil
}

// DetectEnvLang inspects POSIX locale environment variables and picks Chinese when
// the active locale begins with "zh", otherwise falling back to English.
func DetectEnvLang(getenv func(string) string) Lang {
	if getenv == nil {
		getenv = os.Getenv
	}
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v := strings.ToLower(strings.TrimSpace(getenv(key)))
		if v == "" || v == "c" || v == "posix" {
			continue
		}
		if strings.HasPrefix(v, "zh") {
			return LangZH
		}
		return LangEN
	}
	return LangEN
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// FormatDuration formats a relative duration succinctly in the active language,
// omitting zero minor units (e.g. "3d" / "3天" instead of "3d0h" / "3天0小时").
func (b Bundle) FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if b.IsZH() {
		switch {
		case d < time.Minute:
			return fmt.Sprintf("%d秒", int(d.Seconds()))
		case d < time.Hour:
			return fmt.Sprintf("%d分钟", int(d.Minutes()))
		case d < 24*time.Hour:
			return formatCompoundDuration(int(d.Hours()), "小时", int(d.Minutes())%60, "分")
		default:
			return formatCompoundDuration(int(d.Hours())/24, "天", int(d.Hours())%24, "小时")
		}
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return formatCompoundDuration(int(d.Hours()), "h", int(d.Minutes())%60, "m")
	default:
		return formatCompoundDuration(int(d.Hours())/24, "d", int(d.Hours())%24, "h")
	}
}

func formatCompoundDuration(major int, majorUnit string, minor int, minorUnit string) string {
	if minor == 0 {
		return fmt.Sprintf("%d%s", major, majorUnit)
	}
	return fmt.Sprintf("%d%s%d%s", major, majorUnit, minor, minorUnit)
}

// CacheMeta formats an inline cache age label for header metadata.
func (b Bundle) CacheMeta(age time.Duration) string {
	rounded := age.Round(time.Second)
	if b.IsZH() {
		return fmt.Sprintf("缓存 %s前", b.FormatDuration(rounded))
	}
	return fmt.Sprintf("cached %s ago", rounded)
}
