# gh-prloop roadmap

**English** | [简体中文](ROADMAP_CN.md) | [README](README.md)

Whether you build with an AI assistant, contribute code, or review changes, you should be able to answer four questions without learning the details of GitHub or GitLab.

1. What needs my attention?
2. What happened?
3. What should happen next?
4. What changed since last time?

Our priorities evolve with feedback from users.

## Shipped

`gh-prloop` works with pull requests on GitHub and merge requests on GitLab.com and self-managed GitLab.

- Find feedback and review requests that need your attention (`inbox`). Each inbox covers one platform and one role, with bot noise filtered by default.
- Group similar CI failures across changes (`ci`) and gather feedback, code snippets, and error excerpts for a coding agent (`pack`).
- Snooze non-blocking feedback locally (`ack`), compare inbox snapshots (`inbox --changes`), and monitor the queue (`watch`).

## Now — Check the progress of a change

- Give people and agents the same status, supporting evidence, and suggested next step. Flag missing information.
- Answer “How's my change doing?” with a short summary. Fetch discussions, diffs, and logs only as needed.
- Organize the [agent skill](skills/gh-prloop/SKILL.md) around everyday requests. Simplify setup and sign-in for both the standalone CLI and the `gh` extension.
- Keep local data separate by platform, host, and account. Preserve existing data when upgrading.
- Establish a baseline for how accurately and efficiently agents handle common tasks.

## Next — One inbox for GitHub and GitLab

- Bring together changes you submitted and requests for your review across configured GitHub and GitLab accounts. Show each change once and explain why it needs attention.
- If one source is unavailable, keep results from the others and identify what couldn't be checked.

## Later

### Pick up where you left off

- Show what's changed in the code and discussions since your last review. Opening a change shouldn't reset that comparison. Explain when history is incomplete.
- Let an agent wait for a check to finish or a new review to arrive, with a time limit.

### Help agents follow through

- Connect outstanding feedback to relevant code and failing checks so an agent can prepare a fix or draft a reply.
- Help agents check for updates before acting, verify the outcome afterward, and flag unresolved issues.

## Exploring

We're considering Model Context Protocol (MCP) support, additional hosting platforms, and narrowly scoped actions such as retrying a failed GitLab job or replying to a specific discussion.

## Out of scope

We have no plans to build a coding agent, embed a language model, manage projects or chat history, schedule agent jobs, or merge changes unattended. General-purpose Git clients and full terminal or web dashboards are also out of scope.

## Ongoing commitments

- Keep state local and remote access **read-only by default**. Require explicit permission for remote changes.
- **Measure accuracy and effort** in reproducible benchmarks by comparing task outcomes, tool calls, context size, and how often users need to step in.
- Keep the Go core deterministic and independent of model providers, with **no third-party dependencies**. Keep the CLI, skill, and bilingual docs in sync.

## Help shape the roadmap

We favor changes that help answer one of the four questions and save work for users, agents, or maintainers. [Suggest a feature](https://github.com/751836594/gh-prloop/issues/new?template=feature_request.yml) with an example of where you got stuck, or see the [contributing guide](CONTRIBUTING.md).
