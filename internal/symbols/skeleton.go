// Package symbols provides source code symbol extraction and skeleton generation.
package symbols

import (
	"bytes"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/recscse/codive/internal/db"
)

// CountLines returns the number of lines in content the way editors and
// `wc -l` count them: a final newline ends the last line instead of starting
// an empty one.
func CountLines(content []byte) int {
	if len(content) == 0 {
		return 0
	}
	n := bytes.Count(content, []byte{'\n'})
	if content[len(content)-1] != '\n' {
		n++
	}
	return n
}

// GenerateSkeleton returns a token-efficient structural outline of a source file.
// It collapses function bodies to line-range markers so an AI agent can read the
// full API surface of a file in ~5% of the tokens needed to read the full file.
//
// Output format (Java example):
//
//	// File: src/main/java/...EventBridgeOperations.java (Total: 420 lines, Language: Java)
//	package com.arisglobal.scheduler.service;
//	@Service @Slf4j
//	public class EventBridgeOperations implements IEventBridgeOperations {
//	    // L45–L90: Constructor & bean initialization
//	    public EventBridgeOperations(EventBridgeClient client) { ... }
//	    // L95–L130: Rule creation & scheduling
//	    public PutRuleResponse createRule(CreateRuleRequest req) { ... }
//	}
func GenerateSkeleton(relPath string, language string, content []byte, syms []db.SymbolRecord) string {
	if len(syms) == 0 {
		var err error
		syms, err = ExtractSymbols(relPath, language, content)
		if err != nil || len(syms) == 0 {
			// No AST info — return a line-counted fallback
			return fmt.Sprintf("// File: %s (Total: %d lines, Language: %s)\n// [No AST symbols — file content not available as skeleton]\n",
				filepath.ToSlash(relPath), CountLines(content), language)
		}
	}

	lines := strings.Split(string(content), "\n")
	totalLines := CountLines(content)

	// Sort symbols by line number
	sort.Slice(syms, func(i, j int) bool {
		return syms[i].LineNumber < syms[j].LineNumber
	})

	// Each symbol's [start, end]: start includes its doc comment and
	// annotations, end is the line that closes its body. Where the extent
	// can't be found, the body is taken to end before the next symbol.
	extents := Extents(language, content, syms)
	endLines := make([]int, len(syms))
	docStarts := make([]int, len(syms))
	for i := range syms {
		decl := syms[i].LineNumber
		if ext := extents[i]; ext[1] >= decl {
			endLines[i], docStarts[i] = ext[1], ext[0]
			continue
		}
		if i+1 < len(syms) {
			endLines[i] = max(syms[i+1].LineNumber-1, decl)
		} else {
			endLines[i] = totalLines
		}
	}

	var sb strings.Builder

	// ── File header ───────────────────────────────────────────────────────────
	sb.WriteString(fmt.Sprintf("// File: %s (Total: %d lines, Language: %s)\n",
		filepath.ToSlash(relPath), totalLines, language))
	sb.WriteString("\n")

	// ── Package / import header ───────────────────────────────────────────────
	headerLines := extractHeader(lines, language)
	if len(headerLines) > 0 {
		for _, l := range headerLines {
			sb.WriteString(l + "\n")
		}
		sb.WriteString("\n")
	}

	// ── Class / struct declaration wrapper ───────────────────────────────────
	// For OOP files, find the top-level class declaration and wrap output.
	classDecl := findClassDecl(syms)

	if classDecl != nil {
		sb.WriteString(openingSig(classDecl.Signature) + " {\n")
	}

	indent := ""
	if classDecl != nil {
		indent = "    "
	}

	// ── Symbol entries ────────────────────────────────────────────────────────
	declarations := 0
	for i, sym := range syms {
		if sym.Kind != "annotation" && sym.Kind != "dependency" {
			declarations++
		}
		// Skip the class declaration itself — we already rendered it above
		if classDecl != nil && sym.Name == classDecl.Name && sym.Kind == classDecl.Kind && sym.LineNumber == classDecl.LineNumber {
			continue
		}

		start := sym.LineNumber
		end := endLines[i]
		lineRange := fmt.Sprintf("L%d–L%d", start, end)
		if docStarts[i] > 0 && docStarts[i] < start {
			lineRange += fmt.Sprintf(" (doc from L%d)", docStarts[i])
		}

		// Compute a human-readable section label from the symbol
		label := sectionLabel(sym)

		switch sym.Kind {
		case "class", "struct", "interface", "enum", "record", "trait", "type":
			sig := openingSig(sym.Signature)
			sb.WriteString(fmt.Sprintf("%s// %s: %s\n", indent, lineRange, label))
			sb.WriteString(fmt.Sprintf("%s%s\n\n", indent, sig))

		case "function", "method", "impl", "constructor":
			sig := openingSig(sym.Signature)
			sb.WriteString(fmt.Sprintf("%s// %s: %s\n", indent, lineRange, label))
			sb.WriteString(fmt.Sprintf("%s%s { ... }\n\n", indent, sig))

		case "annotation":
			// An annotation written on a declaration is already part of that
			// declaration's signature; show only ones that stand alone.
			if annotatesNext(syms, i) {
				continue
			}
			sig := formatSig(sym.Signature)
			sb.WriteString(fmt.Sprintf("%s%s  // L%d\n", indent, sig, start))

		case "dependency":
			sig := formatSig(sym.Signature)
			sb.WriteString(fmt.Sprintf("%s// [dependency] %s  // L%d\n", indent, sig, start))

		default:
			sig := formatSig(sym.Signature)
			sb.WriteString(fmt.Sprintf("%s// [%s] %s  // L%d\n", indent, sym.Kind, sig, start))
		}
	}

	if classDecl != nil {
		sb.WriteString("}\n")
	}

	sb.WriteString(fmt.Sprintf("\n// (%d declarations indexed)\n", declarations))
	return strings.TrimRight(sb.String(), "\n")
}

// extractHeader returns the first meaningful header lines (package, import, use, #include, from).
func extractHeader(lines []string, language string) []string {
	var header []string
	inImportBlock := false
	blankAfterImport := 0

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if inImportBlock {
				blankAfterImport++
				if blankAfterImport > 2 {
					break
				}
			}
			if len(header) > 0 {
				header = append(header, "")
			}
			continue
		}
		// Stop at annotations and class/function declarations
		if strings.HasPrefix(trimmed, "@") && language == "Java" {
			break
		}
		if isCodeDeclaration(trimmed, language) {
			break
		}
		if strings.HasPrefix(trimmed, "package ") ||
			strings.HasPrefix(trimmed, "import ") ||
			strings.HasPrefix(trimmed, "from ") ||
			strings.HasPrefix(trimmed, "use ") ||
			strings.HasPrefix(trimmed, "#include") ||
			strings.HasPrefix(trimmed, "using ") {
			header = append(header, line)
			inImportBlock = true
			blankAfterImport = 0
		}
	}

	// Trim trailing blanks
	for len(header) > 0 && strings.TrimSpace(header[len(header)-1]) == "" {
		header = header[:len(header)-1]
	}
	return header
}

// isCodeDeclaration returns true if a line looks like a type or function declaration.
func isCodeDeclaration(line, language string) bool {
	_ = language
	for _, kw := range []string{"class ", "interface ", "struct ", "func ", "def ", "pub fn ", "fn ", "public class ", "private class "} {
		if strings.Contains(line, kw) {
			return true
		}
	}
	return false
}

// EnclosingFunctionName finds the nearest function/method declared before the
// given line within fileSymbols (a single file's symbols), i.e. which function
// a caller reference line falls inside. Returns "" if none is found.
func EnclosingFunctionName(fileSymbols []db.SymbolRecord, line int) string {
	var best db.SymbolRecord
	found := false
	for _, s := range fileSymbols {
		if (s.Kind == "function" || s.Kind == "method") && s.LineNumber <= line {
			if !found || s.LineNumber > best.LineNumber {
				best = s
				found = true
			}
		}
	}
	if !found {
		return ""
	}
	return best.Name
}

// IsASTCapableLanguage reports whether ExtractSymbols has a real parser for
// this language (mirrors its switch cases exactly). Anything else always
// falls through to extractGenericSymbols, which returns no symbols, so a
// skeleton for it is always the empty fallback.
func IsASTCapableLanguage(lang string) bool {
	switch lang {
	case "Go", "Python", "TypeScript", "JavaScript", "Java", "C#", "Rust":
		return true
	default:
		return false
	}
}

// findClassDecl finds the primary class/struct/interface declaration in a symbol list.
func findClassDecl(syms []db.SymbolRecord) *db.SymbolRecord {
	for i := range syms {
		k := syms[i].Kind
		if k == "class" || k == "struct" || k == "interface" || k == "record" {
			return &syms[i]
		}
	}
	return nil
}

// sectionLabel returns a human-readable description for a symbol's collapsed section.
func sectionLabel(sym db.SymbolRecord) string {
	name := sym.Name
	is := func(verbs ...string) bool {
		for _, v := range verbs {
			if hasVerbPrefix(name, v) {
				return true
			}
		}
		return false
	}
	// Heuristics for common patterns. They read the name only, so a verb
	// counts only as a whole word: `settle` is not a setter.
	switch {
	case strings.EqualFold(name, "constructor") || strings.HasSuffix(name, "Constructor"):
		return "Constructor & initialization"
	case is("get"):
		return fmt.Sprintf("Getter: %s", name)
	case is("set"):
		return fmt.Sprintf("Setter: %s", name)
	case is("create", "save"):
		return fmt.Sprintf("Create / persist: %s", name)
	case is("delete", "remove"):
		return fmt.Sprintf("Delete / cleanup: %s", name)
	case is("find", "fetch", "query"):
		return fmt.Sprintf("Query / fetch: %s", name)
	case is("update", "modify"):
		return fmt.Sprintf("Update: %s", name)
	case is("handle", "process"):
		return fmt.Sprintf("Handler: %s", name)
	case is("validate", "check"):
		return fmt.Sprintf("Validation: %s", name)
	case is("send", "publish", "emit"):
		return fmt.Sprintf("Event / messaging: %s", name)
	case is("test") || strings.HasSuffix(strings.ToLower(name), "test"):
		return fmt.Sprintf("Test: %s", name)
	default:
		return name
	}
}

// hasVerbPrefix reports whether name starts with verb as a whole word:
// `getName`, `get_name` and `Get` do; `getaway` and `settle` don't.
func hasVerbPrefix(name, verb string) bool {
	if len(name) < len(verb) || !strings.EqualFold(name[:len(verb)], verb) {
		return false
	}
	if len(name) == len(verb) {
		return true
	}
	c := name[len(verb)]
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// openingSig is a declaration's signature without the `{` that opens its
// body, so the skeleton can add its own.
func openingSig(sig string) string {
	sig = formatSig(sig)
	sig = strings.TrimSpace(strings.TrimSuffix(sig, "{"))
	return sig
}

// annotatesNext reports whether the annotation entry syms[i] belongs to the
// next declaration, whose signature already shows it.
func annotatesNext(syms []db.SymbolRecord, i int) bool {
	ann := formatSig(syms[i].Signature)
	for j := i + 1; j < len(syms); j++ {
		switch syms[j].Kind {
		case "annotation":
			continue
		case "dependency":
			return false
		}
		return strings.Contains(formatSig(syms[j].Signature), ann)
	}
	return false
}

// formatSig cleans up a signature for display: removes extra whitespace.
func formatSig(sig string) string {
	sig = strings.TrimSpace(sig)
	// Collapse internal multi-spaces
	for strings.Contains(sig, "  ") {
		sig = strings.ReplaceAll(sig, "  ", " ")
	}
	return sig
}
