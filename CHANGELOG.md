# Changelog

All notable changes to `codive` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

---

## [1.7.0](https://github.com/recscse/codive/compare/v1.6.1...v1.7.0) (2027-01-02)


### Features

* **db:** convert file_fts to contentless FTS5 to shrink index.db ([24de0d4](https://github.com/recscse/codive/commit/24de0d4c35f05a9ae507b56d4cfbf60a2bd653e7))
* **db:** convert file_fts to contentless FTS5 to shrink index.db ([320bc9c](https://github.com/recscse/codive/commit/320bc9cacd1a01a1475544b4fc5d1da86ebb27fc))


### Bug Fixes

* **daemon:** fix EOF drain race and add codive diff --tests ([11b9ae6](https://github.com/recscse/codive/commit/11b9ae6813f6d119602bbb8c61f2375257dd5838))
* **daemon:** write EOF response before clearing pending map ([8f22dfa](https://github.com/recscse/codive/commit/8f22dfafe1fb39072b601648f28a96b64f1154cd))
* **mcp:** bound auto-index by the call deadline and share pooled DBs ([5c98ba8](https://github.com/recscse/codive/commit/5c98ba8d163a8da114384b588bec42dfa10cbc81))
* **mcp:** bound auto-index by the call deadline, share pooled DBs, and refuse unverified upgrades ([c2bc70f](https://github.com/recscse/codive/commit/c2bc70f6e5d4320d215a5f6ddad543fe96a61efa))

## [1.6.1](https://github.com/recscse/codive/compare/v1.6.0...v1.6.1) (2026-12-28)


### Bug Fixes

* **core:** compact graph_edges, fix DBPool race, and unblock Windows CI ([9fa7933](https://github.com/recscse/codive/commit/9fa7933531c7d94d89a745e792d75ef7161ebcf3))
* **core:** compact graph_edges, fix DBPool race, unblock Windows CI, and update site ([6aeeeab](https://github.com/recscse/codive/commit/6aeeeabbdac6afee50260cfc7980d365cbf3d6fd))
* **core:** harden path checks, drain daemon EOF, and speed up indexing/graph ([51ad2e3](https://github.com/recscse/codive/commit/51ad2e3775f978b68956569459aa30068093654f))
* **core:** harden path checks, drain daemon EOF, and speed up indexing/graph ([23f526f](https://github.com/recscse/codive/commit/23f526f5c751734e1f8843bf4b50f1b7bdfb200e))

## [1.6.0](https://github.com/recscse/codive/compare/v1.5.0...v1.6.0) (2026-12-22)


### Features

* **agent:** enforce coding workflow and conventional commits ([5f786d2](https://github.com/recscse/codive/commit/5f786d270eab94b39f2fc53cd3d34639281ce392))
* **agent:** guide agents through verified coding and release workflow ([99ddbf3](https://github.com/recscse/codive/commit/99ddbf31aa8dd5e5890f275573bed125e3986a28))
* **ci:** enforce conventional commit subjects in pull requests ([0cace9d](https://github.com/recscse/codive/commit/0cace9d7f74a2a1ac2463b5bbde5afb1016bc589))
* **hooks:** validate conventional commit messages ([7e5205e](https://github.com/recscse/codive/commit/7e5205edecb7b59277efc5d1fc83a449b02133cb))
* **setup:** install commit policy hooks automatically ([12648bf](https://github.com/recscse/codive/commit/12648bfe7fdbefffe75a4c6e4c85955346ddd111))


### Bug Fixes

* **agent:** preserve newlines in generated workflow guidance ([3607d08](https://github.com/recscse/codive/commit/3607d080cabd561d64f075fa339c535b906fa9a1))
* **ci:** correct conventional commit title validation ([b132750](https://github.com/recscse/codive/commit/b132750505d4d9d191365deb2d456e1194f76da4))
* **ci:** correct conventional commit title validation ([95176f2](https://github.com/recscse/codive/commit/95176f25f97922e32a9a59580aadedebbdbc1c97))
* **ci:** validate conventional titles with portable regex ([7dcd7ac](https://github.com/recscse/codive/commit/7dcd7ac0eafcaf8ea3aeb0f2db715520fd568f40))
* correct Java declarations, find Java tests, and stop graph tools timing out ([95dc223](https://github.com/recscse/codive/commit/95dc22356f20d3cd29f07b73239daae0bfdf1c5b))
* **graph:** build the code graph in the background, not inside a tool call ([33ab587](https://github.com/recscse/codive/commit/33ab587780b0ba18b02b61150c762fe7f48eee62))
* **hooks:** run commit validation before existing hook exits ([45a0006](https://github.com/recscse/codive/commit/45a00066649bc3c9a8fb263fd6d33fb7f8e7e262))
* **mcp:** find Java tests, say what was searched, and never hang on the graph ([68eefa4](https://github.com/recscse/codive/commit/68eefa4063139aaed6ce0c0c6b41d6061931d233))
* **setup:** auto-approve read-only relationship query ([1fe52b9](https://github.com/recscse/codive/commit/1fe52b950b82f3b94fc07d1fe0391f4df313d8b3))
* **symbols:** list only real Java declarations in the index and skeleton ([b656173](https://github.com/recscse/codive/commit/b6561739c6bae61c12b327d51f5e6fe5de9fab65))
* **test:** assert preserved hook body after validator insertion ([76f58e5](https://github.com/recscse/codive/commit/76f58e502f5f6c4c0beff17ddb82250e8bde7797))
* **test:** correct commit hook test error assignment ([1791e4b](https://github.com/recscse/codive/commit/1791e4bccac3eff379a13f3b7b41203641e7b9de))
* **test:** match preserved hook newline correctly ([b3fbc25](https://github.com/recscse/codive/commit/b3fbc2502231c05c69f67748fabb50cac63a9236))
* **test:** use real newlines in existing hook fixture ([d1a77c8](https://github.com/recscse/codive/commit/d1a77c8b9a3b2aab988349d17235375c1109f458))
* **test:** validate release-please asset naming contract ([3563ea6](https://github.com/recscse/codive/commit/3563ea6457b14cdd8cc0c692730dc1cea2e92f83))

## [Unreleased]

## [v1.5.0] - 2026-12-08

### Added
- **Java and Spring Boot are understood from the syntax tree, not line patterns.** Java files are parsed with tree-sitter and names are resolved through imports and packages, so the graph now has Java inheritance, overrides, and method calls typed from fields, parameters, locals, `var` initialisers and return types. It also has Spring components and constructor, field, Lombok and `@Bean` injection, `@RestController` endpoints with their handlers, JPA entities, tables and relations, Spring Data repositories with derived, JPQL and native queries, `@Value`/`@ConfigurationProperties` keys found in `application*.properties/yml`, Spring Security path rules matched to endpoints, `@Scheduled` and listener methods, and tests linked by what they call, the URLs they request, `@WebMvcTest` and `@InjectMocks`. Every edge records how it was established and its confidence. A call through an interface with several implementations is reported as ambiguous instead of followed, and a call whose receiver type can't be determined (a lambda parameter, say) is listed as unresolved instead of guessed. `CODIVE_JAVA_AST=0` turns it off.
- **`get_relationships` MCP tool**: implementations, subclasses, supertypes, dependencies, dependents, endpoints, components, entities, configuration keys and tests, each answer with its evidence.
- **`get_execution_flow` takes what you would type**: `GET /api/orders/{id}`, a concrete `GET /api/orders/42`, or `OrderController.getOrder`, besides node IDs, and `format: "text"` gives a readable trace with the evidence for each hop, the related tests and the calls on the path that could not be followed. Flows now include an `unresolved` list.
- **`blast_radius` covers Java** and reports, for any language, the endpoints and scheduled jobs that reach the changed code, callers that call it through an interface it implements, tests linked to those callers (each with the reason), and unresolved call sites that share the method's name. For Java, `Class.method` selects one class.
- `find_callees` answers Java methods from the resolved call graph, and `find_tests_for` lists the tests the graph links to a Java symbol before name matches.

### Fixed
- Java interface methods written without modifiers (`Optional<User> findByEmail(String e);`) were not indexed as symbols, so `find_symbol` missed every Spring Data query method. They are now (symbol extractor version 5; existing indexes re-extract on the next start).

## [v1.4.2] - 2026-12-02

### Added
- Refuse filesystem-root and home-directory indexing by default, with an explicit `CODIVE_ALLOW_BROAD_ROOT=1` override.
- Bound parallel parsing workers and in-flight queues during indexing.
- Stream full rebuild file content and extracted symbols directly into a SQLite replacement transaction; publish only on commit and roll back on cancellation or write failure.
- Verify release archive SHA-256 checksums in Unix and Windows installers.
- Add installer syntax and mirrored-copy checks to CI.
- Document all 18 MCP tools and an evidence-based distribution and validation plan.

### Fixed
- Apply workspace-root validation to init, update, watch, reindex, MCP startup, and MCP workspace selection.
- Prevent reindex from deleting an existing index before rejecting an unsafe broad root.
- Make installers fail clearly when neither a verified release download nor a source build succeeds.
- Include all read-only graph tools in Cline/Roo Code auto-approval while keeping `save_decision` approval-gated.
- Resolve MCP file paths before reading and refuse symlinks whose targets escape the workspace or resolve to credential-like filenames.


## [v1.4.1] - 2026-12-02

### Fixed
- Exclude symlinked files from indexing so links cannot bypass path-based credential exclusions or expose files outside the workspace.
- Add an explicit MCP discovery regression assertion for the existing `read_symbol` tool.

## [v1.4.0] - 2026-11-17

### Added
- **One shared background process for all AI clients.** Every client used to start its own `codive serve`, so a machine with several editors open ran a dozen processes syncing and writing the same index, which caused the "database is locked" failures. `codive serve` is now a thin forwarder: the first one starts a single per-user daemon (detached, loopback only, guarded by a random token), and every client talks to it. The daemon is the only writer of each index, keeps a repository open while clients use it and for 5 minutes after, and exits after 10 minutes with no clients. If a codive upgrade changes the version, the next client replaces the old daemon. If the daemon restarts or crashes, the forwarder reconnects and replays the client's handshake; only requests in flight are answered with an error. Set `CODIVE_STANDALONE=1`, or run where the daemon can't start, to serve from the client's own process as before. New command: `codive daemon [start|stop|status]`.
- **`codive doctor` checks the index for the problems that made large repositories slow or wrong**: a second index nested inside a repository, an index over 1 GB, an index built by an older symbol extractor, recent index sync failures in the logs, `codive serve` processes running without the shared daemon, and a daemon of a different version.

### Fixed
- **One repository, one index.** The index used for a client is now the nearest existing one above the directory it started in, otherwise the root of the git repository, not whatever folder the client happened to start in. Starting from a subfolder no longer builds a second index.
- **The first reply on a new repository no longer waits for indexing.** `initialize` and `tools/list` are answered at once. A tool call that arrives while the first index is being built waits up to 40 seconds and then says the index is still being built, instead of hanging until the client gives up. The automatic first index also used to build the code graph, which took about 30 seconds even for a one-file Go repository; the graph is now built in the background and the graph tools use it once it is ready. Indexing a very large repository for the first time can still take several minutes.
- `codive serve` no longer creates a `.codive` folder in whatever directory the client started it in.

### Changed
- **A `find_symbol` that finds nothing now says what it searched and why a miss can be wrong.** It used to answer "No symbols found", which reads as "the name doesn't exist". It now reports how many files were searched, which languages have symbol extractors and which are searchable as text only, says that a miss isn't proof (declarations are found by pattern, Go excepted), and lists up to five lines where the name appears as text, marking those in languages with no extractor. `read_symbol` carries the same caution.
- **README corrected and extended.** The language table now lists only what each extractor produces (for example, no imports, C# properties or Rust macros), and says which languages use a real parser (Go) and which use line patterns. The tool list now shows all 18 tools, the skeleton format is the real one, and the unmeasured "saves 3,000–8,000 tokens per turn" claim is gone. New sections: how the shared daemon works, what is indexed and what is never indexed, large repositories, known limits, and the measured benchmark table with its caveats. The uninstall instructions no longer suggest `find / … rm -rf`.

## [v1.3.4] - 2026-11-17

### Fixed
- **Functions whose parameter list spans several lines are indexed.** A declaration such as `def run(` followed by its parameters on the next lines was dropped, so `find_symbol` and `read_symbol` answered "not found" for code that exists and the file outline gave its lines to the function above. This affected Python, TypeScript/JavaScript, Java, C# and Rust. Existing indexes are rebuilt once in the background.
- **Java and C# statements are no longer indexed as methods.** `return compute(x)` and `throw new MyError(msg)` were recorded as methods named `compute` and `MyError`.
- **A slow or blocked sync no longer turns tool calls into timeouts.** The index sync ran inside each tool call, on the call's 60-second budget. On a large repository, or when another codive process held the database, the sync used the whole budget, the call failed, and the next call started the same sync again. The sync now runs on its own clock: a call waits up to 5 seconds for it and is otherwise answered from the index as it is. After a failed sync the next attempt waits (2 seconds, doubling to a minute) instead of every query retrying it.
- **Updating one file no longer scans the full-text tables.** Deleting a file's old rows filtered on a column the full-text index can't look up, so every sync read both tables in full while holding the write lock. The rows are now found through an index and deleted by rowid.
- **Only one process rebuilds a shared index.** When several AI clients each run `codive serve` on the same repository, they all used to start the rebuild after an upgrade, each holding every file in memory. A lock file in `.codive` now lets one do it.
- **`.codive` ignores itself in git.** The directory gets its own `.gitignore`, so the index no longer appears as untracked files and can't be committed by accident. Your repository's `.gitignore` is not edited.
- The file outline reported one line too many for files ending in a newline.

### Changed
- **`search_code` lists every matching line with its line number.** It used to show one excerpt per file with no line number, and its count was of files, so three matches in one file read as one. A query in double quotes is now an exact phrase. The heading says when more files match than are shown. New optional argument: `max_lines_per_file`.
- **Token savings are only reported where they are measured.** The footer on `find_symbol`, `find_references`, `find_callers` and `find_files` claimed a saving computed from a fixed number of tokens per result (for example 1,200 per reference). Those footers now state the size of the response only. `get_file_skeleton` compares against the real size of the file. `codive stats` reports queries served and the token counts for partial file reads (outlines and single definitions); the latency, cost and speed-multiplier lines, which came from assumed constants, are gone. `codive stats --json` fields changed to match.
- `find_references` marks the line that declares the symbol with `← definition`, and labels ordinary source files `Source` instead of `Caller / Reference`.
- Docs: removed the unmeasured "10–80× fewer tokens" figure and the description of search operators `search_code` never supported; corrected the tool count (18).

### Added
- **The web explorer has a plain-language repository overview**: the languages and main areas of the repository for someone who doesn't know it yet, served at `/api/explorer/overview`.
- **`codive init` shows when the code graph build starts**, and logs how long indexing and graph building each took.
- **`scripts/agentbench`** runs the same tasks with and without codive on identical checkouts and records success, turns, tokens, cost and time. No results are published yet.

### Upgrading
Running `codive serve` processes keep the old code until they are restarted, so restart your AI clients after installing. The first server to start after the upgrade rebuilds the index once, in the background.

## [v1.3.3] - 2026-11-12

### Fixed
- **`codive upgrade` no longer fails on slower networks or hides why it failed.** A single 10-second timeout covered the whole download, so the 6.5 MB release archive could time out, and every failure was reported as "asset not found" with advice to run `go install`. The version check (15 s) and the download (5 min) now have separate timeouts, transient errors and 5xx responses are retried 3 times, the real cause (for example `HTTP 404` or a timeout) is printed, and the command exits non-zero on failure. The fallback hint now points to the installer (`irm https://recscse.github.io/codive/install.ps1 | iex` or `curl -fsSL https://recscse.github.io/codive/install.sh | sh`) and the releases page, so users no longer need Go installed. If you are on v1.2.0, run the installer once to get this fix.

### Changed
- **Releases are automatic.** Merging to `main` with a new `Version` in `main.go` runs the tests on Linux, macOS and Windows, builds all five platform archives with SHA-256 files, publishes the GitHub release with these notes plus the generated list of merged changes, and then downloads the published archives on each OS to check the checksum and that the binary runs. A version without a changelog section stops the release, and a test catches it on the PR.
- CI now runs on every push, not just on `main`.

### Added
- **`codive bench` measures intent search on the repository's own history.** Each recent commit becomes a question: the subject (minus prefixes such as `fix(mcp):`) is the query, and the definitions the commit changed, if they still exist, are the right answers. Docs, chore, merge and broad-refactor commits are skipped. The report shows how often the right function and the right file rank 1st, in the top 3 and in the top 10, next to a grep-style baseline that ranks files by how often the query's words appear. It logs nothing, so it never feeds the ranker. Measured with the starting weights:
  - go-chi/chi, 306 questions: the right function ranked first 35% of the time and in the top 3 53%. The right file ranked first 51% of the time, against 17% for the grep-style baseline.
  - spf13/cobra, 210 questions: the right function ranked first 17% of the time and in the top 3 37%. The right file ranked first 43% of the time, against 28% for the baseline.
- **`codive ranker history` trains the intent ranker on git history,** so ranking can improve on day one instead of waiting for 20 real uses. Test functions don't count as right answers: commits change a test alongside the code, but an agent asking where something happens wants the code. Without this rule, training made ranking worse. The trained model is kept only if it ranks held-out commits better. Held-out MRR went from 0.57 to 0.66 on chi and from 0.43 to 0.63 on cobra. After training, `codive bench` scores the same commits it learned from; use `CODIVE_LEARNING=off codive bench` to see the starting weights.

## [v1.3.2] - 2026-11-10

### Added
- **`codive config`**: shows, gets, sets and unsets per-project settings stored in `.codive.json` at the repository root, and lists `.codiveignore` exclusions. Settings: `port` for `codive web` (`--port` still overrides it) and `watch_interval` for `codive watch`. The file lives outside `.codive/`, so `codive clean` keeps it and teams can commit it.

### Fixed
- The explorer explains when it can't reach `codive web`, for example after the server stops, instead of showing "Failed to fetch".
- Tests that run `codive init` no longer record their temporary folders in the developer's real project list.

## [v1.3.1] - 2026-11-10

### Added
- **`codive clean`**: lists every indexed project with its index size, and deletes one project's `.codive` folder after confirmation (`-y` skips the prompt). Project code is never touched. Projects are recorded when `codive init` runs, so ones indexed with older versions appear after their next `init`.

### Changed
- **Warning when the Go toolchain is missing**: without Go, standard library types can't be loaded and some callers are missed. `codive init`, `codive blast`, the `blast_radius` MCP tool and the explorer now say so and explain how to fix it.

## [v1.3.0] - 2026-11-10

### Added
- **Type-checked Go code graph**: calls are resolved with the Go type checker instead of matching names. Interface calls link to the repo types that implement the interface, marked as inferred, and functions passed as values are recorded as references.
- **Routes and CLI commands from parsed code**: HTTP routes, including router group prefixes, and CLI subcommands are read from Go source. Database tables are read from SQL strings and linked to the functions using them.
- **`codive web` explorer, rebuilt**: search-first home page, your uncommitted changes and what they affect, callers and callees, execution flow, blast radius with a `go test` command to copy, and a package map. It works offline and handles large repositories.
- **`codive web --port N`**.
- **`get_execution_flow` and `get_codebase_graph` MCP tools**.
- **Accuracy check against gopls**: `benchmarks/accuracy.py` compares codive's Go callers with the official language server.

### Changed
- **`codive blast` and the `blast_radius` MCP tool** use the type-checked graph for Go functions. Other symbols fall back to the previous text search, and the output says which method was used.
- **Website, docs and blog** rebuilt, with unmeasured performance and token-savings figures removed.

### Fixed
- **Installers** downloaded a `v1.0.0` file that doesn't exist, so installing only worked when Go was present. They now fetch the latest release. The PowerShell installer no longer reports success when nothing was installed.
- **Explorer server** rejects requests whose Host header isn't localhost, which blocks DNS rebinding.
- **Go toolchain selection**: codive runs `go` outside the indexed repository with the local toolchain, so a repository's `go.mod` can't choose what is executed. Indexing gitea previously crashed.

### Known limitations
- Calls through standard library interfaces, reflection and some platform-specific files may be missing. Treat blast radius as known callers, not a guarantee.
- Call graphs are Go only.
- Full results need the Go toolchain installed.

## [v1.2.2] - 2026-10-23

### Added
- **Proportional Tree Budgeting (`get_repo_map` / `codive map`)**: Replaced greedy alphabetical directory loops with a two-pass round-robin budget allocator. Guarantees that every top-level package and module (including late-alphabet folders like `services/`, `utils/`, `web/`) is visibly represented within the token budget.
- **Subword Intent Decomposition & Synonym Expansion (`pack_feature_context`)**: Added camelCase/snake_case subword tokenization, character trigram similarity, and domain synonym clustering (`internal/ranker/intent.go`). Queries for conceptual tasks like `login`, `throttle`, or `db` now automatically match relevant codebase symbols (`VerifyCredentials`, `RateLimiter`).
- **Attention U-Curve Layout**: Arranged context in `pack_feature_context` according to Karpathy's Transformer Attention U-Curve (Core Types & Interfaces at the top priming anchor, skeletons in the middle, and implementation functions & test assertions at the bottom recency anchor).
- **Session Working-Set Deduplication**: Added in-memory session tracking (`internal/mcp/session.go`). Within active MCP connections, re-requesting already-delivered file skeletons or symbol bodies emits compact reference anchors, saving 3,000–8,000 redundant tokens per turn (pass `force: true` to bypass).

## [v1.2.1] - 2026-10-23

### Added
- **`find_files` MCP Tool**: Fast pattern/glob/wildcard file finder that queries SQLite `files` in `< 0.3ms` without scanning disk.
- **Global Claude Code MCP Registration**: `codive setup` now automatically detects and configures Claude Code globally via `~/.claude.json`.
- **SHA-256 Release Checksums**: Automated generation and upload of `.sha256` asset digests in GitHub Actions release workflow.

### Performance
- **Batched Database Writes**: Multi-row batch inserts for files, symbols, FTS, and batched deletions in `ApplyIndexChanges`.
- **Memory-Mapped I/O**: Enabled `PRAGMA mmap_size = 268435456` (256MB) and `temp_store = MEMORY` for faster query execution.

## [v1.2.0] - 2026-10-23

### Added
- **Interactive Web Architecture Visualizer (`codive web`)**: Completely revamped local browser architecture graph with 60 FPS $O(N)$ force-directed physics, directory clustering, smooth mouse-wheel zoom & pan, node dragging, live syntax-rendered code snippet inspector with line numbers, and token-optimized Markdown context prompt exporter.
- **SQLite Concurrency & Batch Inserts**: Added memory-mapped I/O (`mmap_size`) and in-memory temporary storage pragmas, along with batching of symbol extraction inserts for faster cold repository indexing.

### Security
- **Local secrets and ignored files were indexed and could be sent to the AI model.** The scanner ignored `.gitignore`, so files such as `.env`, private keys, and gitignored build output were indexed, and `search_code` could return their contents to the agent, and from there to its model provider. codive now follows `.gitignore` (nested files, `.git/info/exclude`, negation, `**`), checked against git's own output. It also never indexes credential-like files (`.env`, `.env.*`, `*.pem`, `*.key`, `id_rsa`, `.npmrc`, `*.tfstate`, …) even when they aren't gitignored. `.env.example` and similar template files are still indexed. The file-reading tools refuse credential files too. Existing indexes drop these files on the next sync.
- **`codive setup` could wipe settings in AI client configs.** It rewrote each client config and dropped anything it didn't recognise, including other MCP servers' `env` blocks (often API keys), remote server URLs and headers, and all of Continue's settings. A config containing comments was replaced entirely. setup now edits only codive's own entry and keeps a one-time `*.codive-backup` of the original. It leaves configs with comments untouched and prints the entry to add by hand.
- **`codive init-rules` overwrote `CLAUDE.md`, `AGENTS.md`, `GEMINI.md`, `.cursorrules` and `.windsurfrules`, and `codive install-hooks` overwrote existing git hooks.** Both now edit only a marked codive block. Hooks follow `core.hooksPath`.
- **`codive upgrade` installed downloads without checking them.** It now verifies the SHA-256 checksum when the release publishes one, and test-runs the new binary before replacing the current one.

### Added
- **`read_symbol` MCP tool** returns exactly one definition (doc comment, signature and full body) instead of the whole file. It accepts `Name`, `Type.Method` or `path:Name`, and suggests close names when nothing matches exactly. On the Go standard library it returned the right definition with 11–86× fewer tokens than reading the file, typically in a few milliseconds.
  - **Go:** where a definition ends comes from Go's own parser, so it's exact.
  - **Python:** the end is found by indentation.
  - **Brace languages (JS/TS, Java, C#, Rust, C/C++, …):** a brace-matching scanner finds the end. It handles strings, raw strings, comments, character literals and Rust lifetimes, braces inside headers (React destructured props, generic constraints), bodyless declarations and Allman-style braces. It agrees with Go's parser on 99.99% of ~105k standard-library declarations, and a test keeps it checked against the parser.
- **`read_symbol` finds code by what it does** when the agent doesn't know the name. Pass `intent` (for example `retry backoff interval payment error`), or a `symbol` containing spaces. Definitions are ranked by the words they share with the intent. The index covers each definition's name split into words (`processPaymentError` → process payment error), its signature and doc comment, and the identifiers and comments in its body, weighted in that order. The best match is shown in full and the next five are listed, and definitions in test files rank below code. When a guessed `symbol` name doesn't exist, an `intent` given in the same call is used instead. On codive's own source, 7 of 10 plain-English questions returned the right function first, in about 2 ms each. Matching is by words, not meaning, so the agent should include identifier words and synonyms it expects the code to use. Existing indexes are rebuilt automatically to add the new search data.
- **Intent ranking learns from use.** When the agent goes on to use one of the results within 15 minutes, codive records that result as useful. Using a result means reading it by name, asking for its callers or tests, reading its lines, or editing its body. After 20 such queries, a small ranking model retrains on that feedback. It weighs the search score, where the query words matched, whether the result is in a test, and how often the definition was useful before. The new model is used only if it ranks held-out queries at least as well as the current one and the starting weights. The model only reorders results that the index found, so it can't invent code or line numbers. Everything stays in `.codive/index.db` and survives index rebuilds. `codive ranker` shows what has been learned, `codive ranker reset` forgets it, and `CODIVE_LEARNING=off` turns logging and learning off.
- **Indexes rebuild automatically when symbol extraction changes.** Each index records which version of the symbol extractor built it. When codive's extractor changes, `serve` rebuilds the index once in the background (queries keep working meanwhile), and `update` and `watch` rebuild before continuing.
- `--dry-run` and `--undo` for `setup`, `init-rules` and `install-hooks`.
- The MCP server supports **roots**: it answers from the workspace the client actually has open, instead of the repository that `setup` was last run in.
- `setup` supports Claude Code (`.mcp.json`), per-project Cursor configs, VS Code's `servers` format, Gemini CLI and Codex CLI, and only configures clients that are installed. `doctor` checks that each detected client really has codive registered.

### Fixed
- Go method signatures were stored without their receiver (`func  Start(...)` instead of `func (s *Server) Start(...)`), so agents couldn't tell same-named methods on different types apart. Existing indexes are rebuilt automatically to pick up the fix.
- A symbol used inside a minified file (one line of hundreds of kilobytes) made `find_references` return the whole line. Reference snippets are now trimmed around the match, and every tool response is size-capped, with a visible marker wherever text was cut.
- `find_references`, `find_callers`, and `blast_radius` could return **nothing at all** for common identifiers on large repositories (e.g. `Fprintf` with ~2,900 references in the Go standard library): the reference scan built an FTS snippet for every candidate file, ran one extra query per candidate, and re-fetched each file's content, so it ran past the tool-call deadline. References are now streamed straight from the full-text index and stop at the requested limit (`find_references` on a 10k-file repo: 1.3s → under 10ms). Measured against `grep -w` on five common symbols: 0 missed, 0 extra.
- Capped results no longer read as complete. `find_references`/`find_callers` say "MORE EXIST" when the limit was hit (previously an agent was told e.g. "Found: 30" for a symbol with thousands of references), `blast_radius` reports "N+" with an explicit lower-bound note, and `find_symbol` returns at most 30 matches (configurable via `limit`) with a "showing N of M" header — a broad query like `New` previously returned ~100,000 tokens in one response.
- `find_references` matched substrings (`Scan` matched `ScanIncremental`, `rescan`), and `find_callers` could miss real callers when a symbol was mostly mentioned in comments or imports. Both now match whole identifiers and filter during the scan.
- Re-running `codive init` kept symbols from deleted files and duplicated any symbol whose line number had moved. `init` now replaces the index atomically.
- `find_tests_for` found test files but never listed the tests inside them.
- Reading a file through the MCP server (e.g. `read_file_context` on `node_modules/.env`) could pull ignored files into the full-text index, and every `find_symbol` match triggered a full re-parse and four table rewrites even for unchanged files. Files are now only re-parsed when already indexed and actually changed.
- `get_git_changes` mishandled paths with spaces or non-ASCII characters (git C-quotes them), collapsed new untracked directories into one unreadable entry, and listed affected symbols in random order.
- Commands that take a symbol name (e.g. `codive blast GenerateToken`) created a stray `./GenerateToken/.codive/` log folder in the current directory.
- A crash between a schema migration and its version bump left the database failing to open with "duplicate column" on every start. Migrations are now transactional.
- A crash mid-sync could leave a file marked as indexed at its new content hash while still holding the previous version's symbols. All index writes for a batch now happen in one transaction.

### Changed
- **Freshness is now guaranteed at query time**: before answering, the MCP server syncs the index if its last sync is more than 2s old, and the background poll adapts to repository size. On a 10k-file repository this cut idle CPU from ~33% of a core to ~3% while new files still become visible within ~1–2s.
- No-op rescans no longer reopen files already known to be binary (0.9s → 0.25s per rescan on a 10k-file repository).
- Every MCP tool call now runs under a 60s deadline, and `get_git_changes` runs a fixed number of git processes (one streamed diff for the whole repo instead of one per changed file), listing at most 500 files and analyzing at most 300 — with any skipped files disclosed in the output.
- `read_file_context` returns at most 1,000 lines per call and accepts `start_line`/`end_line`.
- MCP auto-indexing of an agent-supplied `workspace_path` is limited to the configured workspace or a git repository root.
- The MCP server negotiates the protocol version (`2025-06-18`, `2025-03-26`, `2024-11-05`) and accepts JSON-RPC batches.
- `find_references`/`find_callers` output is grouped by file, using 10–25% fewer tokens than the equivalent `grep -rn` output.
- Indexing (`init`, `update`, `watch`, `serve` auto-sync, MCP auto-index) now shares one implementation instead of four drifted copies.

---

## [v1.1.1] - 2026-09-07

### Fixed
- `codive serve` corrupted the MCP stdio JSON-RPC transport with human-readable progress-bar and summary text on the very first connection to any workspace that hadn't been `codive init`'d yet — exactly the state `codive setup`'s automated onboarding leaves every new user in. Auto-indexing on first connect now runs silently.
- `codive stats` fabricated baseline numbers (12 queries, 32,500 tokens saved, 38.4s latency saved) for a fresh install with no recorded usage, and reported a hardcoded 4.8x/5.2x "speed multiplier" regardless of actual activity. Now computed entirely from real recorded telemetry, and correctly reports all-zeros before any tool has been called.
- `get_git_changes` had a status-parsing bug where trimming the *entire* `git status --porcelain` output (instead of just its trailing newline) ate the leading status-column space off the first changed file only, silently truncating its path (e.g. `tracked.go` reported as `racked.go`).
- `get_git_changes` always reported 0 changed lines and no affected symbols for brand-new (untracked) files, since `git diff` has nothing to compare them against. Its enclosing-symbol lookup also used a fuzzy "search by file path as if it were a symbol name" query that rarely matched anything, even for ordinarily modified/tracked files. Replaced with an exact per-file symbol lookup and a real new-file code path.
- Files whose mtime changed on disk but whose content hash didn't (e.g. a touch, or a checkout resetting timestamps) were never persisted with their refreshed metadata, so they were silently rehashed from scratch on every single scan, forever.

### Changed
- Deduplicated blast-radius and call-relationship helper logic that had drifted into byte-identical copies across the CLI and MCP server, so the two surfaces can no longer silently disagree.

---

## [v1.1.0] - 2026-09-03

### Added
- **Java & C# AST Support**: New symbol extractors for Java (including Spring annotations) and C#, plus `pom.xml` parsing for Maven projects.
- **Dynamic Workspace Routing & Auto-Indexing**: MCP tools now resolve the nearest `.codive/index.db` by walking up from the target path and auto-index on the fly when no index exists yet.
- **LLM-Optimized MCP Output**: Semantic role classification (e.g. "Test Case", "Type Definition") on `find_symbol`/`find_references` results, auto-recall of relevant `save_decision` entries injected into tool responses, and a per-response token-budget footer showing tokens used vs. saved.
- **Production-grade CLI UI redesign** with refreshed docs across README and the docs site.

### Fixed
- Progress bar and connection/tool-update issues in the MCP server.
- Slow initial indexing time on large repositories.
- MCP `initialize` response now reports the actual build-time binary version instead of a hardcoded, drifted string.
- `pack_feature_context` (both the MCP tool and `codive pack`) never returned a real code skeleton for any query — it passed the literal string `"auto"` as the language, which matched no case in the symbol extractor and silently produced an empty skeleton every time. Its file-relevance ranking was also alphabetical rather than relevance-based, letting unrelated docs crowd out the actually relevant source file.
- `find_callers` was a literal alias for `find_references` (identical results, including the symbol's own declaration as a "caller"). It's now a genuinely narrower query that excludes the declaration and requires an actual call expression.
- `pack_feature_context` had no caller/callee relationship data at all; it now includes a "Call Relationships" section for the top matched symbols.
- `find_callees` used a hardcoded 60-line scan window, silently truncating analysis for any function longer than that (common in this codebase itself); it also reported struct/type names from a function's own signature line as false-positive "callees." Both fixed.
- The TypeScript/JavaScript symbol extractor had no detection at all for ES6 class methods (only top-level `function` declarations and arrow-function exports were recognized), and its arrow-function pattern didn't account for an explicit return-type annotation — so class methods and many arrow functions were invisible to every MCP tool. Fixed and verified against a live multi-language test repo.
- `.gemini/rules/codive.md` referenced a nonexistent `puck` MCP tool instead of `codive` (a copy-paste leftover).

### Changed
- Project renamed from `devctx`/`ctxd` to `codive` throughout: Go module path, all agent-rules files, CI config, install scripts, docs, and rebrand assets.
- README, docs site, and blog corrected for accuracy (MCP tool parameter names, Go version requirements, fabricated C/C++ AST-support claim removed) and the blog rebuilt as real standalone pages instead of a JS-modal index with no crawlable URLs.

---

## [v1.0.0] - 2026-08-25 — *Inaugural Official Release*

Welcome to the initial release of **`codive`**, the high-performance local-first AST context engine and Model Context Protocol (MCP) server for AI coding assistants.

### 🌟 Core Highlights
- **14-Tool Model Context Protocol Suite**: Complete JSON-RPC 2.0 stdio server supporting Claude Code, Cursor, Windsurf, Google Antigravity, and VS Code.
- **One-Shot Feature Context Packer (`pack_feature_context` / `codive pack`)**: Bundles related routes, data models, schemas, skeletons, and test suites in 1 single turn (250 tokens vs. 8,000 tokens).
- **Code Skeletonizer (`get_file_skeleton`)**: Strips function bodies into `{ /* L45-L92 */ }` comments, turning 2,000-line files into concise 50-token skeletons.
- **PR Blast Radius Analyzer (`blast_radius` / `codive blast`)**: Answers *"If I change this symbol, what will break?"* by discovering direct callers, affected modules, and exact test suites to execute.
- **Real-Time Token & Money Savings Tracker (`codive stats`)**: Quantifies exact queries served, latency reduced, tokens saved vs. brute-force grep, and cloud dollar savings with embeddable README shields.
- **Interactive Web Architecture Map (`codive map --web` / `codive web`)**: Spins up a local browser UI on `localhost:7890` displaying an interactive radial force network graph connecting Files, Classes, Functions, and Callers.
- **Persistent Agent Memory (`save_decision` & `get_decisions`)**: Durable SQLite store allowing AI agents to record and retrieve architectural invariants.
- **Sub-Millisecond Line-Number Drift Protection**: Automatically detects edited files on-the-fly and micro-reparses in $<2\text{ms}$.
- **Multi-Language AST Parsers**: Deterministic lexical extractors for **Go**, **TypeScript / JavaScript**, **Python**, and **Rust**.
- **SQLite WAL Mode Engine**: Zero-lock concurrent database with symbol-boosted FTS5 full-text search.
- **Universal 1-Command Auto-Configurator (`codive setup`)**: Detects installed AI editors and configures MCP servers with `autoApprove: true`.
- **Git Hook Integration (`codive install-hooks`)**: Automatically synchronizes repository index on commits and branch switches.
