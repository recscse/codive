package graph

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/parse"
)

// The Java pass parses every .java file with tree-sitter and resolves names
// the way javac scopes them: nested types, single-type imports, the file's
// own package, on-demand imports, then java.lang. It does not load jars, so
// a type from a dependency is known only by the name it was imported under.
//
// Every edge it adds says how it was established, in its metadata under
// "resolution", and a call it could not tie to a declaration is recorded on
// the calling method instead of being guessed.

// javaAnalysisVersion is part of the graph fingerprint: changing what this
// pass extracts must make stored graphs stale.
const javaAnalysisVersion = "java-ast-1"

// javaASTEnv turns the Java pass off ("0", "false", "off").
const javaASTEnv = "CODIVE_JAVA_AST"

func javaASTEnabled() bool {
	switch strings.ToLower(os.Getenv(javaASTEnv)) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// How a Java edge was established. Each implies a confidence; see the
// conf* constants.
const (
	ResolutionTypeResolved    = "type-resolved"       // receiver's declared type is known, method found in it
	ResolutionSameClass       = "same-class"          // unqualified call to a method of the class or its supertypes
	ResolutionStaticImport    = "static-import"       // call to a statically imported method
	ResolutionDispatch        = "interface-dispatch"  // implementation of the abstract method actually called
	ResolutionOverload        = "overload-ambiguous"  // several overloads take this many arguments
	ResolutionFramework       = "framework-inherited" // method a Spring Data repository inherits
	ResolutionImportResolved  = "import-resolved"     // type name resolved through an import
	ResolutionSamePackage     = "same-package"        // type name resolved in the file's package
	ResolutionAnnotation      = "annotation"          // read from an annotation
	ResolutionDerivedQuery    = "derived-query"       // Spring Data query derived from the method name
	ResolutionJPQL            = "jpql-query"          // entity named in a @Query
	ResolutionNativeQuery     = "native-query"        // table named in a native @Query
	ResolutionURLMatch        = "url-match"           // test request path matched to an endpoint template
	ResolutionPathPattern     = "path-pattern"        // security matcher pattern matched to an endpoint
	ResolutionNaming          = "naming"              // FooTest is assumed to test Foo
	ResolutionCalls           = "calls"               // the test calls the method
	ResolutionOverride        = "override"            // method overrides or implements a supertype method
	ResolutionPropertyKey     = "property-key"        // configuration key found in a properties/YAML file
	ResolutionSpringPrimary   = "spring-primary"      // the one @Primary bean among several implementations
	ResolutionSpringQualifier = "spring-qualifier"    // bean selected by @Qualifier
)

const (
	confResolved        = 0.95
	confSameClass       = 0.9
	confOverload        = 0.6
	confDispatchUnique  = 0.75
	confDispatchShared  = 0.4 // below minTraversalConfidence: never followed silently
	confFramework       = 0.9
	confDerivedQuery    = 0.9
	confURLMatch        = 0.8
	confPathPattern     = 0.7
	confNaming          = 0.6
	maxJavaFileBytes    = 2 << 20
	maxUnresolvedListed = 15
)

// javaLang are the java.lang types used often enough to matter. A name not
// found anywhere else is assumed to be one of these or to come from an
// on-demand import of a dependency; either way it is outside the repository.
var javaLang = map[string]bool{
	"Object": true, "String": true, "StringBuilder": true, "Integer": true, "Long": true, "Short": true,
	"Byte": true, "Double": true, "Float": true, "Boolean": true, "Character": true, "Number": true,
	"Math": true, "System": true, "Thread": true, "Runnable": true, "Iterable": true, "Comparable": true,
	"CharSequence": true, "Class": true, "Enum": true, "Record": true, "Void": true, "Throwable": true,
	"Exception": true, "RuntimeException": true, "Error": true, "IllegalArgumentException": true,
	"IllegalStateException": true, "NullPointerException": true, "UnsupportedOperationException": true,
	"AutoCloseable": true, "Override": true, "Deprecated": true, "SuppressWarnings": true, "FunctionalInterface": true,
}

var javaPrimitives = map[string]bool{
	"int": true, "long": true, "short": true, "byte": true, "char": true, "boolean": true,
	"float": true, "double": true, "void": true, "var": true,
}

// javaUnit is one parsed file and its import scope.
type javaUnit struct {
	path      string
	file      *parse.JavaFile
	imports   map[string]string // simple name -> imported qualified name
	wildcards []string          // packages or types imported on demand
	statics   map[string]string // static member name -> declaring type's qualified name
	staticWC  []string          // types whose static members are imported on demand
	isTest    bool
}

// javaType is a declared type with its resolved relationships.
type javaType struct {
	unit       *javaUnit
	t          *parse.JavaType
	fqn        string
	id         string
	outer      *javaType
	supers     []*javaType // resolved supertypes in the repository
	superRefs  []parse.JavaTypeRef
	external   []string // supertypes outside the repository, qualified when the import says so
	subs       []*javaType
	methods    []*javaMethod
	stereotype string // Spring role: rest-controller, controller, service, repository, component, configuration ...
	beanName   string
	entity     bool
	entityName string // JPQL name
	table      string
	repoEntity *javaType // entity a Spring Data repository manages
	repoBase   string    // the Spring Data interface it extends
	testClass  bool
	mocks      map[string]bool // fields that are Mockito mocks: calls on them are stubs
}

type javaMethod struct {
	owner      *javaType
	m          *parse.JavaMethod
	id         string
	test       bool
	unresolved []string
	external   int
}

func (t *javaType) isInterface() bool { return t.t.Kind == "interface" }

// abstract reports a method whose body is elsewhere: an interface method
// without a default body, or an abstract method.
func (m *javaMethod) abstract() bool {
	return !m.m.HasBody && !m.m.Constructor
}

func (m *javaMethod) label() string { return m.owner.t.Qualified + "." + m.m.Name }

// javaAnalyzer holds the repository-wide type tables for one graph build.
type javaAnalyzer struct {
	units   []*javaUnit
	types   []*javaType
	byFQN   map[string]*javaType
	byID    map[string]*javaMethod
	nodes   []Node
	nodeIdx map[string]int // node id -> index in nodes
	edges   []Edge
	nodeMap map[string]bool
	// synthetic nodes for methods Spring Data repositories inherit
	inherited map[string]string
	endpoints []*javaEndpoint
	config    map[string][]configDef
}

// javaParseCache keeps parsed files across graph builds in a long-running
// server, keyed by root and path, valid while the content hash is unchanged.
const maxJavaCacheEntries = 20000

var (
	javaParseCache sync.Map // string -> javaCacheEntry
	javaCacheMu    sync.Mutex
	javaCacheCount int
)

type javaCacheEntry struct {
	hash string
	file *parse.JavaFile
}

// EvictJavaCache removes cached parsed Java ASTs belonging to rootDir so a
// long-running daemon releases memory when an idle repository is closed.
func EvictJavaCache(rootDir string) {
	prefix := rootDir + "\x00"
	removed := 0
	javaParseCache.Range(func(k, _ any) bool {
		if ks, ok := k.(string); ok && strings.HasPrefix(ks, prefix) {
			javaParseCache.Delete(k)
			removed++
		}
		return true
	})
	if removed > 0 {
		javaCacheMu.Lock()
		javaCacheCount = max(0, javaCacheCount-removed)
		javaCacheMu.Unlock()
	}
}

func storeJavaCache(key string, entry javaCacheEntry) {
	if _, existed := javaParseCache.Swap(key, entry); existed {
		return
	}
	javaCacheMu.Lock()
	javaCacheCount++
	over := javaCacheCount > maxJavaCacheEntries
	if over {
		javaCacheCount = 0
	}
	javaCacheMu.Unlock()
	if over {
		javaParseCache.Range(func(k, _ any) bool {
			javaParseCache.Delete(k)
			return true
		})
		javaParseCache.Store(key, entry)
		javaCacheMu.Lock()
		javaCacheCount = 1
		javaCacheMu.Unlock()
	}
}

// parseJavaFiles parses the indexed Java files, in parallel, reusing cached
// results for files whose content hash hasn't changed.
func parseJavaFiles(rootDir string, allFiles map[string]db.FileRecord) []*javaUnit {
	var paths []string
	for p, rec := range allFiles {
		if rec.Language == "Java" {
			paths = append(paths, filepath.ToSlash(p))
		}
	}
	sort.Strings(paths)
	units := make([]*javaUnit, len(paths))
	workers := min(runtime.NumCPU(), 8)
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				p := paths[i]
				rec := allFiles[p]
				if rec.Path == "" {
					rec = allFiles[filepath.FromSlash(p)]
				}
				key := rootDir + "\x00" + p
				if rec.ContentHash != "" {
					if v, ok := javaParseCache.Load(key); ok && v.(javaCacheEntry).hash == rec.ContentHash {
						units[i] = &javaUnit{path: p, file: v.(javaCacheEntry).file}
						continue
					}
				}
				src, err := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(p)))
				if err != nil || len(src) > maxJavaFileBytes {
					continue
				}
				f, err := parse.ExtractJava(src)
				if err != nil {
					continue
				}
				if rec.ContentHash != "" {
					storeJavaCache(key, javaCacheEntry{hash: rec.ContentHash, file: f})
				}
				units[i] = &javaUnit{path: p, file: f}
			}
		}()
	}
	for i := range paths {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	out := units[:0]
	for _, u := range units {
		if u != nil {
			out = append(out, u)
		}
	}
	return out
}

// analyzeJava adds Java types, methods, endpoints, entities and configuration
// to the graph, with the edges between them. funcsByFile receives each
// file's methods so the line-pattern pass can attribute SQL to them.
func analyzeJava(rootDir string, units []*javaUnit, allFiles map[string]db.FileRecord, nodeMap map[string]bool, funcsByFile map[string][]fileFunc) ([]Node, []Edge) {
	a := &javaAnalyzer{
		units:     units,
		byFQN:     make(map[string]*javaType),
		byID:      make(map[string]*javaMethod),
		nodeMap:   nodeMap,
		nodeIdx:   make(map[string]int),
		inherited: make(map[string]string),
	}
	a.declare()
	a.resolveHierarchy()
	a.classifySpring()
	a.emitDeclarations(funcsByFile)
	a.config = loadSpringConfig(rootDir, allFiles)
	a.emitHierarchy()
	a.emitInjection()
	a.emitEntities()
	a.emitCalls()
	a.emitEndpoints()
	a.emitConfig()
	a.emitSecurity()
	a.emitTests()
	a.emitMessaging()
	a.finishMethods()
	return a.nodes, a.edges
}

// declare builds the import scope of each file and registers its types.
func (a *javaAnalyzer) declare() {
	for _, u := range a.units {
		u.imports = make(map[string]string)
		u.statics = make(map[string]string)
		u.isTest = isTestPath(u.path)
		for _, imp := range u.file.Imports {
			switch {
			case imp.Static && imp.Wildcard:
				u.staticWC = append(u.staticWC, imp.Path)
			case imp.Static:
				if i := strings.LastIndex(imp.Path, "."); i > 0 {
					u.statics[imp.Path[i+1:]] = imp.Path[:i]
				}
			case imp.Wildcard:
				u.wildcards = append(u.wildcards, imp.Path)
			default:
				u.imports[simple(imp.Path)] = imp.Path
			}
		}
		byQualified := make(map[string]*javaType)
		for _, t := range u.file.Types {
			jt := &javaType{unit: u, t: t, fqn: qualify(u.file.Package, t.Qualified), id: symbolID(u.path, t.Name, t.Line)}
			if i := strings.LastIndex(t.Qualified, "."); i > 0 {
				jt.outer = byQualified[t.Qualified[:i]]
			}
			byQualified[t.Qualified] = jt
			// A duplicate qualified name (two source sets) keeps the first.
			if _, dup := a.byFQN[jt.fqn]; !dup {
				a.byFQN[jt.fqn] = jt
			}
			a.types = append(a.types, jt)
			for i := range t.Methods {
				m := &t.Methods[i]
				jm := &javaMethod{owner: jt, m: m, id: symbolID(u.path, m.Name, m.Line), test: isJavaTestMethod(m)}
				if jm.test {
					jt.testClass = true
				}
				jt.methods = append(jt.methods, jm)
				a.byID[jm.id] = jm
			}
		}
	}
}

func qualify(pkg, name string) string {
	if pkg == "" {
		return name
	}
	return pkg + "." + name
}

func simple(n string) string {
	if i := strings.LastIndex(n, "."); i >= 0 {
		return n[i+1:]
	}
	return n
}

// resolveType resolves a type name written in u (inside owner, which may be
// nil) to a repository type, or to the qualified name of a type outside the
// repository. how says which rule matched.
func (a *javaAnalyzer) resolveType(u *javaUnit, owner *javaType, name string) (t *javaType, external string, how string) {
	name = strings.TrimSpace(name)
	if name == "" || javaPrimitives[name] || name == "?" {
		return nil, "", ""
	}
	if i := strings.Index(name, "."); i > 0 {
		if t := a.byFQN[name]; t != nil {
			return t, "", ResolutionImportResolved
		}
		head, rest := name[:i], name[i+1:]
		ht, hext, hhow := a.resolveType(u, owner, head)
		if ht != nil {
			if t := a.byFQN[ht.fqn+"."+rest]; t != nil {
				return t, "", hhow
			}
			return nil, ht.fqn + "." + rest, "external"
		}
		if hext != "" {
			return nil, hext + "." + rest, "external"
		}
		return nil, name, "external" // a qualified name of a package outside the repository
	}
	// Member types of the enclosing types and their supertypes.
	for o := owner; o != nil; o = o.outer {
		if t := a.byFQN[o.fqn+"."+name]; t != nil {
			return t, "", ResolutionSameClass
		}
		for _, s := range o.supers {
			if t := a.byFQN[s.fqn+"."+name]; t != nil {
				return t, "", ResolutionSameClass
			}
		}
	}
	if q, ok := u.imports[name]; ok {
		if t := a.byFQN[q]; t != nil {
			return t, "", ResolutionImportResolved
		}
		return nil, q, "external"
	}
	if t := a.byFQN[qualify(u.file.Package, name)]; t != nil {
		return t, "", ResolutionSamePackage
	}
	for _, w := range u.wildcards {
		if t := a.byFQN[w+"."+name]; t != nil {
			return t, "", ResolutionImportResolved
		}
	}
	if javaLang[name] {
		return nil, "java.lang." + name, "external"
	}
	// Not declared in the repository where this file can see it: it comes
	// from a dependency through an on-demand import (or the file doesn't
	// compile). It is never matched to a same-named type elsewhere.
	return nil, name, "external"
}

// resolveRef resolves a type reference, looking through containers: for
// List<Order>, Optional<Order> or Order[] the element type is returned with
// container set.
func (a *javaAnalyzer) resolveRef(u *javaUnit, owner *javaType, ref parse.JavaTypeRef) (t *javaType, external, how string, container bool) {
	t, external, how = a.resolveType(u, owner, ref.Name)
	if t != nil {
		return t, "", how, ref.Array
	}
	if len(ref.Args) > 0 && isContainer(simple(ref.Name)) {
		elem := ref.Args[len(ref.Args)-1] // Map<K, V>: the value
		if et, _, ehow := a.resolveType(u, owner, elem.Name); et != nil {
			return et, "", ehow, true
		}
	}
	return nil, external, how, ref.Array
}

func isContainer(n string) bool {
	switch n {
	case "List", "Set", "Collection", "Iterable", "Optional", "Map", "Stream", "Flux", "Mono",
		"ObjectProvider", "Provider", "Supplier", "Page", "Slice", "SortedSet", "Queue", "Deque", "ArrayList", "HashSet":
		return true
	}
	return false
}

// resolveHierarchy links each type to its supertypes.
func (a *javaAnalyzer) resolveHierarchy() {
	for _, jt := range a.types {
		refs := append(append([]parse.JavaTypeRef{}, jt.t.Extends...), jt.t.Implements...)
		jt.superRefs = refs
		for _, r := range refs {
			// A supertype is resolved from the scope outside the type itself.
			st, ext, _ := a.resolveType(jt.unit, jt.outer, r.Name)
			switch {
			case st != nil && st != jt:
				jt.supers = append(jt.supers, st)
				st.subs = append(st.subs, jt)
			case ext != "":
				jt.external = append(jt.external, ext)
			}
		}
	}
}

// ancestors returns t's supertypes in the repository, nearest first.
func (t *javaType) ancestors() []*javaType {
	var out []*javaType
	seen := map[*javaType]bool{t: true}
	queue := append([]*javaType{}, t.supers...)
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		queue = append(queue, s.supers...)
	}
	return out
}

// descendants returns the types below t in the repository.
func (t *javaType) descendants() []*javaType {
	var out []*javaType
	seen := map[*javaType]bool{t: true}
	queue := append([]*javaType{}, t.subs...)
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		queue = append(queue, s.subs...)
	}
	return out
}

// hasExternalAncestor reports whether a method missing from t could be
// inherited from a type outside the repository.
func (t *javaType) hasExternalAncestor() bool {
	if len(t.external) > 0 {
		return true
	}
	for _, s := range t.ancestors() {
		if len(s.external) > 0 {
			return true
		}
	}
	return false
}

func arityMatches(m *parse.JavaMethod, args int) bool {
	if args < 0 {
		return true
	}
	n := len(m.Params)
	if n == args {
		return true
	}
	// Varargs accept n-1 or more arguments.
	return n > 0 && m.Params[n-1].Type.Array && args >= n-1
}

// findMethods looks for methods named name taking args arguments in t, then
// in its supertypes, nearest first. Constructors are never returned.
func (a *javaAnalyzer) findMethods(t *javaType, name string, args int) []*javaMethod {
	levels := append([]*javaType{t}, t.ancestors()...)
	for _, lt := range levels {
		var found []*javaMethod
		for _, m := range lt.methods {
			if !m.m.Constructor && m.m.Name == name && arityMatches(m.m, args) {
				found = append(found, m)
			}
		}
		if len(found) > 0 {
			return found
		}
	}
	return nil
}

func (a *javaAnalyzer) findField(t *javaType, name string) (*parse.JavaField, *javaType) {
	for _, lt := range append([]*javaType{t}, t.ancestors()...) {
		for i := range lt.t.Fields {
			if lt.t.Fields[i].Name == name {
				return &lt.t.Fields[i], lt
			}
		}
	}
	return nil, nil
}

// overriders returns the methods in types below t that override m.
func (a *javaAnalyzer) overriders(t *javaType, m *javaMethod) []*javaMethod {
	var out []*javaMethod
	for _, d := range t.descendants() {
		for _, dm := range d.methods {
			if dm.m.Name == m.m.Name && len(dm.m.Params) == len(m.m.Params) && !dm.abstract() && !dm.m.Constructor {
				out = append(out, dm)
			}
		}
	}
	return out
}

// emitDeclarations adds a node for every type and method.
func (a *javaAnalyzer) emitDeclarations(funcsByFile map[string][]fileFunc) {
	for _, jt := range a.types {
		kind := KindClass
		switch jt.t.Kind {
		case "interface", "annotation":
			kind = KindInterface
		case "enum", "record":
			kind = KindStruct
		}
		if jt.entity {
			kind = KindModel
		}
		meta := map[string]string{"fqn": jt.fqn, "java_kind": jt.t.Kind}
		if jt.unit.file.Package != "" {
			meta["package"] = jt.unit.file.Package
		}
		if jt.stereotype != "" {
			meta["stereotype"] = jt.stereotype
		}
		if jt.beanName != "" {
			meta["bean_name"] = jt.beanName
		}
		if len(jt.external) > 0 {
			meta["external_supertypes"] = strings.Join(jt.external, ", ")
		}
		if jt.entity {
			meta["table"] = jt.table
			meta["entity_name"] = jt.entityName
		}
		if jt.repoEntity != nil {
			meta["repository_for"] = jt.repoEntity.t.Qualified
			meta["repository_base"] = jt.repoBase
		}
		if jt.unit.file.HasErrors {
			meta["parse_errors"] = "true"
		}
		a.addNode(Node{
			ID: jt.id, Kind: kind, Label: jt.t.Name, FilePath: jt.unit.path,
			LineNumber: jt.t.Line, EndLineNumber: jt.t.EndLine, Language: "Java",
			Signature: typeSignature(jt), Metadata: meta,
		})
		a.edges = append(a.edges, Edge{SourceID: "file:" + jt.unit.path, TargetID: jt.id, Kind: EdgeContains, Evidence: EvidenceDirect, Confidence: 1})

		for _, jm := range jt.methods {
			kind := KindMethod
			if jm.test {
				kind = KindTest
			}
			meta := map[string]string{"class": jt.t.Qualified, "fqn": jt.fqn + "#" + jm.m.Name}
			if jm.m.Constructor {
				meta["constructor"] = "true"
			}
			if jm.abstract() {
				meta["abstract"] = "true"
			}
			if len(jm.m.Annotations) > 0 {
				var names []string
				for _, an := range jm.m.Annotations {
					names = append(names, "@"+an.Name)
				}
				meta["annotations"] = strings.Join(names, " ")
			}
			a.addNode(Node{
				ID: jm.id, Kind: kind, Label: jm.m.Name, FilePath: jt.unit.path,
				LineNumber: jm.m.Line, EndLineNumber: jm.m.EndLine, Language: "Java",
				Signature: methodSignature(jm), Metadata: meta,
			})
			a.edges = append(a.edges, Edge{SourceID: jt.id, TargetID: jm.id, Kind: EdgeContains, Evidence: EvidenceDirect, Confidence: 1})
			funcsByFile[jt.unit.path] = append(funcsByFile[jt.unit.path], fileFunc{id: jm.id, line: jm.m.Line})
		}
	}
	for p := range funcsByFile {
		fs := funcsByFile[p]
		sort.SliceStable(fs, func(i, j int) bool { return fs[i].line < fs[j].line })
	}
}

func (a *javaAnalyzer) addNode(n Node) {
	if a.nodeMap[n.ID] {
		return
	}
	a.nodeMap[n.ID] = true
	if n.Metadata == nil {
		n.Metadata = map[string]string{}
	}
	a.nodeIdx[n.ID] = len(a.nodes)
	a.nodes = append(a.nodes, n)
}

func typeSignature(jt *javaType) string {
	var sb strings.Builder
	for _, an := range jt.t.Annotations {
		sb.WriteString("@" + an.Name + " ")
	}
	sb.WriteString(jt.t.Kind + " " + jt.t.Qualified)
	var ext, impl []string
	for _, r := range jt.t.Extends {
		ext = append(ext, r.String())
	}
	for _, r := range jt.t.Implements {
		impl = append(impl, r.String())
	}
	if len(ext) > 0 {
		sb.WriteString(" extends " + strings.Join(ext, ", "))
	}
	if len(impl) > 0 {
		sb.WriteString(" implements " + strings.Join(impl, ", "))
	}
	return sb.String()
}

func methodSignature(jm *javaMethod) string {
	var params []string
	for _, p := range jm.m.Params {
		params = append(params, strings.TrimSpace(p.Type.String()+" "+p.Name))
	}
	s := jm.owner.t.Qualified + "." + jm.m.Name + "(" + strings.Join(params, ", ") + ")"
	if !jm.m.Constructor && jm.m.Return.Name != "" {
		s += ": " + jm.m.Return.String()
	}
	return s
}

func isJavaTestMethod(m *parse.JavaMethod) bool {
	for _, n := range []string{"Test", "ParameterizedTest", "RepeatedTest", "TestFactory", "TestTemplate"} {
		if parse.Annotation(m.Annotations, n) != nil {
			return true
		}
	}
	return false
}

// emitHierarchy adds EXTENDS and IMPLEMENTS between types, and IMPLEMENTS
// from a method to the supertype method it overrides.
func (a *javaAnalyzer) emitHierarchy() {
	for _, jt := range a.types {
		for _, r := range jt.t.Extends {
			a.superEdge(jt, r, EdgeExtends)
		}
		for _, r := range jt.t.Implements {
			a.superEdge(jt, r, EdgeImplements)
		}
		for _, jm := range jt.methods {
			if jm.m.Constructor {
				continue
			}
			for _, anc := range jt.ancestors() {
				for _, sm := range anc.methods {
					if sm.m.Name == jm.m.Name && len(sm.m.Params) == len(jm.m.Params) && !sm.m.Constructor {
						a.edges = append(a.edges, Edge{
							SourceID: jm.id, TargetID: sm.id, Kind: EdgeImplements, Evidence: EvidenceDirect,
							LocationFile: jt.unit.path, LocationLine: jm.m.Line, Confidence: confSameClass,
							Metadata: map[string]string{"resolution": ResolutionOverride},
						})
					}
				}
			}
		}
	}
}

func (a *javaAnalyzer) superEdge(jt *javaType, r parse.JavaTypeRef, kind EdgeKind) {
	st, _, how := a.resolveType(jt.unit, jt.outer, r.Name)
	if st == nil || st == jt {
		return
	}
	// An interface's "extends" list holds interfaces it extends.
	a.edges = append(a.edges, Edge{
		SourceID: jt.id, TargetID: st.id, Kind: kind, Evidence: EvidenceDirect,
		LocationFile: jt.unit.path, LocationLine: jt.t.Line, Confidence: confResolved,
		Metadata: map[string]string{"resolution": how},
	})
}

// --- calls ---------------------------------------------------------------

// valueType is the static type of an expression: a repository type, the
// name of an outside type, or unknown.
type valueType struct {
	t        *javaType
	external string
	args     []parse.JavaTypeRef
	static   bool // the expression names a type, so the call is static
	mock     bool // a Mockito mock: calls on it are stubbing, not use
	field    *parse.JavaField
}

func (v valueType) known() bool { return v.t != nil || v.external != "" }

type callScope struct {
	unit   *javaUnit
	owner  *javaType
	method *javaMethod
}

func (a *javaAnalyzer) typeOfRef(s callScope, ref parse.JavaTypeRef) valueType {
	t, ext, _ := a.resolveType(s.unit, s.owner, ref.Name)
	return valueType{t: t, external: ext, args: ref.Args}
}

// exprType infers the static type of a receiver expression.
func (a *javaAnalyzer) exprType(s callScope, e *parse.JavaExpr, line, depth int) valueType {
	if e == nil || depth > 8 {
		return valueType{}
	}
	switch e.Kind {
	case parse.ExprThis:
		return valueType{t: s.owner}
	case parse.ExprSuper:
		for _, st := range s.owner.supers {
			if !st.isInterface() {
				return valueType{t: st}
			}
		}
		if len(s.owner.external) > 0 {
			return valueType{external: s.owner.external[0]}
		}
		return valueType{external: "java.lang.Object"}
	case parse.ExprName:
		return a.nameType(s, e.Name, line, depth)
	case parse.ExprField:
		obj := a.exprType(s, e.Object, line, depth+1)
		if obj.t != nil {
			if f, ft := a.findField(obj.t, e.Name); f != nil {
				v := a.typeOfRef(callScope{unit: ft.unit, owner: ft}, f.Type)
				v.field = f
				v.mock = ft.mocks[f.Name]
				return v
			}
			// Outer.Inner used as a qualifier for a static call.
			if nt := a.byFQN[obj.t.fqn+"."+e.Name]; nt != nil {
				return valueType{t: nt, static: true}
			}
			return valueType{}
		}
		if obj.external != "" {
			return valueType{external: obj.external + "#" + e.Name}
		}
		// com.acme.Util.call(): a qualified type name.
		if t, ext, _ := a.resolveType(s.unit, s.owner, e.Text); t != nil || (ext != "" && strings.Contains(e.Text, ".")) {
			return valueType{t: t, external: ext, static: true}
		}
	case parse.ExprCall:
		if e.Call == nil {
			return valueType{}
		}
		return a.callResultType(s, e.Call, depth+1)
	case parse.ExprTyped:
		return a.typeOfRef(s, e.Type)
	case parse.ExprOther:
		if strings.HasPrefix(e.Text, `"`) {
			return valueType{external: "java.lang.String"}
		}
	}
	return valueType{}
}

// nameType resolves a bare identifier: a local, a parameter, a field of the
// class or its outer classes, or a type name.
func (a *javaAnalyzer) nameType(s callScope, name string, line, depth int) valueType {
	if s.method != nil {
		var local *parse.JavaLocal
		for i := range s.method.m.Locals {
			l := &s.method.m.Locals[i]
			if l.Name == name && l.Line <= line {
				local = l
			}
		}
		if local != nil {
			if local.Type.Name == "var" {
				return a.exprType(s, local.Init, line, depth+1)
			}
			return a.typeOfRef(s, local.Type)
		}
		for _, p := range s.method.m.Params {
			if p.Name == name {
				return a.typeOfRef(s, p.Type)
			}
		}
	}
	for o := s.owner; o != nil; o = o.outer {
		if f, ft := a.findField(o, name); f != nil {
			v := a.typeOfRef(callScope{unit: ft.unit, owner: ft}, f.Type)
			v.field = f
			v.mock = ft.mocks[f.Name]
			return v
		}
	}
	// A capitalised name that isn't a variable is a type: a static call.
	if name != "" && name[0] >= 'A' && name[0] <= 'Z' {
		t, ext, _ := a.resolveType(s.unit, s.owner, name)
		return valueType{t: t, external: ext, static: true}
	}
	return valueType{}
}

// callResultType is the type a call returns, when its target is known.
func (a *javaAnalyzer) callResultType(s callScope, c *parse.JavaCall, depth int) valueType {
	if c.Kind == "new" && c.Receiver != nil {
		return a.typeOfRef(s, c.Receiver.Type)
	}
	recv := valueType{t: s.owner}
	if c.Receiver != nil {
		recv = a.exprType(s, c.Receiver, c.Line, depth)
	} else if len(a.findMethods(s.owner, c.Name, c.Args)) == 0 {
		// Not the class's own method: a static import, or inherited from a
		// type outside the repository. Its result is outside too.
		if q, ok := s.unit.statics[c.Name]; ok {
			if t := a.byFQN[q]; t != nil {
				recv = valueType{t: t, static: true}
			} else {
				return valueType{external: q + "#" + c.Name}
			}
		} else if len(s.unit.staticWC) > 0 || s.owner.hasExternalAncestor() || mockitoCalls[c.Name] {
			return valueType{external: "#" + c.Name}
		}
	}
	if recv.t == nil {
		if recv.external != "" {
			// A library type's method returns a library type (or one we can't name).
			return valueType{external: recv.external + "#" + c.Name}
		}
		return valueType{}
	}
	if ms := a.findMethods(recv.t, c.Name, c.Args); len(ms) > 0 {
		m := ms[0]
		ret := m.m.Return
		if ret.Name == "" || javaPrimitives[ret.Name] {
			return valueType{}
		}
		return a.typeOfRef(callScope{unit: m.owner.unit, owner: m.owner}, ret)
	}
	if recv.t.repoEntity != nil {
		switch c.Name {
		case "save", "saveAndFlush", "getReferenceById", "getById", "getOne":
			return valueType{t: recv.t.repoEntity}
		case "findById":
			return valueType{external: "java.util.Optional"}
		}
	}
	return valueType{}
}

// emitCalls resolves every call in every method body.
func (a *javaAnalyzer) emitCalls() {
	for _, jt := range a.types {
		for _, jm := range jt.methods {
			s := callScope{unit: jt.unit, owner: jt, method: jm}
			for i := range jm.m.Calls {
				a.resolveCall(s, &jm.m.Calls[i])
			}
		}
	}
}

func (a *javaAnalyzer) unresolved(jm *javaMethod, c *parse.JavaCall, why string) {
	recv := ""
	if c.Receiver != nil && c.Receiver.Kind != parse.ExprTyped {
		recv = c.Receiver.Text + "."
	}
	jm.unresolved = append(jm.unresolved, fmt.Sprintf("line %d: %s%s(): %s", c.Line, recv, c.Name, why))
}

func (a *javaAnalyzer) callEdge(jm *javaMethod, target string, c *parse.JavaCall, how string, conf float64, evidence EvidenceType, extra map[string]string) {
	meta := map[string]string{"resolution": how}
	for k, v := range extra {
		meta[k] = v
	}
	a.edges = append(a.edges, Edge{
		SourceID: jm.id, TargetID: target, Kind: EdgeCalls, Evidence: evidence,
		LocationFile: jm.owner.unit.path, LocationLine: c.Line, Confidence: conf, Metadata: meta,
	})
}

// mockitoCalls are the static entry points of Mockito and BDDMockito: their
// result is a stub builder, so a call on it is not a call into the code.
var mockitoCalls = map[string]bool{
	"when": true, "verify": true, "given": true, "then": true, "doReturn": true, "doThrow": true,
	"doNothing": true, "doAnswer": true, "willReturn": true, "willThrow": true, "inOrder": true,
}

func (a *javaAnalyzer) resolveCall(s callScope, c *parse.JavaCall) {
	jm := s.method
	if c.Kind == "new" {
		vt := a.typeOfRef(s, c.Receiver.Type)
		if vt.t == nil {
			if vt.external != "" {
				jm.external++
			}
			return
		}
		var ctors []*javaMethod
		for _, m := range vt.t.methods {
			if m.m.Constructor && arityMatches(m.m, c.Args) {
				ctors = append(ctors, m)
			}
		}
		if len(ctors) == 0 {
			// The implicit constructor: the edge goes to the class.
			a.callEdge(jm, vt.t.id, c, ResolutionTypeResolved, confResolved, EvidenceDirect, map[string]string{"call": "new"})
			return
		}
		for _, m := range ctors {
			conf := confResolved
			if len(ctors) > 1 {
				conf = confOverload
			}
			a.callEdge(jm, m.id, c, ResolutionTypeResolved, conf, EvidenceDirect, map[string]string{"call": "new"})
		}
		return
	}

	var recv valueType
	how := ResolutionTypeResolved
	if c.Receiver == nil {
		// Unqualified: the class and its outer classes, then static imports.
		for o := s.owner; o != nil; o = o.outer {
			if ms := a.findMethods(o, c.Name, c.Args); len(ms) > 0 {
				a.linkTargets(jm, c, o, ms, ResolutionSameClass, valueType{t: o})
				return
			}
		}
		if q, ok := s.unit.statics[c.Name]; ok {
			if t := a.byFQN[q]; t != nil {
				if ms := a.findMethods(t, c.Name, c.Args); len(ms) > 0 {
					a.linkTargets(jm, c, t, ms, ResolutionStaticImport, valueType{t: t, static: true})
					return
				}
			}
			jm.external++
			return
		}
		for _, q := range s.unit.staticWC {
			if t := a.byFQN[q]; t != nil {
				if ms := a.findMethods(t, c.Name, c.Args); len(ms) > 0 {
					a.linkTargets(jm, c, t, ms, ResolutionStaticImport, valueType{t: t, static: true})
					return
				}
			}
		}
		if len(s.unit.staticWC) > 0 || s.owner.hasExternalAncestor() || mockitoCalls[c.Name] {
			jm.external++ // a static import from a dependency, or an inherited method
			return
		}
		a.unresolved(jm, c, "no declaration found in the class, its supertypes or static imports")
		return
	}

	if c.Receiver.Kind == parse.ExprCall && c.Receiver.Call != nil && mockitoCalls[c.Receiver.Call.Name] {
		jm.external++ // verify(mock).save(x): stubbing, not a call
		return
	}
	recv = a.exprType(s, c.Receiver, c.Line, 0)
	if recv.mock {
		return // a call on a mock is stubbing or verification
	}
	if recv.t == nil {
		if recv.external != "" {
			jm.external++
			return
		}
		a.unresolved(jm, c, "receiver type unknown")
		return
	}
	if ms := a.findMethods(recv.t, c.Name, c.Args); len(ms) > 0 {
		a.linkTargets(jm, c, recv.t, ms, how, recv)
		return
	}
	if recv.t.repoEntity != nil {
		a.frameworkCall(jm, c, recv.t)
		return
	}
	if recv.t.t.Kind == "enum" || recv.t.t.Kind == "record" || recv.t.hasExternalAncestor() {
		jm.external++ // values(), valueOf(), accessors, or a method from an outside supertype
		return
	}
	a.unresolved(jm, c, fmt.Sprintf("no method %s(%d args) in %s or its supertypes", c.Name, c.Args, recv.t.t.Qualified))
}

// linkTargets adds the call edges for a call resolved to ms in type t. A
// call to an abstract method also gets dispatch edges to the
// implementations, which are inferences: the runtime type isn't known.
func (a *javaAnalyzer) linkTargets(jm *javaMethod, c *parse.JavaCall, t *javaType, ms []*javaMethod, how string, recv valueType) {
	conf := confResolved
	if how == ResolutionSameClass {
		conf = confSameClass
	}
	resolution := how
	if len(ms) > 1 {
		conf, resolution = confOverload, ResolutionOverload
	}
	for _, m := range ms {
		a.callEdge(jm, m.id, c, resolution, conf, EvidenceDirect, nil)
		if !m.abstract() || recv.static {
			continue
		}
		// Only implementations below the receiver's static type apply.
		a.dispatch(jm, c, m, a.overriders(t, m), recv)
	}
}

func (a *javaAnalyzer) dispatch(jm *javaMethod, c *parse.JavaCall, m *javaMethod, impls []*javaMethod, recv valueType) {
	if len(impls) == 0 {
		if m.owner.repoEntity == nil && !m.owner.unit.isTest {
			a.unresolved(jm, c, fmt.Sprintf("%s is abstract and has no implementation in the repository", m.label()))
		}
		return
	}
	// A Spring bean injected into a field can be narrowed by @Qualifier or @Primary.
	how, conf := ResolutionDispatch, confDispatchUnique
	if len(impls) > 1 && recv.field != nil {
		if q := parse.Annotation(recv.field.Annotations, "Qualifier"); q != nil {
			if pick := pickBean(impls, func(t *javaType) bool { return t.beanName == q.Args["value"] }); pick != nil {
				impls, how = []*javaMethod{pick}, ResolutionSpringQualifier
			}
		}
	}
	if len(impls) > 1 {
		if pick := pickBean(impls, func(t *javaType) bool { return parse.Annotation(t.t.Annotations, "Primary") != nil }); pick != nil {
			impls, how = []*javaMethod{pick}, ResolutionSpringPrimary
		}
	}
	if len(impls) > 1 {
		conf = confDispatchShared
		var names []string
		for _, im := range impls {
			names = append(names, im.owner.t.Qualified)
		}
		a.unresolved(jm, c, fmt.Sprintf("%s has %d implementations (%s); the one called depends on runtime configuration", m.label(), len(impls), strings.Join(names, ", ")))
	}
	for _, im := range impls {
		a.callEdge(jm, im.id, c, how, conf, EvidenceInferred, map[string]string{"via": m.label(), "candidates": fmt.Sprint(len(impls))})
	}
}

func pickBean(impls []*javaMethod, ok func(*javaType) bool) *javaMethod {
	var pick *javaMethod
	for _, im := range impls {
		if ok(im.owner) {
			if pick != nil {
				return nil
			}
			pick = im
		}
	}
	return pick
}

// frameworkCall links a call to a method a Spring Data repository inherits
// (save, findById ...) to a node standing for it, and that node to the
// entity it reads or writes.
func (a *javaAnalyzer) frameworkCall(jm *javaMethod, c *parse.JavaCall, repo *javaType) {
	id := symbolID(repo.unit.path, c.Name, repo.t.Line)
	if _, ok := a.inherited[id]; !ok {
		a.inherited[id] = c.Name
		a.addNode(Node{
			ID: id, Kind: KindMethod, Label: c.Name, FilePath: repo.unit.path, LineNumber: repo.t.Line, Language: "Java",
			Signature: fmt.Sprintf("%s.%s(...) (inherited from %s)", repo.t.Qualified, c.Name, repo.repoBase),
			Metadata: map[string]string{
				"class": repo.t.Qualified, "inherited_from": repo.repoBase, "framework": "spring-data", "synthetic": "true",
			},
		})
		a.edges = append(a.edges, Edge{SourceID: repo.id, TargetID: id, Kind: EdgeContains, Evidence: EvidenceInferred, Confidence: 1})
		if kind, ok := repositoryAccess(c.Name); ok {
			a.edges = append(a.edges, Edge{
				SourceID: id, TargetID: repo.repoEntity.id, Kind: kind, Evidence: EvidenceDirect,
				LocationFile: repo.unit.path, LocationLine: repo.t.Line, Confidence: confFramework,
				Metadata: map[string]string{"resolution": ResolutionFramework, "entity": repo.repoEntity.t.Qualified},
			})
		}
	}
	a.callEdge(jm, id, c, ResolutionFramework, confFramework, EvidenceDirect, map[string]string{"inherited_from": repo.repoBase})
}

// repositoryAccess classifies a repository method name as a read or a write.
func repositoryAccess(name string) (EdgeKind, bool) {
	for _, p := range []string{"save", "delete", "remove", "insert", "update", "persist", "merge"} {
		if strings.HasPrefix(name, p) {
			return EdgeWritesTo, true
		}
	}
	for _, p := range []string{"find", "get", "read", "query", "search", "stream", "count", "exists", "load"} {
		if strings.HasPrefix(name, p) {
			return EdgeReadsFrom, true
		}
	}
	return "", false
}

// finishMethods records, on each method node, the calls that could not be
// tied to a declaration.
func (a *javaAnalyzer) finishMethods() {
	for _, jt := range a.types {
		for _, jm := range jt.methods {
			if _, ok := a.nodeIdx[jm.id]; !ok {
				continue
			}
			md := a.nodeMeta(jm.id)
			if jm.external > 0 {
				md["external_calls"] = fmt.Sprint(jm.external)
			}
			if len(jm.unresolved) == 0 {
				continue
			}
			md["unresolved_count"] = fmt.Sprint(len(jm.unresolved))
			list := jm.unresolved
			if len(list) > maxUnresolvedListed {
				list = append(list[:maxUnresolvedListed:maxUnresolvedListed], fmt.Sprintf("... and %d more", len(jm.unresolved)-maxUnresolvedListed))
			}
			md["unresolved_calls"] = strings.Join(list, "\n")
		}
	}
}
