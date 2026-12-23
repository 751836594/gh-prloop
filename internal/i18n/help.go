package i18n

import (
	"fmt"
	"strings"

	"github.com/junwen-lu/gh-prloop/internal/render"
)

// FlagSpec describes a single CLI flag for bilingual help panels and shell completions.
type FlagSpec struct {
	Name        string
	ValueHintEN string
	ValueHintZH string
	DescEN      string
	DescZH      string
	Values      []string
	CSVValues   bool
	IsBool      bool
}

// CommandSpec describes a CLI subcommand for bilingual help and shell completions.
type CommandSpec struct {
	Name       string
	SummaryEN  string
	SummaryZH  string
	UsageEN    []string
	UsageZH    []string
	Flags      []FlagSpec
	Positional []string
	ExamplesEN []string
	ExamplesZH []string
}

var (
	allBucketValues     = []string{"ACTION_REQUIRED", "CONFLICTING", "CI_FAILED", "APPROVED_CI_FAIL", "APPROVED", "AWAITING_RE_REVIEW", "WAITING_REVIEW"}
	failingBucketValues = []string{"CI_FAILED", "APPROVED_CI_FAIL"}
	platformValues      = []string{"github", "gitlab", "auto"}
	roleValues          = []string{"author", "reviewer"}
	langValues          = []string{"en", "zh", "auto"}
	inboxFormatValues   = []string{"text", "md", "markdown", "json"}
	inboxSortValues     = []string{"updated", "stars", "age"}
	inboxGroupByValues  = []string{"bucket", "repo"}
	shellValues         = []string{"zsh", "bash", "fish"}
)

var commandSpecs = []CommandSpec{
	{
		Name:      "inbox",
		SummaryEN: "Triage open GitHub PRs or GitLab MRs into actionable buckets with bot noise filtered",
		SummaryZH: "按优先级分拣打开的 GitHub PR 或 GitLab MR，并自动过滤机器人噪音",
		UsageEN: []string{
			"gh prloop inbox [flags]",
			"gh prloop [flags]",
		},
		UsageZH: []string{
			"gh prloop inbox [参数]",
			"gh prloop [参数]",
		},
		Flags: []FlagSpec{
			{
				Name:        "platform",
				ValueHintEN: "github|gitlab|auto",
				DescEN:      "Select one platform (github by default without --unified). auto detects the platform from Git fetch remotes",
				DescZH:      "指定单个平台（普通模式默认 github）。auto 根据 Git 远程仓库的拉取地址判断",
				Values:      platformValues,
			},
			{
				Name:   "unified",
				IsBool: true,
				DescEN: "Show changes you authored and incoming review requests on GitHub.com and the configured GitLab host (gitlabHost, default gitlab.com). Overrides defaultPlatform",
				DescZH: "汇总 GitHub.com 和 gitlabHost（默认 gitlab.com）上你发起的 PR 或 MR，以及收到的评审请求。此模式优先于 defaultPlatform",
			},
			{
				Name:        "role",
				ValueHintEN: "author|reviewer",
				DescEN:      "Show changes you authored (author, default) or are asked to review (reviewer). --unified defaults to both roles",
				DescZH:      "查看你发起的 PR 或 MR（author，默认），或请求你评审的 PR 或 MR（reviewer）。--unified 默认查看两种角色",
				Values:      roleValues,
			},
			{
				Name:        "repo",
				ValueHintEN: "owner/repo,...",
				DescEN:      "Filter by repository or GitLab project path (comma-separated). With --unified, pass --platform explicitly",
				DescZH:      "按仓库或 GitLab 项目路径过滤，多个路径用逗号分隔。与 --unified 同用时须显式指定 --platform",
			},
			{Name: "exclude-repo", ValueHintEN: "owner/repo,...", DescEN: "Exclude repositories (comma-separated owner/repo or owner/*; merged with config ignoreRepos)", DescZH: "排除指定仓库（支持逗号分隔 owner/repo 或 owner/*，并与 config.json 中 ignoreRepos 合并）"},
			{
				Name:        "match",
				ValueHintEN: "text",
				ValueHintZH: "文本",
				DescEN:      "Match a substring in the project path, title, source branch, or full reference (case-insensitive, any format). Incompatible with --changes",
				DescZH:      "在项目路径、标题、来源分支或完整引用中匹配子串，不区分大小写。适用于所有输出格式，不可与 --changes 同用",
			},
			{Name: "sort", ValueHintEN: "updated|stars|age", DescEN: "Sort within each bucket: updated (default), stars, or age", DescZH: "分组内排序方式：updated（默认最新更新）、stars（星标从高到低）或 age（最久未更新）", Values: inboxSortValues},
			{Name: "group-by", ValueHintEN: "bucket|repo", DescEN: "Group by triage bucket (default) or repository (repo). repo is incompatible with --unified", DescZH: "分组维度为 bucket（默认按状态分组）或 repo（按仓库聚合）。repo 不可与 --unified 同用", Values: inboxGroupByValues},
			{Name: "stale", ValueHintEN: "duration", ValueHintZH: "时长", DescEN: "Only show items untouched for at least this duration (e.g. 14d, 2w, 72h; defaults to all buckets sorted by age)", DescZH: "仅显示超过指定时长未更新的条目（如 14d、2w、72h；默认展开全部分组并按 age 排序）"},
			{Name: "bucket", ValueHintEN: "LIST", DescEN: "Show only specific buckets (comma-separated, e.g. ACTION_REQUIRED,CI_FAILED)", DescZH: "仅显示指定分组（逗号分隔，如 ACTION_REQUIRED,CI_FAILED）", Values: allBucketValues, CSVValues: true},
			{Name: "all", IsBool: true, DescEN: "Show all buckets including APPROVED, AWAITING_RE_REVIEW, and WAITING_REVIEW. --unified defaults to four buckets", DescZH: "显示全部分组（含已审批、待复审、待评审）。--unified 默认显示四个待关注分组"},
			{Name: "verbose", IsBool: true, DescEN: "Show full unaddressed feedback bodies for ACTION_REQUIRED. Incompatible with --unified", DescZH: "展开 ACTION_REQUIRED 的完整未处理评审意见正文。不可与 --unified 同用"},
			{Name: "changes", IsBool: true, DescEN: "Show changes since the previous --changes snapshot and update it. Incompatible with --unified", DescZH: "显示自上次 --changes 快照以来的变更，并更新快照。不可与 --unified 同用"},
			{Name: "format", ValueHintEN: "text|md|json", DescEN: "Output format: text (default), md/markdown, or json", DescZH: "输出格式：text（默认）、md/markdown 或 json", Values: inboxFormatValues},
			{Name: "no-drafts", IsBool: true, DescEN: "Exclude drafts from inbox results", DescZH: "排除草稿"},
			{Name: "no-acks", IsBool: true, DescEN: "Ignore local acknowledgments saved by gh prloop ack", DescZH: "忽略 gh prloop ack 保存的本地确认记录"},
			{Name: "cache", ValueHintEN: "duration", ValueHintZH: "时长", DescEN: "Reuse an inbox snapshot within this duration (e.g. 60s, 0 disables). GitLab caching requires an explicit --cache value", DescZH: "复用指定时长内的本地快照（如 60s，0 表示禁用）。GitLab 须显式传入 --cache 和时长"},
			{Name: "limit", ValueHintEN: "n", DescEN: "Max open PRs or MRs to fetch (0 = all). Applies per platform and role with --unified", DescZH: "最多拉取的 PR 或 MR 数量（0 表示全部）。统一模式下按平台和角色分别计算"},
			{Name: "include-bots", IsBool: true, DescEN: "Do not filter out automated bot comments and reviews", DescZH: "关闭自动机器人评论与评审过滤"},
			{Name: "ignore-bots", ValueHintEN: "logins", ValueHintZH: "账号列表", DescEN: "Comma-separated extra bot logins to ignore", DescZH: "额外忽略的机器人账号（逗号分隔）"},
			{Name: "lang", ValueHintEN: "en|zh|auto", DescEN: "Output language (en, zh, auto)", DescZH: "输出语言（en、zh、auto）", Values: langValues},
			{Name: "json", IsBool: true, DescEN: "Output machine-readable JSON (shorthand for --format json)", DescZH: "输出机器可读 JSON（等价于 --format json）"},
			{
				Name:   "compact",
				IsBool: true,
				DescEN: "Single-line JSON. Requires --json or --format json. Honors --all and --bucket. Without --unified, includes counts for all seven buckets and lists items from four by default. Incompatible with --changes",
				DescZH: "输出单行精简 JSON，需使用 --json 或 --format json，支持 --all 和 --bucket。普通模式包含全部七个分组的计数，默认从四个分组中列出条目。不可与 --changes 同用",
			},
			{Name: "no-color", IsBool: true, DescEN: "Disable ANSI color output", DescZH: "禁用 ANSI 彩色输出"},
		},
		ExamplesEN: []string{
			"gh prloop inbox --unified --json --compact",
			"gh prloop --platform gitlab",
			"gh prloop inbox --platform gitlab --role reviewer --repo group/subgroup/project",
			"gh prloop inbox --verbose",
			"gh prloop inbox --group-by repo --all",
			"gh prloop inbox --sort stars --exclude-repo org/noisy",
			"gh prloop inbox --stale 14d",
			"gh prloop inbox --json --compact --match 'login timeout'",
			"gh prloop inbox --platform github --changes --format md",
			"gh prloop inbox --platform gitlab --changes --format md",
		},
		ExamplesZH: []string{
			"gh prloop inbox --unified --json --compact --lang zh",
			"gh prloop --platform gitlab --lang zh",
			"gh prloop inbox --platform gitlab --role reviewer --repo group/subgroup/project --lang zh",
			"gh prloop inbox --verbose --lang zh",
			"gh prloop inbox --group-by repo --all --lang zh",
			"gh prloop inbox --sort stars --exclude-repo org/noisy --lang zh",
			"gh prloop inbox --stale 14d --lang zh",
			"gh prloop inbox --json --compact --match 'login timeout' --lang zh",
			"gh prloop inbox --platform github --changes --format md --lang zh",
			"gh prloop inbox --platform gitlab --changes --format md --lang zh",
		},
	},
	{
		Name:      "status",
		SummaryEN: "Check the current branch or one GitHub PR or GitLab MR, including closed and merged changes",
		SummaryZH: "查看当前分支或指定 GitHub PR、GitLab MR 的状态，也支持已关闭或已合并的改动",
		UsageEN:   []string{"gh prloop status [owner/repo#number | 'group/project!number' | URL] [flags]"},
		UsageZH:   []string{"gh prloop status [owner/repo#编号 | 'group/project!编号' | 链接] [参数]"},
		Flags: []FlagSpec{
			{Name: "platform", ValueHintEN: "github|gitlab|auto", DescEN: "Select the platform. With no reference, auto checks Git remotes", DescZH: "选择平台。省略引用时，auto 根据 Git 远程仓库判断", Values: platformValues},
			{Name: "role", ValueHintEN: "author|reviewer", DescEN: "Classify status from the author (default) or reviewer perspective", DescZH: "按作者（author，默认）或评审人（reviewer）视角判断状态与下一步动作", Values: roleValues},
			{Name: "timeline", IsBool: true, DescEN: "Include up to eight recent reviews, comments and commits", DescZH: "附带最近的评审、留言和提交，最多八条"},
			{Name: "lang", ValueHintEN: "en|zh|auto", DescEN: "Output language (en, zh, auto)", DescZH: "输出语言（en、zh、auto）", Values: langValues},
			{Name: "json", IsBool: true, DescEN: "Output concise JSON", DescZH: "输出精简 JSON"},
			{Name: "no-color", IsBool: true, DescEN: "Disable ANSI color output", DescZH: "禁用 ANSI 彩色输出"},
		},
		ExamplesEN: []string{"gh prloop status", "gh prloop status owner/repo#123 --json", "gh prloop status owner/repo#123 --role reviewer --timeline --json", "gh prloop status 'group/project!42' --timeline --json"},
		ExamplesZH: []string{"gh prloop status --lang zh", "gh prloop status owner/repo#123 --json", "gh prloop status owner/repo#123 --role reviewer --timeline --json", "gh prloop status 'group/project!42' --timeline --json"},
	},
	{
		Name:      "ci",
		SummaryEN: "Diagnose CI failures on GitHub PRs and GitLab MRs and group them by root cause",
		SummaryZH: "诊断 GitHub PR 和 GitLab MR 的 CI 失败并按根因归类",
		UsageEN: []string{
			"gh prloop ci [owner/repo#number|PR-URL ...] [flags]",
			"gh prloop ci ['group/subgroup/project!number'|MR-URL ...] [flags]",
			"gh prloop ci --failed [flags]",
		},
		UsageZH: []string{
			"gh prloop ci [owner/repo#编号|PR链接 ...] [参数]",
			"gh prloop ci ['group/subgroup/project!编号'|MR链接 ...] [参数]",
			"gh prloop ci --failed [参数]",
		},
		Flags: []FlagSpec{
			{
				Name:        "platform",
				ValueHintEN: "github|gitlab|auto",
				DescEN:      "Select the platform. Without a reference, auto uses Git fetch remotes",
				DescZH:      "选择平台。省略引用时，auto 根据 Git 远程仓库的拉取地址判断",
				Values:      platformValues,
			},
			{Name: "failed", IsBool: true, DescEN: "Scan open PRs or MRs you authored for failing CI checks across all buckets", DescZH: "跨分组查找你发起的、CI 失败的开放 PR 或 MR"},
			{Name: "summary", IsBool: true, DescEN: "Show only root-cause groups in text output. Compact JSON includes items and groups", DescZH: "文本输出仅显示根因汇总。精简 JSON 包含各条目以及根因分组"},
			{Name: "rerun-flakes", IsBool: true, DescEN: "Rerun LIKELY_EXTERNAL_OR_FLAKE jobs on GitHub Actions (write action, GitHub only)", DescZH: "重跑归类为 LIKELY_EXTERNAL_OR_FLAKE 的 GitHub Actions 任务（写操作，仅 GitHub）"},
			{Name: "dry-run", IsBool: true, DescEN: "Preview --rerun-flakes on GitHub without making write requests", DescZH: "只读预览 GitHub 上 --rerun-flakes 将重跑的任务"},
			{Name: "repo", ValueHintEN: "path,...", DescEN: "Filter by repository or GitLab project path with --failed (comma-separated)", DescZH: "配合 --failed 按仓库或 GitLab 项目路径过滤，多个路径用逗号分隔"},
			{Name: "bucket", ValueHintEN: "LIST", DescEN: "Filter failing buckets when --failed is set (CI_FAILED,APPROVED_CI_FAIL)", DescZH: "配合 --failed 过滤失败分组（CI_FAILED,APPROVED_CI_FAIL）", Values: failingBucketValues, CSVValues: true},
			{Name: "limit", ValueHintEN: "n", DescEN: "Max open PRs or MRs to scan with --failed (0 = all)", DescZH: "配合 --failed 最多扫描的开放 PR 或 MR 数量（0 表示全部）"},
			{Name: "cache", ValueHintEN: "duration", ValueHintZH: "时长", DescEN: "Reuse cached inbox snapshot when --failed is set (e.g. 60s; 0 disables)", DescZH: "配合 --failed 复用本地收件箱缓存（如 60s；0 表示禁用）"},
			{Name: "lang", ValueHintEN: "en|zh|auto", DescEN: "Output language (en, zh, auto)", DescZH: "输出语言（en、zh、auto）", Values: langValues},
			{Name: "json", IsBool: true, DescEN: "Output machine-readable JSON", DescZH: "输出机器可读 JSON"},
			{
				Name:   "compact",
				IsBool: true,
				DescEN: "Single-line JSON with review progress, failure diagnoses, and root-cause groups. Requires --json. Incompatible with --rerun-flakes",
				DescZH: "输出单行 JSON，包含评审进展、失败诊断和根因分组。需使用 --json。不可与 --rerun-flakes 同用",
			},
			{Name: "no-color", IsBool: true, DescEN: "Disable ANSI color output", DescZH: "禁用 ANSI 彩色输出"},
		},
		ExamplesEN: []string{
			"gh prloop ci",
			"gh prloop ci owner/repo#123 owner/repo#456",
			"gh prloop ci --failed --summary",
			"gh prloop ci --failed --summary --json --compact",
			"gh prloop ci --failed --rerun-flakes --dry-run",
			"gh prloop ci owner/repo#123 --rerun-flakes",
			"gh prloop ci 'group/subgroup/project!123' --json",
			"gh prloop ci --platform gitlab",
			"gh prloop ci --platform gitlab --failed --summary --repo group/subgroup/project",
		},
		ExamplesZH: []string{
			"gh prloop ci --lang zh",
			"gh prloop ci owner/repo#123 owner/repo#456 --lang zh",
			"gh prloop ci --failed --summary --lang zh",
			"gh prloop ci --failed --summary --json --compact --lang zh",
			"gh prloop ci --failed --rerun-flakes --dry-run --lang zh",
			"gh prloop ci owner/repo#123 --rerun-flakes --lang zh",
			"gh prloop ci 'group/subgroup/project!123' --json --lang zh",
			"gh prloop ci --platform gitlab --lang zh",
			"gh prloop ci --platform gitlab --failed --summary --repo group/subgroup/project --lang zh",
		},
	},
	{
		Name:      "pack",
		SummaryEN: "Pack GitHub PR or GitLab MR context as Markdown or JSON for coding agents",
		SummaryZH: "将 GitHub PR 或 GitLab MR 的上下文打包成 Markdown 或 JSON，供 Coding Agent 使用",
		UsageEN: []string{
			"gh prloop pack [owner/repo#number|PR-URL] [flags]",
			"gh prloop pack ['group/subgroup/project!number'|MR-URL] [flags]",
		},
		UsageZH: []string{
			"gh prloop pack [owner/repo#编号|PR链接] [参数]",
			"gh prloop pack ['group/subgroup/project!编号'|MR链接] [参数]",
		},
		Flags: []FlagSpec{
			{
				Name:        "platform",
				ValueHintEN: "github|gitlab|auto",
				DescEN:      "Select the platform. Without a reference, auto uses Git fetch remotes",
				DescZH:      "选择平台。省略引用时，auto 根据 Git 远程仓库的拉取地址判断",
				Values:      platformValues,
			},
			{Name: "role", ValueHintEN: "author|reviewer", DescEN: "Pack perspective: author (follow-up bundle) or reviewer (AI code-review bundle)", DescZH: "打包视角：author（跟进修复上下文）或 reviewer（AI 代码评审上下文）", Values: roleValues},
			{Name: "diff", IsBool: true, DescEN: "Include a filtered unified diff. Default for reviewers in the full bundle. In compact mode, request it with --diff or --file", DescZH: "附带过滤后的统一 diff。完整评审包默认附带 diff。精简模式通过 --diff 或 --file 请求 diff"},
			{Name: "file", ValueHintEN: "path,...", ValueHintZH: "文件路径,...", DescEN: "Comma-separated file paths or basenames to include in diff (implies --diff)", DescZH: "仅导出指定文件或文件名的 diff（逗号分隔，自动开启 --diff）"},
			{Name: "max-diff-lines", ValueHintEN: "n", DescEN: "Max diff lines when --diff is set (default 400; 0 = unlimited)", DescZH: "开启 --diff 时的最大行数上限（默认 400；0 表示不截断）"},
			{Name: "ci", IsBool: true, DescEN: "Include CI details in the full bundle and failure diagnoses in compact JSON. Use --ci=false to skip", DescZH: "完整包附带 CI 详情，精简 JSON 附带失败诊断。用 --ci=false 跳过"},
			{Name: "anchors", IsBool: true, DescEN: "Attach matching diff snippets for file:line comment references (enabled by default in the full bundle)", DescZH: "自动提取评论中 file:line 锚点对应的 diff 代码片段（完整包默认开启）"},
			{Name: "include-bots", IsBool: true, DescEN: "Include automated bot comments and reviews", DescZH: "包含自动化机器人评论与评审"},
			{Name: "ignore-bots", ValueHintEN: "logins", ValueHintZH: "账号列表", DescEN: "Comma-separated extra bot logins to ignore", DescZH: "额外忽略的机器人账号（逗号分隔）"},
			{Name: "copy", IsBool: true, DescEN: "Copy canonical raw Markdown (or JSON with --json) to the system clipboard", DescZH: "将纯净原始 Markdown（或配合 --json 时的 JSON）直接复制到系统剪贴板"},
			{Name: "json", IsBool: true, DescEN: "Output a structured JSON context bundle with canonical Markdown by default", DescZH: "输出结构化 JSON 上下文包（默认包含原始 Markdown）"},
			{
				Name:   "compact",
				IsBool: true,
				DescEN: "Single-line JSON with status, changed files, feedback excerpts, and CI diagnoses. Requires --json. Incompatible with --anchors=true",
				DescZH: "输出单行 JSON，包含状态、变更文件、反馈摘录和 CI 诊断。需使用 --json。不可与 --anchors=true 同用",
			},
			{Name: "raw", IsBool: true, DescEN: "Output raw unstyled Markdown even in an interactive terminal", DescZH: "在交互式终端中也输出原始未着色 Markdown"},
			{Name: "no-color", IsBool: true, DescEN: "Disable ANSI terminal styling (outputs raw Markdown)", DescZH: "禁用终端彩色排版（输出原始 Markdown）"},
		},
		ExamplesEN: []string{
			"gh prloop pack --copy",
			"gh prloop pack owner/repo#123 --diff | claude -p -",
			"gh prloop pack --role reviewer owner/repo#123 --copy",
			"gh prloop pack owner/repo#123 --json",
			"gh prloop pack owner/repo#123 --json --compact",
			"gh prloop pack --role reviewer 'group/subgroup/project!123'",
			"gh prloop pack --platform gitlab",
		},
		ExamplesZH: []string{
			"gh prloop pack --copy",
			"gh prloop pack owner/repo#123 --diff | claude -p -",
			"gh prloop pack --role reviewer owner/repo#123 --copy",
			"gh prloop pack owner/repo#123 --json",
			"gh prloop pack owner/repo#123 --json --compact",
			"gh prloop pack --role reviewer 'group/subgroup/project!123'",
			"gh prloop pack --platform gitlab",
		},
	},
	{
		Name:      "ack",
		SummaryEN: "Acknowledge non-blocking feedback or snooze CI flakes locally until new activity or expiry. GitHub requires online account verification",
		SummaryZH: "本地确认非阻塞反馈或静默 CI 波动，直到有新动态或到期。使用 GitHub 时需在线核验当前账号",
		UsageEN: []string{
			"gh prloop ack [owner/repo#number|PR-URL ...] [flags]",
			"gh prloop ack ['group/subgroup/project!number'|MR-URL ...] [flags]",
			"gh prloop ack --ci [PR-or-MR-reference ...] [--note ...] [--until 7d]",
			"gh prloop ack --ci --all-flakes [--dry-run] [--json] [flags]",
			"gh prloop ack --list [--json]",
			"gh prloop ack --undo [PR-or-MR-reference ...]",
			"gh prloop ack --clear",
			"gh prloop ack --platform github --import-legacy (--dry-run | --confirm-account HOST/USER_ID) [--json]",
		},
		UsageZH: []string{
			"gh prloop ack [owner/repo#编号|PR链接 ...] [参数]",
			"gh prloop ack ['group/subgroup/project!编号'|MR链接 ...] [参数]",
			"gh prloop ack --ci [PR 或 MR 引用 ...] [--note ...] [--until 7d]",
			"gh prloop ack --ci --all-flakes [--dry-run] [--json] [参数]",
			"gh prloop ack --list [--json]",
			"gh prloop ack --undo [PR 或 MR 引用 ...]",
			"gh prloop ack --clear",
			"gh prloop ack --platform github --import-legacy (--dry-run | --confirm-account HOST/USER_ID) [--json]",
		},
		Flags: []FlagSpec{
			{
				Name:        "platform",
				ValueHintEN: "github|gitlab|auto",
				DescEN:      "Select the platform. Without a reference, auto uses Git fetch remotes",
				DescZH:      "选择平台。省略引用时，auto 根据 Git 远程仓库的拉取地址判断",
				Values:      platformValues,
			},
			{Name: "ci", IsBool: true, DescEN: "Snooze confirmed flakes on this commit. A failed retry with a new job ID resurfaces", DescZH: "静默当前提交已确认的偶发失败。重跑任务的 ID 变化后，若再次失败会重新提醒"},
			{Name: "all-flakes", IsBool: true, DescEN: "Batch-snooze PRs or MRs whose failures are all LIKELY_EXTERNAL_OR_FLAKE (requires --ci)", DescZH: "批量静默所有失败项均为 LIKELY_EXTERNAL_OR_FLAKE 的 PR 或 MR（需配合 --ci）"},
			{Name: "import-legacy", IsBool: true, DescEN: "Copy legacy state.json acknowledgments after confirming they belong to the current GitHub account", DescZH: "确认旧版 state.json 的记录属于当前 GitHub 账号后再导入"},
			{Name: "confirm-account", ValueHintEN: "host/userId", DescEN: "For --import-legacy, confirm the host and numeric user ID from the preview", DescZH: "导入旧记录时，用预览中的主机名和数字用户 ID 确认目标账号"},
			{Name: "dry-run", IsBool: true, DescEN: "Preview --all-flakes or --import-legacy without writing local state", DescZH: "预览 --all-flakes 或 --import-legacy，不写入本地状态"},
			{Name: "repo", ValueHintEN: "path,...", DescEN: "Filter by repository or GitLab project path with --all-flakes (comma-separated)", DescZH: "配合 --all-flakes 按仓库或 GitLab 项目路径过滤，多个路径用逗号分隔"},
			{Name: "limit", ValueHintEN: "n", DescEN: "Max open PRs or MRs to scan with --all-flakes (0 = all)", DescZH: "配合 --all-flakes 最多扫描的开放 PR 或 MR 数量（0 表示全部）"},
			{Name: "note", ValueHintEN: "text", ValueHintZH: "备注文本", DescEN: "Optional local note explaining why this PR or MR is acknowledged", DescZH: "附带本地备忘说明（仅存本地）"},
			{Name: "until", ValueHintEN: "dur|date", ValueHintZH: "时长|日期", DescEN: "Auto-resurface after duration or date (e.g. 3d, 12h, 1w, 2026-12-27)", DescZH: "到期自动恢复提醒（如 3d、12h、1w、2026-12-27）"},
			{Name: "undo", IsBool: true, DescEN: "Remove acknowledgments for these PRs or MRs (with GitLab --ci, only CI records)", DescZH: "撤销指定 PR 或 MR 的确认记录（在 GitLab 上加 --ci 仅撤销 CI 记录）"},
			{Name: "list", IsBool: true, DescEN: "List local acknowledgments (with GitLab --ci, only CI records)", DescZH: "列出本地确认记录（在 GitLab 上加 --ci 仅列出 CI 记录）"},
			{Name: "clear", IsBool: true, DescEN: "Clear local acknowledgments (with GitLab --ci, only CI records)", DescZH: "清空本地确认记录（在 GitLab 上加 --ci 仅清空 CI 记录）"},
			{Name: "lang", ValueHintEN: "en|zh|auto", DescEN: "Output language (en, zh, auto)", DescZH: "输出语言（en、zh、auto）", Values: langValues},
			{Name: "json", IsBool: true, DescEN: "Output machine-readable JSON (with --list, --all-flakes, or --import-legacy)", DescZH: "输出机器可读 JSON（配合 --list、--all-flakes 或 --import-legacy 使用）"},
			{Name: "no-color", IsBool: true, DescEN: "Disable ANSI color output", DescZH: "禁用 ANSI 彩色输出"},
		},
		ExamplesEN: []string{
			`gh prloop ack owner/repo#123 --note "Saturday merge" --until 3d`,
			`gh prloop ack owner/repo#123 --ci --note "upstream feed stale" --until 7d`,
			`gh prloop ack --ci --all-flakes --dry-run`,
			"gh prloop ack --list",
			"gh prloop ack --undo owner/repo#123",
			legacyAckPreviewCommand,
			"gh prloop ack --platform gitlab 'group/subgroup/project!123' --until 3d",
			"gh prloop ack 'group/subgroup/project!123' --ci --until 7d",
			"gh prloop ack --platform gitlab --ci --all-flakes --dry-run --json",
			"gh prloop ack --platform gitlab --ci --list",
		},
		ExamplesZH: []string{
			`gh prloop ack owner/repo#123 --note "周六合并" --until 3d --lang zh`,
			`gh prloop ack owner/repo#123 --ci --note "上游偶发波动" --until 7d --lang zh`,
			`gh prloop ack --ci --all-flakes --dry-run --lang zh`,
			"gh prloop ack --list --lang zh",
			"gh prloop ack --undo owner/repo#123 --lang zh",
			legacyAckPreviewCommand + " --lang zh",
			"gh prloop ack --platform gitlab 'group/subgroup/project!123' --until 3d --lang zh",
			"gh prloop ack 'group/subgroup/project!123' --ci --until 7d --lang zh",
			"gh prloop ack --platform gitlab --ci --all-flakes --dry-run --json --lang zh",
			"gh prloop ack --platform gitlab --ci --list --lang zh",
		},
	},
	{
		Name:      "watch",
		SummaryEN: "Poll open PRs or MRs read-only and emit only incremental changes (with optional desktop notifications)",
		SummaryZH: "只读轮询打开的 PR 或 MR，仅在出现新动态时输出（支持桌面通知）",
		UsageEN: []string{
			"gh prloop watch [flags]",
		},
		UsageZH: []string{
			"gh prloop watch [参数]",
		},
		Flags: []FlagSpec{
			{
				Name:        "platform",
				ValueHintEN: "github|gitlab|auto",
				DescEN:      "Select the platform (auto detects from Git fetch remotes)",
				DescZH:      "选择平台（auto 根据 Git 远程仓库的拉取地址判断）",
				Values:      platformValues,
			},
			{Name: "interval", ValueHintEN: "duration", ValueHintZH: "间隔", DescEN: "Polling interval (minimum 30s, default 5m)", DescZH: "轮询间隔（最小 30s，默认 5m）"},
			{Name: "count", ValueHintEN: "n", DescEN: "Number of polling cycles before exiting (0 = run until Ctrl+C)", DescZH: "轮询次数上限（0 表示持续运行直到 Ctrl+C）"},
			{Name: "notify", IsBool: true, DescEN: "Send a desktop notification when new changes are detected", DescZH: "检测到新变更时发送 macOS / Linux 桌面通知"},
			{Name: "role", ValueHintEN: "author|reviewer", DescEN: "Watch your open PRs or MRs (author, default) or incoming review requests (reviewer)", DescZH: "守望自己发起的 PR 或 MR（author，默认），或请求你评审的 PR 或 MR（reviewer）", Values: roleValues},
			{Name: "repo", ValueHintEN: "owner/repo,...", DescEN: "Filter by repository or GitLab project path (comma-separated)", DescZH: "按仓库或 GitLab 项目路径过滤，多个路径用逗号分隔"},
			{Name: "bucket", ValueHintEN: "LIST", DescEN: "Comma-separated buckets to watch (e.g. ACTION_REQUIRED,CI_FAILED)", DescZH: "仅关注指定分组的变更（逗号分隔）", Values: allBucketValues, CSVValues: true},
			{Name: "limit", ValueHintEN: "n", DescEN: "Max open PRs or MRs to fetch per poll (0 = all)", DescZH: "每次轮询最多拉取的 PR 或 MR 数量（0 表示全部）"},
			{Name: "no-drafts", IsBool: true, DescEN: "Exclude drafts from watch results", DescZH: "排除草稿"},
			{Name: "no-acks", IsBool: true, DescEN: "Ignore local acknowledgments saved by gh prloop ack", DescZH: "忽略 gh prloop ack 保存的本地确认记录"},
			{Name: "include-bots", IsBool: true, DescEN: "Do not filter out automated bot comments and reviews", DescZH: "关闭自动机器人评论与评审过滤"},
			{Name: "ignore-bots", ValueHintEN: "logins", ValueHintZH: "账号列表", DescEN: "Comma-separated extra bot logins to ignore", DescZH: "额外忽略的机器人账号（逗号分隔）"},
			{Name: "lang", ValueHintEN: "en|zh|auto", DescEN: "Output language (en, zh, auto)", DescZH: "输出语言（en、zh、auto）", Values: langValues},
			{Name: "json", IsBool: true, DescEN: "Emit one compact JSON delta object per baseline/change event (NDJSON)", DescZH: "每条基线或变更事件输出一行紧凑 JSON（NDJSON）"},
			{Name: "no-color", IsBool: true, DescEN: "Disable ANSI color output", DescZH: "禁用 ANSI 彩色输出"},
		},
		ExamplesEN: []string{
			"gh prloop watch --interval 5m --notify",
			"gh prloop watch --role reviewer --interval 2m --notify",
			"gh prloop watch --interval 1m --count 1 --json",
			"gh prloop watch --platform gitlab --repo group/subgroup/project --notify",
		},
		ExamplesZH: []string{
			"gh prloop watch --interval 5m --notify --lang zh",
			"gh prloop watch --role reviewer --interval 2m --notify --lang zh",
			"gh prloop watch --interval 1m --count 1 --json",
			"gh prloop watch --platform gitlab --repo group/subgroup/project --notify --lang zh",
		},
	},
	{
		Name:      "stats",
		SummaryEN: "Show merge statistics and top projects for your PRs or MRs, plus GitHub Pull Shark progress",
		SummaryZH: "查看自己发起的 PR 或 MR 的合并统计和项目排名，以及 GitHub 的 Pull Shark 成就进度",
		UsageEN: []string{
			"gh prloop stats [flags]",
		},
		UsageZH: []string{
			"gh prloop stats [参数]",
		},
		Flags: []FlagSpec{
			{Name: "platform", ValueHintEN: "github|gitlab|auto", DescEN: "Select the platform (auto uses Git fetch remotes)", DescZH: "选择平台（auto 根据 Git 远程仓库的拉取地址判断）", Values: platformValues},
			{Name: "lang", ValueHintEN: "en|zh|auto", DescEN: "Output language (en, zh, auto)", DescZH: "输出语言（en、zh、auto）", Values: langValues},
			{Name: "json", IsBool: true, DescEN: "Output machine-readable JSON", DescZH: "输出机器可读 JSON"},
			{Name: "no-color", IsBool: true, DescEN: "Disable ANSI color output", DescZH: "禁用 ANSI 彩色输出"},
		},
		ExamplesEN: []string{
			"gh prloop stats",
			"gh prloop stats --json",
			"gh prloop stats --platform gitlab --json",
		},
		ExamplesZH: []string{
			"gh prloop stats --lang zh",
			"gh prloop stats --json",
			"gh prloop stats --platform gitlab --json",
		},
	},
	{
		Name:      "doctor",
		SummaryEN: "Check GitHub authentication, quotas, and local files, or verify the current GitLab account",
		SummaryZH: "检查 GitHub 认证、API 配额与本地文件，或只读核验当前 GitLab 账号",
		UsageEN: []string{
			"gh prloop doctor [flags]",
		},
		UsageZH: []string{
			"gh prloop doctor [参数]",
		},
		Flags: []FlagSpec{
			{Name: "platform", ValueHintEN: "github|gitlab|auto", DescEN: "Select the platform (auto uses Git fetch remotes)", DescZH: "选择平台（auto 根据 Git 远程仓库的拉取地址判断）", Values: platformValues},
			{Name: "lang", ValueHintEN: "en|zh|auto", DescEN: "Output language (en, zh, auto)", DescZH: "输出语言（en、zh、auto）", Values: langValues},
			{Name: "json", IsBool: true, DescEN: "Output machine-readable JSON", DescZH: "输出机器可读 JSON"},
			{Name: "no-color", IsBool: true, DescEN: "Disable ANSI color output", DescZH: "禁用 ANSI 彩色输出"},
		},
		ExamplesEN: []string{
			"gh prloop doctor",
			"gh prloop doctor --json",
			"gh prloop doctor --platform gitlab --json",
		},
		ExamplesZH: []string{
			"gh prloop doctor --lang zh",
			"gh prloop doctor --json",
			"gh prloop doctor --platform gitlab --json",
		},
	},
	{
		Name:      "init",
		SummaryEN: "Interactively create or update ~/.config/gh-prloop/config.json with sensible defaults",
		SummaryZH: "交互式创建或更新 ~/.config/gh-prloop/config.json 配置文件",
		UsageEN: []string{
			"gh prloop init [flags]",
		},
		UsageZH: []string{
			"gh prloop init [参数]",
		},
		Flags: []FlagSpec{
			{Name: "platform", ValueHintEN: "github|gitlab|auto", DescEN: "Set the default platform. Interactive GitLab setup prompts for the host and aliases", DescZH: "设置默认平台。GitLab 交互配置会询问主机和别名", Values: platformValues},
			{Name: "lang", ValueHintEN: "en|zh|auto", DescEN: "Default output language to write and display (en, zh, auto)", DescZH: "写入并使用的默认输出语言（en、zh、auto）", Values: langValues},
			{Name: "yes", IsBool: true, DescEN: "Non-interactive mode: write sensible defaults without prompting", DescZH: "非交互模式：直接采用推荐默认值写入，不逐项询问"},
			{Name: "force", IsBool: true, DescEN: "Overwrite an existing config.json without confirmation", DescZH: "覆盖已存在的 config.json（无需再次确认）"},
			{Name: "no-color", IsBool: true, DescEN: "Disable ANSI color output", DescZH: "禁用 ANSI 彩色输出"},
		},
		ExamplesEN: []string{
			"gh prloop init",
			"gh prloop init --yes --lang en",
			"gh prloop init --force",
			"gh prloop init --platform gitlab",
		},
		ExamplesZH: []string{
			"gh prloop init --lang zh",
			"gh prloop init --yes --lang zh",
			"gh prloop init --force --lang zh",
			"gh prloop init --platform gitlab --lang zh",
		},
	},
	{
		Name:       "completion",
		SummaryEN:  "Generate shell completion scripts for zsh, bash, or fish (supports both gh prloop and gh-prloop)",
		SummaryZH:  "生成 zsh、bash 或 fish 的 Shell 自动补全脚本（同时支持 gh prloop 与 gh-prloop）",
		UsageEN:    []string{"gh prloop completion <zsh|bash|fish>"},
		UsageZH:    []string{"gh prloop completion <zsh|bash|fish>"},
		Positional: shellValues,
		ExamplesEN: []string{
			`eval "$(gh prloop completion zsh)"`,
			`source <(gh prloop completion bash)`,
			`gh prloop completion fish | source`,
		},
		ExamplesZH: []string{
			`eval "$(gh prloop completion zsh)"   # 加入 ~/.zshrc 永久生效`,
			`source <(gh prloop completion bash)  # 加入 ~/.bashrc 永久生效`,
			`gh prloop completion fish | source   # 或输出到 ~/.config/fish/completions/gh-prloop.fish`,
		},
	},
}

// Commands returns a copy of all canonical subcommand specifications in display order.
func Commands() []CommandSpec {
	out := make([]CommandSpec, len(commandSpecs))
	copy(out, commandSpecs)
	return out
}

// CommandByName looks up a subcommand specification by its canonical name.
func CommandByName(name string) (CommandSpec, bool) {
	for _, spec := range commandSpecs {
		if spec.Name == name {
			return spec, true
		}
	}
	return CommandSpec{}, false
}

// SubcommandHelp renders a formatted bilingual help panel with aligned flags and examples.
func (b Bundle) SubcommandHelp(name string) (string, bool) {
	spec, ok := CommandByName(name)
	if !ok {
		return "", false
	}

	var sb strings.Builder
	summary := spec.SummaryEN
	usages := spec.UsageEN
	examples := spec.ExamplesEN
	usageHdr, flagsHdr, examplesHdr := "Usage:", "Flags:", "Examples:"
	helpDesc := "Show help for this command"
	if b.IsZH() {
		summary = spec.SummaryZH
		usages = spec.UsageZH
		examples = spec.ExamplesZH
		usageHdr, flagsHdr, examplesHdr = "用法:", "参数:", "示例:"
		helpDesc = "显示此子命令的帮助信息"
	}

	fmt.Fprintf(&sb, "gh prloop %s — %s\n\n%s\n", spec.Name, summary, usageHdr)
	for _, u := range usages {
		fmt.Fprintf(&sb, "  %s\n", u)
	}

	type flagRow struct {
		left string
		desc string
	}
	rows := make([]flagRow, 0, len(spec.Flags)+1)
	maxW := 0
	for _, f := range spec.Flags {
		left := formatFlagLeft(f, b.IsZH())
		desc := f.DescEN
		if b.IsZH() {
			desc = f.DescZH
		}
		rows = append(rows, flagRow{left: left, desc: desc})
		maxW = max(maxW, render.DisplayWidth(left))
	}
	helpLeft := "-h, --help"
	rows = append(rows, flagRow{left: helpLeft, desc: helpDesc})
	maxW = max(maxW, render.DisplayWidth(helpLeft))

	fmt.Fprintf(&sb, "\n%s\n", flagsHdr)
	for _, r := range rows {
		fmt.Fprintf(&sb, "  %s   %s\n", render.PadRight(r.left, maxW), r.desc)
	}

	if len(examples) > 0 {
		fmt.Fprintf(&sb, "\n%s\n", examplesHdr)
		for _, ex := range examples {
			fmt.Fprintf(&sb, "  %s\n", ex)
		}
	}
	return sb.String(), true
}

func formatFlagLeft(f FlagSpec, isZH bool) string {
	if f.IsBool {
		return "--" + f.Name
	}
	hint := f.ValueHintEN
	if isZH && f.ValueHintZH != "" {
		hint = f.ValueHintZH
	}
	if hint == "" {
		return "--" + f.Name
	}
	return fmt.Sprintf("--%s <%s>", f.Name, hint)
}

// HelpHint returns a concise localized pointer to a subcommand's `--help` panel.
func (b Bundle) HelpHint(cmd string) string {
	if b.IsZH() {
		return fmt.Sprintf("运行 'gh prloop %s --help' 查看完整用法。", cmd)
	}
	return fmt.Sprintf("Run 'gh prloop %s --help' for usage.", cmd)
}
