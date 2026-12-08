package parse

import (
	"fmt"
	"strings"
	"sync"

	gts "github.com/odvcencio/gotreesitter"
	java "github.com/odvcencio/gotreesitter/grammars/java"
)

// Java extraction walks the syntax tree directly instead of running tag
// queries. The graph needs structure that tags don't carry: the type each
// method belongs to, the declared types of fields, parameters and locals (to
// type the receiver of a call), and the arguments of annotations.
//
// Nothing here resolves a name to a declaration. Type names are returned as
// written, and the graph package resolves them against the imports and the
// other files of the repository.

// JavaFile is everything extracted from one .java file.
type JavaFile struct {
	Package string
	Imports []JavaImport
	Types   []*JavaType
	// HasErrors is true when the parser recovered from a syntax error, so some
	// declarations in the file may be missing or incomplete.
	HasErrors bool
}

// JavaImport is one import declaration. Path is the imported name, without
// ".*" for a wildcard import.
type JavaImport struct {
	Path     string
	Static   bool
	Wildcard bool
	Line     int
}

// JavaAnnotation is an annotation as written. A single unnamed argument is
// stored under "value". String values are unquoted; arrays are joined with
// ","; anything else is the source text.
type JavaAnnotation struct {
	Name string
	Args map[string]string
	Line int
}

// JavaTypeRef is a type as written: Name is "List", "java.util.List" or
// "Map.Entry", without type arguments, which are in Args.
type JavaTypeRef struct {
	Name  string
	Args  []JavaTypeRef
	Array bool
}

// String renders the type as it would appear in source.
func (t JavaTypeRef) String() string {
	if t.Name == "" {
		return ""
	}
	s := t.Name
	if len(t.Args) > 0 {
		parts := make([]string, len(t.Args))
		for i, a := range t.Args {
			parts[i] = a.String()
		}
		s += "<" + strings.Join(parts, ", ") + ">"
	}
	if t.Array {
		s += "[]"
	}
	return s
}

// JavaParam is a method or constructor parameter.
type JavaParam struct {
	Name        string
	Type        JavaTypeRef
	Annotations []JavaAnnotation
}

// JavaField is a field, or a component of a record.
type JavaField struct {
	Name        string
	Type        JavaTypeRef
	Annotations []JavaAnnotation
	Modifiers   []string
	Line        int
	HasInit     bool // declared with an initializer
}

// JavaLocal is a local variable. Type is "var" when the type is inferred, in
// which case Init is the initializer the type can be inferred from.
type JavaLocal struct {
	Name string
	Type JavaTypeRef
	Init *JavaExpr
	Line int
}

// JavaExprKind classifies the receiver of a call.
type JavaExprKind string

const (
	ExprThis  JavaExprKind = "this"
	ExprSuper JavaExprKind = "super"
	ExprName  JavaExprKind = "name"  // a bare identifier: variable, field or type
	ExprField JavaExprKind = "field" // Object.Name
	ExprCall  JavaExprKind = "call"  // the result of another call
	ExprTyped JavaExprKind = "typed" // new T(...) or (T) x: a value of known type
	ExprOther JavaExprKind = "other" // anything else (literals, lambdas, array access ...)
)

// JavaExpr is the part of an expression needed to type a call receiver.
type JavaExpr struct {
	Kind   JavaExprKind
	Name   string
	Object *JavaExpr
	Call   *JavaCall
	Type   JavaTypeRef
	Text   string // short source text, for reporting what couldn't be resolved
}

// JavaCall is a call site inside a method. Kind is "call" for a method
// invocation, "new" for a constructor call and "ref" for a method reference
// (Type::name).
type JavaCall struct {
	Name       string
	Receiver   *JavaExpr // nil for an unqualified call
	Kind       string
	Args       int // -1 for a method reference, which fits any arity
	StringArgs []string // string literal arguments, in order
	Line       int
}

// JavaMethod is a method or a constructor.
type JavaMethod struct {
	Name        string
	Line        int // line of the name
	EndLine     int
	Constructor bool
	Return      JavaTypeRef
	Params      []JavaParam
	Annotations []JavaAnnotation
	Modifiers   []string
	Calls       []JavaCall
	Locals      []JavaLocal
	// HasBody is false for abstract and interface methods.
	HasBody bool
}

// JavaType is a class, interface, enum, record or annotation type. Nested
// types are listed separately, with Qualified naming the nesting
// ("Outer.Inner").
type JavaType struct {
	Kind        string
	Name        string
	Qualified   string
	Line        int
	EndLine     int
	Annotations []JavaAnnotation
	Modifiers   []string
	Extends     []JavaTypeRef
	Implements  []JavaTypeRef
	Fields      []JavaField
	Methods     []JavaMethod
}

// Annotation returns the annotation with this simple name, or nil.
func Annotation(anns []JavaAnnotation, name string) *JavaAnnotation {
	for i := range anns {
		if simpleName(anns[i].Name) == name {
			return &anns[i]
		}
	}
	return nil
}

func simpleName(n string) string {
	if i := strings.LastIndex(n, "."); i >= 0 {
		return n[i+1:]
	}
	return n
}

var (
	javaLangOnce sync.Once
	javaLang     *gts.Language
	javaParsers  sync.Pool // *gts.Parser; one per goroutine at a time
)

func javaLanguage() *gts.Language {
	javaLangOnce.Do(func() { javaLang = java.Language() })
	return javaLang
}

// ExtractJava parses one Java source file.
func ExtractJava(src []byte) (*JavaFile, error) {
	lang := javaLanguage()
	p, _ := javaParsers.Get().(*gts.Parser)
	if p == nil {
		p = gts.NewParser(lang)
	}
	defer javaParsers.Put(p)

	tree, err := p.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("parse java: %w", err)
	}
	if tree == nil || tree.RootNode() == nil {
		return nil, fmt.Errorf("parse java: no tree")
	}
	defer tree.Release()

	w := &javaWalker{src: src, lang: lang}
	root := tree.RootNode()
	out := &JavaFile{HasErrors: root.HasError()}
	for i := 0; i < root.NamedChildCount(); i++ {
		n := root.NamedChild(i)
		switch w.typ(n) {
		case "package_declaration":
			// The package name follows any package annotations.
			for j := 0; j < n.NamedChildCount(); j++ {
				k := n.NamedChild(j)
				if t := w.typ(k); t == "scoped_identifier" || t == "identifier" {
					out.Package = w.text(k)
					break
				}
			}
		case "import_declaration":
			out.Imports = append(out.Imports, w.importDecl(n))
		default:
			if isTypeDecl(w.typ(n)) {
				w.typeDecl(n, "", &out.Types)
			}
		}
	}
	return out, nil
}

type javaWalker struct {
	src  []byte
	lang *gts.Language
}

func (w *javaWalker) typ(n *gts.Node) string  { return n.Type(w.lang) }
func (w *javaWalker) text(n *gts.Node) string { return n.Text(w.src) }
func (w *javaWalker) field(n *gts.Node, name string) *gts.Node {
	return n.ChildByFieldName(name, w.lang)
}
func line(n *gts.Node) int    { return int(n.StartPoint().Row) + 1 }
func endLine(n *gts.Node) int { return int(n.EndPoint().Row) + 1 }

func firstNamed(n *gts.Node) *gts.Node {
	if n.NamedChildCount() == 0 {
		return nil
	}
	return n.NamedChild(0)
}

func isTypeDecl(t string) bool {
	switch t {
	case "class_declaration", "interface_declaration", "enum_declaration", "record_declaration", "annotation_type_declaration":
		return true
	}
	return false
}

func (w *javaWalker) importDecl(n *gts.Node) JavaImport {
	imp := JavaImport{Line: line(n), Static: strings.HasPrefix(strings.TrimSpace(w.text(n)), "import static")}
	for i := 0; i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch w.typ(c) {
		case "scoped_identifier", "identifier":
			imp.Path = w.text(c)
		case "asterisk":
			imp.Wildcard = true
		}
	}
	return imp
}

func (w *javaWalker) typeDecl(n *gts.Node, outer string, out *[]*JavaType) {
	t := &JavaType{Line: line(n), EndLine: endLine(n)}
	switch w.typ(n) {
	case "class_declaration":
		t.Kind = "class"
	case "interface_declaration":
		t.Kind = "interface"
	case "enum_declaration":
		t.Kind = "enum"
	case "record_declaration":
		t.Kind = "record"
	case "annotation_type_declaration":
		t.Kind = "annotation"
	}
	if name := w.field(n, "name"); name != nil {
		t.Name = w.text(name)
		t.Line = line(name)
	}
	t.Qualified = t.Name
	if outer != "" {
		t.Qualified = outer + "." + t.Name
	}

	for i := 0; i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch w.typ(c) {
		case "modifiers":
			t.Annotations, t.Modifiers = w.modifiers(c)
		case "superclass":
			for j := 0; j < c.NamedChildCount(); j++ {
				t.Extends = append(t.Extends, w.typeRef(c.NamedChild(j)))
			}
		case "super_interfaces":
			t.Implements = append(t.Implements, w.typeList(c)...)
		case "extends_interfaces":
			t.Extends = append(t.Extends, w.typeList(c)...)
		case "formal_parameters":
			// Record components are fields with accessors.
			for _, p := range w.params(c) {
				t.Fields = append(t.Fields, JavaField{Name: p.Name, Type: p.Type, Annotations: p.Annotations, Line: line(c)})
			}
		}
	}

	*out = append(*out, t)
	body := w.field(n, "body")
	if body != nil {
		w.typeBody(body, t, out)
	}
}

func (w *javaWalker) typeList(n *gts.Node) []JavaTypeRef {
	var out []JavaTypeRef
	for i := 0; i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if w.typ(c) == "type_list" {
			for j := 0; j < c.NamedChildCount(); j++ {
				out = append(out, w.typeRef(c.NamedChild(j)))
			}
		} else {
			out = append(out, w.typeRef(c))
		}
	}
	return out
}

func (w *javaWalker) typeBody(body *gts.Node, t *JavaType, out *[]*JavaType) {
	for i := 0; i < body.NamedChildCount(); i++ {
		c := body.NamedChild(i)
		switch typ := w.typ(c); {
		case typ == "field_declaration" || typ == "constant_declaration":
			t.Fields = append(t.Fields, w.fields(c)...)
		case typ == "method_declaration" || typ == "constructor_declaration" || typ == "compact_constructor_declaration":
			t.Methods = append(t.Methods, w.method(c, t.Name))
		case typ == "enum_body_declarations":
			w.typeBody(c, t, out)
		case typ == "annotation_type_element_declaration":
			m := JavaMethod{Line: line(c), EndLine: endLine(c)}
			if name := w.field(c, "name"); name != nil {
				m.Name, m.Line = w.text(name), line(name)
			}
			if rt := w.field(c, "type"); rt != nil {
				m.Return = w.typeRef(rt)
			}
			t.Methods = append(t.Methods, m)
		case isTypeDecl(typ):
			w.typeDecl(c, t.Qualified, out)
		}
	}
}

func (w *javaWalker) modifiers(n *gts.Node) (anns []JavaAnnotation, mods []string) {
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		switch w.typ(c) {
		case "marker_annotation", "annotation":
			anns = append(anns, w.annotation(c))
		default:
			if !c.IsNamed() {
				mods = append(mods, w.text(c))
			}
		}
	}
	return anns, mods
}

func (w *javaWalker) annotation(n *gts.Node) JavaAnnotation {
	a := JavaAnnotation{Line: line(n), Args: map[string]string{}}
	if name := w.field(n, "name"); name != nil {
		a.Name = w.text(name)
	}
	args := w.field(n, "arguments")
	if args == nil {
		return a
	}
	for i := 0; i < args.NamedChildCount(); i++ {
		c := args.NamedChild(i)
		if w.typ(c) == "element_value_pair" {
			k, v := w.field(c, "key"), w.field(c, "value")
			if k != nil && v != nil {
				a.Args[w.text(k)] = w.elementValue(v)
			}
			continue
		}
		a.Args["value"] = w.elementValue(c)
	}
	return a
}

// elementValue renders an annotation argument value.
func (w *javaWalker) elementValue(n *gts.Node) string {
	switch w.typ(n) {
	case "string_literal":
		return unquote(w.text(n))
	case "element_value_array_initializer", "array_initializer":
		var parts []string
		for i := 0; i < n.NamedChildCount(); i++ {
			parts = append(parts, w.elementValue(n.NamedChild(i)))
		}
		return strings.Join(parts, ",")
	case "binary_expression":
		// "a" + "b": constant string concatenation.
		l, r := w.field(n, "left"), w.field(n, "right")
		if l != nil && r != nil {
			return w.elementValue(l) + w.elementValue(r)
		}
	}
	return w.text(n)
}

func unquote(s string) string {
	switch {
	case strings.HasPrefix(s, `"""`) && strings.HasSuffix(s, `"""`) && len(s) >= 6:
		return strings.TrimSpace(s[3 : len(s)-3])
	case len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"':
		return s[1 : len(s)-1]
	}
	return s
}

func (w *javaWalker) typeRef(n *gts.Node) JavaTypeRef {
	if n == nil {
		return JavaTypeRef{}
	}
	switch w.typ(n) {
	case "generic_type":
		var t JavaTypeRef
		for i := 0; i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if w.typ(c) == "type_arguments" {
				for j := 0; j < c.NamedChildCount(); j++ {
					t.Args = append(t.Args, w.typeRef(c.NamedChild(j)))
				}
			} else if t.Name == "" {
				t.Name = w.typeRef(c).Name
			}
		}
		return t
	case "array_type":
		t := w.typeRef(w.field(n, "element"))
		t.Array = true
		return t
	case "annotated_type":
		for i := 0; i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if t := w.typ(c); t != "marker_annotation" && t != "annotation" {
				return w.typeRef(c)
			}
		}
	case "wildcard":
		// ? extends T: the bound is the useful part.
		for i := 0; i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if t := w.typ(c); t != "marker_annotation" && t != "annotation" {
				return w.typeRef(c)
			}
		}
		return JavaTypeRef{Name: "?"}
	case "scoped_type_identifier":
		// Strip annotations and type arguments of the scope: keep the dotted name.
		var parts []string
		for i := 0; i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			switch w.typ(c) {
			case "type_identifier", "identifier":
				parts = append(parts, w.text(c))
			case "scoped_type_identifier", "generic_type":
				parts = append(parts, w.typeRef(c).Name)
			}
		}
		return JavaTypeRef{Name: strings.Join(parts, ".")}
	}
	return JavaTypeRef{Name: strings.TrimSpace(w.text(n))}
}

func (w *javaWalker) params(n *gts.Node) []JavaParam {
	var out []JavaParam
	for i := 0; i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch w.typ(c) {
		case "formal_parameter", "spread_parameter":
			p := JavaParam{}
			for j := 0; j < c.NamedChildCount(); j++ {
				k := c.NamedChild(j)
				switch w.typ(k) {
				case "modifiers":
					p.Annotations, _ = w.modifiers(k)
				case "variable_declarator":
					if nm := w.field(k, "name"); nm != nil {
						p.Name = w.text(nm)
					}
				}
			}
			if t := w.field(c, "type"); t != nil {
				p.Type = w.typeRef(t)
			} else if w.typ(c) == "spread_parameter" {
				// Type... name: the type is the first type-like child.
				for j := 0; j < c.NamedChildCount(); j++ {
					k := c.NamedChild(j)
					if kt := w.typ(k); kt != "modifiers" && kt != "variable_declarator" {
						p.Type = w.typeRef(k)
						p.Type.Array = true
						break
					}
				}
			}
			if nm := w.field(c, "name"); nm != nil {
				p.Name = w.text(nm)
			}
			out = append(out, p)
		}
	}
	return out
}

func (w *javaWalker) fields(n *gts.Node) []JavaField {
	var anns []JavaAnnotation
	var mods []string
	var typ JavaTypeRef
	var out []JavaField
	for i := 0; i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if w.typ(c) == "modifiers" {
			anns, mods = w.modifiers(c)
		}
	}
	if t := w.field(n, "type"); t != nil {
		typ = w.typeRef(t)
	}
	for i := 0; i < n.ChildCount(); i++ {
		if n.FieldNameForChild(i, w.lang) != "declarator" {
			continue
		}
		d := n.Child(i)
		f := JavaField{Type: typ, Annotations: anns, Modifiers: mods, Line: line(d)}
		if nm := w.field(d, "name"); nm != nil {
			f.Name = w.text(nm)
		}
		f.HasInit = w.field(d, "value") != nil
		if f.Name != "" {
			out = append(out, f)
		}
	}
	return out
}

func (w *javaWalker) method(n *gts.Node, typeName string) JavaMethod {
	m := JavaMethod{Line: line(n), EndLine: endLine(n)}
	switch w.typ(n) {
	case "constructor_declaration", "compact_constructor_declaration":
		m.Constructor = true
		m.Name = typeName
	}
	if nm := w.field(n, "name"); nm != nil {
		m.Name, m.Line = w.text(nm), line(nm)
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); w.typ(c) == "modifiers" {
			m.Annotations, m.Modifiers = w.modifiers(c)
		}
	}
	if t := w.field(n, "type"); t != nil {
		m.Return = w.typeRef(t)
	}
	if p := w.field(n, "parameters"); p != nil {
		m.Params = w.params(p)
	}
	if body := w.field(n, "body"); body != nil {
		m.HasBody = true
		w.body(body, &m)
	}
	return m
}

// body collects calls and local variables. Calls inside lambdas and anonymous
// classes are attributed to the enclosing method; local and nested class
// declarations are skipped.
func (w *javaWalker) body(n *gts.Node, m *JavaMethod) {
	switch w.typ(n) {
	case "class_declaration", "interface_declaration", "enum_declaration", "record_declaration":
		return
	case "method_invocation", "object_creation_expression", "method_reference":
		if c := w.call(n); c != nil {
			m.Calls = append(m.Calls, *c)
		}
	case "local_variable_declaration":
		var typ JavaTypeRef
		if t := w.field(n, "type"); t != nil {
			typ = w.typeRef(t)
		}
		for i := 0; i < n.ChildCount(); i++ {
			if n.FieldNameForChild(i, w.lang) != "declarator" {
				continue
			}
			d := n.Child(i)
			l := JavaLocal{Type: typ, Line: line(d)}
			if nm := w.field(d, "name"); nm != nil {
				l.Name = w.text(nm)
			}
			if v := w.field(d, "value"); v != nil {
				l.Init = w.expr(v)
			}
			m.Locals = append(m.Locals, l)
		}
	case "enhanced_for_statement", "catch_formal_parameter", "resource":
		t, nm := w.field(n, "type"), w.field(n, "name")
		if t != nil && nm != nil {
			m.Locals = append(m.Locals, JavaLocal{Name: w.text(nm), Type: w.typeRef(t), Line: line(nm)})
		}
	case "catch_clause":
		// catch (A | B e): the parameter's type field holds a catch_type.
		for i := 0; i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if w.typ(c) != "catch_formal_parameter" {
				continue
			}
			var tn *gts.Node
			for j := 0; j < c.NamedChildCount(); j++ {
				if k := c.NamedChild(j); w.typ(k) == "catch_type" && k.NamedChildCount() > 0 {
					tn = k.NamedChild(0)
				}
			}
			if nm := w.field(c, "name"); nm != nil && tn != nil {
				m.Locals = append(m.Locals, JavaLocal{Name: w.text(nm), Type: w.typeRef(tn), Line: line(nm)})
			}
		}
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		w.body(n.NamedChild(i), m)
	}
}

func (w *javaWalker) call(n *gts.Node) *JavaCall {
	c := &JavaCall{Line: line(n)}
	switch w.typ(n) {
	case "method_invocation":
		c.Kind = "call"
		if nm := w.field(n, "name"); nm != nil {
			c.Name = w.text(nm)
			c.Line = line(nm)
		}
		if obj := w.field(n, "object"); obj != nil {
			c.Receiver = w.expr(obj)
		}
		w.args(w.field(n, "arguments"), c)
	case "object_creation_expression":
		c.Kind = "new"
		t := w.typeRef(w.field(n, "type"))
		c.Name = simpleName(t.Name)
		c.Receiver = &JavaExpr{Kind: ExprTyped, Type: t, Text: t.String()}
		w.args(w.field(n, "arguments"), c)
	case "method_reference":
		// Type::name, this::name, expr::name, Type::new
		c.Kind = "ref"
		c.Args = -1 // a reference doesn't fix the arity
		if n.NamedChildCount() == 0 {
			return nil
		}
		first := n.NamedChild(0)
		c.Receiver = w.expr(first)
		if n.NamedChildCount() > 1 {
			c.Name = w.text(n.NamedChild(n.NamedChildCount() - 1))
		} else {
			// Type::new has no identifier child.
			c.Name = "new"
		}
		if c.Name == "new" {
			c.Kind = "new"
			c.Name = simpleName(w.typeRef(first).Name)
			c.Receiver = &JavaExpr{Kind: ExprTyped, Type: w.typeRef(first), Text: w.text(first)}
		}
	}
	if c.Name == "" {
		return nil
	}
	return c
}

func (w *javaWalker) args(n *gts.Node, c *JavaCall) {
	if n == nil {
		return
	}
	c.Args = n.NamedChildCount()
	for i := 0; i < n.NamedChildCount(); i++ {
		if a := n.NamedChild(i); w.typ(a) == "string_literal" {
			c.StringArgs = append(c.StringArgs, unquote(w.text(a)))
		}
	}
}

func (w *javaWalker) expr(n *gts.Node) *JavaExpr {
	switch w.typ(n) {
	case "this":
		return &JavaExpr{Kind: ExprThis, Text: "this"}
	case "super":
		return &JavaExpr{Kind: ExprSuper, Text: "super"}
	case "identifier", "type_identifier":
		return &JavaExpr{Kind: ExprName, Name: w.text(n), Text: w.text(n)}
	case "field_access":
		e := &JavaExpr{Kind: ExprField, Text: shorten(w.text(n))}
		if f := w.field(n, "field"); f != nil {
			e.Name = w.text(f)
		}
		if o := w.field(n, "object"); o != nil {
			e.Object = w.expr(o)
		}
		return e
	case "method_invocation":
		return &JavaExpr{Kind: ExprCall, Call: w.call(n), Text: shorten(w.text(n))}
	case "object_creation_expression":
		t := w.typeRef(w.field(n, "type"))
		return &JavaExpr{Kind: ExprTyped, Type: t, Text: shorten(w.text(n))}
	case "cast_expression":
		if t := w.field(n, "type"); t != nil {
			return &JavaExpr{Kind: ExprTyped, Type: w.typeRef(t), Text: shorten(w.text(n))}
		}
	case "parenthesized_expression":
		if c := firstNamed(n); c != nil {
			return w.expr(c)
		}
	case "scoped_type_identifier", "generic_type":
		t := w.typeRef(n)
		return &JavaExpr{Kind: ExprName, Name: t.Name, Text: t.Name}
	}
	return &JavaExpr{Kind: ExprOther, Text: shorten(w.text(n))}
}

// shorten keeps reported expressions to one readable line.
func shorten(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 60 {
		return s[:57] + "..."
	}
	return s
}
