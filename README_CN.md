# ![gh-prloop](docs/banner.svg)

[English](README.md) · [使用 AI 助手](#使用-ai-助手) · [安装](#安装) · [命令](#使用方式) · [路线图](ROADMAP_CN.md)

**知道发生了什么，也知道下一步该做什么。**

`gh-prloop` 在本地整理 GitHub 和 GitLab 上的评审意见、代码改动和检查结果。你可以用自己的话问 AI 助手，也可以直接在终端查看。默认只读。

![助手跟进客户页面的改动。评审人希望导出表格多一列，三项改动遇到同样的登录超时。修复已合并，是否上线还需核实。](docs/demo_zh.svg)

- **知道该谁跟进。** 过滤机器人留言，对照回复和提交，分清哪些意见需要你处理、哪些改动还在等复审。
- **少走弯路。** 三项改动都遇到登录超时？先查查它们的共同点，再决定要不要改代码。
- **让助手少读一点。** [官方 Skill](skills/gh-prloop/SKILL.md) 会引导助手按需查询。问“合并了吗”，只查状态。追问“改哪里”，再看代码。

<details>
<summary>查看示例对话和对应命令</summary>

示例中的 GitHub 和 GitLab 项目均为虚构。试用时，请把 `team/crm#128` 换成自己的 PR。

**今天有哪些改动需要我处理？** Mira 在 GitHub 上对客户页面提了修改意见。GitLab 上还有一条 MR 等你评审。

```bash
gh prloop inbox --unified --json --compact
```

**那我需要改哪里？** Mira 希望导出的表格多一列，显示每位客户的创建日期。

```bash
gh prloop pack team/crm#128 --json --compact --ci=false
```

**检查没通过，是我改坏了吗？** 另外两项改动也遇到了同样的登录超时，原因还不能确定。

```bash
gh prloop ci --failed --json --compact
```

**我改好之后，有新进展吗？** Lin 在 10:42 UTC 合并了改动。是否已上线，还要看发布记录。

```bash
gh prloop status team/crm#128 --json
```

</details>

[![CI](https://github.com/junwen-lu/gh-prloop/actions/workflows/ci.yml/badge.svg)](https://github.com/junwen-lu/gh-prloop/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/junwen-lu/gh-prloop)](https://github.com/junwen-lu/gh-prloop/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

<a name="配合-coding-agent-使用内置官方-skill"></a>

## 使用 AI 助手

用 Codex、Claude Code 等能运行本地命令的助手打开项目。把这段话发给助手，必要时附上项目链接。

> 帮我安装 `junwen-lu/gh-prloop` 的命令行工具和官方 Skill。使用当前项目和已有的登录信息。如果不确定项目、平台地址或账号，请先问我。安装后请用只读方式查一下我有哪些待办，说明原因并附上链接。

接着可以问“谁在等我评审？”或“检查为什么没通过？”要跟进某项改动，可以提供功能名、分支名或链接。

**给 AI 助手的指引** · 请阅读 [SKILL.md](skills/gh-prloop/SKILL.md)，确认权限和查询范围。有足够依据回答问题时就停止查询。已知改动编号时，用 `status REF --json` 查进度。`inbox`、`pack` 和 `ci` 可搭配 `--json --compact` 获取摘要。

<details>
<summary>手动安装 Skill</summary>

请先[安装命令行工具并登录](#安装)，再给助手安装官方 Skill。

```bash
npx skills add junwen-lu/gh-prloop
```

也可以把 [SKILL.md](skills/gh-prloop/SKILL.md) 复制到 `~/.agents/skills/gh-prloop/` 或 `~/.claude/skills/gh-prloop/`。

</details>

## 安装

任选一种安装方式，都支持 GitHub 和 GitLab。如果安装了独立程序，请把示例中的 `gh prloop` 换成 `gh-prloop`。

### GitHub CLI 扩展

如果已在使用 [GitHub CLI](https://cli.github.com/)，可以直接安装扩展。

```bash
gh extension install junwen-lu/gh-prloop
```

### 独立安装

macOS 和 Linux 用户可以通过 Homebrew 安装预编译程序和 Shell 补全。

```bash
brew install junwen-lu/tap/gh-prloop
```

也可以用 Go 从源码安装。

```bash
go install github.com/junwen-lu/gh-prloop@latest
```

### GitHub

使用已有的 `gh` 登录信息（可运行 `gh auth login` 登录），或使用 `GH_TOKEN`、`GITHUB_TOKEN`。

```bash
gh prloop inbox --platform github
```

### GitLab

使用对应主机的 `glab` 登录信息或 `GITLAB_TOKEN`。GitLab 默认连接 `gitlab.com`。

如果使用**公司内部部署的 GitLab**，请在首次查询前确认主机地址。需要配置时，可运行交互式向导，在本地保存地址并将 GitLab 设为默认平台。

```bash
gh prloop init --platform gitlab
```

然后查看 GitLab 收件箱。

```bash
gh prloop inbox --platform gitlab
```

## 接下来要做什么

我们希望无论技术背景如何，每个人都能轻松跟进从评审到合并的整个过程。`gh-prloop` 提供依据，助手负责解释，**下一步由你决定**。

我们计划展示上次评审以来的代码和讨论变化。详见[路线图](ROADMAP_CN.md)。

## 使用方式

在项目目录里，`--platform auto` 会根据 Git 远程仓库识别平台。未指定改动、也未设置平台时，默认使用 GitHub。

```bash
gh prloop status --platform auto
gh prloop inbox --platform auto --role reviewer
gh prloop ci --platform auto --failed --summary
```

用 `gh prloop inbox --unified` 一起查看 GitHub 和 GitLab 上你发起的开放改动和当前收到的评审请求。

“上次查看待办之后，有什么新进展？”首次运行 `gh prloop inbox --changes` 会在本地保存快照。再次运行时，会和该收件箱上一次 `--changes` 的结果对比。

本地状态按平台、主机和账号隔离。Go 核心没有第三方依赖，不调用大模型。只有显式请求重跑符合条件的 GitHub Actions 任务时，`gh-prloop` 才会写入远端。

<details>
<summary><a name="查看单个-pr-或-mr-的进展"></a><a name="status"></a><strong>status</strong> · 合并了吗？查看改动状态和评审时间线</summary>

```bash
gh prloop status                              # 当前分支
gh prloop status owner/repo#123 --json
gh prloop status owner/repo#123 --role reviewer --timeline --json
gh prloop status 'group/project!42' --timeline --json
```

传入引用、GitHub.com 链接或已配置的 GitLab 主机链接，即可查询开放、已合并或已关闭的改动，无需进入本地仓库。省略引用时，可用 `--platform auto` 根据 Git 远程仓库识别平台。找不到当前分支对应的改动时，不能据此判断它已合并。

`--json` 输出带版本号的精简结果，包含 `author` 字段。先看 `items[0].state`。`reviewDecision` 表示整体评审决定，`effectiveReview` 会结合可见评审记录和机器人过滤规则判断。默认查询跳过讨论、文件、Diff、CI 日志和本地已读记录，不返回 `bucket`。证据不足时也会省略 `nextAction`。

对于开放的改动，`changesRequestedAt` 记录最近一次仍然有效且时间已知的修改要求。在 GitHub 上，即使 `reviewDecision` 为空，单个评审人也可能要求修改。

加上 `--timeline` 可按时间顺序查看最多八条事件，优先保留当前评审决定、待处理反馈和最近的作者活动。开放的改动默认附带作者视角的 `bucket`，传入 `--role reviewer` 则按当前账号的评审人视角计算 `bucket` 和 `nextAction`。同一行（`line`）可以有多条讨论。有 `discussionId` 时用它关联回复，再查看 `resolved`、`outdated` 和可选的 `diffSide`。仅凭 `author_comment` 无法判断问题已解决。历史不完整、缺少时间或配置不可读（`config_unavailable`）时查看 `warnings`，原文超过 240 个字符时会标记 `truncated`。

</details>

<details>
<summary><a name="1-智能分诊你的-open-pr--mr-收件箱支持-github-与-gitlab"></a><a name="inbox"></a><strong>inbox</strong> · 有哪些事情需要我处理？</summary>

```bash
gh prloop                        # GitHub：默认只展示需要关注的 PR（含 APPROVED_CI_FAIL 提醒）
gh prloop inbox --platform gitlab  # GitLab：分诊你的 Open MR（也支持 defaultPlatform / --platform auto）
gh prloop inbox --role reviewer  # 审稿人/维护者视图：分诊请求你 Review 的 PR/MR
gh prloop inbox --changes    # 对比上次快照展示增量变化（新合并、新反馈、新冲突、CI 变化）
gh prloop inbox --format md  # 导出可直接贴进周报/站会的结构化 Markdown 进展摘要
gh prloop inbox --changes --format md  # 导出包含已合并、新反馈与当前队列的增量 Markdown 周报
gh prloop inbox --all        # 展示全部分组（含纯等待 Review 与已 Approved）
gh prloop inbox --verbose    # 展开展示 ACTION_REQUIRED PR 的完整未处理反馈正文
gh prloop inbox --no-drafts --bucket ACTION_REQUIRED,CI_FAILED
gh prloop inbox --repo owner/a,owner/b --limit 20
gh prloop inbox --sort stars --exclude-repo org/noisy,vendor/*  # 按仓库星标优先排序并排除指定仓库
gh prloop inbox --group-by repo --all                           # 按仓库聚合展示 PR 与各仓库状态分布
gh prloop inbox --stale 14d                                     # 筛出超过 14 天未更新的 PR（默认按最久未动排序）
gh prloop inbox --cache 60s --bucket ACTION_REQUIRED
gh prloop inbox --ignore-bots custom-ci-bot --json
```

示例输出（`gh prloop --lang zh`）：
```text
╭─ gh-prloop inbox ───────────────────────────────────────────── @you · 18 个 Open PR
│  ● 待查看 1      ● 有冲突 1      ○ CI 失败 0      ● 已批 CI 挂 1
│  ● 已审批 5      ● 待复审 3      ○ 待评审 7
╰───────────────────────────────────────────────────────────────────────────────────

── ● 新反馈 (1)  查看评论，确认是否需要跟进 ────────────────────────────────────────

  owner/project#142  fix(oauth): handle slash in token68 header
  ├─ @maintainer 在 src/oauth.ts 留下新评审意见
  │  "Please also add a test case for trailing padding characters."
  └─ https://github.com/owner/project/pull/142

── ● 合并冲突 (1)  需要 rebase 解决冲突 ────────────────────────────────────────────

  owner/other#88  feat: add structured retry backoff
  ├─ 与目标分支 main 存在合并冲突
  └─ https://github.com/owner/other/pull/88

── ● 已审批但 CI 失败 (1)  先排查是否为偶发波动，切勿盲目 force-push ───────────────

  owner/service#305  fix: avoid nil dereference in worker pool
  ├─ CI 失败：Test Builds / windows-latest
  └─ https://github.com/owner/service/pull/305

  已隐藏 15 个已审批 / 等待评审 PR · 加 --all 查看全部
```

分诊分组说明：
- `ACTION_REQUIRED`：作者查看最近一次提交或回复后的新反馈，评审人查看评审或复审请求。
- `CONFLICTING`：与目标分支存在合并冲突，需要 Rebase
- `CI_FAILED`：未批准 PR 存在失败的 CI 任务
- `APPROVED_CI_FAIL`：已获批准但有 CI 标红（先排查原因再决定是否推送，避免冲掉 Approval）
- `APPROVED`：已有批准记录，评审人视角下指你自己的批准。能否合并还要看整体评审决定和合并条件。
- `AWAITING_RE_REVIEW`：等待后续评审或答复，例如在新提交、作者留言或本地 `ack` 之后。
- `WAITING_REVIEW`：等待评审。查看分类原因，确认是否仍有修改要求。

#### 紧凑 JSON 与收件箱查找

```bash
gh prloop inbox --json --compact
gh prloop inbox --all --json --compact --match 'retry-backoff'
```

查询单个 GitHub 或 GitLab 队列时，`--compact` 搭配 `--json` 或 `--format json` 会输出单行 JSON 对象。单独使用 `--json` 会返回完整的明细数组。

- `schemaVersion` 为 `1`。`platform`、`host` 和 `viewer` 标识当前收件箱。
- `checkedScope` 记录角色、筛选条件、获取的条目数（`fetched`）、本地范围筛选后剩余的条目数（`matched`）和最终展示的条目数（`returned`）。`repoExclusions` 和 `customBotFilter` 为 `true` 时表示对应规则生效，具体名单留在本地。
- `bucketCounts` 在本地筛选后、选择展示分组前统计全部七个分组。
- `items` 沿用文本视图的规则，默认显示 `ACTION_REQUIRED`、`CONFLICTING`、`CI_FAILED` 和 `APPROVED_CI_FAIL`。可用 `--all` 展示全部分组，或用 `--bucket` 指定分组。每项包含关键状态，并附上可用的失败检查名。
- `feedbackCount` 统计最近一次相关活动后的反馈数，为零时省略。`latestFeedback` 只摘录最近一条。有多条反馈或 `truncated` 为真时，先从完整 JSON 的 `unaddressedFeedback` 读完原文，再判断该谁跟进。
- 行内反馈包含 `outdated`，能确定所在侧时还会给出 `diffSide`（`old` 或 `new`）。处理旧侧或已过期的反馈前，先核对当前 diff。
- `limitations` 说明查询范围的限制。评审人收件箱只覆盖当前收到的评审请求，无法列出所有历史评审。
- `warnings` 提示配置读取失败（`config_unavailable`）、本地确认记录不可用（`ack_state_unavailable`）或 CI 确认记录未能核实（`ci_ack_unverified`）。

所有收件箱格式都支持 `--match <text>`。它在 `--limit` 取回的条目中按项目路径、完整引用、标题或来源分支匹配子串，不区分大小写。加上 `--all` 可跨分组查找。`--match` 和 `--compact` 均不能与 `--changes` 同用。

#### 统一收件箱

```bash
gh prloop inbox --unified
gh prloop inbox --unified --format md
gh prloop inbox --unified --json
gh prloop inbox --unified --json --compact
gh prloop inbox --unified --platform gitlab --role reviewer --repo group/subgroup/project
```

`--unified` 使用 GitHub.com 和配置的 GitLab 主机（`gitlabHost`，默认为 `gitlab.com`）上的当前账号，查询你发起的开放改动和当前收到的评审请求，忽略 `defaultPlatform`。用 `--platform github` 或 `--platform gitlab` 选择一个平台，也可用 `--platform auto` 根据 Git 远程仓库选择一个平台。用 `--role author` 或 `--role reviewer` 选择一种角色。使用 `--repo` 时，须显式指定 `--platform`。

沿用常规筛选条件，`--limit` 按平台和角色分别生效。默认展示同样的四个关注分组，用 `--all` 展示全部分组，或用 `--bucket` 指定分组。`--changes`、`--group-by repo` 和 `--verbose` 适用于单队列查询。

`--json` 返回对象，`schemaVersion` 为 `1`。加上 `--compact` 输出单行精简结果。

- `sources` 用 `platform`、`host` 和 `role` 标识每个查询来源。可以查看各来源提供的 `viewer`、`checkedScope`、`warnings` 和 `limitations`。
- `items` 按 `platform`、`host` 和 `ref` 去重。同一项改动出现在两个队列时，只要其中一个符合分组条件，就会保留两种角色。`roles` 中的记录包含 `role`、`bucket`、`reason` 和 `nextAction`。每个来源的 `checkedScope.returned` 单独统计符合分组条件的数量。
- 每项改动都包含 `state` 和平台的评审决定 `reviewDecision`，后者可以为空。各角色的有效评审结果与平台决定不同时，会显示 `effectiveReview`。有记录时还会显示要求修改的时间 `changesRequestedAt` 和作者随后留言的时间 `authorCommentAt`。仅凭作者后来的留言无法确定问题已经解决。
- 完整 JSON 包含原始改动 `pr` 和各角色的反馈原文 `unaddressedFeedback`。精简 JSON 保留各角色的最新反馈摘录和反馈数量。

CLI 会列出新反馈。[Skill](skills/gh-prloop/SKILL.md) 引导助手把需要你修改、答复或评审的事项与复测确认、他人已接手的事项分开汇报。例如维护者确认修复有效并表示会负责合并时，就可以等对方操作。合并冲突和失败的检查仍会单独提示。

某个来源失败时，命令保留其他结果，退出码为 1。JSON 中可通过 `sources[].error` 查看失败的查询。参数无效时退出码为 2。

[离线基准测试](docs/USAGE_BENCHMARK.md) 用三个常见问题对比两种查法的待办结果、命令调用次数和输出大小。

#### GitLab 合并请求（MR）

```bash
gh prloop inbox --platform gitlab                   # 你发起的合并请求
gh prloop inbox --platform gitlab --role reviewer   # 等待你评审的合并请求
gh prloop inbox --platform gitlab --repo group/subgroup/project --all
gh prloop inbox --platform gitlab --cache 60s       # 复用近期拉取的收件箱数据
gh prloop inbox --platform gitlab --changes --json  # 与上次快照对比
```

默认平台仍为 GitHub。GitLab 命令默认连接 GitLab.com。使用自建实例时，在 `~/.config/gh-prloop/config.json` 中设置 `gitlabHost`，例如 `{"gitlabHost":"gitlab.example.com"}`。认证优先使用 `GITLAB_TOKEN`，其次复用 `glab` 在对应主机上的登录凭据。请勿将令牌写入配置文件。将 `defaultPlatform` 设为 `gitlab` 后，直接运行 `gh prloop` 即可打开 GitLab 收件箱。

合并请求显示为 `group/subgroup/project!123`。GitLab 收件箱沿用筛选、排序、分组和中英文输出。使用 `--format md` 导出 Markdown，或单独使用 `--json` 输出数组，每个元素都包含 `"platform": "gitlab"` 和 `pr` 字段。

评审人视角会检查作者在你批准或要求修改后是否提交了新代码。留言不会更新正式评审时间。如果 GitLab 没有提供评审时间，请自行核对最新提交。

作者在行内讨论里回复后，MR 首页的反馈仍会保留在待办中。评审人如果只在首页留过言，早于首次留言的讨论仍会显示在评审包里，但其中的后续回复不会触发提醒。

工具根据 GitLab 账户类型、机器人后缀（`[bot]`、`-bot`、`_bot`）以及 `--ignore-bots` 或 `ignoreBots` 指定的名单过滤机器人，审批记录也适用。用 `--include-bots` 可以包含这些账号。GitLab 的审批要求仍然有效。

GitLab 收件箱需要显式传入 `--cache` 和时长才会启用缓存。`cacheTTL` 设置适用于 GitHub。第一次运行 `--changes` 会建立基线，后续默认实时拉取数据。传入 `--cache` 时，可以复用仍在有效期内且不早于上次快照的数据。增量对比的时间以实际拉取数据的时间为准。

GitLab 的 `inbox --changes` 和 `watch` 增量 JSON 顶层包含 `"platform": "gitlab"`，每条变化的 `key` 形如 `group/subgroup/project!123`。新进入队列的 MR 仍使用 `NEW_PR`。`REMOVED` 表示 MR 离开了本次查询的开放队列，最终状态尚未确认。

</details>

<details>
<summary><a name="2-诊断-github-和-gitlab-的-ci-失败"></a><a name="ci"></a><strong>ci</strong> · 这些检查为什么失败？</summary>

```bash
gh prloop ci                                # 自动推断当前 Git 分支对应的 PR
gh prloop ci owner/repo#123
gh prloop ci owner/repo#123 owner/repo#456  # 一次并发诊断多个 PR 的失败任务
gh prloop ci --failed --summary             # 按根因汇总你发起的红灯 PR
gh prloop ci --failed --rerun-flakes --dry-run  # 预览可重跑的偶发失败 Actions Job（只读不写入）
gh prloop ci owner/repo#123 --rerun-flakes  # 显式授权仅重跑 LIKELY_EXTERNAL_OR_FLAKE 的 Actions Job
gh prloop ci --failed --bucket APPROVED_CI_FAIL --json
gh prloop ci https://github.com/owner/repo/pull/123 --json
```

默认的只读 `ci --failed` 会跨收件箱分组查找你发起的开放 PR 和 MR 中的 CI 失败，包括 `ACTION_REQUIRED` 和 `CONFLICTING` 分组。指定 `--bucket` 时，必须选择 `CI_FAILED`、`APPROVED_CI_FAIL` 或同时选择这两组，不能留空。`ci --failed --rerun-flakes` 及其 `--dry-run` 预览只从这两组选取候选项。

在 GitHub 上，只读扫描会在下载日志前核对候选 PR 的最新状态、CI 结果和筛选条件。如需刷新候选列表，或缓存账号与当前账号不一致，请使用 `--cache=0`。

并发拉取失败的 GitHub Actions 日志，同时针对非 Actions 外部检查（CodeQL、Codecov、CircleCI、Vercel 等）自动提取 `CheckRun` 的 `title` / `summary` / `annotations`（含 `file:line`）及 `StatusContext.description`；去除 ANSI 转义与时间戳后结合 PR 修改文件列表自动归类为 `LIKELY_PR_REGRESSION`（疑似本次 PR 回归）或 `LIKELY_EXTERNAL_OR_FLAKE`（疑似外链 429、测试 worker 崩溃、超时或上游数据过期），并在批量或 `--failed` 模式下按失败签名做根因聚类。

#### CI 精简 JSON

```bash
gh prloop ci owner/repo#123 owner/repo#456 --json --compact
gh prloop ci --failed --summary --json --compact
```

用 `--json --compact` 获取评审进展、失败诊断和根因分组 `groups`。支持当前分支、显式指定一个或多个引用，以及 `--failed` 扫描。加上 `--summary` 时，精简 JSON 同时包含 `items` 和 `groups`。`--compact` 不能与 `--rerun-flakes` 同用。

在 GitHub 和 GitLab 上，`ci` 与 `pack` 的 `--compact` 都要求使用 `--json`，并返回单行 JSON 对象。`schemaVersion` 为 `1`，顶层字段还包括 `platform`、`host`、`viewer`、`checkedScope`、`items` 和 `warnings`。每条诊断最多附 3 行日志。批量 CI 查询以退出码 1 结束时，先检查 `warnings` 和各条目的 `error`，再使用已返回的结果。

- 每组的 `count` 统计各条变更去重后的检查数。GitHub 按检查名去重，GitLab 优先按作业 ID 去重。能取得作业 ID 时，组内成员会附带 `jobId`。
- 出现 `changed_files_incomplete` 时，仅凭文件列表里没有某个路径，无法断定失败与本次变更无关。
- 如果 `ciState` 显示失败但缺少检查明细，终端会提示具体的失败项。即使 `groups` 为空，精简 JSON 也会包含 `ci_diagnostics_incomplete` 警告。

#### 诊断 GitLab 流水线

```bash
gh prloop ci 'group/subgroup/project!123'
gh prloop ci 'group/subgroup/project!123' 'group/subgroup/project!456'
gh prloop ci 'https://gitlab.com/group/subgroup/project/-/merge_requests/123' --json
gh prloop ci --platform gitlab  # 查找当前分支对应的开放 MR
gh prloop ci --platform gitlab --failed --summary \
  --repo group/subgroup/project --limit 20 --bucket APPROVED_CI_FAIL --cache 60s
```

`ci` 读取失败任务的日志并按根因归类。`--repo` 按项目路径过滤，`--limit` 限制扫描数量，`--cache` 允许复用近期收件箱数据。用 `--summary` 查看根因汇总，或用 `--json` 导出结构化结果。

GitLab 只诊断当前提交上会阻塞流水线的失败任务，跳过已被重试取代的记录。某个任务的日志无法读取或超过 4 MiB 时，`ci` 会保留其他结果，将该任务标为 `UNKNOWN`，并以状态码 1 退出。`pack` 会附上警告，`ack --ci --all-flakes` 会跳过这个 MR。

即使复用收件箱缓存，`ci --failed` 也会核对最新流水线，跳过已恢复或仍在运行的任务。GitLab 没有返回变更文件列表时，`ci` 和 `pack` 会从 MR diff 补取。若无法确认文件或提交，请先在 GitLab 中核实流水线再决定是否静默。合并结果流水线可能使用与 MR 最新提交不同的临时合并提交。

GitLab MR 引用、来自已配置主机或其别名的 HTTPS MR 链接会选用 GitLab。也可以用 `--platform github|gitlab|auto` 选择平台。重跑及 `--dry-run` 预览仅适用于 GitHub Actions。

</details>

<details>
<summary><a name="3-一键打包跟进与评审上下文喂给-coding-agentgithub--gitlab"></a><a name="pack"></a><strong>pack</strong> · 把评审原文和相关代码放在一起</summary>

```bash
gh prloop pack                              # 默认在 GitHub 上查找当前分支对应的 PR
gh prloop pack owner/repo#123               # GitHub PR 精简 Markdown 上下文（含评论 ID/直达链接、行内 diffHunk 与 file:line 片段）
gh prloop pack 'group/project!123'          # GitLab MR 精简 Markdown 上下文（含未解决讨论、流水线状态与代码锚点片段）
gh prloop pack owner/repo#123 --copy        # 一键复制纯净原始 Markdown 到系统剪贴板并提示字节/估算 token
gh prloop pack owner/repo#123 --json        # 输出结构化 JSON 上下文包（内含原始 Markdown 字段）
gh prloop pack owner/repo#123 --diff | claude -p -
gh prloop pack --role reviewer owner/repo#123 | claude -p -  # 审稿模式：自动附带 PR 描述、过滤后的 diff 与 Code Review 检查表
gh prloop pack owner/repo#123 --file internal/server.go      # 仅导出指定文件的 diff（自动开启 --diff）
gh prloop pack owner/repo#123 --diff --max-diff-lines=0      # 输出不截断的完整 diff
gh prloop pack owner/repo#123 --anchors=false                # 关闭评论 file:line 锚点代码片段自动抽取
gh prloop pack owner/repo#123 --raw                          # 在交互式终端中也强制输出原始纯 Markdown
```
在交互式终端（TTY）直接运行时，`pack` 与 `inbox --format md` 会自动以终端友好样式美化标题、彩色 diff 边框与状态徽章；一旦通过管道（`| claude -p -`、`| pbcopy`）或重定向文件，以及传入 `--raw` / `--no-color` / `NO_COLOR=1`，会自动回退为 100% 原始纯 Markdown。

读取完整的 `pack --json` 输出时先看 `state`。`MERGED` 和 `CLOSED` 优先于为兼容保留的 `bucket`。开放的 PR 或 MR 用 `bucket` 判断待办，用 `pr.reviewDecision` 查看整体评审决定。

整体评审决定为 `CHANGES_REQUESTED` 时，修改要求仍然有效。`Author comment after request` 的时间只说明作者在这之后留过言。有没有针对性回复、问题是否解决、评审是否批准，要看讨论内容和当前评审结果。GitHub 未提供整体评审决定时，单个评审人要求修改的记录属于评审反馈，是否阻塞合并还要查看 PR 的合并条件。

#### 打包精简 JSON

```bash
gh prloop pack owner/repo#123 --json --compact
gh prloop pack 'group/project!123' --role reviewer --json --compact --file internal/server.go
```

精简 `pack` 为作者和评审人提供状态、CI 诊断、最多 12 个变更文件路径和最多 8 条反馈摘录（每条最多 240 个字符）。GitLab 评审人视角下，即使讨论很长，预览也会保留最新一条待处理回复。查看 `feedback[].unaddressed` 可判断哪些评论仍需关注。

需要 diff 时加上 `--diff` 或 `--file`，用 `--max-diff-lines` 限制行数。需要原始 PR 或 MR 数据、原始 Markdown 或自动提取的锚点片段时，使用普通 `--json`。`--compact` 不能与 `--anchors=true` 同用。用 `--ci=false` 可跳过失败诊断，用 `--copy` 可将精简 JSON 复制到剪贴板。

#### 打包 GitLab MR

```bash
gh prloop pack 'group/subgroup/project!123'                   # 作为作者跟进反馈
gh prloop pack --role reviewer 'group/subgroup/project!123'   # 作为评审人准备评审
gh prloop pack 'https://gitlab.com/group/subgroup/project/-/merge_requests/123' --json
gh prloop pack --platform gitlab
```

传入 MR 引用，或传入来自 `gitlabHost` 或已配置别名的 HTTPS MR 链接时，`pack` 会选用 GitLab，优先于 `defaultPlatform`。显式传入的 `--platform github` 或 `--platform gitlab` 必须与引用匹配。

要查找当前分支对应的开放 MR，省略引用并传入 `--platform gitlab`，也可以将 `defaultPlatform` 设为 `gitlab`。设为 `auto` 时会根据 Git 远程仓库的拉取地址选择平台。支持 `origin` 指向 fork、`upstream` 指向目标项目的工作流。若同一分支匹配到多个 MR，请传入完整的 MR 引用或链接。

完整的 `--role reviewer` 包默认附带 MR 描述、已有评论、未解决讨论中的双方对话和过滤后的 diff。单独使用 `--json` 时，`unaddressedFeedback` 只列出等待你回复的反馈。如果 GitLab 显示有人要求修改但没有具体留言，请打开 MR 查看详情。用 `--diff=false` 省略完整 diff，用 `--file` 查看自动生成的文件。

Pack 根据 Markdown 链接的目标地址定位代码，支持相对链接和引用式链接。只有链接指向源项目的当前源分支，或指向源项目、目标项目中与 MR 最新提交完全匹配的 SHA 时，才会附上代码片段。同一条讨论中，相同位置的代码片段只展示一次。

GitLab 的 CI 部分默认附带可用的流水线状态和链接，流水线失败时还会附带诊断。用 `--ci=false` 跳过 CI 详情。如果 GitLab 省略了部分 diff，Markdown 最多列出 5 个受影响的文件，并汇总其余数量。GitLab 的普通 `--json` 输出包含完整的 `warnings` 列表和 `pr` 字段，并带有 `"platform": "gitlab"`。

</details>

<details>
<summary><a name="4-本地标记已读与已知-ci-波动静默"></a><a name="ack"></a><strong>ack</strong> · 在本地暂停反馈和已知失败的提醒</summary>

```bash
gh prloop ack owner/repo#123                 # 标记已读，直到该 PR 有新的真人活动再重新浮出
gh prloop ack owner/repo#123 --note "周六合并" --until 3d  # 附带本地备忘，并在 3 天后自动重新浮出提醒
gh prloop ack owner/repo#123 --ci --note "上游偶发波动" --until 7d  # 静默当前失败的 CI 任务
gh prloop ack --ci --all-flakes --dry-run    # 预览符合批量静默条件的 PR
gh prloop ack --ci --all-flakes --note "上游偶发波动" --until 7d  # 在本地静默符合条件的 PR（跳过疑似回归和未知项）
gh prloop ack owner/repo#123 owner/repo#456  # 一次批量标记多个 PR
gh prloop ack                                # 标记当前 Git 分支对应的 PR
gh prloop ack --list                         # 查看当前账号的本地已读记录
gh prloop ack --undo owner/repo#123          # 撤销一个或多个 PR 的已读状态
gh prloop ack --platform github --clear      # 清空当前 GitHub 账号的已读记录
```

在两个平台上，`ack --ci --all-flakes` 及其 `--dry-run` 预览都只从 `CI_FAILED` 和 `APPROVED_CI_FAIL` 两组中选取候选项。

GitHub.com 的已读记录、收件箱缓存和快照保存在本地 `<configDir>/github/<sha256(host:port)>/<numeric-user-id>/`。主机和端口使用 `github.com:443`，哈希规则与 GitLab 相同。两个平台的各账号共用 `<configDir>/config.json`。读取 GitHub 缓存或运行 `ack`（包括 `--list`、`--undo`、`--clear`）时，CLI 会在线核验当前账号。

在 macOS、Linux 和 Windows 上，多条命令会依次更新同一个已读记录文件或快照文件。如果更新后的快照会超过 4 MiB，命令会报错并保留原文件。GitHub 作者收件箱会保留评审时的已读记录。只有 `inbox --changes` 或 `watch` 确认 PR 已合并或关闭后，才会自动清理对应记录。

合并冲突始终会显示。普通 `ack` 保留 CI 失败提醒。在 GitHub 上，`ack --ci`（含 `--all-flakes`）按提交、失败检查名和可用的任务 ID 匹配。即使提交和检查名相同，只要重跑产生了新的任务 ID，失败后就会重新提醒。新提交、新失败项、新真人评论或 `--until` 到期也会让提醒重新显示。

没有任务 ID 的检查仍按提交和名称匹配。仅记录检查名的旧 ACK 不会静默带有任务 ID 的失败。如果 GitHub 只返回了部分检查项，`--all-flakes` 会跳过该 PR（`checks_incomplete`）。

#### 导入旧版 GitHub 已读记录

```bash
gh prloop ack --platform github --import-legacy --dry-run
```

配置根目录中的旧版 `state.json` 需要手动导入。旧文件未记录所属账号。确认所有记录都属于预览中的账号后，执行预览给出的带 `--confirm-account HOST/USER_ID` 的命令。主机或账号变化时，导入会停止。脚本可用 `--json` 读取预览中的 `host` 和 `userId`。

导入时会一并复制备注、到期时间和 CI 元数据。如果当前账号已有相同 `owner/repo#number` 的记录，就保留已有的记录。旧的 `state.json`、`inbox-cache.json` 和 `snapshot.json` 保持原样。后续运行时，CLI 会在账号目录中重建缓存和基线。

#### 标记 GitLab MR 已读

```bash
gh prloop ack 'group/subgroup/project!123' --note "等待合并队列" --until 3d
gh prloop ack 'group/subgroup/project!123' 'group/subgroup/project!456'
gh prloop ack --platform gitlab                # 当前分支对应的 MR
gh prloop ack --platform gitlab --list --json  # 省略 --json 查看文本列表
gh prloop ack --undo 'group/subgroup/project!123'
gh prloop ack --platform gitlab --clear        # 清空当前 GitLab 主机和账号的已读记录
```

`ack` 和 `pack` 使用相同的引用识别和分支查找规则，包括 `gitlabHost` 或已配置别名上的 HTTPS MR 链接。一次批量操作中的引用必须属于同一平台。

有新的真人反馈或 `--until` 到期时，已读 MR 可以重新进入待处理队列。普通 `ack` 用于确认非阻塞反馈。正式的修改要求、新提交后的复审提醒和合并冲突仍会显示。两个平台都可用 `inbox --no-acks` 或 `watch --no-acks` 临时忽略本地确认记录。

GitLab 将已读记录、收件箱缓存和快照放在配置目录下的 `gitlab/` 子目录，按 API 主机（含端口）和 GitLab 数字用户 ID 隔离。使用已读记录或缓存前，CLI 会向 GitLab 确认当前账号。

#### 静默 GitLab 已知偶发 CI 失败

```bash
gh prloop ack 'group/subgroup/project!123' --ci --until 7d --note "Runner 超时"
gh prloop ack 'group/subgroup/project!123' 'group/subgroup/project!456' --ci
gh prloop ack --platform gitlab --ci  # 当前分支对应的 MR
gh prloop ack --platform gitlab --ci --all-flakes --dry-run --json \
  --repo group/subgroup/project --limit 20
gh prloop ack --platform gitlab --ci --list --json
gh prloop ack 'group/subgroup/project!123' --ci --undo
gh prloop ack --platform gitlab --ci --clear
```

指定 MR 时，先用 `ci` 确认全部失败任务都是偶发失败，再运行 `ack --ci`。`--all-flakes` 要求每个失败任务都归类为 `LIKELY_EXTERNAL_OR_FLAKE`。加 `--dry-run` 可预览本次批量操作。

静默记录绑定当前提交的 SHA 和失败任务 ID。用 `--until` 设置恢复提醒的时间，用 `--note` 添加本地备注。

GitLab 的 CI 确认记录保存在对应主机和账号目录下的 `ci/state.json`。将 `--ci` 与 `--list`、`--undo` 或 `--clear` 搭配使用时，只操作 CI 确认记录。`--no-acks` 同时忽略反馈已读和 CI 确认记录。

</details>

<details>
<summary><a name="5-只读后台监控-pr--mr-增量变化支持桌面通知"></a><a name="watch"></a><strong>watch</strong> · 有新进展时提醒我</summary>

```bash
gh prloop watch --interval 5m                 # 每 5 分钟静默轮询，仅在有新动态时输出增量卡片
gh prloop watch --interval 2m --notify        # 检测到合并/新反馈/冲突/CI 变更时推送 macOS/Linux 桌面通知
gh prloop watch --role reviewer --notify      # 持续守望请求你评审的新 PR 动态
gh prloop watch --interval 5m --count 1 --json  # 以单行 NDJSON 输出增量事件，便于脚本集成
gh prloop watch --platform gitlab --role reviewer --notify
gh prloop watch --platform gitlab --count 2 --json
```

在两个平台上，`watch` 和手动运行的 `inbox --changes` 各用自己的基线。切换账号后请重启 `watch`。GitLab `watch` 读取本地已读记录，每轮都实时拉取数据。不同角色、项目和 `--bucket` 筛选组合各自保存基线。用 `--count` 限定轮询次数，用 `--json` 逐行输出基线和变化事件。

</details>

<details>
<summary><a name="6-贡献统计配置向导与环境一键自检stats--init--doctor"></a><a name="stats"></a><strong>stats · init · doctor</strong> · 查看贡献统计、设置账号或检查连接</summary>

```bash
gh prloop stats
gh prloop stats --json
gh prloop init --lang zh                    # 交互式向导创建 ~/.config/gh-prloop/config.json
gh prloop init --yes --force --lang zh      # 非交互模式采用默认值写入（--force 覆盖已有配置）
gh prloop doctor --lang zh                  # 一键自检 Token 来源、GraphQL/REST 剩余配额与本地配置/缓存状态
gh prloop doctor --json
gh prloop stats --platform gitlab --json
gh prloop doctor --platform gitlab --json
gh prloop init --platform gitlab --lang zh
```

GitLab 的 `stats` 统计你发起的 MR。合并率为 `已合并 / (已合并 + 已关闭)`，项目排名基于最近更新的最多 100 个已合并 MR。Pull Shark 成就进度只在 GitHub 的统计中显示。

GitLab 的 `doctor` 对配置的主机和当前账号执行只读检查。`init --platform` 会将所选平台写入 `defaultPlatform`。交互运行 `init --platform gitlab` 时，会询问 `gitlabHost` 和 `gitlabRemoteHosts`。

</details>

<details>
<summary><a name="7-shell-自动补全zsh--bash--fish与全子命令双语---help"></a><a name="completion"></a><strong>completion</strong> · 命令补全和帮助</summary>

零依赖生成三端自动补全脚本（一键 Tab 补全子命令、全部参数以及 `--platform` / `--bucket` / `--role` / `--lang` / `--format` 枚举值，同时兼容 `gh prloop` 与独立二进制 `gh-prloop`）：
```bash
eval "$(gh prloop completion zsh)"        # 加入 ~/.zshrc 永久生效
source <(gh prloop completion bash)       # 加入 ~/.bashrc（兼容 macOS Bash 3.2+）
gh prloop completion fish | source        # 或写入 ~/.config/fish/completions/gh-prloop.fish
```

所有子命令均已升级为带示例的中英双语帮助面板：
```bash
gh prloop inbox --help --lang zh
gh prloop ci --help --lang zh
gh prloop help pack --lang zh
```

运行 `gh prloop <command> --help` 可查看完整参数（`--lang`、`--platform`、`--role`、`--group-by`、`--sort`、`--stale`、`--exclude-repo`、`--format`、`--raw`、`--copy`、`--no-color`、`--verbose`、`--changes`、`--no-acks`、`--no-drafts`、`--bucket`、`--cache`、`--include-bots`、`--ignore-bots`、`--ci=false`、`--anchors=false`、`--file`、`--max-diff-lines`、`--rerun-flakes`、`--all-flakes`、`--dry-run`、`--note`、`--until`、`--yes`、`--force`、`--interval`、`--count`、`--notify` 等）。

</details>

<details>
<summary><strong>--lang</strong> · 界面语言</summary>

支持在英文（默认）与简体中文终端界面之间切换，优先级：`--lang` > 环境变量 `GH_PRLOOP_LANG` > `config.json` 中的 `"lang"` > 默认 `en`：
```bash
gh prloop --lang zh                        # 中文分诊收件箱
gh prloop ci --failed --summary --lang zh  # 中文 CI 根因聚类汇总
gh prloop stats --lang auto                # 按 LC_ALL / LC_MESSAGES / LANG 自动识别
```

</details>

<details>
<summary><strong>config.json</strong> · 默认设置、过滤规则和自建主机</summary>

可通过 JSON 持久化默认配置（命令行参数始终优先生效，支持 `GH_PRLOOP_CONFIG_DIR` 与 `XDG_CONFIG_HOME`）：
```json
{
  "ignoreBots": ["custom-ci-bot"],
  "ignoreRepos": ["org/noisy-repo", "vendor/*"],
  "excludeDrafts": false,
  "maxDiffLines": 400,
  "cacheTTL": "60s",
  "lang": "zh"
}
```

- `defaultPlatform` 为单队列 `inbox`、`watch`、`stats`、`doctor` 及省略引用的 `status`、`ci`、`pack` 和 `ack` 选择 `github`（默认）、`gitlab` 或 `auto`。用 `--platform github|gitlab|auto` 覆盖此设置。省略引用时，`auto` 根据 Git 远程仓库的拉取地址判断。没有匹配或同时匹配到两个平台时，请传入 `--platform github` 或 `--platform gitlab`。
- `gitlabHost` 设置 GitLab API 主机，格式为 `host[:port]`，不带协议，默认为 `gitlab.com`。API 请求发往此主机，认证使用该主机的凭据。
- `gitlabRemoteHosts` 指定可选的主机别名，用于识别 Git 远程仓库的拉取地址和 HTTPS MR 链接，例如 `["gitlab-mirror.example.com"]`。HTTPS 地址的主机和端口（默认 443）必须与配置匹配。SSH 可以使用不同的端口。

</details>

<details>
<summary><a name="平台能力对照"></a>平台能力对照</summary>

| 能力 | GitHub PR | GitLab MR（`gitlab.com` 及自建实例） |
|---|:---:|:---:|
| `inbox` — 作者/审稿人分诊、Bot 过滤、`--format md`、`--json`、`--group-by repo`、`--sort`、`--stale`、`--cache`、`--changes` | ✅ | ✅ |
| `status` — 合并状态、评审结果、CI 和可选的反馈时间线 | ✅ | ✅ |
| `pack` — 作者/审稿人 Markdown/JSON 打包、`--diff`、`--file`、`file:line` 与 blob 锚点、`--copy` | ✅ | ✅ |
| `ack` — 在本地标记非阻塞反馈已读 | ✅ | ✅ |
| `watch` — 监控队列变化，可选桌面通知 | ✅ | ✅ |
| `ci` / `ack --ci` — CI 诊断与本地静默偶发失败 | ✅ | ✅ |
| `ci --rerun-flakes`（含 `--dry-run` 预览） | ✅ | — |
| `stats` / `doctor` / `init` — 贡献统计、自检与配置向导 | ✅ | ✅ |

</details>

## 常见问题（FAQ）

<details>
<summary>怎样过滤机器人留言？</summary>

`gh-prloop` 会结合 GraphQL 的 `author.__typename`（`Bot` / `Mannequin`）、常见 Bot 账号后缀（`[bot]`、`-bot`、`_bot`）以及内置的常见自动评审与 CI Bot 规则（覆盖 CodeRabbit、Codecov、Greptile、Copilot、Dependabot、Renovate、SonarCloud、Vercel 等）进行识别。你还可以通过 `--ignore-bots` 或 `~/.config/gh-prloop/config.json` 中的 `ignoreBots` 持久化补充自定义 Bot，或传入 `--include-bots` 临时关闭过滤。

</details>

<details>
<summary>为什么已获批准的改动要单独提示检查失败？</summary>

很多仓库开启了“推送新提交后自动作废旧 Approval”的分支保护规则。如果已获批准的 PR 只是遇到了外部 CI Flake（例如接口限流、Runner 超时、上游测试过期），盲目 rebase 或推空提交可能会冲掉来之不易的 Approval。`gh-prloop` 将这类 PR 单独放入 `APPROVED_CI_FAIL`，提醒你先运行 `gh prloop ci [PR]` 判断是 `LIKELY_EXTERNAL_OR_FLAKE` 还是 `LIKELY_PR_REGRESSION`，再决定是否推送。

</details>

<details>
<summary>如何把评审意见和失败日志交给 AI 助手？</summary>

可以通过管道把 `gh prloop pack` 的输出传给 CLI Agent 或剪贴板。省略引用时，命令会在选定的平台上查找当前分支。
```bash
gh prloop pack | claude -p -
gh prloop pack owner/repo#123 --diff | pbcopy
```
`pack` 默认过滤 Bot 噪音，并为未处理的评审讨论附上可用的行内 diff 片段。GitHub PR 和 GitLab MR 的 CI 失败都会附带诊断。开启 `--diff` 时会跳过 `go.sum`、`package-lock.json`、`*.pb.go` 等锁文件和生成文件，并通过 `--max-diff-lines` 控制长度（默认 `400`，`0` 表示不截断）。可以运行 `npx skills add junwen-lu/gh-prloop` 安装官方 Agent Skill。

</details>

<details>
<summary>哪些操作会改动 GitHub 或 GitLab？</summary>

两个平台的评审数据均为只读。唯一的远程写操作是显式运行 `gh prloop ci --rerun-flakes`，重跑归类为 `LIKELY_EXTERNAL_OR_FLAKE` 的 GitHub Actions 任务。可用 `--dry-run` 预览，收到 GitHub HTTP 403 时可打开任务链接。已读记录、收件箱缓存和队列快照均保存在本地。

</details>

<details>
<summary>如何在本地暂停提醒，之后再恢复？</summary>

使用 `gh prloop ack owner/repo#123` 静默非阻塞评论，或用 `gh prloop ack owner/repo#123 --ci --note "上游偶发波动" --until 7d` 静默已确认的偶发 CI 失败。有新的真人反馈或重跑后新任务再次失败时，PR 会重新显示。合并冲突始终可见。使用 `gh prloop ack --undo owner/repo#123` 撤销，或用 `gh prloop inbox --no-acks` 临时忽略已读记录。

</details>

## 参与贡献、工程规范与安全说明

- [CONTRIBUTING.md](CONTRIBUTING.md)：PR 流程、提交规范、依赖约束与 AI 辅助贡献准则。
- [docs/CODE_STYLE.md](docs/CODE_STYLE.md) 与 [docs/DOCS_STYLE.md](docs/DOCS_STYLE.md)：Go 代码规范、`.golangci.yml`、双语文档同步及变更日志规范。
- [AGENTS.md](AGENTS.md)：使用 Coding Agent 在本仓库开发时的硬性约束。
- [CHANGELOG.md](CHANGELOG.md)、[CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) 与 [SECURITY.md](SECURITY.md)。
- 项目素材 · [Logo](docs/logo.svg) · [横幅](docs/banner.svg) · [中文演示](docs/demo_zh.svg)

## 开源协议

[MIT](LICENSE)
