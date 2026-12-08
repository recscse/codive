## What and why

<!-- Describe the problem, the change, and why this is the right solution. -->

## Release classification

The PR title must follow Conventional Commits. Choose the matching type in the title:
- `feat:` / `feat(scope):` — user-visible capability; minor release
- `fix:` / `perf:` — bug fix or performance improvement; patch release
- `type(scope)!:` — breaking change; major release
- `docs:`, `test:`, `ci:`, `build:`, `chore:` — no release by default

Do not manually edit `main.go`'s version or versioned `CHANGELOG.md` sections. Release Please owns both.

## Validation

- [ ] Added or updated tests for changed behavior
- [ ] Ran the relevant test command(s) and recorded the result
- [ ] Ran build and lint/static analysis where applicable
- [ ] Reviewed `codive get_git_changes` and the final diff
- [ ] Checked callers, references, and affected tests for changed symbols
