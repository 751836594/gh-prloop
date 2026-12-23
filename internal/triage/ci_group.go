package triage

import (
	"regexp"
	"sort"
	"strings"

	"github.com/junwen-lu/gh-prloop/internal/review"
)

const maxSignatureRunes = 90

var (
	goFailTestRe  = regexp.MustCompile(`^---\s+FAIL:\s+(\S+)`)
	pytestFailRe  = regexp.MustCompile(`^FAILED\s+(\S+)`)
	jestFailRe    = regexp.MustCompile(`^FAIL\s+(\S+)`)
	rustFailRe    = regexp.MustCompile(`^test\s+(\S+)\s+\.{3}\s+FAILED\b`)
	goPkgFailRe   = regexp.MustCompile(`^FAIL\t(\S+)`)
	genericExitRe = regexp.MustCompile(`^process completed with exit code \d+\.?$`)
)

// CIFailureEntry pairs a PR identifier and review status with one diagnosed failing check.
type CIFailureEntry struct {
	Platform  string
	PR        string
	Review    string
	Diagnosis JobDiagnosis
}

type ciFailureItemKey struct {
	pr        string
	checkName string
	jobID     int64
}

func (e CIFailureEntry) itemKey() ciFailureItemKey {
	pr := strings.ToLower(e.PR)
	if e.Platform == review.GitLab && e.Diagnosis.JobID > 0 {
		return ciFailureItemKey{pr: pr, jobID: e.Diagnosis.JobID}
	}
	return ciFailureItemKey{pr: pr, checkName: strings.ToLower(e.Diagnosis.CheckName)}
}

// CIFailureItem identifies a single failing PR check belonging to a root-cause group.
type CIFailureItem struct {
	PR        string `json:"pr"`
	CheckName string `json:"checkName"`
	JobID     int64  `json:"jobId,omitempty"`
	Review    string `json:"review,omitempty"`
}

// CIFailureGroup clusters multiple failing checks that share the same classification and signature.
type CIFailureGroup struct {
	Classification CIClassification `json:"classification"`
	Signature      string           `json:"signature"`
	Reason         string           `json:"reason"`
	Count          int              `json:"count"`
	Items          []CIFailureItem  `json:"items"`
}

// FailureSignature extracts a concise normalized root-cause identifier from a JobDiagnosis
// so repeated flakes or shared regressions across PRs cluster cleanly.
func FailureSignature(d JobDiagnosis) string {
	if sig := extractTestFailureSig(d.ErrorLines); sig != "" {
		return clipSignature(sig)
	}
	if sig := extractActionErrorSig(d.ErrorLines); sig != "" {
		return clipSignature(sig)
	}
	if r := strings.TrimSpace(d.Reason); r != "" &&
		r != "inspect extracted failure lines" &&
		!strings.HasPrefix(r, "external status check") {
		return clipSignature(r)
	}
	if name := strings.TrimSpace(d.CheckName); name != "" {
		return clipSignature(name)
	}
	return "unknown failure"
}

func extractTestFailureSig(lines []string) string {
	var pkgFallback string
	for _, raw := range lines {
		l := strings.TrimSpace(raw)
		if m := goFailTestRe.FindStringSubmatch(l); len(m) == 2 {
			return m[1]
		}
		if m := pytestFailRe.FindStringSubmatch(l); len(m) == 2 {
			return strings.TrimRight(m[1], ":-")
		}
		if m := rustFailRe.FindStringSubmatch(l); len(m) == 2 {
			return m[1]
		}
		if m := jestFailRe.FindStringSubmatch(l); len(m) == 2 {
			return m[1]
		}
		if pkgFallback == "" {
			if m := goPkgFailRe.FindStringSubmatch(l); len(m) == 2 {
				pkgFallback = m[1]
			}
		}
	}
	return pkgFallback
}

func extractActionErrorSig(lines []string) string {
	for _, raw := range lines {
		l := strings.TrimSpace(raw)
		if !strings.HasPrefix(l, "##[error]") {
			continue
		}
		msg := strings.TrimSpace(strings.TrimPrefix(l, "##[error]"))
		if msg == "" || genericExitRe.MatchString(strings.ToLower(msg)) {
			continue
		}
		return msg
	}
	return ""
}

func clipSignature(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxSignatureRunes {
		return string(r)
	}
	return string(r[:maxSignatureRunes-1]) + "…"
}

// GroupCIDiagnoses aggregates failing check diagnoses by (classification, normalized signature),
// sorted with likely PR regressions first, then larger clusters first.
func GroupCIDiagnoses(entries []CIFailureEntry) []CIFailureGroup {
	if len(entries) == 0 {
		return nil
	}
	type groupKey struct {
		class CIClassification
		sig   string
	}
	byKey := make(map[groupKey]*CIFailureGroup)
	seenItem := make(map[groupKey]map[ciFailureItemKey]struct{})

	for _, e := range entries {
		sig := e.Diagnosis.Signature
		if sig == "" {
			sig = FailureSignature(e.Diagnosis)
		}
		gk := groupKey{class: e.Diagnosis.Classification, sig: strings.ToLower(sig)}
		grp, ok := byKey[gk]
		if !ok {
			grp = &CIFailureGroup{
				Classification: e.Diagnosis.Classification,
				Signature:      sig,
				Reason:         e.Diagnosis.Reason,
			}
			byKey[gk] = grp
			seenItem[gk] = make(map[ciFailureItemKey]struct{})
		}
		itemKey := e.itemKey()
		if _, dup := seenItem[gk][itemKey]; dup {
			continue
		}
		seenItem[gk][itemKey] = struct{}{}
		grp.Items = append(grp.Items, CIFailureItem{
			PR:        e.PR,
			CheckName: e.Diagnosis.CheckName,
			JobID:     e.Diagnosis.JobID,
			Review:    e.Review,
		})
		grp.Count = len(grp.Items)
	}

	out := make([]CIFailureGroup, 0, len(byKey))
	for _, grp := range byKey {
		sort.Slice(grp.Items, func(i, j int) bool {
			if grp.Items[i].PR != grp.Items[j].PR {
				return grp.Items[i].PR < grp.Items[j].PR
			}
			if grp.Items[i].CheckName == grp.Items[j].CheckName {
				return grp.Items[i].JobID < grp.Items[j].JobID
			}
			return grp.Items[i].CheckName < grp.Items[j].CheckName
		})
		out = append(out, *grp)
	}

	sort.Slice(out, func(i, j int) bool {
		pi, pj := ciClassPriority(out[i].Classification), ciClassPriority(out[j].Classification)
		if pi != pj {
			return pi < pj
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return strings.ToLower(out[i].Signature) < strings.ToLower(out[j].Signature)
	})
	return out
}

func ciClassPriority(c CIClassification) int {
	switch c {
	case CILikelyPRRegression:
		return 1
	case CIUnknown:
		return 2
	default:
		return 3
	}
}
