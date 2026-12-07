// Package parse extracts definitions, calls and imports from source files
// with tree-sitter. It is a second, slower pass that adds call resolution to
// languages whose symbols come from the line-based extractors.
//
// A language is added by embedding its grammar and two query files in
// queries/: one marking definitions and calls, one marking imports.
package parse

import (
	"embed"
	"fmt"
	"path"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	javascript "github.com/odvcencio/gotreesitter/grammars/javascript"
	python "github.com/odvcencio/gotreesitter/grammars/python"
	tsx "github.com/odvcencio/gotreesitter/grammars/tsx"
	typescript "github.com/odvcencio/gotreesitter/grammars/typescript"
)

//go:embed queries/*.scm
var queryFS embed.FS

// Def is a declaration found in a file. Line is 1-based.
type Def struct {
	Kind string // "function", "method", "class", "interface"
	Name string
	Line int
}

// Call is a call site. Method is true for calls on a receiver (obj.name()),
// which are weaker evidence than a bare name().
type Call struct {
	Name   string
	Line   int
	Method bool
}

// Import is the module text exactly as written, e.g. "./util" or "pkg.mod".
type Import struct {
	Module string
	Line   int
}

// Result is everything extracted from one file.
type Result struct {
	Defs    []Def
	Calls   []Call
	Imports []Import
}

type grammar struct {
	lang    func() *gts.Language
	tags    string
	imports string
}

var grammars = map[string]grammar{
	"python":     {python.Language, "python_tags.scm", "python_imports.scm"},
	"typescript": {typescript.Language, "typescript_tags.scm", "js_imports.scm"},
	"tsx":        {tsx.Language, "typescript_tags.scm", "js_imports.scm"},
	"javascript": {javascript.Language, "javascript_tags.scm", "js_imports.scm"},
}

// grammarFor maps codive's language name and the file path to a grammar key.
// TSX needs its own grammar even though codive reports it as TypeScript.
func grammarFor(language, relPath string) (string, bool) {
	switch language {
	case "Python":
		return "python", true
	case "JavaScript":
		return "javascript", true
	case "TypeScript":
		if strings.EqualFold(path.Ext(relPath), ".tsx") {
			return "tsx", true
		}
		return "typescript", true
	}
	return "", false
}

// Supported reports whether files of this language can be extracted.
func Supported(language string) bool {
	_, ok := grammarFor(language, "")
	return ok
}

type engine struct {
	tagger  *gts.Tagger
	imports *gts.Query
}

// pools hand each goroutine its own engine, so nothing here relies on the
// tree-sitter objects being safe for concurrent use.
var pools sync.Map // grammar key -> *sync.Pool

func newEngine(key string) (*engine, error) {
	g := grammars[key]
	tagsQ, err := queryFS.ReadFile("queries/" + g.tags)
	if err != nil {
		return nil, err
	}
	impQ, err := queryFS.ReadFile("queries/" + g.imports)
	if err != nil {
		return nil, err
	}
	lang := g.lang()
	tg, err := gts.NewTagger(lang, string(tagsQ))
	if err != nil {
		return nil, fmt.Errorf("%s tags query: %w", key, err)
	}
	iq, err := gts.NewQuery(string(impQ), lang)
	if err != nil {
		return nil, fmt.Errorf("%s imports query: %w", key, err)
	}
	return &engine{tagger: tg, imports: iq}, nil
}

func acquire(key string) (*engine, *sync.Pool, error) {
	v, _ := pools.LoadOrStore(key, &sync.Pool{})
	pool := v.(*sync.Pool)
	if e, ok := pool.Get().(*engine); ok {
		return e, pool, nil
	}
	e, err := newEngine(key)
	return e, pool, err
}

// Extract parses src and returns its definitions, calls and imports. It
// returns an error for an unsupported language or a file that fails to parse.
func Extract(language, relPath string, src []byte) (*Result, error) {
	key, ok := grammarFor(language, relPath)
	if !ok {
		return nil, fmt.Errorf("parse: unsupported language %q", language)
	}
	e, pool, err := acquire(key)
	if err != nil {
		return nil, err
	}
	defer pool.Put(e)

	tags, tree := e.tagger.TagIncremental(src, nil)
	if tree == nil {
		return nil, fmt.Errorf("parse: %s did not produce a tree", relPath)
	}
	defer tree.Release()

	res := &Result{}
	for _, t := range tags {
		line := int(t.NameRange.StartPoint.Row) + 1
		switch {
		case strings.HasPrefix(t.Kind, "definition."):
			res.Defs = append(res.Defs, Def{Kind: strings.TrimPrefix(t.Kind, "definition."), Name: t.Name, Line: line})
		case t.Kind == "reference.call":
			res.Calls = append(res.Calls, Call{Name: t.Name, Line: line})
		case t.Kind == "reference.method_call":
			res.Calls = append(res.Calls, Call{Name: t.Name, Line: line, Method: true})
		}
	}
	for _, m := range e.imports.Execute(tree) {
		for _, c := range m.Captures {
			if c.Name == "module" {
				res.Imports = append(res.Imports, Import{Module: c.Node.Text(src), Line: int(c.Node.StartPoint().Row) + 1})
			}
		}
	}
	return res, nil
}
