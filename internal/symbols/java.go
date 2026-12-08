package symbols

import (
	"fmt"
	"strings"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/parse"
)

// extractJavaSymbols keeps everything the line patterns find (including the
// Spring annotation entries) and adds the declarations only the syntax tree
// sees, such as interface methods written without modifiers:
//
//	Optional<User> findByEmail(String email);
//
// A file that fails to parse keeps the line-pattern result alone.
func extractJavaSymbols(relPath string, content []byte) ([]db.SymbolRecord, error) {
	syms, err := extractOOPCLikeSymbols(relPath, content)
	if err != nil {
		return syms, err
	}
	f, perr := parse.ExtractJava(content)
	if perr != nil {
		return syms, nil
	}
	have := make(map[string]bool, len(syms))
	for _, s := range syms {
		have[fmt.Sprintf("%s:%d", s.Name, s.LineNumber)] = true
	}
	add := func(s db.SymbolRecord) {
		key := fmt.Sprintf("%s:%d", s.Name, s.LineNumber)
		if have[key] {
			return
		}
		have[key] = true
		syms = append(syms, s)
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
			add(db.SymbolRecord{FilePath: relPath, Name: m.Name, Kind: "method", LineNumber: m.Line, Signature: sig})
		}
	}
	return syms, nil
}
