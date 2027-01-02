package main

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/recscse/codive/internal/cmd"
	"github.com/recscse/codive/internal/logger"
	"github.com/recscse/codive/internal/ui"
)

// Build metadata injected via -ldflags during build
var (
	Version   = "v1.7.0" // x-release-please-version
	GitCommit = "none"
	BuildDate = "2026-12-02"
)

func printUsage() {
	fmt.Println()
	fmt.Printf("  %s  %s\n\n",
		ui.GreenBold.Sprint("codive"),
		ui.Dim.Sprintf("%s  ·  Local-first context engine for AI coding agents", Version),
	)

	fmt.Printf("  %s\n\n", ui.Dim.Sprint("Usage:  codive <command> [path] [flags]"))

	sections := []struct {
		heading  string
		commands [][]string
	}{
		{
			"Index Management",
			[][]string{
				{"init          ", "[path]  ", "Scan and index a repository from scratch"},
				{"reindex       ", "[path]  ", "Clean wipe and rebuild the index"},
				{"update        ", "[path]  ", "Incrementally sync changed files"},
				{"watch         ", "[path]  ", "Auto-sync changes in real-time"},
			},
		},
		{
			"Code Intelligence",
			[][]string{
				{"symbol        ", "<name>  ", "Find symbol definitions across the repo"},
				{"refs          ", "<name>  ", "Find call sites, imports, and usages"},
				{"search        ", "<query> ", "Fast full-text search across indexed files"},
				{"blast         ", "<name>  ", "Blast radius — PR impact & regression scope"},
				{"pack          ", "<query> ", "Build a token-optimized context pack for LLMs"},
				{"map           ", "[path]  ", "Print a structural repository symbol map"},
				{"diff          ", "[path]  ", "AST-aware summary of uncommitted git changes"},
			},
		},
		{
			"Setup & Configuration",
			[][]string{
				{"setup         ", "[path]  ", "Auto-configure MCP for installed AI agents"},
				{"install-hooks ", "[path]  ", "Install Git post-commit & post-checkout hooks"},
				{"init-rules    ", "[path]  ", "Auto-generate AI architecture rules file"},
			},
		},
		{
			"Diagnostics & Info",
			[][]string{
				{"status        ", "[path]  ", "Display index status and language breakdown"},
				{"doctor        ", "[path]  ", "Diagnose index health and agent configurations"},
				{"stats         ", "[path]  ", "Queries served and measured token counts"},
				{"ranker        ", "[history|reset]", "What intent ranking has learned; learn from git history; forget it"},
				{"bench         ", "[path] [commits] [misses]", "Measure intent search using the repo's own git history"},
				{"decisions     ", "[topic] ", "View recorded architectural decisions"},
				{"clean         ", "[path]  ", "Show index disk usage, or delete one project's index"},
				{"config        ", "[set KEY VALUE]", "Show or change this project's settings"},
				{"logs          ", "[path]  ", "Tail recent log entries"},
			},
		},
		{
			"Runtime",
			[][]string{
				{"web           ", "[path]  ", "Launch interactive architecture network graph"},
				{"serve         ", "[path]  ", "Run the MCP (Model Context Protocol) server"},
				{"daemon        ", "[start|stop|status]", "The shared background process behind `serve`"},
				{"upgrade       ", "        ", "Self-update codive to the latest release"},
				{"version       ", "        ", "Show version and build info"},
				{"about         ", "        ", "Project background, author, and license"},
			},
		},
	}

	for _, sec := range sections {
		fmt.Printf("  %s\n", ui.Dim.Sprint(sec.heading))
		for _, c := range sec.commands {
			fmt.Printf("    %s %s  %s\n",
				ui.Bold.Sprint(c[0]),
				ui.Dim.Sprint(c[1]),
				c[2],
			)
		}
		fmt.Println()
	}

	fmt.Printf("  %s\n", ui.Dim.Sprint("Flags"))
	fmt.Printf("    %s  %s\n", ui.Bold.Sprint("--json     "), "Output results in machine-readable JSON")
	fmt.Printf("    %s  %s\n", ui.Bold.Sprint("--no-color "), "Disable ANSI color output")
	fmt.Printf("    %s  %s\n", ui.Bold.Sprint("--verbose  "), "Stream structured logs to stderr")
	fmt.Printf("    %s  %s\n", ui.Bold.Sprint("--dry-run  "), "setup, init-rules, install-hooks: show changes without writing")
	fmt.Printf("    %s  %s\n", ui.Bold.Sprint("--undo     "), "setup, init-rules, install-hooks: remove what codive added")
	fmt.Printf("    %s  %s\n", ui.Bold.Sprint("--tests    "), "diff: list affected test files and suggested test commands")
	fmt.Println()
	fmt.Printf("  %s\n", ui.Dim.Sprint("Examples"))
	fmt.Printf("    %s\n", ui.Dim.Sprint("codive setup"))
	fmt.Printf("    %s\n", ui.Dim.Sprint("codive init ./my-project"))
	fmt.Printf("    %s\n", ui.Dim.Sprint(`codive search "PaymentProcessor"`))
	fmt.Printf("    %s\n", ui.Dim.Sprint("codive blast GenerateToken"))
	fmt.Printf("    %s\n", ui.Dim.Sprint("codive pack auth"))
	fmt.Println()
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}

	// Filter global flags
	var args []string
	asJSON := false
	asCompact := false
	noColor := false
	verbose := false
	dryRun := false
	undo := false
	showTests := false

	baseRef := ""
	for i := 1; i < len(os.Args); i++ {
		arg := os.Args[i]
		switch {
		case arg == "--base":
			if i+1 >= len(os.Args) {
				ui.Error("--base needs a branch or commit, e.g. --base main")
				os.Exit(1)
			}
			i++
			baseRef = os.Args[i]
			continue
		case strings.HasPrefix(arg, "--base="):
			baseRef = strings.TrimPrefix(arg, "--base=")
			continue
		}
		switch arg {
		case "--dry-run":
			dryRun = true
		case "--undo":
			undo = true
		case "--tests":
			showTests = true
		case "--no-color":
			noColor = true
		case "--json":
			asJSON = true
		case "--compact", "-c":
			asCompact = true
		case "--verbose":
			verbose = true
		default:
			args = append(args, arg)
		}
	}

	if noColor {
		ui.SetNoColor(true)
	}

	if len(args) == 0 {
		printUsage()
		os.Exit(0)
	}

	command := strings.ToLower(args[0])

	// Initialize structured logging
	// serve and daemon choose their own log: a shim has no repository log to
	// write (and must not create a .codive folder wherever a client started
	// it), and the daemon logs for many repositories at once.
	if command != "help" && command != "--help" && command != "-h" && command != "version" && command != "--version" && command != "-v" &&
		command != "serve" && command != "daemon" {
		_ = logger.InitLogger(logDirFor(args), verbose)
		defer logger.Close()
	}

	switch command {
	case "init":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunInit(targetDir); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "init-rules", "rules":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunInitRules(targetDir, dryRun, undo); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "install-hooks", "hooks":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunInstallHooks(targetDir, dryRun, undo); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "decisions":
		topic := ""
		if len(args) >= 2 {
			topic = args[1]
		}
		targetDir := "."
		if len(args) >= 3 {
			targetDir = args[2]
		}
		if err := cmd.RunDecisions(targetDir, topic, asJSON); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "reindex":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunReindex(targetDir); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "doctor":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunDoctor(targetDir, Version); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "diff", "changes":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunChangesWithOptions(targetDir, asJSON, baseRef, showTests); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "update":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunUpdate(targetDir); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "status", "info-status":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunStatus(targetDir, asJSON); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "stats", "savings":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunStats(targetDir, asJSON); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "bench":
		targetDir, commits, show := ".", 300, 0
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if len(args) >= 3 {
			if n, err := strconv.Atoi(args[2]); err == nil && n > 0 {
				commits = n
			}
		}
		if len(args) >= 4 {
			if n, err := strconv.Atoi(args[3]); err == nil && n >= 0 {
				show = n
			}
		}
		if err := cmd.RunBench(targetDir, commits, show, asJSON); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "ranker":
		action, targetDir := "status", "."
		rest := args[1:]
		if len(rest) > 0 && (rest[0] == "status" || rest[0] == "reset" || rest[0] == "history") {
			action, rest = rest[0], rest[1:]
		}
		if len(rest) > 0 {
			targetDir = rest[0]
		}
		if err := cmd.RunRanker(targetDir, action, asJSON); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "blast", "blast-radius":
		if len(args) < 2 {
			ui.Error("usage: codive blast <symbol> [path]")
			os.Exit(1)
		}
		symbol := args[1]
		targetDir := "."
		if len(args) >= 3 {
			targetDir = args[2]
		}
		if err := cmd.RunBlast(targetDir, symbol, asJSON); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "web":
		runWeb(args[1:])

	case "map":
		targetDir := "."
		if len(args) >= 2 {
			if args[1] == "--web" || args[1] == "-web" {
				runWeb(args[2:])
				return
			}
			targetDir = args[1]
		}
		if err := cmd.RunMap(targetDir, asJSON); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "symbol", "find-symbol":
		if len(args) < 2 {
			ui.Error("usage: codive symbol <name> [path]")
			os.Exit(1)
		}
		query := args[1]
		targetDir := "."
		if len(args) >= 3 {
			targetDir = args[2]
		}
		if err := cmd.RunFindSymbol(targetDir, query, asJSON, asCompact); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "refs", "references", "find-references":
		if len(args) < 2 {
			ui.Error("usage: codive refs <symbol> [path]")
			os.Exit(1)
		}
		symbol := args[1]
		targetDir := "."
		if len(args) >= 3 {
			targetDir = args[2]
		}
		if err := cmd.RunRefs(targetDir, symbol, 30, asJSON); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "search":
		if len(args) < 2 {
			ui.Error("usage: codive search <query> [path]")
			os.Exit(1)
		}
		query := args[1]
		targetDir := "."
		if len(args) >= 3 {
			targetDir = args[2]
		}
		if err := cmd.RunSearch(targetDir, query, 20, asJSON); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "pack":
		if len(args) < 2 {
			ui.Error("usage: codive pack <query> [path]")
			os.Exit(1)
		}
		query := args[1]
		targetDir := "."
		if len(args) >= 3 {
			targetDir = args[2]
		}
		if err := cmd.RunPack(targetDir, query); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "watch":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunWatch(targetDir, 0); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "setup":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunSetup(targetDir, dryRun, undo); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "logs":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunLogs(targetDir, 50); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "daemon":
		if err := cmd.RunDaemonCommand(args[1:], Version); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "serve":
		targetDir := "."
		if len(args) >= 2 {
			targetDir = args[1]
		}
		if err := cmd.RunServe(targetDir, Version); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "config":
		if err := cmd.RunConfig(args[1:]); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "clean":
		target, assumeYes := "", false
		for _, a := range args[1:] {
			if a == "--yes" || a == "-y" {
				assumeYes = true
			} else {
				target = a
			}
		}
		if err := cmd.RunClean(target, assumeYes, os.Stdin); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "upgrade", "self-update":
		if err := cmd.RunUpgrade(Version); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "about", "info":
		if err := cmd.RunAbout(Version, BuildDate, GitCommit); err != nil {
			ui.Error(err.Error())
			os.Exit(1)
		}

	case "version", "--version", "-v":
		if asJSON {
			_ = ui.PrintJSON(map[string]string{
				"version":    Version,
				"git_commit": GitCommit,
				"build_date": BuildDate,
				"go_version": runtime.Version(),
				"platform":   fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH),
			})
		} else {
			fmt.Println()
			fmt.Printf("  %s  %s\n", ui.GreenBold.Sprint("codive"), Version)
			fmt.Printf("  %-20s  %s\n", ui.Dim.Sprint("Git Commit"), GitCommit)
			fmt.Printf("  %-20s  %s\n", ui.Dim.Sprint("Build Date"), BuildDate)
			fmt.Printf("  %-20s  %s\n", ui.Dim.Sprint("Go Version"), runtime.Version())
			fmt.Printf("  %-20s  %s/%s\n", ui.Dim.Sprint("Platform"), runtime.GOOS, runtime.GOARCH)
			fmt.Println()
		}

	case "help", "--help", "-h":
		printUsage()

	default:
		fmt.Println()
		fmt.Printf("  %s  unknown command: %s\n\n", ui.Red.Sprint("error:"), command)
		fmt.Printf("  Run %s for available commands.\n\n", ui.Bold.Sprint("codive help"))
		os.Exit(1)
	}
}

// logDirFor picks the workspace directory whose .codive/ folder should hold
// the log file. Positional arguments are only treated as a directory when one
// actually exists on disk: many commands take a symbol or query first (e.g.
// `codive blast GenerateToken`), and blindly using that argument as a path
// used to create a stray ./GenerateToken/.codive/ folder in the caller's cwd.
func logDirFor(args []string) string {
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if info, err := os.Stat(a); err == nil && info.IsDir() {
			return a
		}
	}
	return "."
}

// runWeb launches the explorer from "[path] [--port N]" arguments.
func runWeb(args []string) {
	targetDir, port, err := parseWebArgs(args)
	if err == nil {
		err = cmd.RunMapWeb(targetDir, port)
	}
	if err != nil {
		ui.Error(err.Error())
		os.Exit(1)
	}
}

func parseWebArgs(args []string) (string, int, error) {
	targetDir, portStr := ".", ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--port" || arg == "-port":
			if i+1 == len(args) {
				return "", 0, fmt.Errorf("--port needs a value")
			}
			i++
			portStr = args[i]
		case strings.HasPrefix(arg, "--port="):
			portStr = strings.TrimPrefix(arg, "--port=")
		default:
			targetDir = arg
		}
	}
	port := 0 // 0 means the project's configured port, or the default
	if portStr != "" {
		parsed, err := strconv.Atoi(portStr)
		if err != nil || parsed < 1 || parsed > 65535 {
			return "", 0, fmt.Errorf("invalid port %q: must be 1-65535", portStr)
		}
		port = parsed
	}
	return targetDir, port, nil
}
