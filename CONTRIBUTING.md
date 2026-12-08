# Contributing to `codive`

Thank you for your interest in contributing to `codive`! We welcome contributions of all kinds: new language AST parsers, MCP tools, bug reports, performance optimizations, and documentation improvements.

---

## 🛠️ Development Setup

### Prerequisites
- **Go 1.27+**: [golang.org/dl](https://golang.org/dl)
- **Git**: [git-scm.com](https://git-scm.com)

### 1. Clone & Build
```bash
# Clone the repository
git clone https://github.com/recscse/codive.git
cd codive

# Download dependencies
go mod download

# Build the local binary
go build -o codive .
```

### 2. Run Tests
Always ensure all tests pass before submitting code:
```bash
# Run unit & integration tests
go test -count=1 -v ./...

# Run Go linter / static analysis
go vet ./...
```

---

## 🧩 Adding a New Language AST Parser

`codive` is designed to be easily extensible to new programming languages:
1. Navigate to `internal/symbols/`.
2. Implement your language symbol extractor (e.g. `ExtractJavaSymbols` or `ExtractCSharpSymbols`).
3. Add the language mapping to `internal/scanner/scanner.go` in `DetectLanguage()`.
4. Add unit test cases in `internal/symbols/symbols_test.go`.

---

## 📦 Adding a New MCP Tool

To expose a new MCP tool to AI agents:
1. Define the tool JSON schema in `internal/mcp/server.go` under `tools/list`.
2. Add the tool execution logic in `executeTool()`.
3. Add integration test coverage in `internal/mcp/server_test.go`.

---

## 🔀 Pull Request Process

1. Create a feature branch from `main`:
   ```bash
   git checkout -b feat/my-amazing-feature
   ```
2. Use Conventional Commit subjects for every commit:
   ```bash
   git commit -m "feat(symbols): add Kotlin symbol extractor"
   ```
3. Open a pull request with a Conventional Commit title, for example:
   `feat(symbols): add Kotlin symbol extractor`.
4. Git hooks installed by `codive setup` validate local commit messages. GitHub Actions independently validates both the PR title and commit subjects, so bypassing a local hook does not bypass repository policy.
5. Before requesting review, run the documented tests, build and lint checks; include the commands and actual results in the PR description.

Supported types include `feat`, `fix`, `perf`, `refactor`, `revert`, `docs`, `build`, `ci`, `test`, and `chore`. Add `!` after the type or scope for a breaking change (for example `feat(api)!: replace the response contract`).

Use a new branch for each change and delete it after the merge. Reusing a merged branch makes the next pull request carry commits that were already reviewed.

---

## 🚀 Releases

Release Please is the single authority for versioning and changelog generation. Do not manually edit `Version` in `main.go`, create release-version headings in `CHANGELOG.md`, or push release tags by hand.

- `feat:` and `feat(scope):` produce a minor release.
- `fix:` and `perf:` produce a patch release.
- A breaking change marked with `!` or a `BREAKING CHANGE:` footer produces a major release.
- `docs:`, `chore:`, `test:`, `ci:`, and `build:` do not trigger a release by default.

After a feature PR is merged to `main`, Release Please opens or updates a release PR with the calculated version and generated changelog. Review and merge that release PR to create the tag and GitHub release. The release workflow then runs cross-platform tests, builds the supported binaries, publishes checksums, and verifies the downloaded artifacts.

Repository setting required for this flow: under **Settings → Actions → General → Workflow permissions**, enable **Allow GitHub Actions to create and approve pull requests**. Keep `main` protected with required CI and release-check status checks.

## 📄 License
By contributing to `codive`, you agree that your contributions will be licensed under the project's [MIT License](LICENSE).
