package i18n

import (
	"fmt"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/render"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

// Usage returns the top-level CLI usage banner.
func (b Bundle) Usage() string {
	if b.IsZH() {
		return `gh-prloop — 开源 PR 后续跟进闭环工具：去噪分拣、CI 根因诊断与 AI 上下文打包。

用法:
  gh prloop [--lang en|zh|auto] [command] [flags]

子命令:
  inbox       按优先级分拣 GitHub PR 或 GitLab MR，并过滤机器人评论（默认）
  status      查看单个 PR 或 MR 是否已合并、评审进展和检查结果
  ci          诊断失败的 CI 检查（提取报错日志、聚类根因、可选重跑偶发波动）
  pack        导出面向 Coding Agent（Claude/Codex 等）的高信噪比 Markdown 上下文
  ack         本地确认 PR 或 MR 的非阻塞留言，有新动态或到期时恢复提醒
  watch       只读轮询 PR 或 MR，仅在出现新动态时输出（支持桌面通知）
  stats       查看个人 PR 或 MR 合并统计及活跃项目
  doctor      检查 GitHub 或 GitLab 认证、API 及本地状态
  init        交互式创建或更新 ~/.config/gh-prloop/config.json 配置文件
  completion  生成 zsh / bash / fish 自动补全脚本
  version     查看当前版本信息
  help        查看顶层或指定子命令的帮助信息

常用示例:
  gh prloop --lang zh                              # 中文界面查看待处理 PR
  gh prloop inbox --platform gitlab --lang zh      # 查看我发起的 GitLab MR
  gh prloop inbox --role reviewer --lang zh        # 审稿人视图：查看请求我评审的 Open PR
  gh prloop inbox --changes --format md --lang zh  # 导出可直接贴进周报的 Markdown 进展摘要
  gh prloop status owner/repo#123 --lang zh        # 查看评审和合并状态
  gh prloop ci --failed --summary --lang zh        # 自动扫描所有失败 PR 并按根因聚类汇总
  gh prloop ci --failed --rerun-flakes --dry-run   # 预览可重跑的偶发失败 Actions Job（只读）
  gh prloop pack | pbcopy                          # 打包当前分支 PR 上下文到剪贴板
  gh prloop pack --role reviewer owner/repo#123 | claude -p -
  gh prloop ack owner/repo#123 --note "周六合并" --until 3d
  gh prloop watch --interval 5m --notify           # 后台静默守望增量变更并推送桌面通知
  gh prloop completion zsh                         # 生成 Zsh 自动补全脚本
  gh prloop help inbox --lang zh                   # 查看指定子命令的参数与示例

语言配置:
  优先级: --lang 标志 > 环境变量 GH_PRLOOP_LANG > ~/.config/gh-prloop/config.json ("lang") > 默认 en
`
	}
	return `gh-prloop — Post-PR triage, CI flake diagnosis, and AI follow-up context packer.

Usage:
  gh prloop [--lang en|zh|auto] [command] [flags]

Commands:
  inbox       Triage GitHub PRs or GitLab MRs with bot noise filtered (default)
  status      Check one PR or MR for merge status, reviews and CI results
  ci          Diagnose failing CI checks (extract errors, cluster root causes, optional flake re-run)
  pack        Export a token-efficient Markdown prompt bundle for coding agents (Claude/Codex/etc.)
  ack         Acknowledge a PR or MR locally until new human activity or --until expiry
  watch       Poll open PRs or MRs read-only and print only incremental changes (optional desktop notifications)
  stats       Show PR or MR merge statistics and recent projects
  doctor      Check GitHub or GitLab authentication, API access, and local state
  init        Interactively create or update ~/.config/gh-prloop/config.json
  completion  Generate zsh, bash, or fish shell completion scripts
  version     Print version information
  help        Show help for gh-prloop or a specific subcommand

Examples:
  gh prloop                                        # Show actionable open PRs
  gh prloop inbox --platform gitlab                # Show GitLab merge requests you opened
  gh prloop inbox --role reviewer                  # Reviewer mode: triage PRs requesting your review
  gh prloop inbox --changes --format md            # Export a Markdown progress report for standups
  gh prloop status owner/repo#123 --timeline       # Show recent review activity
  gh prloop ci --failed --summary                  # Auto-scan all failing PRs grouped by root cause
  gh prloop ci --failed --rerun-flakes --dry-run   # Preview flaky Actions jobs eligible for re-run
  gh prloop pack | pbcopy                          # Pack current branch's PR
  gh prloop pack --role reviewer owner/repo#123 | claude -p -
  gh prloop ack owner/repo#123 --note "Saturday merge" --until 3d
  gh prloop watch --interval 5m --notify           # Quietly monitor PR changes with desktop notifications
  gh prloop completion zsh                         # Generate Zsh completion script
  gh prloop help inbox                             # Show flags and examples for a subcommand

Language:
  Priority: --lang flag > GH_PRLOOP_LANG env > ~/.config/gh-prloop/config.json ("lang") > en
`
}

// FetchingStatus returns the transient TTY status line while paginating open PRs.
func (b Bundle) FetchingStatus(loaded int) string {
	return b.FetchingStatusForRole(triage.RoleAuthor, loaded)
}

// FetchingStatusForRole returns the transient TTY status line for author or reviewer inbox paging.
func (b Bundle) FetchingStatusForRole(role triage.Role, loaded int) string {
	item := b.inboxChangeAbbr()
	if b.IsZH() {
		status := "正在拉取 Open " + item + "..."
		if role == triage.RoleReviewer {
			status = "正在拉取待评审 " + item + "..."
		}
		if loaded > 0 {
			status += fmt.Sprintf(" 已加载 %d 个", loaded)
		}
		return status
	}
	status := "Fetching open " + item + "s..."
	if role == triage.RoleReviewer {
		status = "Fetching review-requested " + item + "s..."
	}
	if loaded > 0 {
		status += fmt.Sprintf(" %d loaded", loaded)
	}
	return status
}

// InboxTitle returns the header card title for the inbox dashboard.
func (b Bundle) InboxTitle(role triage.Role) string {
	return b.inboxTitle("inbox", role)
}

func (b Bundle) UnifiedInboxTitle(shown int) string {
	if b.IsZH() {
		return fmt.Sprintf("统一收件箱 · 显示 %d 项", shown)
	}
	return fmt.Sprintf("Unified inbox · %d shown", shown)
}

func (b Bundle) UnifiedUnavailable() string {
	if b.IsZH() {
		return "未能检查"
	}
	return "Could not check"
}

func (b Bundle) InboxRole(role triage.Role) string {
	if !b.IsZH() {
		return string(role)
	}
	if role == triage.RoleReviewer {
		return "评审人"
	}
	return "作者"
}

// ChangesTitle returns the header card title for `inbox --changes`.
func (b Bundle) ChangesTitle(role triage.Role) string {
	return b.inboxTitle("changes", role)
}

func (b Bundle) inboxTitle(mode string, role triage.Role) string {
	title := "gh-prloop " + mode
	if b.GitLab {
		title += " · GitLab"
	}
	if role == triage.RoleReviewer {
		if b.IsZH() {
			return title + " · 审稿视图"
		}
		return title + " (reviewer)"
	}
	return title
}

func (b Bundle) inboxChangeAbbr() string {
	if b.GitLab {
		return "MR"
	}
	return "PR"
}

// OpenPRsCount formats an open PR or MR count for headers.
func (b Bundle) OpenPRsCount(n int) string {
	item := b.inboxChangeAbbr()
	if b.IsZH() {
		return fmt.Sprintf("%d 个 Open %s", n, item)
	}
	if n != 1 {
		item += "s"
	}
	return fmt.Sprintf("%d open %s", n, item)
}

// OpenPRsRange formats the change in open PR or MR counts between snapshots.
func (b Bundle) OpenPRsRange(previous, current int) string {
	item := b.inboxChangeAbbr()
	if b.IsZH() {
		return fmt.Sprintf("%d→%d Open %s", previous, current, item)
	}
	return fmt.Sprintf("%d→%d open %ss", previous, current, item)
}

// BucketShortLabel returns the compact metric-strip label for a triage bucket.
func (b Bundle) BucketShortLabel(bucket triage.Bucket) string {
	if b.IsZH() {
		switch bucket {
		case triage.BucketActionRequired:
			return "待查看"
		case triage.BucketConflicting:
			return "有冲突"
		case triage.BucketCIFailed:
			return "CI 失败"
		case triage.BucketApprovedCIFail:
			return "已批 CI 挂"
		case triage.BucketApproved:
			return "已审批"
		case triage.BucketAwaitingReReview:
			return "待复审"
		default:
			return "待评审"
		}
	}
	switch bucket {
	case triage.BucketActionRequired:
		return "ACTION_REQUIRED"
	case triage.BucketConflicting:
		return "CONFLICTING"
	case triage.BucketCIFailed:
		return "CI_FAILED"
	case triage.BucketApprovedCIFail:
		return "APPROVED_CI_FAIL"
	case triage.BucketApproved:
		return "APPROVED"
	case triage.BucketAwaitingReReview:
		return "AWAITING_RE_REVIEW"
	default:
		return "WAITING_REVIEW"
	}
}

// BucketHeading returns the localized section title and subtitle for a triage bucket.
func (b Bundle) BucketHeading(bucket triage.Bucket) (title, subtitle string) {
	return b.BucketHeadingForRole(triage.RoleAuthor, bucket)
}

// BucketHeadingForRole returns the localized section title and subtitle tailored to author or reviewer mode.
func (b Bundle) BucketHeadingForRole(role triage.Role, bucket triage.Bucket) (title, subtitle string) {
	title, subtitle = b.bucketHeading(role, bucket)
	if b.GitLab {
		subtitle = b.gitLabBucketSubtitle(role, bucket, subtitle)
	}
	return title, subtitle
}

func (b Bundle) bucketHeading(role triage.Role, bucket triage.Bucket) (title, subtitle string) {
	if role == triage.RoleReviewer {
		return b.reviewerBucketHeading(bucket)
	}
	if b.IsZH() {
		switch bucket {
		case triage.BucketActionRequired:
			return "新反馈", "查看评论，确认是否需要跟进"
		case triage.BucketConflicting:
			return "合并冲突", "需要 rebase 解决冲突"
		case triage.BucketCIFailed:
			return "CI 失败", "存在失败的检查项"
		case triage.BucketApprovedCIFail:
			return "已审批但 CI 失败", "先排查是否为偶发波动，切勿盲目 force-push"
		case triage.BucketApproved:
			return "已审批", "随时可合并"
		case triage.BucketAwaitingReReview:
			return "等待复审", "等待评审方进一步反馈"
		default:
			return "等待评审", ""
		}
	}
	switch bucket {
	case triage.BucketActionRequired:
		return "ACTION_REQUIRED", "check whether the feedback needs a response"
	case triage.BucketConflicting:
		return "CONFLICTING", "rebase needed"
	case triage.BucketCIFailed:
		return "CI_FAILED", "failing checks"
	case triage.BucketApprovedCIFail:
		return "APPROVED_CI_FAIL", "approved with failing CI — check before pushing"
	case triage.BucketApproved:
		return "APPROVED", "ready to merge"
	case triage.BucketAwaitingReReview:
		return "AWAITING_RE_REVIEW", "waiting for further review"
	default:
		return "WAITING_REVIEW", ""
	}
}

func (b Bundle) reviewerBucketHeading(bucket triage.Bucket) (title, subtitle string) {
	if b.IsZH() {
		switch bucket {
		case triage.BucketActionRequired:
			return "待你评审", "初次请求评审或作者已更新"
		case triage.BucketConflicting:
			return "合并冲突", "需作者先 rebase 解决冲突"
		case triage.BucketCIFailed:
			return "CI 失败", "作者提交存在失败的检查项"
		case triage.BucketApprovedCIFail:
			return "你已审批但 CI 失败", "已批准但存在失败的检查项"
		case triage.BucketApproved:
			return "你已审批", ""
		case triage.BucketAwaitingReReview:
			return "等待作者回应", "已评审，等待作者修改或回复"
		default:
			return "草稿 / 暂缓", "草稿 " + b.inboxChangeAbbr() + " 或暂无需介入"
		}
	}
	switch bucket {
	case triage.BucketActionRequired:
		return "ACTION_REQUIRED", "needs your review or re-review"
	case triage.BucketConflicting:
		return "CONFLICTING", "author needs to resolve merge conflicts"
	case triage.BucketCIFailed:
		return "CI_FAILED", "failing checks on PR head"
	case triage.BucketApprovedCIFail:
		return "APPROVED_CI_FAIL", "approved by you with failing CI"
	case triage.BucketApproved:
		return "APPROVED", "approved by you"
	case triage.BucketAwaitingReReview:
		return "AWAITING_RE_REVIEW", "waiting on " + b.inboxChangeAbbr() + " author"
	default:
		return "WAITING_REVIEW", "draft or queued"
	}
}

func (b Bundle) gitLabBucketSubtitle(role triage.Role, bucket triage.Bucket, fallback string) string {
	switch bucket {
	case triage.BucketCIFailed, triage.BucketApprovedCIFail:
		if b.IsZH() {
			return "在 GitLab 查看失败的流水线"
		}
		return "view the failed pipeline in GitLab"
	case triage.BucketApproved:
		return b.approvalStatus(role)
	case triage.BucketConflicting:
		if b.IsZH() {
			if role == triage.RoleReviewer {
				return "需作者解决合并冲突"
			}
			return "需要解决合并冲突"
		}
		if role != triage.RoleReviewer {
			return "resolve merge conflicts"
		}
	case triage.BucketWaitingReview:
		if role != triage.RoleReviewer {
			if b.IsZH() {
				return "暂无需处理的反馈"
			}
			return "no feedback requiring action"
		}
	case triage.BucketAwaitingReReview:
		if role != triage.RoleReviewer {
			return ""
		}
	}
	return fallback
}

func (b Bundle) approvalStatus(role triage.Role) string {
	if role == triage.RoleReviewer {
		if b.IsZH() {
			return "已记录你的审批"
		}
		return "approved by you"
	}
	if b.IsZH() {
		return "已满足审批要求"
	}
	return "approval requirements met"
}

const (
	gitLabShowAllFlags = "`--platform gitlab --all`"
	gitLabNoAcksFlags  = "`--platform gitlab --no-acks`"
)

// InboxHiddenFooter formats the footer shown when non-actionable PRs or MRs are hidden.
func (b Bundle) InboxHiddenFooter(hidden, acked int) string {
	if b.GitLab {
		count := b.OpenPRsCount(hidden)
		if b.IsZH() {
			if acked > 0 {
				return fmt.Sprintf("已隐藏 %s（含 %d 个本地已确认）· 重新运行时使用 %s 或 %s", count, acked, gitLabShowAllFlags, gitLabNoAcksFlags)
			}
			return "已隐藏 " + count + " · 重新运行时使用 " + gitLabShowAllFlags + " 查看全部"
		}
		if acked > 0 {
			return fmt.Sprintf("%s hidden (including %d locally acknowledged) · rerun with %s or %s", count, acked, gitLabShowAllFlags, gitLabNoAcksFlags)
		}
		return count + " hidden · rerun with " + gitLabShowAllFlags + " to view all"
	}
	if b.IsZH() {
		if acked > 0 {
			return fmt.Sprintf("已隐藏 %d 个已审批 / 等待评审 PR（含 %d 个本地已确认）· 加 --all 或 --no-acks 查看", hidden, acked)
		}
		return fmt.Sprintf("已隐藏 %d 个已审批 / 等待评审 PR · 加 --all 查看全部", hidden)
	}
	if acked > 0 {
		return fmt.Sprintf("%d approved / awaiting-review PRs hidden (including %d locally acked) · pass --all or --no-acks", hidden, acked)
	}
	return fmt.Sprintf("%d approved / awaiting-review PRs hidden · pass --all to view", hidden)
}

// InboxAckedFooter notes locally acknowledged PRs or MRs under --all/--bucket.
func (b Bundle) InboxAckedFooter(acked int) string {
	item := b.inboxChangeAbbr()
	flags := "--no-acks"
	if b.GitLab {
		flags = gitLabNoAcksFlags
	}
	if b.IsZH() {
		return fmt.Sprintf("%d 个 %s 已在本地确认静默 · 加 %s 查看原始状态", acked, item, flags)
	}
	return fmt.Sprintf("%d %s(s) locally acknowledged · pass %s to view unacked state", acked, item, flags)
}

// InboxEmptyMessage returns the empty-state message when no PRs are rendered.
func (b Bundle) InboxEmptyMessage(filtered bool) string {
	return b.InboxEmptyMessageForRole(triage.RoleAuthor, 1, filtered)
}

// InboxEmptyMessageForRole returns a role- and queue-aware empty-state message when no PRs are rendered.
func (b Bundle) InboxEmptyMessageForRole(role triage.Role, total int, filtered bool) string {
	item := b.inboxChangeAbbr()
	switch {
	case filtered:
		if b.IsZH() {
			return "没有符合当前筛选条件的 " + item + "。"
		}
		return "No " + item + "s matched the active filters."
	case total == 0:
		if b.IsZH() {
			if role == triage.RoleReviewer {
				return "当前没有请求你评审的 Open " + item + "。"
			}
			return "当前没有进行中的 Open " + item + "。"
		}
		name := "pull requests"
		if b.GitLab {
			name = "merge requests"
		}
		if role == triage.RoleReviewer {
			return "No open " + name + " are currently requesting your review."
		}
		return "No open " + name + " found."
	case b.IsZH():
		return "Inbox 清零！当前没有需要立即处理的 " + item + "。"
	default:
		return "Inbox zero! No " + item + "s require immediate action."
	}
}

// InboxEmptyTip returns the follow-up tip below the empty-state message.
func (b Bundle) InboxEmptyTip(total, acked int, showAll, filtered bool) string {
	if acked > 0 {
		if b.GitLab {
			return b.InboxAckedFooter(acked)
		}
		if b.IsZH() {
			return fmt.Sprintf("提示: 有 %d 个 PR 已在本地确认（加 --no-acks 可重新显示）。", acked)
		}
		return fmt.Sprintf("Tip: %d PR(s) locally acknowledged (pass --no-acks to include).", acked)
	}
	if filtered || showAll || total <= 0 {
		return ""
	}
	if b.GitLab {
		if b.IsZH() {
			return "重新运行时使用 " + gitLabShowAllFlags + " 查看全部 MR。"
		}
		return "Rerun with " + gitLabShowAllFlags + " to view all MRs."
	}
	if b.IsZH() {
		return "提示: 运行 `gh prloop inbox --all` 查看已审批和等待评审的 PR。"
	}
	return "Tip: run `gh prloop inbox --all` to view approved and waiting PRs."
}

// ChangesBaselineSaved returns the message and follow-up tip after writing the first snapshot.
func (b Bundle) ChangesBaselineSaved(openCount int) (msg, tip string) {
	if b.GitLab {
		count := b.OpenPRsCount(openCount)
		const command = "`gh prloop inbox --platform gitlab --changes`"
		if b.IsZH() {
			return "已保存基线快照（共 " + count + "）。",
				"保留相同的筛选条件，再次运行 " + command + " 查看变更。"
		}
		return "Saved baseline snapshot (" + count + ").",
			"Run " + command + " again with the same filters to see what changed."
	}
	if b.IsZH() {
		return fmt.Sprintf("已保存基线快照（共 %d 个 Open PR）。", openCount),
			"稍后再次运行 `gh prloop inbox --changes` 即可查看已合并 PR、新反馈、冲突和 CI 变化。"
	}
	return fmt.Sprintf("Saved baseline snapshot (%d open PRs).", openCount),
		"Run `gh prloop inbox --changes` again later to see merged PRs, new feedback, conflicts, and CI shifts."
}

// ChangesMeta formats the delta header metadata line.
func (b Bundle) ChangesMeta(viewer string, prevOpen, currOpen int, since, cacheNote string) string {
	count := b.OpenPRsRange(prevOpen, currOpen)
	var base string
	if b.IsZH() {
		base = fmt.Sprintf("@%s · %s · 对比 %s前", viewer, count, since)
	} else {
		base = fmt.Sprintf("@%s · %s · vs %s ago", viewer, count, since)
	}
	if cacheNote != "" {
		return base + " · " + cacheNote
	}
	return base
}

// ChangesNone returns the message when zero changes occurred since the previous snapshot.
func (b Bundle) ChangesNone() string {
	if b.IsZH() {
		return "相比上次快照暂无变化。"
	}
	return "No changes since the previous snapshot."
}

// DeltaShortLabel returns the compact metric-strip label for a delta category.
func (b Bundle) DeltaShortLabel(kind triage.DeltaKind) string {
	if b.GitLab && kind == triage.DeltaRemoved {
		if b.IsZH() {
			return "移出队列"
		}
		return "REMOVED"
	}
	if b.IsZH() {
		switch kind {
		case triage.DeltaNewFeedback:
			return "新反馈"
		case triage.DeltaMerged:
			return "已合并"
		case triage.DeltaBucketChanged:
			return "状态变更"
		case triage.DeltaCIChanged:
			return "CI 变更"
		case triage.DeltaNewPR:
			return "新增 " + b.inboxChangeAbbr()
		default:
			return "已关闭"
		}
	}
	switch kind {
	case triage.DeltaNewFeedback:
		return "NEW_FEEDBACK"
	case triage.DeltaMerged:
		return "MERGED"
	case triage.DeltaBucketChanged:
		return "STATUS"
	case triage.DeltaCIChanged:
		return "CI"
	case triage.DeltaNewPR:
		if b.GitLab {
			return "NEW MR"
		}
		return "NEW"
	default:
		return "CLOSED"
	}
}

// DeltaHeading returns the section title and subtitle for a delta category.
func (b Bundle) DeltaHeading(kind triage.DeltaKind) (title, subtitle string) {
	if b.IsZH() {
		switch kind {
		case triage.DeltaNewFeedback:
			return "新增评审反馈", "有未回复的真人评论"
		case triage.DeltaMerged:
			return "已合并", ""
		case triage.DeltaBucketChanged:
			return "状态变更", ""
		case triage.DeltaCIChanged:
			return "CI 变更", ""
		case triage.DeltaNewPR:
			return "新增 " + b.inboxChangeAbbr(), ""
		case triage.DeltaClosed:
			return "已关闭", ""
		default:
			return "已移出 Open 队列", ""
		}
	}
	switch kind {
	case triage.DeltaNewFeedback:
		return "NEW FEEDBACK", "unaddressed human comments"
	case triage.DeltaMerged:
		return "MERGED", ""
	case triage.DeltaBucketChanged:
		return "STATUS CHANGES", ""
	case triage.DeltaCIChanged:
		return "CI CHANGES", ""
	case triage.DeltaNewPR:
		return "NEW " + b.inboxChangeAbbr() + "s", ""
	case triage.DeltaClosed:
		return "CLOSED", ""
	default:
		return "REMOVED FROM OPEN QUEUE", ""
	}
}

// CISummaryMeta formats the header metadata for `ci --failed` / batch CI summaries.
func (b Bundle) CISummaryMeta(prs, checks int) string {
	if b.IsZH() {
		return fmt.Sprintf("%d 个 %s · %d 项失败检查", prs, b.inboxChangeAbbr(), checks)
	}
	prWord := b.inboxChangeAbbr()
	if prs != 1 {
		prWord += "s"
	}
	checkWord := "failing checks"
	if checks == 1 {
		checkWord = "failing check"
	}
	return fmt.Sprintf("%d %s · %d %s", prs, prWord, checks, checkWord)
}

// CIClassShortLabel returns the metric-strip label for a CI classification.
func (b Bundle) CIClassShortLabel(class triage.CIClassification) string {
	if b.IsZH() {
		switch class {
		case triage.CILikelyPRRegression:
			return "疑似回归"
		case triage.CIUnknown:
			return "待排查"
		default:
			return "偶发波动"
		}
	}
	switch class {
	case triage.CILikelyPRRegression:
		return "REGRESSION"
	case triage.CIUnknown:
		return "UNKNOWN"
	default:
		return "FLAKE"
	}
}

// CIClassHeading returns the section title and subtitle for a CI classification.
func (b Bundle) CIClassHeading(class triage.CIClassification) (title, subtitle string) {
	if b.IsZH() {
		switch class {
		case triage.CILikelyPRRegression:
			return "疑似回归", "大概率由本 " + b.inboxChangeAbbr() + " 改动引入"
		case triage.CIUnknown:
			return "待人工排查", "需要进一步检查日志"
		default:
			return "偶发波动", "外部环境/无关单测 · 已审批 " + b.inboxChangeAbbr() + " 请勿直接 force-push"
		}
	}
	switch class {
	case triage.CILikelyPRRegression:
		return "REGRESSION", "likely caused by your " + b.inboxChangeAbbr() + " diff"
	case triage.CIUnknown:
		return "UNKNOWN", "needs manual inspection"
	default:
		return "FLAKE", "external/transient — do not force-push approved " + b.inboxChangeAbbr() + "s"
	}
}

// CINoFailingPRs returns the green empty message for `ci --failed`.
func (b Bundle) CINoFailingPRs() string {
	if b.IsZH() {
		return "太棒了！当前没有 CI 失败的 Open " + b.inboxChangeAbbr() + "。"
	}
	return "No open " + b.inboxChangeAbbr() + "s with failing CI checks found."
}

// CINoFailingChecks returns the green empty message for single/batch PR checks.
func (b Bundle) CINoFailingChecks() string {
	if b.IsZH() {
		return "当前提交没有失败的 CI 检查。"
	}
	return "No failing CI checks found on current head."
}

// CIMissingCheckDetails reports a known failure without individual checks.
func (b Bundle) CIMissingCheckDetails() string {
	if b.IsZH() {
		return "CI 失败，缺少检查明细，无法诊断原因。"
	}
	return "CI failed. Check details are unavailable."
}

// CISingleFlakesTitle returns the collapsed group header for single-PR flakes.
func (b Bundle) CISingleFlakesTitle(count int) string {
	if b.IsZH() {
		return fmt.Sprintf("零星单 %s 波动 (%d)", b.inboxChangeAbbr(), count)
	}
	return fmt.Sprintf("Single-%s flakes (%d)", b.inboxChangeAbbr(), count)
}

// CIGroupCount formats the count tag inside a CI root-cause group header.
func (b Bundle) CIGroupCount(count int) string {
	if b.GitLab {
		if b.IsZH() {
			return fmt.Sprintf("%d 个任务", count)
		}
		if count == 1 {
			return "1 job"
		}
		return fmt.Sprintf("%d jobs", count)
	}
	if b.IsZH() {
		return fmt.Sprintf("%d %s", count, b.inboxChangeAbbr())
	}
	if count == 1 {
		return "1 " + b.inboxChangeAbbr()
	}
	return fmt.Sprintf("%d %ss", count, b.inboxChangeAbbr())
}

// CIFooterLegend returns optional approved marker legend and next-step hint for CI summaries.
// When showInspectHint is false (detail cards are already printed inline), the generic
// "Inspect logs" hint is omitted while preserving the approved legend and regression next steps.
func (b Bundle) CIFooterLegend(hasApproved bool, firstRegressionPR string, showInspectHint bool) (legend, nextStep string) {
	if hasApproved {
		if b.IsZH() {
			legend = "* = 已审批 " + b.inboxChangeAbbr() + "（切勿直接 force-push）"
		} else {
			legend = "* = approved " + b.inboxChangeAbbr() + " (do not force-push)"
		}
	}
	if firstRegressionPR != "" {
		return legend, b.ciRegressionNextStep(firstRegressionPR, showInspectHint)
	}
	if !showInspectHint {
		return legend, ""
	}
	if b.GitLab {
		if b.IsZH() {
			return legend, "查看单条日志：gh prloop ci 'group/project!123'"
		}
		return legend, "Inspect logs: gh prloop ci 'group/project!123'"
	}
	if b.IsZH() {
		nextStep = "查看单条完整日志: gh prloop ci <owner/repo#编号>"
	} else {
		nextStep = "Inspect logs: gh prloop ci <owner/repo#number>"
	}
	return legend, nextStep
}

func (b Bundle) ciRegressionNextStep(pr string, showInspectHint bool) string {
	if b.GitLab {
		pr = "'" + pr + "'"
	}
	switch {
	case b.IsZH() && showInspectHint:
		return fmt.Sprintf("下一步: gh prloop ci %s  ·  gh prloop pack %s --diff", pr, pr)
	case b.IsZH():
		return fmt.Sprintf("下一步: gh prloop pack %s --diff", pr)
	case showInspectHint:
		return fmt.Sprintf("Next: gh prloop ci %s  |  gh prloop pack %s --diff", pr, pr)
	default:
		return fmt.Sprintf("Next: gh prloop pack %s --diff", pr)
	}
}

// CIDetailLabels holds localized field labels for single-PR CI diagnosis output.
type CIDetailLabels struct {
	State      string
	Review     string
	CI         string
	Files      string
	Reason     string
	URL        string
	ErrorLines string
}

// CIDetail returns localized field labels for single-PR CI diagnosis output.
func (b Bundle) CIDetail() CIDetailLabels {
	if b.IsZH() {
		return CIDetailLabels{
			State:      "状态",
			Review:     "评审",
			CI:         "CI",
			Files:      "改动文件",
			Reason:     "原因",
			URL:        "链接",
			ErrorLines: "关键报错",
		}
	}
	return CIDetailLabels{
		State:      "State",
		Review:     "Review",
		CI:         "CI",
		Files:      "Changed files",
		Reason:     "Reason",
		URL:        "URL",
		ErrorLines: "Key error lines",
	}
}

// PRStateLabel localizes non-open PR states (MERGED / CLOSED) for detail cards.
func (b Bundle) PRStateLabel(state string) string {
	s := strings.ToUpper(strings.TrimSpace(state))
	if !b.IsZH() {
		return s
	}
	switch s {
	case "MERGED":
		return "已合并 (MERGED)"
	case "CLOSED":
		return "已关闭 (CLOSED)"
	default:
		return s
	}
}

// CIClassBadge returns the badge text rendered beside a single CI check name.
func (b Bundle) CIClassBadge(c triage.CIClassification) string {
	if b.IsZH() {
		switch c {
		case triage.CILikelyPRRegression:
			return "疑似回归 · LIKELY_PR_REGRESSION"
		case triage.CILikelyExternalFlake:
			return "偶发波动 · LIKELY_EXTERNAL_OR_FLAKE"
		default:
			return "待排查 · UNKNOWN"
		}
	}
	return string(c)
}

var statusLabels = map[string]struct{ en, zh string }{
	"review":                 {"Review", "评审"},
	"review_change":          {"Review the latest changes", "评审最新改动"},
	"individual_request":     {"Changes requested by a reviewer", "有评审人要求修改"},
	"resolved":               {"Resolved", "已解决"},
	"outdated":               {"Outdated", "已过时"},
	"draft":                  {"Draft", "草稿"},
	"inspect_feedback":       {"Check the latest feedback", "查看最新评审意见"},
	"inspect_ci":             {"Inspect failing checks", "排查失败的检查"},
	"resolve_conflicts":      {"Resolve merge conflicts", "处理合并冲突"},
	"wait_for_review":        {"Waiting for review", "等待评审"},
	"history_incomplete":     {"Only part of the history is shown", "仅展示部分历史记录"},
	"checks_incomplete":      {"Only part of the checks are shown", "仅展示部分检查结果"},
	"merge_time_unavailable": {"Merge time unavailable", "无法获取合并时间"},
	"close_time_unavailable": {"Close time unavailable", "无法获取关闭时间"},
	"author_comment":         {"Author comment", "作者留言"},
	"comment":                {"Comment", "留言"},
	"thread":                 {"Discussion", "行内讨论"},
	"commit":                 {"Commit", "提交"},
}

// StatusLabel localizes action, event and warning codes from status.
func (b Bundle) StatusLabel(code string) string {
	label, ok := statusLabels[code]
	if !ok {
		return code
	}
	if b.IsZH() {
		return label.zh
	}
	return label.en
}

// ReviewLabel localizes a GitHub review status string while keeping standard meaning clear.
func (b Bundle) ReviewLabel(status string) string {
	if !b.IsZH() {
		if status == "" {
			return "NONE"
		}
		return status
	}
	switch status {
	case "APPROVED":
		return "已审批 (APPROVED)"
	case "CHANGES_REQUESTED":
		return "要求修改 (CHANGES_REQUESTED)"
	case "REVIEW_REQUIRED":
		return "待评审"
	default:
		return "无"
	}
}

// MoreItems formats an overflow suffix like "(+3 more)" / "(另有 3 项)".
func (b Bundle) MoreItems(n int) string {
	if b.IsZH() {
		return fmt.Sprintf(" (+%d 项)", n)
	}
	return fmt.Sprintf(" (+%d more)", n)
}

// StatsLabels returns localized labels for `gh prloop stats`.
type StatsLabels struct {
	Total           string
	Merged          string
	MergedRateFmt   string
	Open            string
	Closed          string
	PullSharkHeader string
	CurrentTier     string
	NextTier        string
	RemainingFmt    string
	MaxTierUnlocked string
	TopReposHeader  string
	TopReposSub     string
	MergedUnit      string
}

// Stats returns localized labels for the stats dashboard.
func (b Bundle) Stats() StatsLabels {
	if b.IsZH() {
		return StatsLabels{
			Total:           "总 " + b.inboxChangeAbbr(),
			Merged:          "已合并",
			MergedRateFmt:   "%.1f%% 合并率",
			Open:            "进行中",
			Closed:          "已关闭",
			PullSharkHeader: "Pull Shark 成就进度",
			CurrentTier:     "当前等级",
			NextTier:        "下一目标",
			RemainingFmt:    "还差 %d 个",
			MaxTierUnlocked: "已解锁最高等级（x4 Gold）！",
			TopReposHeader:  "高频贡献仓库",
			TopReposSub:     "最近 100 个已合并 " + b.inboxChangeAbbr(),
			MergedUnit:      "已合并",
		}
	}
	return StatsLabels{
		Total:           "Total",
		Merged:          "Merged",
		MergedRateFmt:   "%.1f%% merge rate",
		Open:            "Open",
		Closed:          "Closed",
		PullSharkHeader: "Pull Shark Progress",
		CurrentTier:     "Current tier",
		NextTier:        "Next target",
		RemainingFmt:    "%d remaining",
		MaxTierUnlocked: "Max tier unlocked (x4 Gold)!",
		TopReposHeader:  "Top Repositories",
		TopReposSub:     "last 100 merged " + b.inboxChangeAbbr() + "s",
		MergedUnit:      "merged",
	}
}

const legacyAckCommand = "gh prloop ack --platform github --import-legacy"
const legacyAckPreviewCommand = legacyAckCommand + " --dry-run"

// LegacyAckHint explains how to preview and import legacy GitHub acknowledgments.
func (b Bundle) LegacyAckHint() string {
	if b.IsZH() {
		return "在配置根目录中发现旧版 state.json。运行 `" + legacyAckPreviewCommand + "` 预览。请先确认旧记录都属于预览中的 GitHub 账号，再用 --confirm-account 导入。"
	}
	return "Found legacy state.json in the configuration root. Run `" + legacyAckPreviewCommand + "` to preview the import. Confirm all records belong to the previewed GitHub account before using --confirm-account."
}

// LegacyAckImport identifies the target account without revealing any ACK contents.
func (b Bundle) LegacyAckImport(host, login string, id int64, imported, skipped int, dryRun bool) string {
	if !dryRun {
		if b.IsZH() {
			return fmt.Sprintf("%s @%s（ID %d）已导入 %d 条旧 GitHub ACK，跳过 %d 条。", host, login, id, imported, skipped)
		}
		return fmt.Sprintf("Imported %d legacy GitHub ACKs to %s @%s (ID %d). Skipped %d.", imported, host, login, id, skipped)
	}
	cmd := fmt.Sprintf("%s --confirm-account %s/%d", legacyAckCommand, host, id)
	if b.IsZH() {
		return fmt.Sprintf("%s @%s（ID %d）预计导入 %d 条旧 GitHub ACK，跳过 %d 条。确认旧记录都属于该账号后再运行\n%s", host, login, id, imported, skipped, cmd)
	}
	return fmt.Sprintf("Would import %d legacy GitHub ACKs to %s @%s (ID %d). Skipped %d. Run only if all records belong to this account.\n%s", imported, host, login, id, skipped, cmd)
}

// AckEmpty returns the message when no PRs or MRs are locally acknowledged.
func (b Bundle) AckEmpty() string {
	item := b.inboxChangeAbbr()
	if b.IsZH() {
		return "当前没有本地已确认静默的 " + item + "。"
	}
	return "No locally acknowledged " + item + "s."
}

// AckCleared returns the confirmation message for `ack --clear`.
func (b Bundle) AckCleared(count int) string {
	if b.IsZH() {
		return fmt.Sprintf("已清空 %d 条本地确认记录。", count)
	}
	return fmt.Sprintf("Cleared %d local acknowledgment(s).", count)
}

// AckRemoved returns the confirmation message for `ack --undo`.
func (b Bundle) AckRemoved(ref string) string {
	if b.IsZH() {
		return fmt.Sprintf("已取消 %s 的本地确认。", ref)
	}
	return fmt.Sprintf("Removed local acknowledgment for %s.", ref)
}

// AckMissing returns the message when `ack --undo` targets a PR that was not acked.
func (b Bundle) AckMissing(ref string) string {
	if b.IsZH() {
		return fmt.Sprintf("未找到 %s 的本地确认记录。", ref)
	}
	return fmt.Sprintf("No local acknowledgment found for %s.", ref)
}

// AckSaved returns the confirmation message for `ack <ref>`.
func (b Bundle) AckSaved(ref, ts string) string {
	return b.AckSavedWithMeta(ref, ts, "", "")
}

// AckSavedWithMeta returns the confirmation message for `ack <ref>` including optional expiry and note.
func (b Bundle) AckSavedWithMeta(ref, ts, untilStr, note string) string {
	var details string
	if b.IsZH() {
		details = fmt.Sprintf("时间 %s", ts)
		if untilStr != "" {
			details += fmt.Sprintf("，到期 %s 自动恢复", untilStr)
		} else {
			details += "，有新动态时将自动恢复提醒"
		}
		if note != "" {
			details += fmt.Sprintf("，备注: %q", note)
		}
		return fmt.Sprintf("已在本地确认 %s（%s）。", ref, details)
	}
	details = fmt.Sprintf("at %s", ts)
	if untilStr != "" {
		details += fmt.Sprintf(", resurfaces at %s", untilStr)
	} else {
		details += ", will resurface on new activity"
	}
	if note != "" {
		details += fmt.Sprintf(", note: %q", note)
	}
	return fmt.Sprintf("Acknowledged %s locally (%s).", ref, details)
}

// AckUntilStatus formats the remaining duration or expired badge for `ack --list`.
// Durations of at least 1 minute round to the nearest minute so freshly set
// deadlines like `--until 3d` display cleanly as `3d` / `3天` instead of `2d23h`.
func (b Bundle) AckUntilStatus(remaining time.Duration, expired bool) string {
	if expired {
		if b.IsZH() {
			return "已到期"
		}
		return "expired"
	}
	if remaining >= time.Minute {
		remaining += 30 * time.Second
	}
	if b.IsZH() {
		return "剩余 " + b.FormatDuration(remaining)
	}
	return "expires in " + b.FormatDuration(remaining)
}

// AckListHeader returns the header metadata for `ack --list`.
func (b Bundle) AckListHeader(count int) string {
	item := b.inboxChangeAbbr()
	if b.IsZH() {
		return fmt.Sprintf("%d 个本地已确认 %s", count, item)
	}
	return fmt.Sprintf("%d locally acknowledged %s(s)", count, item)
}

// AckListSubtitle returns the concise description line inside the `ack --list` header card.
func (b Bundle) AckListSubtitle() string {
	if b.GitLab {
		if b.IsZH() {
			return "本地静默记录 · 有新动态或到期时恢复提醒"
		}
		return "Locally silenced MRs · resurface on new activity or expiry"
	}
	if b.IsZH() {
		return "本地静默记录 · 有新动态或 CI 变更时自动恢复提醒"
	}
	return "Locally silenced PRs · automatically resurface on new activity or CI changes"
}

// AckCIBadge renders the CI flake fingerprint badge in `ack --list`.
func (b Bundle) AckCIBadge(headSHA string, checkCount int) string {
	short := headSHA
	if len(short) > 8 {
		short = short[:8]
	}
	if b.IsZH() {
		if checkCount > 0 {
			return fmt.Sprintf("CI 静默: %d 项 @ %s", checkCount, short)
		}
		return fmt.Sprintf("CI 静默 @ %s", short)
	}
	if checkCount > 0 {
		return fmt.Sprintf("CI snooze: %d check(s) @ %s", checkCount, short)
	}
	return fmt.Sprintf("CI snooze @ %s", short)
}

// AckCISaved returns the confirmation message for `ack --ci <ref>`.
func (b Bundle) AckCISaved(ref, headSHA string, checkCount int, untilStr, note string) string {
	short := headSHA
	if len(short) > 8 {
		short = short[:8]
	}
	if b.IsZH() {
		details := fmt.Sprintf("绑定提交 %s", short)
		if checkCount > 0 {
			details += fmt.Sprintf(" · %d 项失败检查", checkCount)
		}
		if untilStr != "" {
			details += fmt.Sprintf("，到期 %s 或有新提交/新失败时自动恢复", untilStr)
		} else {
			details += "，有新提交、新失败项或新评论时自动恢复"
		}
		if note != "" {
			details += fmt.Sprintf("，备注: %q", note)
		}
		return fmt.Sprintf("已本地静默 %s 的已知 CI 波动（%s）。", ref, details)
	}
	details := fmt.Sprintf("head %s", short)
	if checkCount > 0 {
		details += fmt.Sprintf(", %d failing check(s)", checkCount)
	}
	if untilStr != "" {
		details += fmt.Sprintf(", resurfaces at %s or on new commit/check failure", untilStr)
	} else {
		details += ", auto-wakes on new commit, new check failure, or new comment"
	}
	if note != "" {
		details += fmt.Sprintf(", note: %q", note)
	}
	return fmt.Sprintf("Snoozed known CI flake for %s (%s).", ref, details)
}

// AckCINoFailing returns the notice when `ack --ci` targets a PR with no failing checks.
func (b Bundle) AckCINoFailing(ref string) string {
	if b.IsZH() {
		return fmt.Sprintf("%s 当前没有失败的 CI 检查，未写入 CI 静默（如仅需静默评论，请去掉 --ci）。", ref)
	}
	return fmt.Sprintf("%s has no failing CI checks to snooze (omit --ci to acknowledge human comments only).", ref)
}

// AckListTimestampLabel returns the timestamp prefix for `ack --list`.
func (b Bundle) AckListTimestampLabel() string {
	if b.IsZH() {
		return "确认于"
	}
	return "acked"
}

// WatchTitle returns the header card title for `gh prloop watch`.
func (b Bundle) WatchTitle(role triage.Role) string {
	return b.inboxTitle("watch", role)
}

// WatchMeta formats the header metadata strip for `gh prloop watch`.
func (b Bundle) WatchMeta(interval time.Duration, repoFilter string, notify bool) string {
	every := b.FormatDuration(interval)
	intervalLabel := "every " + every
	notifyLabel := "notify on"
	stopLabel := "Ctrl+C to stop"
	if b.IsZH() {
		intervalLabel = "每 " + every + " 轮询"
		notifyLabel = "桌面通知"
		stopLabel = "Ctrl+C 退出"
	}
	parts := []string{intervalLabel}
	if repoFilter != "" {
		parts = append(parts, repoFilter)
	}
	if notify {
		parts = append(parts, notifyLabel)
	}
	parts = append(parts, stopLabel)
	return strings.Join(parts, " · ")
}

// WatchBaselineWaiting returns the startup baseline confirmation line in watch mode.
func (b Bundle) WatchBaselineWaiting(openCount int) string {
	if b.GitLab {
		count := b.OpenPRsCount(openCount)
		if b.IsZH() {
			return "已保存基线快照（" + count + "），正在静默守望后续变更..."
		}
		return "Saved baseline snapshot (" + count + "). Watching for changes..."
	}
	if b.IsZH() {
		return fmt.Sprintf("已保存基线快照（%d 个 Open PR），正在静默守望后续变更...", openCount)
	}
	return fmt.Sprintf("Saved baseline snapshot (%d open PRs); watching quietly for changes...", openCount)
}

// WatchQuietStart returns the first-tick no-changes status line in watch mode.
func (b Bundle) WatchQuietStart(openCount int) string {
	if b.GitLab {
		count := b.OpenPRsCount(openCount)
		if b.IsZH() {
			return "暂无变化（" + count + "），开始静默守望..."
		}
		return "No changes yet (" + count + "). Watching for changes..."
	}
	if b.IsZH() {
		return fmt.Sprintf("暂无变化（%d 个 Open PR），开始静默守望...", openCount)
	}
	return fmt.Sprintf("No changes yet (%d open PRs); watching quietly...", openCount)
}

// WatchNotifyTitle returns the desktop notification title for `watch --notify`.
func (b Bundle) WatchNotifyTitle() string {
	item := b.inboxChangeAbbr()
	if b.IsZH() {
		return "gh-prloop " + item + " 动态提醒"
	}
	return "gh-prloop " + item + " update"
}

// MarkdownLabels holds localized labels for `inbox --format md` reports.
type MarkdownLabels struct {
	Updated       string
	Window        string
	Changes       string
	Queue         string
	Reason        string
	LatestComment string
}

// Markdown returns localized field labels for Markdown summary exports.
func (b Bundle) Markdown() MarkdownLabels {
	if b.IsZH() {
		return MarkdownLabels{
			Updated:       "更新时间",
			Window:        "对比窗口",
			Changes:       "变更汇总",
			Queue:         "当前队列",
			Reason:        "状态",
			LatestComment: "最新反馈",
		}
	}
	return MarkdownLabels{
		Updated:       "Updated",
		Window:        "Window",
		Changes:       "Changes",
		Queue:         "Current queue",
		Reason:        "Reason",
		LatestComment: "Latest feedback",
	}
}

// InboxMarkdownTitle returns the top-level heading for `inbox --format md`.
func (b Bundle) InboxMarkdownTitle(role triage.Role, viewer string) string {
	item := b.markdownChangeName()
	if role == triage.RoleReviewer {
		if b.IsZH() {
			return fmt.Sprintf("待评审 %s 摘要（@%s）", item, viewer)
		}
		return fmt.Sprintf("%s Review Queue (@%s)", item, viewer)
	}
	if b.IsZH() {
		return fmt.Sprintf("%s 进展摘要（@%s）", item, viewer)
	}
	return fmt.Sprintf("%s Status Summary (@%s)", item, viewer)
}

// ChangesMarkdownTitle returns the top-level heading for `inbox --changes --format md`.
func (b Bundle) ChangesMarkdownTitle(role triage.Role, viewer string) string {
	item := b.markdownChangeName()
	if role == triage.RoleReviewer {
		if b.IsZH() {
			return fmt.Sprintf("待评审 %s 增量摘要（@%s）", item, viewer)
		}
		return fmt.Sprintf("%s Review Changes Summary (@%s)", item, viewer)
	}
	if b.IsZH() {
		return fmt.Sprintf("%s 增量进展摘要（@%s）", item, viewer)
	}
	return fmt.Sprintf("%s Changes Summary (@%s)", item, viewer)
}

func (b Bundle) markdownChangeName() string {
	if b.GitLab {
		return "GitLab MR"
	}
	return "PR"
}

// ChangesMarkdownWindow formats the comparison time range for `inbox --changes --format md`.
func (b Bundle) ChangesMarkdownWindow(prevAt, currAt time.Time, since string) string {
	prevStr := prevAt.UTC().Format("2006-01-02 15:04 UTC")
	currStr := currAt.UTC().Format("2006-01-02 15:04 UTC")
	if b.IsZH() {
		return fmt.Sprintf("%s → %s（对比 %s前）", prevStr, currStr, since)
	}
	return fmt.Sprintf("%s → %s (vs %s ago)", prevStr, currStr, since)
}

// CIRerunLabels holds localized labels for `gh prloop ci --rerun-flakes`.
type CIRerunLabels struct {
	Triggered    string
	DryRun       string
	Forbidden    string
	Skipped      string
	Failed       string
	ExternalSkip string
	ClosedPRSkip string
}

// CIRerun returns localized labels for flaky job rerun reporting.
func (b Bundle) CIRerun() CIRerunLabels {
	if b.IsZH() {
		return CIRerunLabels{
			Triggered:    "已触发重跑",
			DryRun:       "预览重跑",
			Forbidden:    "HTTP 403 · 无写权限",
			Skipped:      "已跳过",
			Failed:       "重跑失败",
			ExternalSkip: "外部检查（无 GitHub Actions Job ID）",
			ClosedPRSkip: "PR 已合并或已关闭，跳过重跑",
		}
	}
	return CIRerunLabels{
		Triggered:    "re-run triggered",
		DryRun:       "dry-run",
		Forbidden:    "HTTP 403 · no write permission",
		Skipped:      "skipped",
		Failed:       "rerun failed",
		ExternalSkip: "external check (no GitHub Actions job ID)",
		ClosedPRSkip: "PR is already merged or closed; skipped",
	}
}

// CIRerunHeading returns the section title and subtitle for `ci --rerun-flakes`.
func (b Bundle) CIRerunHeading(dryRun bool) (title, subtitle string) {
	if dryRun {
		if b.IsZH() {
			return "偶发波动重跑预览", "演练模式 · 不会向 GitHub 发起写请求"
		}
		return "FLAKE RERUN PREVIEW", "dry-run — no write requests sent to GitHub"
	}
	if b.IsZH() {
		return "偶发波动重跑", "仅重跑偶发波动（LIKELY_EXTERNAL_OR_FLAKE）的 Actions Job"
	}
	return "FLAKE RERUN", "re-running LIKELY_EXTERNAL_OR_FLAKE Actions jobs"
}

// CIRerunNoEligible returns the notice when no flaky checks qualify for rerun.
func (b Bundle) CIRerunNoEligible(untouched int) string {
	if untouched > 0 {
		if b.IsZH() {
			return fmt.Sprintf("当前没有可重跑的偶发波动检查（另有 %d 项疑似回归或待排查检查未触碰）。", untouched)
		}
		return fmt.Sprintf("No LIKELY_EXTERNAL_OR_FLAKE checks eligible to re-run (%d regression/unknown check(s) left untouched).", untouched)
	}
	if b.IsZH() {
		return "当前没有可重跑的偶发波动检查。"
	}
	return "No LIKELY_EXTERNAL_OR_FLAKE checks eligible to re-run."
}

// CIRerunForbiddenHint explains a 403 rerun response on an external repository.
func (b Bundle) CIRerunForbiddenHint(repo string) string {
	if b.IsZH() {
		return fmt.Sprintf("外部仓库 %s 无写权限（或 Token 缺少 Actions 权限），请打开下方链接查看或请维护者重跑", repo)
	}
	return fmt.Sprintf("No Actions write permission on %s (or token lacks workflow scope) — open link or ask a maintainer to re-run", repo)
}

// CIRerunDryRunTip returns the follow-up tip after a `--rerun-flakes --dry-run` preview.
func (b Bundle) CIRerunDryRunTip(eligible int) string {
	if b.IsZH() {
		return fmt.Sprintf("提示：去掉 --dry-run 即可对上述 %d 个符合条件的 GitHub Actions Job 发起重跑。", eligible)
	}
	return fmt.Sprintf("Tip: remove --dry-run to trigger re-run for %d eligible GitHub Actions job(s).", eligible)
}

// CIRerunUntouchedNote reports how many non-flake checks were intentionally skipped.
func (b Bundle) CIRerunUntouchedNote(untouched int) string {
	if b.IsZH() {
		return fmt.Sprintf("已保留 %d 项疑似回归 / 待排查检查未重跑（--rerun-flakes 仅作用于偶发波动）。", untouched)
	}
	return fmt.Sprintf("Left %d regression/unknown check(s) untouched (--rerun-flakes targets flakes only).", untouched)
}

// PackCopied formats the confirmation line printed by `gh prloop pack --copy`.
func (b Bundle) PackCopied(ref, kind string, byteCount, estTokens int) string {
	bytesFmt := render.FormatIntCommas(byteCount)
	tokensFmt := render.FormatIntCommas(estTokens)
	if b.IsZH() {
		return fmt.Sprintf("已将 %s 的原始 %s 上下文复制到剪贴板（%s 字节 · 约 %s tokens）。", ref, kind, bytesFmt, tokensFmt)
	}
	return fmt.Sprintf("Copied %s raw %s bundle to clipboard (%s bytes · ~%s tokens).", ref, kind, bytesFmt, tokensFmt)
}

// DoctorLabels holds metric labels for `gh prloop doctor`.
type DoctorLabels struct {
	Pass string
	Warn string
	Fail string
}

// Doctor returns localized status counter labels for `gh prloop doctor`.
func (b Bundle) Doctor() DoctorLabels {
	if b.IsZH() {
		return DoctorLabels{Pass: "通过", Warn: "警告", Fail: "失败"}
	}
	return DoctorLabels{Pass: "Pass", Warn: "Warn", Fail: "Fail"}
}

// DoctorAuthOK describes a resolved token source (without exposing any secret).
func (b Bundle) DoctorAuthOK(source string) string {
	if b.IsZH() {
		return fmt.Sprintf("认证就绪（Token 来源: %s）", source)
	}
	return fmt.Sprintf("Authentication ready (token source: %s)", source)
}

// DoctorAuthMissing describes missing authentication for the selected platform.
func (b Bundle) DoctorAuthMissing() string {
	if b.GitLab {
		if b.IsZH() {
			return "未检测到 GitLab 认证（请使用 glab 登录该实例或设置 GITLAB_TOKEN）"
		}
		return "GitLab authentication missing (sign in to the instance with glab or set GITLAB_TOKEN)"
	}
	if b.IsZH() {
		return "未检测到 GitHub 认证（请运行 gh auth login 或设置 GH_TOKEN）"
	}
	return "GitHub authentication missing (run `gh auth login` or set GH_TOKEN)"
}

// DoctorAPIOK describes a successful GitHub API connectivity check.
func (b Bundle) DoctorAPIOK(viewer string) string {
	if b.IsZH() {
		return fmt.Sprintf("GitHub API 连接正常（已登录 @%s）", viewer)
	}
	return fmt.Sprintf("GitHub API reachable (authenticated as @%s)", viewer)
}

// DoctorAPIFailed describes a failed GitHub API probe.
func (b Bundle) DoctorAPIFailed() string {
	if b.IsZH() {
		return "GitHub API 连通性检查失败"
	}
	return "GitHub API connectivity check failed"
}

// DoctorGitLabAPIOK describes a successful GitLab REST or GraphQL probe.
func (b Bundle) DoctorGitLabAPIOK(api, viewer string) string {
	if b.IsZH() {
		if viewer != "" {
			return fmt.Sprintf("%s 连接正常（已登录 @%s）", api, viewer)
		}
		return api + " 连接正常"
	}
	if viewer != "" {
		return fmt.Sprintf("%s reachable (authenticated as @%s)", api, viewer)
	}
	return api + " reachable"
}

// DoctorGitLabAPIFailed describes a failed GitLab REST or GraphQL probe.
func (b Bundle) DoctorGitLabAPIFailed(api string) string {
	if b.IsZH() {
		return api + " 连通性检查失败"
	}
	return api + " connectivity check failed"
}

// DoctorRateLimit formats a GraphQL or REST rate-limit status line.
func (b Bundle) DoctorRateLimit(apiLabel string, remaining, limit int, resetIn string) string {
	remFmt := render.FormatIntCommas(remaining)
	limFmt := render.FormatIntCommas(limit)
	if b.IsZH() {
		if resetIn != "" {
			return fmt.Sprintf("%s 配额: 剩余 %s / %s（约 %s 后重置）", apiLabel, remFmt, limFmt, resetIn)
		}
		return fmt.Sprintf("%s 配额: 剩余 %s / %s", apiLabel, remFmt, limFmt)
	}
	if resetIn != "" {
		return fmt.Sprintf("%s rate limit: %s / %s remaining (resets in %s)", apiLabel, remFmt, limFmt, resetIn)
	}
	return fmt.Sprintf("%s rate limit: %s / %s remaining", apiLabel, remFmt, limFmt)
}

// DoctorConfigDefault describes using default settings when config.json does not exist.
func (b Bundle) DoctorConfigDefault() string {
	if b.IsZH() {
		return "配置正常（未创建 config.json，使用默认值）"
	}
	return "Config OK (config.json not present; using defaults)"
}

// DoctorConfigLoaded describes a valid config.json file.
func (b Bundle) DoctorConfigLoaded(path string) string {
	if b.IsZH() {
		return fmt.Sprintf("配置已加载：%s", path)
	}
	return fmt.Sprintf("Config loaded: %s", path)
}

// DoctorConfigError describes an invalid config.json file.
func (b Bundle) DoctorConfigError() string {
	if b.IsZH() {
		return "配置文件解析失败"
	}
	return "Configuration error"
}

// DoctorStateError describes an invalid state.json file.
func (b Bundle) DoctorStateError() string {
	if b.IsZH() {
		return "本地状态文件 state.json 解析失败"
	}
	return "Local state.json parse error"
}

// DoctorLocalFileOK describes a valid local state file.
func (b Bundle) DoctorLocalFileOK(path string) string {
	if b.IsZH() {
		return path + " 读取正常"
	}
	return path + " readable"
}

// DoctorLocalFileAbsent describes a local state file that has not been created.
func (b Bundle) DoctorLocalFileAbsent(path string) string {
	if b.IsZH() {
		return path + " 尚未创建"
	}
	return path + " not present"
}

// DoctorLocalFileError describes unreadable or invalid local state.
func (b Bundle) DoctorLocalFileError(path string) string {
	if b.IsZH() {
		return path + " 无法读取或内容无效"
	}
	return path + " unreadable or invalid"
}

// DoctorWatchSnapshots counts valid watch snapshots in the current account.
func (b Bundle) DoctorWatchSnapshots(count int) string {
	if b.IsZH() {
		return fmt.Sprintf("watch 快照读取正常（%d 个）", count)
	}
	return fmt.Sprintf("Watch snapshots readable (%d)", count)
}

// DoctorStateSummary summarizes active/CI/expired acks and local storage size.
func (b Bundle) DoctorStateSummary(active, ciAcks, expired int, totalBytes int64) string {
	sizeFmt := formatBytesCompact(totalBytes)
	if b.IsZH() {
		s := fmt.Sprintf("本地状态正常：生效静默 %d 项", active)
		if ciAcks > 0 {
			s += fmt.Sprintf("（含 %d 项 CI 静默）", ciAcks)
		}
		if expired > 0 {
			s += fmt.Sprintf(" · 已到期 %d 项", expired)
		}
		if b.GitLab {
			return s + fmt.Sprintf(" · 文件大小 %s", sizeFmt)
		}
		return s + fmt.Sprintf(" · 缓存与状态占用 %s", sizeFmt)
	}
	s := fmt.Sprintf("Local state OK: %d active ack(s)", active)
	if ciAcks > 0 {
		s += fmt.Sprintf(" (%d CI snooze)", ciAcks)
	}
	if expired > 0 {
		s += fmt.Sprintf(" · %d expired", expired)
	}
	return s + fmt.Sprintf(" · local files %s", sizeFmt)
}

func formatBytesCompact(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// AckFlakesHeading returns the header title and subtitle for `ack --ci --all-flakes`.
func (b Bundle) AckFlakesHeading(dryRun bool) (title, subtitle string) {
	if dryRun {
		if b.IsZH() {
			return "批量 CI 波动静默预览", "演练模式 · 不会写入 state.json"
		}
		return "BATCH CI FLAKE SNOOZE PREVIEW", "dry-run — state.json will not be modified"
	}
	if b.IsZH() {
		return "批量 CI 波动静默", "仅静默全部失败项均为偶发波动的 " + b.inboxChangeAbbr() + "（绑定提交 SHA）"
	}
	return "BATCH CI FLAKE SNOOZE", "snoozing " + b.inboxChangeAbbr() + "s where all failing checks are LIKELY_EXTERNAL_OR_FLAKE"
}

// AckFlakesMeta formats the header metadata string for `ack --ci --all-flakes`.
func (b Bundle) AckFlakesMeta(scanned, eligible, skipped int) string {
	if b.IsZH() {
		return fmt.Sprintf("扫描 %d 个红灯 %s · 可静默 %d · 跳过 %d", scanned, b.inboxChangeAbbr(), eligible, skipped)
	}
	return fmt.Sprintf("scanned %d failing %s(s) · eligible %d · skipped %d", scanned, b.inboxChangeAbbr(), eligible, skipped)
}

// AckFlakesNoFailing reports when no unacknowledged failing PRs were found to scan.
func (b Bundle) AckFlakesNoFailing() string {
	if b.IsZH() {
		return "当前没有未静默的红灯 " + b.inboxChangeAbbr() + "，无需批量处理。"
	}
	return "No unacknowledged failing " + b.inboxChangeAbbr() + "s found."
}

// AckFlakesNoneEligible reports when no failing changes are eligible for batch snooze.
func (b Bundle) AckFlakesNoneEligible() string {
	if b.IsZH() {
		return "没有符合批量静默条件的 " + b.inboxChangeAbbr() + "。"
	}
	return "No " + b.inboxChangeAbbr() + "s eligible for batch snooze."
}

// AckFlakesDryRunTip guides the user to apply the previewed batch CI snooze.
func (b Bundle) AckFlakesDryRunTip(count int) string {
	if b.IsZH() {
		return fmt.Sprintf("提示：去掉 --dry-run 即可将上述 %d 个偶发波动 %s 写入本地静默。", count, b.inboxChangeAbbr())
	}
	return fmt.Sprintf("Tip: remove --dry-run to locally snooze %d flaky %s(s).", count, b.inboxChangeAbbr())
}

// AckFlakesSkippedHeader labels the skipped section of `ack --ci --all-flakes`.
func (b Bundle) AckFlakesSkippedHeader(count int) string {
	if b.IsZH() {
		return fmt.Sprintf("跳过的 %s（%d）", b.inboxChangeAbbr(), count)
	}
	return fmt.Sprintf("Skipped %ss (%d)", b.inboxChangeAbbr(), count)
}

// AckFlakesSkipReason explains why a failing PR was skipped by `--all-flakes`.
func (b Bundle) AckFlakesSkipReason(kind string) string {
	if b.IsZH() {
		switch kind {
		case "regression":
			return "包含疑似 " + b.inboxChangeAbbr() + " 回归失败"
		case "unknown":
			return "包含未归类 / 需排查的失败项"
		case "no_sha":
			return "缺少 head 提交 SHA"
		case "no_checks":
			return "未解析出具体失败检查项"
		case "checks_incomplete":
			return "GitHub 仅返回了此提交的部分检查项"
		default:
			return "诊断拉取失败"
		}
	}
	switch kind {
	case "regression":
		return "contains LIKELY_PR_REGRESSION failure"
	case "unknown":
		return "contains UNKNOWN failure requiring inspection"
	case "no_sha":
		return "missing head commit SHA"
	case "no_checks":
		return "no concrete failing checks identified"
	case "checks_incomplete":
		return "GitHub returned only part of the checks for this commit"
	default:
		return "diagnosis fetch failed"
	}
}

// InitPromptLabels holds localized interactive prompt strings for `gh prloop init`.
type InitPromptLabels struct {
	Overwrite         string
	Lang              string
	CacheTTL          string
	ExcludeDrafts     string
	MaxDiffLines      string
	IgnoreBots        string
	IgnoreRepos       string
	Platform          string
	GitLabHost        string
	GitLabRemoteHosts string
}

// InitPrompts returns localized prompts for `gh prloop init`.
func (b Bundle) InitPrompts() InitPromptLabels {
	if b.IsZH() {
		return InitPromptLabels{
			Overwrite:         "配置文件已存在，是否覆盖？",
			Lang:              "默认输出语言 (auto / en / zh)",
			CacheTTL:          "Inbox 本地缓存时长 (如 60s，0 表示禁用)",
			ExcludeDrafts:     "默认排除 Draft 草稿 PR？",
			MaxDiffLines:      "pack --diff 最大行数上限 (默认 400，0 表示不截断)",
			IgnoreBots:        "额外忽略的机器人账号 (逗号分隔，留空跳过)",
			IgnoreRepos:       "默认忽略的仓库 (逗号分隔 owner/repo 或 owner/*，留空跳过)",
			Platform:          "默认平台 (github / gitlab / auto)",
			GitLabHost:        "GitLab 实例 (主机、主机:端口或 HTTPS 首页)",
			GitLabRemoteHosts: "GitLab 远程主机别名 (逗号分隔，可选)",
		}
	}
	return InitPromptLabels{
		Overwrite:         "Config file already exists. Overwrite?",
		Lang:              "Default output language (auto / en / zh)",
		CacheTTL:          "Inbox local cache TTL (e.g. 60s, or 0 to disable)",
		ExcludeDrafts:     "Exclude draft PRs by default?",
		MaxDiffLines:      "Max diff lines for pack --diff (default 400, 0 = unlimited)",
		IgnoreBots:        "Extra bot logins to ignore (comma-separated, blank to skip)",
		IgnoreRepos:       "Repositories to ignore by default (comma-separated owner/repo or owner/*, blank to skip)",
		Platform:          "Default platform (github / gitlab / auto)",
		GitLabHost:        "GitLab instance (host, host:port, or HTTPS homepage)",
		GitLabRemoteHosts: "GitLab remote host aliases (comma-separated, optional)",
	}
}

// InitSubtitle returns the header subtitle for `gh prloop init`.
func (b Bundle) InitSubtitle() string {
	if b.IsZH() {
		return "配置向导 · 生成本地 config.json 默认配置"
	}
	return "Setup wizard · create or update local config.json"
}

// InitExistingNotice explains how to overwrite an existing config.json in non-interactive mode.
func (b Bundle) InitExistingNotice(path string) string {
	if b.IsZH() {
		return fmt.Sprintf("配置文件已存在：%s（加 --force 可覆盖）。", path)
	}
	return fmt.Sprintf("Config already exists: %s (pass --force to overwrite).", path)
}

// InitCancelled reports that the user declined overwriting an existing config.json.
func (b Bundle) InitCancelled() string {
	if b.IsZH() {
		return "已取消，未修改现有配置。"
	}
	return "Cancelled; existing config left unchanged."
}

// InitSaved confirms writing config.json.
func (b Bundle) InitSaved(path string) string {
	if b.IsZH() {
		return fmt.Sprintf("已写入配置文件：%s", path)
	}
	return fmt.Sprintf("Saved configuration: %s", path)
}

// InitNextStep suggests running doctor and inbox after init.
func (b Bundle) InitNextStep(platform string) string {
	if platform == "gitlab" || platform == "auto" {
		if b.IsZH() {
			return "下一步：运行 gh prloop doctor --lang zh 检查认证和 API 连通性，或运行 gh prloop --lang zh 查看收件箱。"
		}
		return "Next: run `gh prloop doctor` to verify auth and API access, or `gh prloop` to open your inbox."
	}
	if b.IsZH() {
		return "下一步：运行 gh prloop doctor --lang zh 检查认证与配额，或运行 gh prloop --lang zh 查看 PR 收件箱。"
	}
	return "Next: run `gh prloop doctor` to verify auth & rate limits, or `gh prloop` to open your PR inbox."
}
