# 📊 codive Empirical Benchmark & Architecture Report

> **Self-run output-size comparison on one repo. Not an independent evaluation.**  
> **Date:** October 2026 | **Target Environment:** Windows x64, Go 1.27.0 | **Tested On:** `github.com/recscse/codive`  
> **Benchmark Tool:** `scripts/benchmark.go` (Reproducible via `go run scripts/benchmark.go`)

---

## 🏛️ Executive Summary

Modern AI coding agents (Claude Code, Google Antigravity, Cursor, Copilot Agent Mode, Windsurf) spend part of their context window and budget discovering and reading source code. 

This report evaluates **`codive`** against standard developer tools (`git grep`, `cat`/`read_file`, `git diff`) across real repository operations. All data points in this document were measured directly from high-resolution timers and token estimators without simulated or hardcoded values.

### Key Takeaways
- **Limits of this benchmark:** it measures one repo (codive), estimates tokens as characters / 4, and compares CLI output size. It does not measure whether an agent finishes real tasks with fewer tokens.
- **Aggregate:** 92.4% smaller output across these five cases (55,804 tokens down to 4,257). Two large cases dominate this total, and the references case is larger than `git grep`, so do not read it as typical savings.
- **Git Changes / PR Review:** **94.8% token reduction** (36,661 tokens down to 1,906 tokens) by summarizing uncommitted diffs to their enclosing AST functions rather than raw patch text. The diff here is the 38 files of two commits, a large change; a small diff will show a smaller saving.
- **File outline:** **95.5% token reduction** on a 2,088-line file (`internal/mcp/server.go`): 16,956 tokens to 755, by replacing method bodies with line ranges. This measures the outline generator behind `get_file_skeleton`; the MCP tool adds a one-line size footer.
- **Where Grep is Better:** For simple, single-line regex matches, raw `git grep` emits fewer tokens than `codive`'s human-oriented CLI decorative headers (though `codive`'s MCP JSON API eliminates that overhead).

---

## 📈 Empirical Benchmark Matrix

*Measured on a Windows workstation with a warm filesystem cache, by `go run ./scripts`. Each command ran twice (1 warm-up, 1 timed). Raw results: `docs/benchmark_results.json`.*

| Benchmark Scenario | Standard Tool | Standard Cost (Tokens) | `codive` Tool | `codive` Cost (Tokens) | Token Savings (%) | Measured Latency |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **1. Uncommitted Git Changes** | `git diff` | **36,661 tokens** | `codive diff` | **1,906 tokens** | **94.8%** | 3,077 ms |
| **2. File Outline (2,088 lines)** | Full `read_file` | **16,956 tokens** | `get_file_skeleton` | **755 tokens** | **95.5%** | 4.9 ms (in-process) |
| **3. Cross-File Reference Search** | `git grep -n` | 370 tokens | `codive refs` | 521 tokens | -40.8% | 568 ms |
| **4. Full-Text Snippet Search** | `git grep` | 1,715 tokens | `codive search` | 974 tokens | 43.2% | 700 ms |
| **5. Exact Function Definition** | `git grep -n` | 102 tokens | `codive symbol` | 101 tokens | 1.0% | 499 ms |
| **Total Turn Tokens** | — | **55,804 tokens** | — | **4,257 tokens** | **92.4%** | — |

*Single run, one repository, tokens estimated as characters / 4. Latency for the CLI rows includes starting the process; the outline row is the generator's time inside one process.*

---

## 🔬 Honest Breakdown: What the Data Actually Tells Us

### 1. Where `codive` Output Was Much Smaller
* **Large Files & Large Diffs:** Reading whole files to inspect an interface burns tens of thousands of tokens. `get_file_skeleton` was 95.5% smaller in this run.
* **Diffs & PR Summaries:** Raw unified diffs are bloated with context headers (`@@ ... @@`) and line shifts. `codive diff` turns the raw diff of 38 files into a summary of the affected functions (94.8% smaller in this run).
* **Blast Radius & Refactoring Impact:** For Go, `codive blast` provides an upstream caller tree and affected test suites in one call; other languages have no caller data yet. This was not measured against `grep` here.

### 2. The Un-Sugarcoated Truth: Where `codive` is NOT Faster or Smaller
* **Single Line CLI Symbol Output:** In the terminal, `codive symbol` prints a title box, file path and signature (101 tokens) and `git grep -n` prints one matching line (102 tokens here, because this repository has a long definition line), so the two are about the same. For a short definition `git grep -n` is smaller.
* **Cross-file references:** `codive refs` returned more text than `git grep -n` (521 tokens against 370, 40.8% more), because it adds a file header and role label per result.
* **Full-Text Searches:** For a string literal like `"database is locked"`, `codive search` was 43.2% smaller than `git grep` in this run, but it returns excerpts, not every matching line. The MCP tool `search_code` lists every matching line with its line number and is not what this row measures.
* **CLI Startup Overhead:** Spawning `codive.exe` from PowerShell takes ~350–500ms on Windows due to Go runtime initialization. Inside an AI client the server process starts once and stays running, so this cost is paid once per session, not per query.

---

## 🛠️ Multi-Agent Integration Architecture

The following diagram demonstrates how any AI coding agent connects to and utilizes `codive`:

```
               ┌────────────────────────────────────────────────────────┐
               │                   AI Coding Agent                      │
               │      (Claude Code, Antigravity, Cursor, Windsurf)      │
               └──────────────────────────┬─────────────────────────────┘
                                          │
                                          │ JSON-RPC 2.0 (MCP Protocol via stdio)
                                          ▼
               ┌────────────────────────────────────────────────────────┐
               │              `codive serve` MCP Daemon                 │
               │   - Persistent in-memory Go process                    │
               │   - No per-call process startup (query speed not benchmarked here)│
               └──────┬───────────────────┬──────────────────────┬──────┘
                      │                   │                      │
         AST Parsing  │      Full-Text    │     Call Graph       │  Git Context
                      ▼                   ▼                      ▼
               ┌──────────────┐    ┌──────────────┐       ┌──────────────┐
               │ Symbol Index │    │ SQLite FTS5  │       │ Caller/Callee│
               │  (Tree-sitter│    │  (Porter     │       │ References   │
               │   / Go AST)  │    │   Tokenizer) │       │ Table        │
               └──────────────┘    └──────────────┘       └──────────────┘
```

### Agent Turn-by-Turn Protocol
1. **Repository Discovery:** Agent calls `get_repo_map` $\rightarrow$ receives a token-budgeted ASCII tree with symbol signatures.
2. **Feature Research:** Agent calls `pack_feature_context(topic)` $\rightarrow$ receives endpoints, types, and test suites in a single turn.
3. **Targeted Reading:** Agent calls `read_symbol(symbol)` $\rightarrow$ receives the exact function body without reading 5,000 irrelevant lines.
4. **Pre-Commit Verification:** Agent calls `get_git_changes` + `blast_radius` $\rightarrow$ verifies impacted callers before saving edits.

---

## ⚠️ Architectural Gaps & Recommendations for Improvement

Based on deep source-code auditing, here are 5 critical engineering improvements needed in `codive`:

1. **Auto-Index Safety Boundary:**
   - *Issue:* Running `codive init` or `serve` in a home directory (e.g. `C:\Users\username`) attempts to traverse and index millions of files (AppData, caches, temp files), consuming 1GB+ RAM and 1,000+ CPU seconds.
   - *Fix:* Enforce a strict safeguard refusing to index root paths (`C:\`, `/`, `~`, `$HOME`) unless a `.git` root is explicitly detected.
2. **Unified Diff Drill-Down in `get_git_changes`:**
   - *Issue:* Currently, `get_git_changes` only lists the enclosing symbols. If an agent actually needs to see the exact line changes inside that function, it has to run a second command.
   - *Fix:* Add an optional `include_hunks: true` parameter returning only the diff hunks within the enclosing function scope.
3. **Dynamic Language Call Graph Resolution:**
   - *Issue:* Symbols are extracted for many languages, but call edges (callers, flow, blast radius) exist only for Go today. For Java, Python, TypeScript and the rest, caller lists are empty rather than complete, and the explorer says so. Dynamic calls (`getattr()`, `send()`, runtime dispatch) would be missed even once more languages are added.
   - *Fix:* Add call resolution for the most-used languages first (Java next), marking inferred edges as such.
4. **Cache Invalidation & Stale Symbols:**
   - *Issue:* If a developer edits files without running `codive watch` or `install-hooks`, the index slowly drifts out of sync.
   - *Fix:* MCP server should implement file stat / mtime checks before serving `read_symbol` (as partially added in `ensureFreshSymbols`).
5. **Windows Path Normalization in MCP Config:**
   - *Issue:* Auto-config tools sometimes hardcode backslashes or fixed paths into `mcp_config.json`, causing working directory mismatches when switching projects.
   - *Fix:* Ensure `codive setup` registers relative workspace roots or utilizes the MCP `roots/list` protocol dynamically.

---

## 🚀 How to Reproduce These Benchmarks

You can run this benchmark on your own repository with one command:

```bash
# Ensure codive is built or on PATH
go run scripts/benchmark.go
```
The framework outputs the benchmark matrix directly to the terminal and updates `docs/benchmark_results.json`.
