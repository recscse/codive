# Codive Distribution & Launch Plan

> **Status: internal plan. Do not publish performance claims until the release gates below are met.**

## 1. Product position

Codive is a local-first codebase context engine and MCP server for AI coding agents. It indexes repository files and symbols into a local SQLite database and exposes focused tools for file discovery, symbol lookup, code search, file skeletons, feature context packs, references, tests, Git changes, and impact exploration.

The core promise should be specific:

- Help an agent find relevant code without repeatedly reading whole files.
- Return bounded, structured context through MCP tools.
- Keep the index local in `.codive/index.db`.
- Integrate with existing coding clients rather than replace them.

Do not position Codive as an autonomous coding agent or claim that it always reduces token usage.

## 2. What is implemented today

### MCP tool surface

The server exposes 20 tools:

- Discovery and context: `find_files`, `get_repo_map`, `get_file_skeleton`, `pack_feature_context`, `read_file_context`, `read_symbol`
- Search and relationships: `search_code`, `find_symbol`, `find_references`, `find_callers`, `find_callees`, `find_tests_for`, `blast_radius`, `get_relationships`
- Repository and graph context: `get_git_changes`, `analyze_change`, `get_codebase_graph`, `get_execution_flow`
- Persistent project memory: `save_decision`, `get_decisions`

### Client setup targets

The setup command contains configuration targets for Claude Code, Cursor, VS Code Copilot agent mode, Claude Desktop, Windsurf, Gemini CLI, Google Antigravity, Cline, Roo Code, and Codex CLI. Unit tests cover configuration formats and preservation of existing settings. Treat these as configured targets, not as a claim that every client/version has passed an end-to-end smoke test. Continue to maintain a tested compatibility matrix.

### Binary distribution

The release workflow is configured to build:

| Platform | Architectures |
|---|---|
| Windows | amd64 |
| macOS | amd64, arm64 |
| Linux | amd64, arm64 |

It attaches SHA-256 files and a consolidated checksum list. The public install scripts must verify the matching checksum before extracting a release archive and must fail clearly if neither a verified download nor a source build succeeds.

## 3. Evidence and claims policy

The current benchmark report is a self-run output-size comparison on one repository, on one Windows workstation. It estimates tokens as characters divided by four. It does not measure full AI-agent sessions, model billing, task completion quality, or performance across arbitrary monorepos.

The current report records:
- A large 38-file Git diff case: 36,661 estimated tokens for raw diff versus 1,906 for Codive's summary.
- A 2,088-line file outline: 16,956 estimated tokens for the full file versus 755 for the outline.
- A reference-search case where Codive output was 40.8% larger than `git grep`.

These are useful examples, not universal savings guarantees. Never use the aggregate 92.4% result as a headline without explaining that two large cases dominate it and one reference-search case is worse.

Do not publish claims such as:
- "95% fewer tokens on every task"
- "sub-millisecond indexing"
- "2-second end-to-end agent tasks"
- "works perfectly on every monorepo"
- "complete call graphs for every language"

The current code's call-graph and caller/callee analysis is strongest for Go. Other language parsers provide symbol extraction, but relationship coverage must be described accurately and tested per language.

## 4. Release gates — complete these before public promotion

### Gate A: reliability and security

- [ ] CI passes on Linux, macOS, and Windows.
- [ ] Symlinked files cannot escape the workspace during indexing.
- [ ] Home and filesystem-root indexing is refused by default.
- [ ] Secret-like files and configured ignore rules are excluded.
- [ ] Release archives are checksum-verified by every installer.
- [ ] Install, upgrade, setup, undo, and uninstall/recovery paths are tested on clean machines.
- [ ] MCP `initialize`, `tools/list`, and `tools/call` work with at least one real client on each supported OS.
- [ ] Tool errors are actionable; no MCP protocol output is polluted by CLI logs.

### Gate B: large-repository performance

Build a reproducible benchmark suite with repositories or generated fixtures at several scales (for example 10k, 50k, and 100k indexable files). Record actual values rather than choosing target numbers in advance:

- First index duration and files/second.
- Peak resident memory during scan, parse, graph build, and database commit.
- CPU use and database size.
- No-change rescan duration.
- Incremental update duration for a small edit.
- Search, symbol lookup, reference lookup, repo-map, and context-pack latency.
- Startup time and memory with one MCP client and with several clients sharing the daemon.

A streaming transactional rebuild is now implemented on the active feature branch: files are parsed through a bounded worker pool and written one at a time into a SQLite replacement transaction. The previous committed index remains visible to readers until commit, and cancellation/write errors roll back. This removes the full source-text and all-symbol accumulation from the Go heap; the scanner still retains file metadata for the traversal, and the Go call-graph build has its own memory profile. Benchmark both before calling large-monorepo performance production-ready.

### Gate C: coding-agent task validation

Use a fixed set of real repository tasks: find an implementation, trace a request path, locate tests, explain a change, and identify impacted callers. Run each task with and without Codive in the same client/model/settings. Record:

- Whether the agent found the correct files and definitions.
- Tool calls and retries.
- Input/output tokens from the model provider, where available.
- Wall-clock completion time.
- Whether the resulting code change passed tests.

Publish raw scripts, task prompts, repository revisions, and results. Separate measured facts from estimates.

## 5. Distribution sequence

### Phase 1 — private alpha

Invite 5–10 developers who use different supported coding clients. Give them a short checklist:

1. Install Codive from a release or with `go install`.
2. Run `codive setup` from a repository.
3. Restart the coding client and confirm the Codive tools appear.
4. Ask the agent to find a known function, read its definition, locate its tests, and explain callers.
5. Run `codive status` and report indexing time, memory, and any errors.

Collect feedback through GitHub Issues. Do not add telemetry by default; ask testers to share logs or benchmark outputs explicitly.

### Phase 2 — public beta

Publish a tagged GitHub Release only after the release gates pass. Make the README the single source of truth for installation, supported platforms, client setup, troubleshooting, and current limitations.

Add:
- A 2–3 minute screen recording showing the actual MCP interaction.
- A small sample repository and repeatable demo task.
- A troubleshooting guide for PATH, MCP configuration, indexing, and stale indexes.
- A clear issue template asking for OS, Codive version, client/version, repository scale, and relevant logs.

### Phase 3 — community distribution

Start with one high-signal post per community, not a mass campaign:

1. Hacker News: a technical Show HN post with a short demo, architecture, limitations, and reproducible benchmark.
2. Reddit: separate technical posts for communities where MCP and coding-agent tooling are relevant; disclose that Codive is your project.
3. GitHub: publish a release note and pin the setup/quickstart instructions.
4. MCP directories and curated lists: submit only after the install and client compatibility paths are verified.
5. Social/video: short screen capture showing one real task, the tool calls, and the resulting code navigation.

Ask for concrete feedback ("Which tool gave a wrong or incomplete result?") rather than generic stars or promotion.

## 6. Honest launch copy

Use this only after the public-beta gates pass:

> **Codive is a local-first MCP codebase context engine for AI coding agents.** It indexes repository files and symbols into a local SQLite database and gives agents focused tools for code search, symbol reading, repository maps, feature context, references, and change impact. It works alongside your coding assistant rather than replacing it.
>
> Install it, run `codive setup`, and connect it to your MCP-compatible coding client. We are looking for developers to test it on real repositories and report where indexing, search, or code relationships are incomplete.

Link to the benchmark report with its one-repository and estimated-token limitations stated clearly.

## 7. Success metrics

Track outcomes that indicate the product works:

- Successful fresh installs by OS.
- Successful MCP handshakes and tool discovery by client.
- First-index completion rate and peak memory by repository size.
- No-change and incremental sync performance.
- Tool success/error rate and agent task success.
- Reproducible bug reports fixed per release.

GitHub stars, views, and downloads are useful reach indicators, not proof of product quality.
