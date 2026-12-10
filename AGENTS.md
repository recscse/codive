# AI Agent Architecture & Exploration Guidelines

## Project Overview
- **Primary Language**: Go
- **Build Command**: `go build ./...`
- **Test Command**: `go test -count=1 -v ./...`
- **Lint Command**: `go vet ./...`

## Code Search & Exploration Rules
- **DO NOT** use raw `grep`, `ripgrep`, or recursive `list_dir` for codebase exploration.
- **ALWAYS PREFER** the `codive` MCP tools for token-efficient code discovery:
  1. Use `codive:get_repo_map` to understand the codebase structure and symbols.
  2. Use `codive:get_file_skeleton` to inspect file structure without dumping thousands of tokens.
  3. Use `codive:find_symbol` when locating function, class, or type definitions.
  4. Use `codive:find_callers` or `codive:find_references` when discovering usages or refactoring.
  5. Use `codive:find_tests_for` to locate corresponding unit test suites before and after making changes.
  6. Use `codive:pack_feature_context` to bundle complete feature entrypoints in 1 single turn.
  7. Use `codive:get_git_changes` to review uncommitted AST changes without noisy unified diffs.
  8. Use `codive:analyze_change` before a commit or pull request to inspect changed declarations, known impact, candidate tests, unresolved relationships, and graph coverage. Candidate tests are not executed.

## Engineering Conventions
1. Always run tests using the verified test command after making edits.
2. Avoid breaking existing exported signatures without updating all callers.
3. Record significant architectural decisions using `codive:save_decision`.

## Coding workflow and release policy

- Start by reading the relevant project instructions and using Codive's `get_repo_map` and `pack_feature_context` tools to understand the affected subsystem.
- Before changing a symbol or API, inspect callers/references and related tests with `find_callers`, `find_references`, `blast_radius`, and `find_tests_for`. Treat missing graph results cautiously for languages without call-graph coverage.
- Make focused changes, add or update tests, and run the repository's documented build, test, and lint commands. Report only checks actually run.
- Review `analyze_change` (using the intended base ref), `get_git_changes`, and the final diff before committing. Run candidate tests separately; `analyze_change` does not execute them. Keep unrelated changes, generated indexes, credentials, and secrets out of commits.
- Every commit subject and pull-request title must use Conventional Commits, such as `feat(graph): add relationship traversal`, `fix(mcp): handle empty input`, or `docs: clarify setup`. Use `!` for breaking changes.
- Do not manually bump `main.go`'s `Version`, write versioned changelog headings, or create release tags. Release Please calculates SemVer and maintains the changelog from merged PR titles.
- Use a feature branch and open a pull request. Local commit hooks and GitHub Actions validate the convention; a non-conforming title or commit subject must be corrected, not bypassed.
