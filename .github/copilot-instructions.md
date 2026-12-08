# Codive coding-agent instructions

Use Codive's local MCP server as the repository context engine.

## Required workflow

1. Read the repository's applicable instructions before editing. Use `get_repo_map` and `pack_feature_context` to understand the affected subsystem.
2. Before changing a symbol or API, inspect callers/references and related tests with `find_callers`, `find_references`, `blast_radius`, and `find_tests_for`. Treat missing graph results cautiously for languages without call-graph coverage.
3. Make focused changes, add or update tests, and run the repository's documented build, test, and lint commands. Report only checks actually run.
4. Review `get_git_changes` and the final diff before committing. Keep unrelated changes, generated indexes, credentials, and secrets out of commits.
5. Every commit subject and pull-request title must use Conventional Commits, such as `feat(graph): add relationship traversal`, `fix(mcp): handle empty input`, or `docs: clarify setup`. Use `!` for breaking changes.
6. Do not manually bump `main.go`'s `Version`, write versioned changelog headings, or create release tags. Release Please calculates SemVer and maintains the changelog from merged PR titles.
7. Use a feature branch and open a pull request. Local commit hooks and GitHub Actions validate the convention; a non-conforming title or commit subject must be corrected, not bypassed.

## Codive tool usage

- `get_repo_map`: repository structure and symbol overview.
- `pack_feature_context`: compact feature context with related types, implementation and tests.
- `find_symbol` / `read_symbol`: locate and inspect declarations.
- `find_callers` / `find_references` / `blast_radius`: assess change impact.
- `find_tests_for`: locate tests for a symbol or file.
- `get_file_skeleton` / `read_file_context`: inspect only relevant source ranges.
- `get_git_changes`: review the current worktree changes.

Plain-text search remains appropriate for literal strings, logs, configuration values, and languages/files without symbol extraction. Empty call-graph results outside supported Go/Java analysis are not proof that no callers exist.
