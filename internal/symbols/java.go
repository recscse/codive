package symbols

import (
	"fmt"
	"strings"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/parse"
)

// extractJavaSymbols lists a Java file's declarations: types, methods and
// constructors, plus the Spring annotation entries the line patterns find.
//
// When the file parses cleanly the syntax tree decides which declarations
// exist. A line the patterns took for a method but the tree knows is a call,
// a lambda or a getter chain is dropped, and a declaration only the tree sees
// (an interface method written without modifiers,
//
//	Optional<User> findByEmail(String email);
//
// or one split oddly across lines) is added. Where both agree, the line
// pattern's signature is kept, because it carries the annotations written
// above the declaration (`@Test`, `@Service("name")`).
//
// A file with syntax errors keeps everything either source found: the tree's
// error recovery can skip real declarations, so it isn't trusted to remove
// any.
func extractJavaSymbols(relPath string, content []byte) ([]db.SymbolRecord, error) {
	lineSyms, err := extractOOPCLikeSymbols(relPath, content)
	if err != nil {
		return lineSyms, err
	}
	f, perr := parse.ExtractJava(content)
	if perr != nil {
		return lineSyms, nil
	}

	key := func(name string, line int) string { return fmt.Sprintf("%s:%d", name, line) }
	type decl struct {
		rec  db.SymbolRecord
		seen bool
	}
	declared := make(map[string]*decl)
	var order []string
	add := func(s db.SymbolRecord) {
		k := key(s.Name, s.LineNumber)
		if _, ok := declared[k]; ok {
			return
		}
		declared[k] = &decl{rec: s}
		order = append(order, k)
	}
	for _, t := range f.Types {
		kind := t.Kind
		if kind == "annotation" {
			kind = "interface"
		}
		add(db.SymbolRecord{FilePath: relPath, Name: t.Name, Kind: kind, LineNumber: t.Line, Signature: kind + " " + t.Qualified})
		for _, m := range t.Methods {
			var params []string
			for _, p := range m.Params {
				params = append(params, strings.TrimSpace(p.Type.String()+" "+p.Name))
			}
			sig := m.Name + "(" + strings.Join(params, ", ") + ")"
			if !m.Constructor && m.Return.Name != "" {
				sig = m.Return.String() + " " + sig
			}
			for i := len(m.Annotations) - 1; i >= 0; i-- {
				sig = "@" + m.Annotations[i].Name + " " + sig
			}
			add(db.SymbolRecord{FilePath: relPath, Name: m.Name, Kind: "method", LineNumber: m.Line, Signature: sig})
		}
	}

	var out []db.SymbolRecord
	for _, s := range lineSyms {
		if !isJavaDeclKind(s.Kind) {
			// Annotation and dependency entries aren't declarations.
			out = append(out, s)
			continue
		}
		if d, ok := declared[key(s.Name, s.LineNumber)]; ok {
			// Both agree; the line pattern's signature has the annotations.
			// The tree's kind wins (a record or enum the patterns called a
			// class, a constructor they called a method).
			d.seen = true
			s.Kind = d.rec.Kind
			out = append(out, s)
			continue
		}
		if f.HasErrors {
			out = append(out, s)
		}
		// Otherwise the tree says this line declares nothing: a call
		// statement, a lambda body or an anonymous class member.
	}
	for _, k := range order {
		if d := declared[k]; !d.seen {
			out = append(out, d.rec)
		}
	}
	return out, nil
}

// isJavaDeclKind reports whether a symbol kind names a declaration the Java
// syntax tree also reports.
func isJavaDeclKind(kind string) bool {
	switch kind {
	case "class", "interface", "enum", "record", "method":
		return true
	}
	return false
}
