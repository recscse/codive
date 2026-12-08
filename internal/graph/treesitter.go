package graph

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/parse"
)

// treeSitterEnv turns on the tree-sitter pass. It is off by default because
// the pass is slower than the line-based indexer (about 50 to 100 files/s).
const treeSitterEnv = "CODIVE_TREESITTER"

func treeSitterEnabled() bool {
	switch strings.ToLower(os.Getenv(treeSitterEnv)) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

// How a call was matched to its target. The confidence of an edge follows
// from this, and the name is stored in the edge's metadata as "resolution".
const (
	ResolutionSameFile = "same-file"
	ResolutionImport   = "import-resolved"
	ResolutionName     = "name-match"
)

const (
	confSameFile      = 0.85
	confImport        = 0.80
	confMethodImport  = 0.60
	confMethodSame    = 0.60
	confUniqueName    = 0.35
	confMethodUnique  = 0.30
	maxParseFileBytes = 1 << 20
)

// family groups languages whose files can call each other, so a Python call
// is never matched to a JavaScript function that happens to share its name.
func family(language string) string {
	switch language {
	case "Python":
		return "py"
	case "JavaScript", "TypeScript":
		return "js"
	}
	return ""
}

var callableKinds = map[string]bool{"function": true, "method": true, "class": true, "constructor": true}

type parsedFile struct {
	path, language string
	res            *parse.Result
}

// analyzeTreeSitter adds CALLS edges for Python, JavaScript and TypeScript.
// Go has its own type-checked analysis and is not touched here.
func analyzeTreeSitter(rootDir string, allFiles map[string]db.FileRecord, allSymbols []db.SymbolRecord, funcsByFile map[string][]fileFunc) []Edge {
	var todo []parsedFile
	fileSet := make(map[string]string) // clean path -> language, for supported files
	for p, rec := range allFiles {
		if family(rec.Language) == "" || !parse.Supported(rec.Language) {
			continue
		}
		clean := filepath.ToSlash(p)
		fileSet[clean] = rec.Language
		todo = append(todo, parsedFile{path: clean, language: rec.Language})
	}
	if len(todo) == 0 {
		return nil
	}

	// Parse in parallel; more than four workers did not help in measurements.
	workers := min(runtime.NumCPU(), 4)
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				f := &todo[i]
				src, err := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(f.path)))
				if err != nil || len(src) > maxParseFileBytes {
					continue
				}
				if res, err := parse.Extract(f.language, f.path, src); err == nil {
					f.res = res
				}
			}
		}()
	}
	for i := range todo {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	// Index callable symbols by file and by name.
	byFile := make(map[string]map[string][]string) // file -> name -> ids
	byName := make(map[string]map[string][]string) // family -> name -> ids
	for _, s := range allSymbols {
		clean := filepath.ToSlash(s.FilePath)
		lang, ok := fileSet[clean]
		if !ok || !callableKinds[strings.ToLower(s.Kind)] {
			continue
		}
		id := symbolID(clean, s.Name, s.LineNumber)
		if byFile[clean] == nil {
			byFile[clean] = make(map[string][]string)
		}
		byFile[clean][s.Name] = append(byFile[clean][s.Name], id)
		fam := family(lang)
		if byName[fam] == nil {
			byName[fam] = make(map[string][]string)
		}
		byName[fam][s.Name] = append(byName[fam][s.Name], id)
	}

	resolver := newImportResolver(fileSet)
	var edges []Edge
	for _, f := range todo {
		if f.res == nil {
			continue
		}
		var imported []string
		for _, imp := range f.res.Imports {
			imported = append(imported, resolver.resolve(f.language, f.path, imp.Module)...)
		}
		for _, call := range f.res.Calls {
			caller := enclosingFunc(funcsByFile[f.path], call.Line)
			if caller == "" {
				continue // module-level code has no function to attribute the call to
			}
			ids, how, conf := resolveCall(call, f.path, imported, byFile, byName[family(f.language)])
			for _, id := range ids {
				edges = append(edges, Edge{
					SourceID:     caller,
					TargetID:     id,
					Kind:         EdgeCalls,
					Evidence:     EvidenceInferred,
					LocationFile: f.path,
					LocationLine: call.Line,
					Confidence:   conf,
					Metadata:     map[string]string{"resolution": how},
				})
			}
		}
	}
	return edges
}

// resolveCall picks the targets for one call from the most trustworthy
// evidence available, and returns nothing rather than guess between several
// same-named functions anywhere in the repository.
func resolveCall(c parse.Call, file string, imported []string, byFile map[string]map[string][]string, byName map[string][]string) (ids []string, how string, conf float64) {
	inImports := func() []string {
		var out []string
		seen := map[string]bool{}
		for _, p := range imported {
			if seen[p] {
				continue
			}
			seen[p] = true
			out = append(out, byFile[p][c.Name]...)
		}
		return out
	}
	sameFile := byFile[file][c.Name]

	if !c.Method {
		if len(sameFile) > 0 {
			return sameFile, ResolutionSameFile, confSameFile
		}
		if ids := inImports(); len(ids) > 0 {
			return ids, ResolutionImport, confImport
		}
	} else {
		// Without the receiver's type, obj.name() can only be matched by name,
		// even inside imported files, so it is never labelled as resolved.
		if ids := inImports(); len(ids) > 0 {
			return ids, ResolutionName, confMethodImport
		}
		if len(sameFile) > 0 {
			return sameFile, ResolutionName, confMethodSame
		}
	}
	if all := byName[c.Name]; len(all) == 1 {
		if c.Method {
			return all, ResolutionName, confMethodUnique
		}
		return all, ResolutionName, confUniqueName
	}
	return nil, "", 0
}

// importResolver maps the module text of an import to indexed files.
type importResolver struct {
	files  map[string]string   // clean path -> language
	byBase map[string][]string // base file name -> paths, for Python source roots
	jsExts []string
}

func newImportResolver(files map[string]string) *importResolver {
	r := &importResolver{files: files, byBase: make(map[string][]string), jsExts: []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"}}
	for p, lang := range files {
		if lang == "Python" {
			r.byBase[path.Base(p)] = append(r.byBase[path.Base(p)], p)
		}
	}
	return r
}

func (r *importResolver) has(p, language string) bool {
	l, ok := r.files[p]
	return ok && family(l) == family(language)
}

func (r *importResolver) resolve(language, from, module string) []string {
	switch family(language) {
	case "py":
		return r.resolvePython(from, module)
	case "js":
		return r.resolveJS(language, from, module)
	}
	return nil
}

func (r *importResolver) resolvePython(from, module string) []string {
	dots := len(module) - len(strings.TrimLeft(module, "."))
	rest := strings.ReplaceAll(strings.TrimLeft(module, "."), ".", "/")
	var out []string
	add := func(p string) {
		if r.has(p, "Python") {
			out = append(out, p)
		}
	}
	if dots > 0 {
		base := path.Dir(from)
		for i := 1; i < dots; i++ {
			base = path.Dir(base)
		}
		if rest == "" {
			add(path.Join(base, "__init__.py"))
		} else {
			add(path.Join(base, rest+".py"))
			add(path.Join(base, rest, "__init__.py"))
		}
		return out
	}
	if rest == "" {
		return nil
	}
	// Absolute import: try the repository root, then any source root (src/, lib/ ...).
	add(rest + ".py")
	add(rest + "/__init__.py")
	if len(out) > 0 {
		return out
	}
	for _, name := range []string{path.Base(rest) + ".py", "__init__.py"} {
		for _, p := range r.byBase[name] {
			if strings.HasSuffix(p, "/"+rest+".py") || strings.HasSuffix(p, "/"+rest+"/__init__.py") {
				out = append(out, p)
			}
		}
	}
	return out
}

func (r *importResolver) resolveJS(language, from, module string) []string {
	if !strings.HasPrefix(module, ".") {
		return nil // a package from node_modules, or an alias this resolver doesn't know
	}
	joined := path.Clean(path.Join(path.Dir(from), module))
	var out []string
	add := func(p string) {
		if r.has(p, language) {
			out = append(out, p)
		}
	}
	add(joined)
	// TypeScript imports "./x.js" for a file that is really x.ts.
	if ext := path.Ext(joined); ext == ".js" || ext == ".jsx" || ext == ".mjs" || ext == ".cjs" {
		stem := strings.TrimSuffix(joined, ext)
		add(stem + ".ts")
		add(stem + ".tsx")
	}
	for _, ext := range r.jsExts {
		add(joined + ext)
	}
	if len(out) == 0 {
		for _, ext := range r.jsExts {
			add(joined + "/index" + ext)
		}
	}
	return out
}
