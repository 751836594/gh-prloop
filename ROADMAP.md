# gh-prloop roadmap

**English** | [简体中文](ROADMAP_CN.md) | [README](README.md)

## Vision

**Make code follow-up effortless, regardless of technical expertise.**

Whether you build with an AI assistant, contribute code, or review changes, you should be able to ask about the work in your own words. Your assistant explains what happened. `gh-prloop` provides the evidence, and you decide what to do.

## Shipped

| Question | What you can do today |
| --- | --- |
| What needs my attention? | Use `inbox` as an author or reviewer. Bot comments are filtered by default. |
| What happened? | Check one PR or MR with `status`. Add `--timeline` for recent feedback and commits. |
| What should I do next? | Group similar failures with `ci --failed`. Use `pack` to read feedback alongside code and error excerpts. |
| What changed since last time? | Compare inbox snapshots with `inbox --changes`, monitor a queue with `watch`, or snooze non-blocking feedback locally with `ack`. |

The [official Skill](skills/gh-prloop/SKILL.md) guides assistants to start with `status` and compact JSON. GitHub, GitLab.com, and self-managed GitLab are supported. Local state is separate by platform, host, and account.

## Now — Get a clear answer about one change

- Show what supports a suggested next step and flag gaps in review history or CI results.
- Check how often assistants get everyday questions right and how many queries they need. Keep the first answer short and load details on demand.
- Simplify setup and sign-in for the standalone CLI and the `gh` extension. Keep existing data available across upgrades.

## Next — One inbox for GitHub and GitLab

Today each inbox covers one platform and one role. We plan to bring your changes and review requests together across configured accounts.

- Show each change once and explain why it needs attention.
- If one source is unavailable, keep the other results and identify what could not be checked.

Our priorities may change as we learn from users.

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
