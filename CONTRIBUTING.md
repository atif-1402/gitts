# Contributing

## Workflow

- Do not commit directly to `main`.
- Create a branch per task: `feat/...`, `fix/...`, `chore/...`, or `docs/...`.
- Use Conventional Commits (e.g. `feat(notify): ...`), in small logical commits.
- Open a pull request for each branch. Do not merge your own PRs; wait for review.
- After a PR is merged: `git checkout main && git pull` before starting the next branch.

## Pull requests

- Keep PRs reviewable (aim for under ~600 changed lines where possible).
- Include in the description: **What**, **Why**, **How verified** (paste gate output), and **What is unverified**.
- Link issues with `Closes #N` when applicable.

## Quality gate

Before opening/updating a PR, run:

```sh
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race -count=1 ./...
```

CI runs the same checks.
