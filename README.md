# codive

**A local code index for AI coding agents.** Instead of reading whole files, your agent asks codive for a file's outline, one definition, the callers of a method, or the tests to run, and gets just that. It runs on your machine, stores everything in a SQLite file inside your repository, and works with any client that speaks MCP: Claude Code, Cursor, VS Code, Windsurf, Gemini CLI, Antigravity, Cline, Codex CLI and others.

[![CI](https://github.com/recscse/codive/actions/workflows/ci.yml/badge.svg)](https://github.com/recscse/codive/actions)
[![Release](https://img.shields.io/github/v/release/recscse/codive?style=flat-square)](https://github.com/recscse/codive/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/recscse/codive)](https://goreportcard.com/report/github.com/recscse/codive)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg?style=flat-square)](LICENSE)

## What it looks like

![codive demo: blast radius, execution flow, and MCP setup on a Spring Boot service](assets/codive-demo.gif)

Watch the [HD MP4 demo (`assets/codive-demo.mp4`)](assets/codive-demo.mp4) — real, unedited output on [`springshop`](internal/graph/testdata/springshop) and `codive setup --dry-run`.

Before changing `OrderServiceImpl.placeOrder` in a Spring Boot service, the agent asks what the change can break:

```text
$ codive blast OrderServiceImpl.placeOrder
Blast radius for 'placeOrder': 1 definition(s)

src/main/java/com/acme/shop/order/OrderServiceImpl.java:28  OrderServiceImpl.placeOrder(Long customerId, List<OrderItem> items): Order
  Risk: LOW | 1 direct, 1 indirect callers | 2 file(s) | 1 test(s)
  Callers found by: 1 type-resolved, 1 interface-dispatch
  Direct callers:
    OrderController.create (src/main/java/com/acme/shop/order/OrderController.java:24)  - calls OrderService.placeOrder, which this implements
  Indirect callers (2 hops):
    POST /api/orders (src/main/java/com/acme/shop/order/OrderController.java:23)
  Affected entry points:
    POST /api/orders (src/main/java/com/acme/shop/order/OrderController.java:23)
  Tests to run:
    OrderServiceImplTest.placeOrderSavesAndCharges (src/test/java/com/acme/shop/order/OrderServiceImplTest.java:34)  - linked to OrderServiceImpl.placeOrder
```

The controller calls the `OrderService` interface, not the class, and a text search for `OrderServiceImpl` would not have found it. This is unedited output on the small Spring Boot project in [`internal/graph/testdata/springshop`](internal/graph/testdata/springshop); the agent gets the same answer from the `blast_radius` tool.

## Install

```powershell
# Windows (PowerShell)
irm https://recscse.github.io/codive/install.ps1 | iex; codive setup
```
```bash
# macOS / Linux
curl -fsSL https://recscse.github.io/codive/install.sh | bash && codive setup
```

Then restart your AI client. That's all: the first time the client opens a repository, codive indexes it in the background (minutes for a large one; a tool call made meanwhile says so and can be repeated).

Other ways to install:
```cmd
:: Windows (Command Prompt)
curl -fsSL https://recscse.github.io/codive/install.cmd -o install.cmd && install.cmd && del install.cmd
```
```bash
go install github.com/recscse/codive@latest
```

`codive setup` registers codive with every AI client it finds on your machine and adds a short "how to use codive" section to your agent instruction files. Details are under [What setup changes](#what-setup-changes). To check that everything works:

```bash
codive doctor          # index, client registration, daemon, recent sync failures
codive daemon status   # the shared background process and the repositories it has open
```

To upgrade, run `codive upgrade`. The shared background process is replaced by the next client that connects; sessions started before the upgrade keep their small forwarding process until they are restarted.

## What your agent can ask

| Task | Tool | What comes back |
| :--- | :--- | :--- |
| Understand a file | `get_file_skeleton` | Declarations with their line ranges, bodies replaced by `{ ... }` |
| Read one definition | `read_symbol` | One function or method with its doc comment, not the whole file |
| Read part of a file | `read_file_context` | Up to 1,000 lines plus the file's outline |
| Find a declaration | `find_symbol` | File, line, kind and signature; a miss says what was searched |
| Find files | `find_files` | Indexed paths matching a name or glob |
| Search text | `search_code` | Every matching line with its line number, grouped by file |
| Who calls this? | `find_callers`, `find_references` | Call sites and usages by name, marked with how each call was resolved where a call graph exists |
| What does this call? | `find_callees` | Calls made inside a definition |
| What can a change break? | `blast_radius` | Callers, affected endpoints and jobs, and the tests to run |
| Which tests cover this? | `find_tests_for` | Test files by name (`foo_test.go`, `test_foo.py`, `foo.spec.ts`, `FooTest`, `FooTests`, `FooIT`, `Foo*Test`) and, for Java, by what they call or mock; every answer says what was searched |
| Follow a request | `get_execution_flow` | The call path from an endpoint (`GET /api/orders/{id}`) or method, with the evidence for each hop |
| Structure | `get_relationships` | Implementations, subclasses, injected dependencies, endpoints, Spring components, JPA entities, config keys, tests |
| Map the repository | `get_repo_map` | A token-budgeted map of folders, files and symbols; a module summary when the repository is too large to list |
| Work on a feature | `pack_feature_context` | Matching types, functions, skeletons, tests and stored decisions in one reply |
| Review changes | `get_git_changes` | Uncommitted changes mapped to the functions they touch |
| Remember decisions | `save_decision`, `get_decisions` | Notes stored in the index and recalled with matching files |
| Raw graph | `get_codebase_graph` | A bounded snapshot of the code graph |

Every tool takes an optional `workspace_path` for clients that work in several repositories.

## Languages

| Language | How it is read | Symbols | Call graph |
| :--- | :--- | :--- | :--- |
| **Go** | `go/parser` and type checking | ✅ | ✅ type-checked |
| **Java** | Syntax tree (tree-sitter, no JDK needed) plus line patterns | ✅ | ✅ from declared types; Spring Boot and JPA understood ([details](#java-and-spring-boot)) |
| **TypeScript / JavaScript** | Line patterns | ✅ | Opt-in: `CODIVE_TREESITTER=1` |
| **Python** | Line patterns | ✅ | Opt-in: `CODIVE_TREESITTER=1` |
| **C#** | Line patterns | ✅ | ❌ |
| **Rust** | Line patterns | ✅ | ❌ |
| **`pom.xml`, `build.gradle`, `package.json`** | Structured parse | Dependencies | — |

Everything else (C/C++, Kotlin, Ruby, PHP, shell, SQL, YAML, …) is indexed for full-text search only: `search_code` finds it, `find_symbol` and the call tools do not. Without a call graph, `find_callers` matches by name, so an empty answer is not proof that nothing calls the symbol.

Not extracted today: C# properties, structs and namespaces, Rust macros, Python docstrings as symbols.

## Measured output size

Output size of one command against its usual alternative, measured on this repository in a single run (tokens estimated as characters / 4). Method and raw results: [the benchmark report](docs/BENCHMARK_REPORT.md).

| Task | Usual tool | codive | Change |
| :--- | :--- | :--- | :--- |
| Uncommitted changes (38 files) | `git diff`: 36,661 tokens | 1,906 tokens | 94.8% smaller |
| Outline of a 2,088-line file | full file: 16,956 tokens | 755 tokens | 95.5% smaller |
| Full-text search | `git grep`: 1,715 tokens | 974 tokens | 43.2% smaller |
| Find a function definition | `git grep -n`: 102 tokens | 101 tokens | about the same |
| Cross-file references | `git grep -n`: 370 tokens | 521 tokens | 40.8% **larger** |

These compare the size of one command's output. They do **not** show that an agent finishes tasks in fewer turns, tokens or minutes: that measurement ([`scripts/agentbench`](scripts/agentbench/README.md)) exists but has not been run yet, so no such claim is made. Scale figures for large repositories are likewise not claimed until [the scale benchmark](docs/SCALE_BENCHMARKS.md) has been run.

## Java and Spring Boot

Java files are parsed with tree-sitter (pure Go, no JDK needed). Type names are resolved the way `javac` scopes them: nested types, single-type imports, the file's package, on-demand imports, then `java.lang`. Jars are not read, so a type from a dependency is known only by its imported name and is never matched to a same-named class in your code. Set `CODIVE_JAVA_AST=0` to turn the pass off.

| Capability | Status | How |
| :--- | :--- | :--- |
| Packages, imports, types, fields, methods, constructors, source ranges | ✅ | Syntax tree |
| Inheritance and interface implementation, method overrides | ✅ | Resolved through imports and packages |
| Method calls | ✅ where the receiver's declared type is known | Fields, parameters, locals, `var` initialisers, `this`/`super`, static imports, return types of resolved calls |
| Calls through an interface | ✅ with confidence | The interface method is resolved; implementations are added as `interface-dispatch` (0.75 if there's one, 0.40 and reported as ambiguous if several; `@Qualifier` and `@Primary` narrow it) |
| Spring stereotypes, constructor/field/Lombok/setter/`@Bean` injection | ✅ | Annotations |
| `@RestController` / `@RequestMapping` endpoints and handlers | ✅ | Annotations, class prefix joined, mappings inherited from interfaces |
| JPA entities, tables, `@OneToMany` & co. | ✅ | Annotations; default table names assume Spring Boot's naming strategy |
| Spring Data repositories, derived queries, `@Query` (JPQL and native) | ✅ | Type arguments, method names, query text |
| `@Value`, `@ConfigurationProperties`, `Environment.getProperty` → keys in `application*.properties/yml` | ✅ | Keys only, never values |
| Spring Security `requestMatchers(...).hasRole(...)` → endpoints | ⚠️ inferred | Path-pattern matching, first rule wins; HTTP-method-specific matchers are not distinguished |
| Tests: `@Test` methods, what they call, MockMvc/TestRestTemplate requests → endpoints, `@WebMvcTest`, `@InjectMocks`, `FooTest` → `Foo` | ✅ / ⚠️ | Calls and annotations are direct; URL and name matching are labelled as inferences. Calls on Mockito mocks are not counted as testing |
| Lambda parameters, generic type inference, reflection, AOP proxies, XML config | ❌ | Reported as unresolved, not guessed |

Every Java edge records how it was established (`type-resolved`, `same-class`, `interface-dispatch`, `framework-inherited`, `derived-query`, `url-match`, `naming`), a confidence, and the source line. Calls that could not be tied to a declaration are listed by `get_execution_flow`, `find_callees` and `blast_radius` instead of being dropped.

## How it runs

- **One index per repository**, in `.codive/index.db` (SQLite in WAL mode). The index is the nearest existing one above the folder the client started in, otherwise the root of the git repository. `.codive/` ignores itself in git.
- **One background process for all your clients.** Each client starts `codive serve`, a small process that forwards to one shared daemon per user (loopback only, guarded by a random token), so every index has exactly one writer. A repository stays open while clients use it and for 5 minutes after; the daemon exits after 10 minutes with no clients. Set `CODIVE_STANDALONE=1` to serve from each client's own process instead.
- **Stays current.** Edits are picked up by a background sync, so a slow sync never blocks a tool call. The code graph is rebuilt in the background after changes; until it is ready, graph tools answer from the previous graph or from text search and say the answer is partial.
- **Answers say what they could not see.** A miss names what was searched; a capped list says more exist.

```bash
codive daemon status   # what is running and which repositories are open
codive daemon stop     # stop it (it starts again with the next client)
```
The daemon logs to `codive/daemon.log` in your user cache folder (`%LOCALAPPDATA%` on Windows).

## Privacy and what is indexed

- **Local only.** The index stays on your machine and codive sends no telemetry. When a tool returns source code to your AI client, the client may send it to its model provider, as it would any file it reads.
- **Respects your ignores.** `.gitignore` is honored, `.codiveignore` adds your own patterns, and these are always skipped: `.git`, `node_modules`, `vendor`, `target`, `build`, `dist`, `bin`, `obj`, `.venv`, `.gradle`, `.mvn`, `.idea`, `.vscode`, `coverage`, `.next`, `.nuxt`, caches, binary files and files over 5 MB.
- **Credentials are never indexed**: `.env` (but not `.env.example`), `*.pem`, `*.key`, `*.p12`, `*.jks`, `*.tfstate`, `id_rsa` and similar. The file-reading tools refuse them too.
- **No accidental giant indexes.** codive refuses to index a filesystem root or your home directory unless `CODIVE_ALLOW_BROAD_ROOT=1` is set.

**Large repositories.** The first index takes minutes, and the index grows with the repository: generated folders and large text or JSON files are the usual cause of a multi-gigabyte index. List them in `.codiveignore` and run `codive reindex`. `codive doctor` warns about an index over 1 GB or a second index nested inside a repository, and `codive clean` shows what each project's index costs.

## What setup changes

| Client | Where codive is registered |
| :--- | :--- |
| Claude Code | `.mcp.json` in the project |
| Cursor | `.cursor/mcp.json` in the project |
| VS Code (Copilot agent mode) | `.vscode/mcp.json` in the project |
| Claude Desktop | `claude_desktop_config.json` |
| Windsurf | `~/.codeium/windsurf/mcp_config.json` |
| Gemini CLI | `~/.gemini/settings.json` |
| Google Antigravity | `~/.gemini/config/mcp_config.json` |
| Cline / Roo Code | their `cline_mcp_settings.json` |
| Codex CLI | `~/.codex/config.toml` |

- Only codive's own entry is edited; your other MCP servers and settings stay as they were. The original file is saved next to it as `*.codive-backup` before the first change. A config file with comments is left alone, and the entry is printed for you to add by hand. Continue is not edited automatically.
- A short "how to use codive" section is added to your agent instruction files (`CLAUDE.md`, `AGENTS.md`, `.cursor/rules/codive.mdc`, …) between `<!-- codive:start -->` and `<!-- codive:end -->` markers. Your own instructions are not touched.
- Inside a git repository, git hooks are installed that re-index in the background after commits, checkouts and merges, plus a `commit-msg` hook that checks Conventional Commit subjects.

```bash
codive setup --dry-run   # show every change without writing
codive setup --undo      # remove only what setup added
```

## Known limits

- **Pattern-based extraction outside Go and Java.** Other languages' symbols are found by line patterns, so unusual formatting can be missed. If `find_symbol` finds nothing for a symbol you know exists, confirm with `grep`.
- **Lookups are by name.** `find_callers` and `find_references` match names, so unrelated symbols that share a name can appear together. Caller accuracy was checked against `gopls` for Go only ([the method](https://recscse.github.io/codive/blog/checking-codive-against-gopls.html)); other languages have not been measured.
- **Java is not compiled.** Call resolution uses declared types, not `javac`: lambda parameters and inferred generic results are left unresolved (and listed), and dispatch among several implementations is reported, not decided. It has been checked against the fixture project above, not measured on large real-world codebases.
- **Agent results are unmeasured.** The figures above compare output size only.

## Roadmap

- **Compiler-grade graphs beyond Go & Java:** measure Java/Spring Boot recall and precision against compiler/LSP ground truth on real repositories, then add type-backed resolution for TypeScript (type checker / LSP or SCIP bridge) and Python (pyright / SCIP) instead of name-only opt-in graphs.
- **End-to-end agent benchmarks:** run [`scripts/agentbench`](scripts/agentbench/README.md) to measure task accuracy, wrong edits avoided, turns, wall-clock time, and cached token cost.
- **Incremental graph updates:** replace generation-gated full graph rebuilds with package-scoped updates for large monorepos.
- **Smaller `index.db`:** schema v11 compacts `graph_edges` with `WITHOUT ROWID`; next is external-content `file_fts` backed by disk reads to eliminate duplicate source text (`file_fts_content`, ~32% of DB size in this repo).

## Command line

The same answers are available from the terminal:

```bash
# Index
codive init [path]           # Build the index
codive update [path]         # Sync changed files
codive reindex [path]        # Rebuild from scratch
codive watch [path]          # Keep syncing as files change

# Ask
codive search "<query>"      # Full-text search
codive symbol <name>         # Find declarations
codive refs <name>           # Find usages
codive blast <name>          # What a change can break
codive pack <feature>        # Context bundle for a feature
codive map [path] [--web]    # Repository map, or an interactive view
codive diff [path]           # Uncommitted changes by function
codive decisions [topic]     # Stored decisions

# Set up
codive setup [path]          # Register with your AI clients
codive install-hooks [path]  # Git hooks only
codive init-rules [path]     # Agent instruction files only
codive config [set KEY VAL]  # Show or change this project's settings

# Check
codive status [path]         # Files, languages, index health
codive doctor [path]         # Index, daemon, git and client configuration
codive stats [path]          # Queries served and measured token counts
codive logs [path]           # Recent log entries
codive clean [path]          # Disk used by indexes, or delete one
codive bench [path]          # Measure intent search on the repo's git history
codive ranker [history|reset] # What intent ranking has learned

# Run
codive web [path] [--port N] # Local code explorer at http://127.0.0.1:7890
codive serve [path]          # MCP server for an AI client
codive daemon [start|stop|status]
codive upgrade               # Update to the latest release
codive version
```

## Uninstall

```bash
codive setup --undo      # remove codive from your AI clients
codive daemon stop       # stop the background process
codive clean             # list every index codive has made
codive clean <path>      # delete one project's index (your code is not touched)
```
Then remove the binary: `rm "$(command -v codive)"` on macOS/Linux, or `Remove-Item "$env:LOCALAPPDATA\codive" -Recurse -Force` in PowerShell on Windows.

## Documentation and contributing

- [Documentation](https://recscse.github.io/codive/docs.html) and [engineering blog](https://recscse.github.io/codive/blog.html)
- [Issues](https://github.com/recscse/codive/issues) for bugs and feature requests
- [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup and the PR process; [SECURITY.md](SECURITY.md) to report a vulnerability privately
- [CHANGELOG.md](CHANGELOG.md) for what shipped in each version

## License

MIT © [Brijesh Yadav](https://github.com/recscse)
