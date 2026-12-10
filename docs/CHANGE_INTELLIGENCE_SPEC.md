# Codive Change Intelligence

## Purpose

Change Intelligence answers one concrete engineering question before a change is merged:

> Given this Git change, what code, entry points, tests, and architectural constraints may be affected, and what evidence supports each finding?

It composes Codive's existing Git diff summarizer, symbol index, dependency graph, blast-radius analysis, test links, and saved decisions. It does not replace those subsystems or introduce a second index.

## Product contract

The first release must:

1. Accept the current working tree or a branch comparison against a supplied base ref.
2. Include committed changes since the merge base, staged changes, unstaged changes, and untracked files.
3. Map changed lines to declarations already indexed by Codive.
4. Analyze each changed declaration using the existing graph and blast-radius implementation.
5. Aggregate impacted files, callers, entry points, and candidate tests without double-counting.
6. Preserve the evidence and confidence already attached to graph relationships.
7. Report incomplete analysis explicitly: unsupported language, missing graph node, unresolved call site, file/symbol cap, or graph/index refresh failure.
8. Return machine-readable JSON for agent orchestration and a concise text report for developers.

The feature must not claim that a test was executed. It recommends candidate tests only.

## Existing capabilities to reuse

- `internal/git.GetGitChangesWithOptions` already supports merge-base comparisons through `GitChangesOptions.Base`, includes committed and working-tree changes, maps changed line ranges to enclosing declarations, and reports caps.
- `internal/graph.AnalyzeBlast` already analyzes Go and Java, and optionally tree-sitter-backed Python/JavaScript/TypeScript, returning direct and transitive callers, impacted files, linked tests, entry points, caller-resolution counts, possible unresolved callers, and warnings.
- `internal/graph.EnsureFresh` refreshes the structural graph before graph queries.
- `internal/db` stores the local index, test metadata, and saved architectural decisions.
- The MCP server already has a `get_git_changes` tool and a `blast_radius` tool. Change Intelligence should compose these capabilities rather than duplicate their algorithms.

## Initial interface

### MCP

Add `analyze_change` with this input:

| Field | Type | Default | Meaning |
|---|---|---|---|
| `base` | string | empty | Optional branch/ref. Compare HEAD with its merge base, including current working-tree changes. |
| `include_hunks` | boolean | false | Include bounded diff hunks for review context. |
| `format` | string | `json` | `json` for structured agent use or `text` for a readable report. |
| `workspace_path` | string | configured workspace | Repository root. |

### Result model

The structured report contains:

- `repository`: root, branch, and optional base ref.
- `change_summary`: changed file count, changed line count, omitted files, and files without symbol-level analysis.
- `changed_files[]`: path, status, changed line count, affected declarations, and any analysis note.
- `symbol_impacts[]`: file-qualified changed declaration and its existing graph impact report, when resolvable.
- `impacted_files[]`: deduplicated files reached by the analyzed graph.
- `candidate_tests[]`: deduplicated test nodes and their evidence/reason metadata.
- `unresolved[]`: unresolved call sites and changed declarations without graph coverage.
- `coverage`: counts of changed declarations analyzed by graph, not resolved, or skipped.
- `risk_factors[]`: explainable facts such as graph-reported risk level, number of known callers, entry points, test links, unresolved relationships, and parser coverage warnings.
- `change_summary.changed_lines_complete`: whether the changed-line total is complete or affected by analysis caps.
- `coverage.declarations_skipped`: declarations intentionally skipped after the graph-analysis safety cap.

Do not emit a single numeric probability or claim a calibrated regression probability. Existing graph risk levels are heuristics and must be labeled as such.

## Evidence rules

- Graph edges and their `resolution`, `evidence`, and `confidence` metadata remain authoritative.
- Directly extracted/type-checked relationships must be distinguished from inferred or name-matched relationships.
- Unresolved call sites are candidates for manual review, not confirmed dependencies.
- A missing graph result is not evidence that a changed symbol has no dependents.
- A candidate test is not a guarantee of coverage and must never be described as executed.
- The report must state when the parser or graph does not cover a changed language.

## Analysis flow

1. Resolve and validate the repository workspace using the existing MCP workspace rules.
2. Refresh the source index through the existing server freshness mechanism.
3. Read Git changes using `GetGitChangesWithOptions`, forwarding `base` and `include_hunks`.
4. For each affected declaration, query graph impact using a file-qualified symbol reference so same-named declarations in other files are not silently conflated.
5. Aggregate the graph reports with stable deduplication.
6. Include graph warnings, unresolved callers, and all Git/index caps.
7. Serialize the report as JSON or render it as text.

The initial implementation should have a small, independently testable analysis package or pure aggregation helpers. MCP transport code should remain a thin adapter. Bound graph analysis to a fixed number of changed declarations per call and reject oversized JSON responses rather than returning truncated, invalid JSON.

## Risk presentation

Use existing graph risk levels as source facts, not as a trained model. Show the underlying factors beside the level. Do not add a new risk formula until benchmark data demonstrates that it improves decisions.

## Non-goals for the first release

- Running tests or mutating the repository.
- Automatically changing code or opening/merging pull requests.
- Training or shipping a Transformer, microGPT, or other ML model.
- Claiming complete call graphs for every language.
- Treating co-change history as proof of a dependency.
- Sending source code or repository history to a hosted service.

## Rollout

### Milestone 1 — Deterministic Change Intelligence

- Add the analysis/report model and aggregation logic.
- Expose `analyze_change` through MCP.
- Support base-ref and working-tree analysis.
- Add unit and MCP integration tests for clean trees, changed declarations, multi-symbol changes, base comparisons, unsupported symbols, unresolved relationships, and caps.
- Update README and usage documentation with precise language coverage.

### Milestone 2 — CLI and CI integration

- Add a CLI command only after the MCP report contract is stable.
- Add optional CI output (for example, JSON artifact or PR comment) only after the local report is validated.
- Never make CI failure decisions from uncalibrated risk heuristics.

### Milestone 3 — Codive Learn

- Collect opt-in/local change episodes and test outcomes.
- Establish temporal train/validation/test splits and simple statistical baselines.
- Compare candidate models against the deterministic baseline.
- Ship predictions only when measured precision/recall and calibration justify them; label predictions separately from graph facts.

## Acceptance criteria

- One MCP call produces a complete, bounded, machine-readable change-impact report for a supported repository.
- Base comparisons use merge-base semantics and include working-tree changes.
- Same-named symbols in different files are analyzed independently where the graph can resolve them.
- Aggregated files and tests are deduplicated deterministically.
- Every missing or partial result has an explicit reason.
- Existing `get_git_changes` and `blast_radius` behavior remains unchanged.
- Tests cover both successful and partial-analysis cases.
- No claim of test execution, complete language coverage, or calibrated prediction is made.
