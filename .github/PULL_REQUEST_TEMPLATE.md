## Summary

<!-- Briefly describe what this PR changes and why. -->

## Verification

<!-- Paste the commands you ran and key output (for bug fixes, include before/after or regression test evidence). -->
```bash
gofmt -l .
go vet ./...
go test -race -count=1 ./...
```

## Checklist

- [ ] PR title follows [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `docs:`, etc.)
- [ ] Scoped to a single concern (no unrelated refactors or formatting churn)
- [ ] Added or updated regression unit tests for behavior changes / bug fixes
- [ ] Functions are concise and readable (no deeply nested branches or duplicated helpers; `make check` passes)
- [ ] No new external dependencies added to core CLI (or discussed beforehand)
- [ ] Updated `README.md` / `README_CN.md` if CLI flags or output changed
