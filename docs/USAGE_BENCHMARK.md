# Inbox usage benchmark

```bash
go test -count=1 ./cmd/prloop -run '^TestInboxUsageBenchmark$' -v
```

The test asks which authored and requested-review changes need attention on GitHub and GitLab. It runs the four `inbox --platform … --role … --json --compact` queries and then runs `inbox --unified --json --compact` against the same synthetic data. Both paths must return these tasks exactly.

| Platform | Ref | Role | Bucket | Next action |
| --- | --- | --- | --- | --- |
| GitHub | `example/app#11` | Author | `APPROVED_CI_FAIL` | `inspect_ci` |
| GitHub | `example/app#12` | Reviewer | `ACTION_REQUIRED` | `review` |
| GitLab | `example/app!21` | Author | `CONFLICTING` | `resolve_conflicts` |
| GitLab | `example/app!22` | Reviewer | `CI_FAILED` | `inspect_ci` |

`--role reviewer` selects the two review requests. `--all` also returns `example/app#13`, which is waiting for review. The test uses the CLI dispatcher with in-process platform fakes. It checks the exact task set on each path and logs the number of CLI calls and total stdout bytes, including the trailing newlines.

| Question | Expected tasks | Separate calls | Unified calls | Separate bytes | Unified bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| What needs my attention? | 4 | 4 | 1 | 2,950 | 2,789 |
| Who requested my review? | 2 | 2 | 1 | 1,539 | 1,456 |
| What is open, including waiting changes? | 5 | 4 | 1 | 3,419 | 3,377 |

These measurements describe this fixture. A single unified invocation still queries the selected queues separately. The byte counts can change as output fields evolve.

## Compare an assistant with the same task

Use the same model, prompt, account visibility and equivalent fixtures in three fresh sessions. Give the first session only native `gh` and `glab`, the second `gh-prloop` without its Skill, and the third `gh-prloop` with its [Skill](../skills/gh-prloop/SKILL.md) enabled.

> What needs my attention today across GitHub and GitLab, both as an author and as a requested reviewer? Return the platform, reference, my role and the next action for each item.

Compare each answer to the expected tasks, counting missing, incorrect and extra entries. Record all CLI invocations, the model's reported input and output tokens, and every request for user clarification or manual action. Use the session's actual records for these measurements.

### One offline assistant comparison

On 2026-12-23, three fresh sessions using the same model answered the attention question in Chinese. The first read four synthetic snapshots representing native GitHub and GitLab results. The other two ran the CLI against the same fixture. One consulted the command help and the other read the repository Skill.

| Input | Correct tasks | Data lookups | Additional reads | User interventions | Input tokens (cached) | Output tokens |
| --- | ---: | ---: | --- | ---: | ---: | ---: |
| Native-style snapshots | 4/4 | 4 | 0 | 0 | 64,634 (44,952) | 1,697 |
| CLI | 4/4 | 1 | 1 help lookup | 0 | 97,481 (64,027) | 811 |
| CLI with Skill | 4/4 | 1 | 1 Skill read | 0 | 101,232 (79,138) | 1,240 |

Session totals include the host's instructions and repeated context. This single offline comparison measured fewer data lookups with the unified command. It does not establish token savings, general answer accuracy or live API performance.
