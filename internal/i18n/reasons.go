package i18n

import (
	"fmt"
	"strings"

	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

// FormatTriageReason renders a human-friendly reason for a triaged PR in the active language.
func (b Bundle) FormatTriageReason(item triage.TriagedPR) string {
	return b.FormatTriageReasonForRole(triage.RoleAuthor, item)
}

// FormatTriageReasonForRole renders a human-friendly reason for author or reviewer mode.
func (b Bundle) FormatTriageReasonForRole(role triage.Role, item triage.TriagedPR) string {
	if state := item.PR.TerminalState(); state != "" {
		return b.PRStateLabel(state)
	}
	if !b.IsZH() {
		if b.GitLab {
			return item.Reason
		}
		return formatENTriageReason(item)
	}
	if b.GitLab {
		const failedPipeline = "当前提交的流水线失败"
		switch item.Bucket {
		case triage.BucketCIFailed:
			return failedPipeline
		case triage.BucketApprovedCIFail:
			return b.approvalStatus(role) + "，但" + failedPipeline
		case triage.BucketApproved:
			return b.formatZHApprovalReason(role, item)
		}
	}
	if role == triage.RoleReviewer {
		return b.formatZHReviewerReason(item)
	}
	return b.formatZHAuthorReason(item)
}

func (b Bundle) formatZHApprovalReason(role triage.Role, item triage.TriagedPR) string {
	status := b.approvalStatus(role)
	switch {
	case item.HasChangeRequest():
		return status + "，仍有人要求修改"
	case item.PR.ReviewDecision == "REVIEW_REQUIRED":
		return status + "，等待其他审批"
	case b.GitLab && item.PR.CIState == "PENDING":
		return status + "，等待流水线完成"
	default:
		return status
	}
}

func (b Bundle) formatZHAuthorReason(item triage.TriagedPR) string {
	switch item.Bucket {
	case triage.BucketActionRequired:
		if b.GitLab && len(item.UnaddressedFeedback) == 0 && item.PR.ReviewDecision == "CHANGES_REQUESTED" {
			return "有人要求修改此 MR"
		}
		return formatZHActionReason(item)
	case triage.BucketConflicting:
		if item.PR.BaseRef != "" {
			return fmt.Sprintf("与目标分支 %s 存在合并冲突", item.PR.BaseRef)
		}
		return "存在合并冲突"
	case triage.BucketApprovedCIFail, triage.BucketCIFailed:
		return formatZHCIFailReason(item.FailingChecks)
	case triage.BucketApproved:
		if item.CIAckedLocally {
			return "已获审批，已知 CI 波动已本地静默"
		}
		return "已获审批，随时可合并"
	case triage.BucketAwaitingReReview:
		if b.GitLab && !item.AckedLocally {
			return "等待进一步评审"
		}
		return formatZHAwaitingReason(item)
	default:
		if item.HasChangeRequest() {
			return "有人要求修改，请查看评审详情"
		}
		if b.GitLab {
			return "等待评审"
		}
		return "状态干净，等待评审"
	}
}

func formatENTriageReason(item triage.TriagedPR) string {
	if item.Bucket != triage.BucketCIFailed && item.Bucket != triage.BucketApprovedCIFail {
		return item.Reason
	}
	if len(item.FailingChecks) == 0 {
		return item.Reason
	}
	if len(item.FailingChecks) == 1 {
		return "failing check: " + render.CleanCheckLabel(item.FailingChecks[0])
	}
	return fmt.Sprintf("%d failing checks%s", len(item.FailingChecks), formatENCheckList(item.FailingChecks))
}

func formatZHCIFailReason(checks []string) string {
	if len(checks) == 0 {
		return "存在失败的 CI 检查"
	}
	if len(checks) == 1 {
		return "CI 失败：" + render.CleanCheckLabel(checks[0])
	}
	return fmt.Sprintf("%d 项 CI 失败%s", len(checks), formatZHCheckList(checks))
}

func (b Bundle) formatZHReviewerReason(item triage.TriagedPR) string {
	author := item.PR.Author
	if author == "" {
		author = "作者"
	}
	switch item.Bucket {
	case triage.BucketActionRequired:
		if strings.Contains(item.Reason, "pushed updates") {
			return fmt.Sprintf("@%s 在你评审后推送了新提交", author)
		}
		if len(item.UnaddressedFeedback) > 0 && strings.Contains(item.Reason, "after your review") {
			latest := item.UnaddressedFeedback[len(item.UnaddressedFeedback)-1]
			return fmt.Sprintf("@%s 在你评审后留下新%s", latest.Author, formatZHEventKind(latest.Kind))
		}
		return fmt.Sprintf("@%s 请求你评审", author)
	case triage.BucketConflicting:
		hint := "（需作者 rebase）"
		if b.GitLab {
			hint = "（需作者处理）"
		}
		if item.PR.BaseRef != "" {
			return fmt.Sprintf("与目标分支 %s 存在合并冲突%s", item.PR.BaseRef, hint)
		}
		return "存在合并冲突" + hint
	case triage.BucketApprovedCIFail, triage.BucketCIFailed:
		return formatZHCIFailReason(item.FailingChecks)
	case triage.BucketApproved:
		if item.CIAckedLocally {
			return "你已审批，已知 CI 波动已本地静默"
		}
		return b.formatZHApprovalReason(triage.RoleReviewer, item)
	case triage.BucketAwaitingReReview:
		if item.CIAckedLocally {
			return fmt.Sprintf("已知 CI 波动已本地静默，等待 @%s 新动态", author)
		}
		if item.AckedLocally {
			return fmt.Sprintf("已在本地确认，等待 @%s 新动态", author)
		}
		return fmt.Sprintf("已评审，等待 @%s 回应", author)
	default:
		if item.PR.IsDraft {
			return fmt.Sprintf("@%s 的草稿 %s", author, b.inboxChangeAbbr())
		}
		return "暂无需介入"
	}
}

func formatZHActionReason(item triage.TriagedPR) string {
	if len(item.UnaddressedFeedback) == 0 {
		return item.Reason
	}
	latest := item.UnaddressedFeedback[len(item.UnaddressedFeedback)-1]
	if latest.Path != "" {
		return fmt.Sprintf("@%s 在 %s 留下新评审意见", latest.Author, latest.Path)
	}
	return fmt.Sprintf("@%s 留下新%s", latest.Author, formatZHEventKind(latest.Kind))
}

func formatZHEventKind(kind string) string {
	switch kind {
	case "comment":
		return "评论"
	case "thread":
		return "行内评审意见"
	case "review:CHANGES_REQUESTED":
		return "修改要求"
	case "review:COMMENTED":
		return "评审意见"
	default:
		return "反馈"
	}
}

func formatZHAwaitingReason(item triage.TriagedPR) string {
	if item.CIAckedLocally {
		return "已知 CI 波动已本地静默，等待新动态"
	}
	if item.AckedLocally {
		return fmt.Sprintf("已在 @%s 之后本地确认，等待新动态", item.LastHumanBy)
	}
	if item.PR.ReviewDecision == "CHANGES_REQUESTED" {
		return "修改要求仍有效，等待复审"
	}
	if !item.ChangesRequestedAt.IsZero() {
		return "评审人提出过修改要求，等待复审"
	}
	if item.ActedAfterFeedback() {
		return fmt.Sprintf("已在 @%s 之后回复或推送，等待维护者", item.LastHumanBy)
	}
	return "等待进一步评审"
}

func formatZHCheckList(checks []string) string {
	const maxPreview = 2
	if len(checks) == 0 {
		return ""
	}
	cleaned := make([]string, 0, min(len(checks), maxPreview))
	for _, ch := range checks[:min(len(checks), maxPreview)] {
		cleaned = append(cleaned, render.CleanCheckLabel(ch))
	}
	if len(checks) <= maxPreview {
		return "：" + strings.Join(cleaned, "、")
	}
	return fmt.Sprintf("：%s（另有 %d 项）", strings.Join(cleaned, "、"), len(checks)-maxPreview)
}

func formatENCheckList(checks []string) string {
	const maxPreview = 2
	cleaned := make([]string, 0, min(len(checks), maxPreview))
	for _, ch := range checks[:min(len(checks), maxPreview)] {
		cleaned = append(cleaned, render.CleanCheckLabel(ch))
	}
	if len(checks) <= maxPreview {
		return ": " + strings.Join(cleaned, ", ")
	}
	return fmt.Sprintf(": %s (+%d more)", strings.Join(cleaned, ", "), len(checks)-maxPreview)
}

// FormatDeltaHeadline renders a concise transition label placed beside the PR ref in `inbox --changes`.
func (b Bundle) FormatDeltaHeadline(ch triage.PRDelta) string {
	switch ch.Kind {
	case triage.DeltaMerged:
		if b.IsZH() {
			return fmt.Sprintf("已合并（原状态：%s）", b.BucketShortLabel(ch.PrevBucket))
		}
		return fmt.Sprintf("merged (was %s)", ch.PrevBucket)
	case triage.DeltaClosed:
		if b.IsZH() {
			return fmt.Sprintf("未合并已关闭（原状态：%s）", b.BucketShortLabel(ch.PrevBucket))
		}
		return fmt.Sprintf("closed without merge (was %s)", ch.PrevBucket)
	case triage.DeltaRemoved:
		if b.IsZH() {
			return fmt.Sprintf("已移出 Open 队列（原状态：%s）", b.BucketShortLabel(ch.PrevBucket))
		}
		return fmt.Sprintf("removed from open queue (was %s)", ch.PrevBucket)
	case triage.DeltaNewPR:
		if b.IsZH() {
			if b.GitLab {
				return fmt.Sprintf("新增 MR（%s）", b.BucketShortLabel(ch.CurrBucket))
			}
			return fmt.Sprintf("新建 PR（%s）", b.BucketShortLabel(ch.CurrBucket))
		}
		return fmt.Sprintf("new open %s (%s)", b.inboxChangeAbbr(), ch.CurrBucket)
	case triage.DeltaBucketChanged, triage.DeltaNewFeedback:
		return b.formatDeltaUpdate(ch)
	case triage.DeltaCIChanged:
		return strings.ReplaceAll(ch.Summary, " -> ", " → ")
	default:
		return ch.Summary
	}
}

func (b Bundle) formatDeltaUpdate(ch triage.PRDelta) string {
	if b.GitLab && ch.Kind == triage.DeltaNewFeedback && ch.CurrBucket != triage.BucketActionRequired {
		if b.IsZH() {
			return fmt.Sprintf("作者有新回复（%s）", b.BucketShortLabel(ch.CurrBucket))
		}
		return fmt.Sprintf("%s (%s)", ch.Summary, ch.CurrBucket)
	}
	if ch.PrevBucket != "" && ch.CurrBucket != "" && ch.PrevBucket != ch.CurrBucket {
		if b.IsZH() {
			return fmt.Sprintf("%s → %s", b.BucketShortLabel(ch.PrevBucket), b.BucketShortLabel(ch.CurrBucket))
		}
		return fmt.Sprintf("%s -> %s", ch.PrevBucket, ch.CurrBucket)
	}
	if b.IsZH() && ch.Kind == triage.DeltaNewFeedback {
		return "收到新的真人评审反馈"
	}
	return ch.Summary
}

// FormatCompactCIReason turns a verbose triage CI reason into a crisp inline tag.
func (b Bundle) FormatCompactCIReason(reason, signature string) string {
	r := strings.TrimSpace(reason)
	if r == "" || strings.EqualFold(r, signature) || r == "inspect extracted failure lines" {
		return ""
	}
	if b.IsZH() {
		return translateZHCIReason(r, true)
	}
	shortEN := map[string]string{
		"failing test/doc appears outside files modified by this PR":  "outside PR diff",
		"check annotation appears outside files modified by this PR":  "outside PR diff",
		"timeout / context deadline exceeded":                         "timeout",
		"upstream stale data dependency":                              "upstream stale data",
		"external HTTP 429 rate-limit":                                "HTTP 429 rate-limit",
		"external status check (no GitHub Actions job log available)": "external check (no Actions log)",
		"CI job cancelled / fail-fast":                                "cancelled / fail-fast",
	}
	if s, ok := shortEN[r]; ok {
		return s
	}
	return r
}

// FormatFullCIReason localizes a full CI diagnosis reason line for `gh prloop ci <ref>`.
func (b Bundle) FormatFullCIReason(reason string) string {
	r := strings.TrimSpace(reason)
	if !b.IsZH() || r == "" {
		return r
	}
	return translateZHCIReason(r, false)
}

func translateZHCIReason(r string, compact bool) string {
	exactCompact := map[string]string{
		"failing test/doc appears outside files modified by this PR":  "非本 PR 改动文件",
		"check annotation appears outside files modified by this PR":  "非本 PR 改动文件",
		"timeout / context deadline exceeded":                         "超时",
		"network i/o timeout":                                         "网络超时",
		"transient network connection reset":                          "网络重置",
		"transient connection refused":                                "连接被拒绝",
		"transient network timeout":                                   "网络超时",
		"transient socket hang up":                                    "连接中断",
		"transient DNS resolution failure":                            "DNS 解析波动",
		"transient TLS handshake timeout":                             "TLS 握手超时",
		"transient upstream HTTP 502":                                 "上游 HTTP 502",
		"transient upstream HTTP 503":                                 "上游 HTTP 503",
		"transient upstream HTTP 504":                                 "上游 HTTP 504",
		"upstream stale data dependency":                              "上游数据过期",
		"external HTTP 429 rate-limit":                                "外部 429 限流",
		"pytest-xdist worker crash":                                   "pytest worker 崩溃",
		"test runner worker crash":                                    "测试进程崩溃",
		"CI job cancelled / fail-fast":                                "任务被取消 / fail-fast",
		"external status check (no GitHub Actions job log available)": "外部检查（无 Actions 日志）",
		"inspect extracted failure lines":                             "请查看下方提取的报错日志",
	}
	if s, ok := exactCompact[r]; ok {
		if !compact && r == "failing test/doc appears outside files modified by this PR" {
			return "失败的测试或文档不在本 PR 修改的文件范围内"
		}
		if !compact && r == "check annotation appears outside files modified by this PR" {
			return "检查告警不在本 PR 修改的文件范围内"
		}
		if !compact && r == "timeout / context deadline exceeded" {
			return "执行超时（context deadline exceeded）"
		}
		return s
	}
	if file, ok := strings.CutPrefix(r, "failure annotation in modified file "); ok {
		return "检查告警命中本 PR 修改的文件 " + file
	}
	if file, ok := strings.CutPrefix(r, "failure references modified file "); ok {
		return "报错命中本 PR 修改的文件 " + file
	}
	if dir, ok := strings.CutPrefix(r, "failure in modified package/directory "); ok {
		return "报错位于本 PR 修改的目录 " + dir
	}
	if detail, ok := strings.CutPrefix(r, "could not download log: "); ok {
		return "无法下载日志：" + detail
	}
	if detail, ok := strings.CutPrefix(r, "canceled: "); ok {
		return "已取消：" + detail
	}
	return r
}

// VerboseEventHeader formats the per-comment metadata tag shown in `inbox --verbose`,
// localizing the event kind, attaching path/line and UTC timestamp, and marking the
// latest entry when multiple unaddressed comments exist on the same PR.
func (b Bundle) VerboseEventHeader(ev triage.HumanEvent, idx, total int) string {
	kind := b.localizeEventKind(ev.Kind)
	var parts []string
	head := "@" + ev.Author + " " + kind
	if !b.IsZH() && ev.Path != "" {
		head += " on " + formatEventPathLine(ev)
	}
	parts = append(parts, head)
	if b.IsZH() && ev.Path != "" {
		parts = append(parts, formatEventPathLine(ev))
	}
	if !ev.Time.IsZero() {
		parts = append(parts, ev.Time.UTC().Format("2006-01-02 15:04 UTC"))
	}
	if total >= 2 {
		parts = append(parts, b.formatEventPosition(idx, total))
	}
	return "[" + strings.Join(parts, " · ") + "]"
}

func (b Bundle) formatEventPosition(idx, total int) string {
	pos := fmt.Sprintf("%d/%d", idx+1, total)
	if idx != total-1 {
		return pos
	}
	if b.IsZH() {
		return pos + " 最新"
	}
	return pos + " latest"
}

func (b Bundle) localizeEventKind(kind string) string {
	if !b.IsZH() {
		return kind
	}
	switch kind {
	case "comment":
		return "评论"
	case "thread":
		return "行内评论"
	case "review:CHANGES_REQUESTED":
		return "要求修改"
	case "review:COMMENTED":
		return "评审评论"
	case "review:APPROVED":
		return "批准评审"
	default:
		return kind
	}
}

func formatEventPathLine(ev triage.HumanEvent) string {
	if ev.Line > 0 {
		return fmt.Sprintf("%s:%d", ev.Path, ev.Line)
	}
	return ev.Path
}
