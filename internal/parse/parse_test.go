package parse

import (
	"errors"
	"reflect"
	"sort"
	"testing"
)

func names(r *Result) (defs, calls, methods, imports []string) {
	for _, d := range r.Defs {
		defs = append(defs, d.Name)
	}
	for _, c := range r.Calls {
		if c.Method {
			methods = append(methods, c.Name)
		} else {
			calls = append(calls, c.Name)
		}
	}
	for _, i := range r.Imports {
		imports = append(imports, i.Module)
	}
	sort.Strings(defs)
	sort.Strings(calls)
	sort.Strings(methods)
	sort.Strings(imports)
	return
}

func TestExtractPython(t *testing.T) {
	src := []byte("import os\nimport a.b as ab\nfrom pkg.util import helper, other\nfrom . import sibling\nfrom ..up.mod import thing\n\n" +
		"class Repo:\n    def save(self):\n        helper(1)\n        self.store.put(2)\n\n" +
		"def main():\n    r = Repo()\n    r.save()\n")
	res, err := Extract("Python", "app/main.py", src)
	if err != nil {
		t.Fatal(err)
	}
	defs, calls, methods, imports := names(res)
	if want := []string{"Repo", "main", "save"}; !reflect.DeepEqual(defs, want) {
		t.Errorf("defs = %v, want %v", defs, want)
	}
	if want := []string{"Repo", "helper"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
	if want := []string{"put", "save"}; !reflect.DeepEqual(methods, want) {
		t.Errorf("method calls = %v, want %v", methods, want)
	}
	// "from . import x" is reported as "." so the caller can look in the package itself.
	if want := []string{".", "..up.mod", "a.b", "os", "pkg.util"}; !reflect.DeepEqual(imports, want) {
		t.Errorf("imports = %v, want %v", imports, want)
	}
	for _, d := range res.Defs {
		if d.Name == "main" && d.Line != 12 {
			t.Errorf("main is on line 12, got %d", d.Line)
		}
	}
}

func TestExtractTypeScriptAndTSX(t *testing.T) {
	src := []byte("import { fmt } from \"./format\";\nimport def from '../lib/thing';\nexport { x } from \"./reexport\";\nconst legacy = require(\"./legacy\");\n\n" +
		"export class Cart {\n  total(): number { return fmt(this.sum()); }\n}\nexport function checkout(c: Cart) { return c.total(); }\n")
	res, err := Extract("TypeScript", "src/cart.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	defs, calls, methods, imports := names(res)
	if want := []string{"Cart", "checkout", "total"}; !reflect.DeepEqual(defs, want) {
		t.Errorf("defs = %v, want %v", defs, want)
	}
	if want := []string{"fmt", "require"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
	if want := []string{"sum", "total"}; !reflect.DeepEqual(methods, want) {
		t.Errorf("method calls = %v, want %v", methods, want)
	}
	if want := []string{"../lib/thing", "./format", "./legacy", "./reexport"}; !reflect.DeepEqual(imports, want) {
		t.Errorf("imports = %v, want %v", imports, want)
	}

	// JSX only parses with the TSX grammar.
	if _, err := Extract("TypeScript", "src/view.tsx", []byte("export const V = () => <div>{render()}</div>;\n")); err != nil {
		t.Errorf("tsx: %v", err)
	}
}

func TestExtractJavaScript(t *testing.T) {
	res, err := Extract("JavaScript", "a.js", []byte("const u = require('./u');\nfunction go() { u.run(); start(); }\n"))
	if err != nil {
		t.Fatal(err)
	}
	defs, calls, methods, imports := names(res)
	if !reflect.DeepEqual(defs, []string{"go"}) || !reflect.DeepEqual(calls, []string{"require", "start"}) ||
		!reflect.DeepEqual(methods, []string{"run"}) || !reflect.DeepEqual(imports, []string{"./u"}) {
		t.Errorf("got defs=%v calls=%v methods=%v imports=%v", defs, calls, methods, imports)
	}
}

func TestExtractUnsupported(t *testing.T) {
	if Supported("Go") || !Supported("Python") {
		t.Error("Supported is wrong")
	}
	if _, err := Extract("Go", "a.go", []byte("package a")); err == nil {
		t.Error("expected an error for an unsupported language")
	}
}

func TestExtractIsSafeConcurrently(t *testing.T) {
	src := []byte("def f():\n    g()\n")
	done := make(chan error, 16)
	for i := 0; i < 16; i++ {
		go func() {
			r, err := Extract("Python", "x.py", src)
			if err == nil && (len(r.Calls) != 1 || r.Calls[0].Name != "g") {
				err = errors.New("unexpected extraction result")
			}
			done <- err
		}()
	}
	for i := 0; i < 16; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
