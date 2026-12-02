# codive — Local Code Knowledge Graph for AI Coding Agents

> **A local-first codebase context engine for AI coding agents. Codive indexes symbols and source text into SQLite, then exposes focused MCP tools for code navigation and context retrieval. No hosted Codive service, vector database, or telemetry.**

[![CI](https://github.com/recscse/codive/actions/workflows/ci.yml/badge.svg)](https://github.com/recscse/codive/actions)
[![Release](https://img.shields.io/github/v/release/recscse/codive?style=flat-square)](https://github.com/recscse/codive/releases)
[![Downloads](https://img.shields.io/github/downloads/recscse/codive/total?style=flat-square&color=20c20e&label=Downloads)](https://github.com/recscse/codive/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/recscse/codive)](https://goreportcard.com/report/github.com/recscse/codive)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg?style=flat-square)](LICENSE)

---

## 🏛️ Why codive? (Understand Your Code — Don't Grep It)

When AI coding assistants (Claude Code, Cursor, Google Antigravity, VS Code, Windsurf) work on real-world repositories, they face two massive bottlenecks:
1. **Token Exhaustion & Lost-in-the-Middle**: Dumping multi-thousand-line files into the context window uses up the context window on code the agent doesn't need.
2. **Slow, Blind Grep**: Raw regex searches take seconds on large repos and lack cross-file caller awareness, causing agents to break downstream API contracts.
3. **Fuzzy Vector Drift**: Vector embeddings guess approximate semantic similarity rather than deterministic syntactic truth, hallucinating caller connections.

`codive` indexes supported declarations and source text into a local SQLite database (WAL mode), then exposes **18 MCP tools** for symbol lookup, code search, context packing, and repository navigation. Call-graph, caller/callee, execution-flow, and blast-radius analysis currently use the Go type-checked graph; other supported languages provide symbol extraction, not equivalent call-edge coverage.

---

## 📦 Three Tangible Outputs Every Run

Running `codive init` or `codive serve` produces three deterministic local assets:

1. **`.codive/index.db` (Local SQLite WAL Engine)**:
   A local SQLite database storing indexed file text, extracted symbols, search indexes, and Go call-graph data. Codive does not upload the index to a Codive-hosted service.
2. **`codive web` (Local Code Explorer)**:
   An embedded HTTP server at `http://127.0.0.1:7890` with symbol search, a package map, callers and callees, execution flow, blast radius, and a live source view. It works offline; use `--port` to change the port.
3. **18 MCP Tools**:
   Auto-registers seamlessly into Claude Code, Cursor, Antigravity, and VS Code with one command (`codive setup`).

---

## ⚖️ Architectural Matrix: Vector RAG vs. Grep vs. codive

| Capability | Vector RAG (Embeddings) | Raw File Grep | `codive` AST Knowledge Graph |
| :--- | :--- | :--- | :--- |
| **Parsing Precision** | Approximate / Semantic drift | Flat regex strings | **Exact Deterministic AST** |
| **Token Consumption** | Chunks raw text (~4,000 tokens) | Dumps entire files (~8,000 tokens) | **Signatures and line ranges only (via skeletons)** |
| **Cross-File Call Graph** | Approximate | Manual search | **Type-checked Go call graph; other languages have symbol indexing only** |
| **Refactoring Context** | Approximate | Manual search | **Go `blast_radius` + test discovery; verify results before editing** |
| **Agent Memory** | Static context | No memory | **`save_decision` durable SQLite memory** |
| **Runtime & Privacy** | Heavy Python / Cloud API | Local | **Single compiled Go binary, 100% local** |

---

## 🚀 Key Features

- **⚡ Local Queries**: Local SQLite with Write-Ahead Logging (`WAL`), `synchronous = NORMAL`, and `busy_timeout = 10000ms` serves symbol lookups locally.
- **🌊 Streaming Full Rebuilds**: Full indexing parses files through a bounded worker pool and writes each completed file into one SQLite transaction. Existing readers keep seeing the last committed index until the replacement is ready; cancellation or a write failure rolls it back.
- **🦴 Token-Compressed Skeletons (`get_file_skeleton`)**: Replaces function and method bodies with `{ /* L45-L92 */ }` line references, reducing token consumption while preserving structural awareness.
- **📦 1-Shot Feature Bundling (`pack_feature_context`)**: Aggregates route handlers, data models, skeletons, and test suites matching a feature in a single query turn. Powered by **Subword Intent Decomposition** (finds `VerifyCredentials` from `"login"`) and **Karpathy's Attention U-Curve** (interfaces at the top, active tests and functions at the bottom).
- **🗺️ Proportional Architecture Maps (`get_repo_map`)**: Employs two-pass proportional tree budgeting so all modules (including late-alphabet folders like `services/`, `utils/`, `web/`) are guaranteed representation without truncation.
- **🧠 Session Working-Set Deduplication**: In multi-turn chat sessions with AI agents, re-queries for already-delivered files or symbols return compact reference anchors, saving 3,000–8,000 redundant tokens per turn.
- **💣 Go Blast Radius Analysis (`blast_radius`)**: Uses the Go type-checked call graph to trace callers and impacted tests. Other languages do not yet have equivalent call-edge coverage.
- **🔒 Local Index & No Telemetry**: `.codive/index.db` stays on your machine and Codive sends no telemetry. Important: when an MCP tool returns source code, your coding client may send that context to its configured model provider; apply that provider's data controls.
- **🔄 Auto-Configuring Multi-Client Setup (`codive setup`)**: Automatically detects and registers the MCP server in Claude Desktop, Cursor IDE, Google Antigravity, and VS Code.

---

## 📊 Benchmarks & Output-Size Measurements

Output-size measurements on this repo, including the cases where `git grep` wins, are in [the benchmark report](docs/BENCHMARK_REPORT.md). They compare tool output, not agent results on real tasks.

For reproducible 10k/50k/100k-file indexing, incremental-sync, SQLite search-latency, database-size, and Go-heap measurements, see [the large-repository scale benchmark](docs/SCALE_BENCHMARKS.md). No scale figures are claimed until the harness has been run and the environment recorded.

---

## 🌐 Supported Languages & Symbol Extractors

| Language | Extracted Declarations & Symbols |
| :--- | :--- |
| **Go** | Functions, methods, receiver types, structs, interfaces, type aliases, imports |
| **TypeScript / JavaScript** | Functions, async methods, classes, interfaces, type aliases, exports |
| **Python** | Functions, async defs, classes, methods, docstrings, decorators |
| **Java** | Classes, interfaces, methods, annotations, record types, constructors |
| **C#** | Classes, interfaces, methods, properties, structs, namespaces |
| **Rust** | Functions, structs, enums, traits, `impl` blocks, macros |

**Call-graph coverage:** Go currently has type-checked caller/callee and execution-flow analysis. TypeScript/JavaScript, Python, Java, C#, and Rust currently provide symbol extraction and search; do not interpret empty caller results in those languages as proof that no callers exist.

---

## 📥 Installation

### Windows (PowerShell)
```powershell
irm https://recscse.github.io/codive/install.ps1 | iex; codive setup
```

### macOS / Linux (bash/curl)
```bash
curl -fsSL https://recscse.github.io/codive/install.sh | bash && codive setup
```

### Windows (Command Prompt / CMD via curl)
```cmd
curl -fsSL https://recscse.github.io/codive/install.cmd -o install.cmd && install.cmd && del install.cmd
```

### Via Go
```bash
go install github.com/recscse/codive@latest
```

---

## ⚡ Quickstart

### 1. Initialize Index
Navigate to a repository directory and run:
```bash
cd /path/to/project
codive init
```

For safety, `codive init`, `update`, and MCP workspace selection refuse to index a filesystem root or your home directory by default. If you intentionally need to index one of those broad locations, set `CODIVE_ALLOW_BROAD_ROOT=1` for that process.
```text
Indexing Codebase [████████████████████████████] 100% (171/171 files in 0.11s | 1,533 files/s) - Symbols & AST extracted

● codive — Repository Index Initialization
────────────────────────────────────────────────────────────
  Indexed Files:     171 files (708.88 KB)
  AST Symbols:       720 symbols
  Language:          Java
  Database Path:     C:\work\project\.codive\index.db
  Latency:           1.120s
────────────────────────────────────────────────────────────
✔ Repository successfully indexed into local SQLite (WAL mode)!
```

### 2. Auto-Connect AI Assistants
```bash
codive setup
```
`codive setup` registers the MCP server with every AI client it detects on your machine. It doesn't configure clients you don't have installed.

| Client | Where codive is registered |
| :--- | :--- |
| **Claude Code** | `.mcp.json` in the project |
| **Cursor** | `.cursor/mcp.json` in the project |
| **VS Code (Copilot agent mode)** | `.vscode/mcp.json` in the project |
| **Claude Desktop** | `claude_desktop_config.json` |
| **Windsurf** | `~/.codeium/windsurf/mcp_config.json` |
| **Gemini CLI** | `~/.gemini/settings.json` |
| **Google Antigravity** | `~/.gemini/config/mcp_config.json` |
| **Cline / Roo Code** | their `cline_mcp_settings.json` |
| **Codex CLI** | `~/.codex/config.toml` |

It edits only codive's own entry, so your other MCP servers, their `env` settings, and every other setting are left exactly as they were. Before first changing an existing file, it saves the original next to it as `*.codive-backup`. If a config file contains comments, setup leaves it alone and prints the entry for you to add by hand. Continue is not edited automatically.

It also adds a short "how to use codive" section to your agent instruction files (`CLAUDE.md`, `AGENTS.md`, `.cursor/rules/codive.mdc`, …), inside `<!-- codive:start -->` / `<!-- codive:end -->` markers. Your own instructions in those files are not touched.

```bash
codive setup --dry-run   # show what would change, without writing anything
codive setup --undo      # remove everything setup added
```

---

## 🛠️ The 18 MCP Tools

When running as an MCP server (`codive serve`), your AI coding agent has access to:

| Tool | Parameters | Description |
| :--- | :--- | :--- |
| **`pack_feature_context`** | `topic` *(string)*, `workspace_path` *(opt)* | One-shot feature discovery: bundles symbol matches, skeletons, test suites, and stored decisions matching a topic. |
| **`get_file_skeleton`** | `path` *(string)*, `workspace_path` *(opt)* | Returns structural outline with `{ /* L45-L92 */ }` line ranges, leaving out function bodies. |
| **`blast_radius`** | `symbol` *(string)*, `workspace_path` *(opt)* | Uses the Go call graph to trace upstream callers, affected files, and tests. Other languages do not yet have equivalent call-edge coverage. |
| **`find_symbol`** | `query` *(string)*, `workspace_path` *(opt)* | Returns exact declaration file, line number, signature, and symbol kind. |
| **`find_callers`** | `symbol` *(string)*, `limit` *(opt)*, `workspace_path` *(opt)* | Finds callers using the Go type-checked call graph; not complete for other languages. |
| **`find_callees`** | `symbol` *(string)*, `workspace_path` *(opt)* | Finds callees using the Go type-checked call graph; not complete for other languages. |
| **`find_references`** | `symbol` *(string)*, `limit` *(opt)*, `workspace_path` *(opt)* | Finds references and usages across the entire codebase. |
| **`find_tests_for`** | `target` *(string)*, `workspace_path` *(opt)* | Resolves the corresponding unit test suite (`*_test.go`, `test_*.py`, `*.spec.ts`). |
| **`get_repo_map`** | `workspace_path`, `max_depth`, `directory_filter`, `include_symbols`, `token_budget` *(all opt)* | Emits a token-budgeted structural architecture map with declared symbols. |
| **`get_git_changes`** | `workspace_path` *(opt)* | Summarizes uncommitted git diffs mapped to enclosing AST functions. |
| **`search_code`** | `query` *(string; wrap in double quotes for an exact phrase)*, `limit` *(opt)*, `max_lines_per_file` *(opt)*, `workspace_path` *(opt)* | Full-text search across all indexed files. Lists every matching line with its line number, grouped by file. |
| **`read_symbol`** | `symbol` *(string: `Name`, `Type.Method`, or `path:Name`)*, `path` *(opt)*, `limit` *(opt)* | Returns just one definition — doc comment, signature, and full body — instead of the whole file. |
| **`read_file_context`** | `path` *(string)*, `start_line`/`end_line` *(opt)*, `workspace_path` *(opt)* | Reads a file (up to 1,000 lines per call) plus its declared symbol outline, with automatic line-drift verification. |
| **`save_decision`** | `topic` *(string)*, `summary` *(string)*, `workspace_path` *(opt)* | Stores persistent architectural invariants and decisions in SQLite. |
| **`get_decisions`** | `topic` *(opt)*, `workspace_path` *(opt)* | Retrieves architectural memory and past decisions matching a topic. |
| **`find_files`** | `pattern`, `limit` *(opt)*, `workspace_path` *(opt)* | Finds indexed files by path or glob pattern. |
| **`get_codebase_graph`** | `limit` *(opt)*, `workspace_path` *(opt)* | Returns a bounded snapshot of the indexed code graph. |
| **`get_execution_flow`** | `node_id`, `depth` *(opt)*, `workspace_path` *(opt)* | Traces a bounded execution path from a graph node. |

---

## 💻 CLI Command Reference

```bash
# Repository Indexing & Health
codive init [path]           # Initialize repository with parallel workers & live progress bar
codive update [path]         # Incrementally synchronize modified files
codive reindex [path]        # Clean wipe and rebuild index from scratch
codive watch [path]          # Live file watcher auto-syncing changes in real-time

# Code Navigation & Analysis
codive search "<query>"      # Instant full-text search
codive symbol <name>         # Find symbol declarations
codive refs <name>           # Find call sites & usages
codive blast <name>          # Analyze PR blast radius impact
codive pack <feature>        # Output token-optimized context pack for LLMs
codive map [path] [--web]    # Structural hierarchy map or interactive web visualization
codive diff [path]           # AST-aware summary of uncommitted git changes

# Setup & Configuration
codive setup [path]          # Auto-configure MCP for installed AI agents
codive install-hooks [path]  # Install Git post-commit & post-checkout sync hooks
codive init-rules [path]     # Auto-generate AI agent architecture rules files

# Diagnostics & Info
codive status [path]         # Display file counts, language breakdown, and index health
codive doctor [path]         # Verify SQLite schema, git status, and client configurations
codive stats [path]          # Queries served and measured token counts
codive decisions [topic]     # View recorded architectural invariants & decisions
codive logs [path]           # Tail recent log entries

# Runtime
codive web [path] [--port N] # Launch the local code explorer
codive serve [path]          # Run the MCP (Model Context Protocol) server
codive upgrade               # Self-update codive binary to latest release
codive version               # Show version and build info
```

---

## 🔒 Concurrency, Multi-Process Safety & Lock Resilience

`codive` is designed from the ground up for high-concurrency multi-agent environments:
- **Embedded DSN Pragmas**: SQLite connections are created with `_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-64000)`.
- **Zero Database Lock Deadlocks**: A bounded retry loop (5 attempts, 100ms apart) on connection open, backed by a 10s DSN-level `busy_timeout`, absorbs `database is locked (261)` errors during IDE restarts.
- **Smart Monorepo Ignores**: Automatically prunes `.git`, `node_modules`, `target`, `build`, `dist`, `.venv`, `.gradle`, `.mvn`, and `jacoco-aggregator`.

---

## 🗑️ Uninstalling

```bash
# macOS / Linux — remove the binary and (optionally) all local indexes
rm "$(command -v codive)"
find / -maxdepth 6 -type d -name ".codive" -prune -exec rm -rf {} + 2>/dev/null

# Windows (PowerShell) — remove the binary and its user PATH entry
Remove-Item "$env:LOCALAPPDATA\codive" -Recurse -Force
```
`.codive/index.db` is per-repository and never leaves your machine, so deleting a repo's `.codive/` folder (or running `codive reindex`) is enough to reclaim disk space without a full uninstall.

---

## 📚 Documentation, Support & Contributing

- **Full documentation**: [recscse.github.io/codive/docs.html](https://recscse.github.io/codive/docs.html) — installation, complete CLI reference, MCP tool schemas, editor integrations, and architecture internals.
- **Engineering blog**: [recscse.github.io/codive/blog.html](https://recscse.github.io/codive/blog.html) — deep-dives into the AST index, SQLite WAL concurrency, and the MCP tool internals.
- **Bug reports & feature requests**: [GitHub Issues](https://github.com/recscse/codive/issues).
- **Contributing**: see [CONTRIBUTING.md](CONTRIBUTING.md) for the dev setup, how to add a new language AST parser, and the PR process.
- **Security issues**: see [SECURITY.md](SECURITY.md) for how to report a vulnerability privately.
- **Release history**: see [CHANGELOG.md](CHANGELOG.md) for what shipped in each version.

---

## 📄 License

MIT © [Brijesh Yadav](https://github.com/recscse)
