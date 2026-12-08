package graph

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/parse"
)

// Spring and JPA meaning is read from annotations, which are exact, and from
// conventions (Spring Data method names, default table naming, test class
// names, security path patterns), which are labelled as such on every edge
// they produce.

var springStereotypes = map[string]string{
	"RestController":        "rest-controller",
	"Controller":            "controller",
	"Service":               "service",
	"Repository":            "repository",
	"Component":             "component",
	"Configuration":         "configuration",
	"SpringBootApplication": "application",
	"RestControllerAdvice":  "controller-advice",
	"ControllerAdvice":      "controller-advice",
}

// springDataBases are the Spring Data interfaces whose first type argument
// is the entity a repository manages.
var springDataBases = map[string]bool{
	"Repository": true, "CrudRepository": true, "ListCrudRepository": true, "PagingAndSortingRepository": true,
	"ListPagingAndSortingRepository": true, "JpaRepository": true, "MongoRepository": true,
	"ReactiveCrudRepository": true, "ReactiveMongoRepository": true, "R2dbcRepository": true,
	"ElasticsearchRepository": true, "CassandraRepository": true, "Neo4jRepository": true,
}

var mappingVerbs = map[string]string{
	"GetMapping": "GET", "PostMapping": "POST", "PutMapping": "PUT", "DeleteMapping": "DELETE",
	"PatchMapping": "PATCH", "RequestMapping": "",
}

// nodeMeta returns the metadata of a node this pass added, for amending.
func (a *javaAnalyzer) nodeMeta(id string) map[string]string {
	i, ok := a.nodeIdx[id]
	if !ok {
		return map[string]string{}
	}
	if a.nodes[i].Metadata == nil {
		a.nodes[i].Metadata = map[string]string{}
	}
	return a.nodes[i].Metadata
}

// classifySpring sets each type's Spring role, entity mapping, repository
// entity and mocks. It runs before nodes are emitted.
func (a *javaAnalyzer) classifySpring() {
	// Annotation types declared in the repository that are themselves
	// stereotypes (@Service on @interface UseCase) make their users beans.
	meta := map[string]string{}
	for _, jt := range a.types {
		if jt.t.Kind != "annotation" {
			continue
		}
		for _, an := range jt.t.Annotations {
			if st, ok := springStereotypes[simple(an.Name)]; ok {
				meta[jt.fqn] = st
			}
		}
	}
	for _, jt := range a.types {
		for _, an := range jt.t.Annotations {
			n := simple(an.Name)
			if st, ok := springStereotypes[n]; ok && jt.stereotype == "" {
				jt.stereotype = st
				jt.beanName = an.Args["value"]
			} else if at, _, _ := a.resolveType(jt.unit, jt.outer, an.Name); at != nil && meta[at.fqn] != "" && jt.stereotype == "" {
				jt.stereotype = meta[at.fqn]
			}
			switch n {
			case "Entity":
				jt.entity = true
				jt.entityName = an.Args["name"]
			case "Document":
				jt.entity = true
				jt.table = an.Args["collection"]
				if jt.table == "" {
					jt.table = an.Args["value"]
				}
			case "Table":
				jt.table = an.Args["name"]
			}
		}
		if jt.entity {
			if jt.entityName == "" {
				jt.entityName = jt.t.Name
			}
			if jt.table == "" {
				jt.table = snakeCase(jt.t.Name) // default naming: see emitEntities
			}
		}
		if jt.stereotype == "" && isSecurityConfig(jt) {
			jt.stereotype = "configuration"
		}
		if jt.stereotype != "" && jt.beanName == "" {
			jt.beanName = decapitalize(jt.t.Name)
		}
		jt.mocks = map[string]bool{}
		for _, f := range jt.t.Fields {
			for _, n := range []string{"Mock", "MockBean", "MockitoBean"} {
				if parse.Annotation(f.Annotations, n) != nil {
					jt.mocks[f.Name] = true
				}
			}
		}
	}
	memo := map[*javaType]bool{}
	for _, jt := range a.types {
		a.repository(jt, memo)
	}
}

// repository finds the entity a Spring Data repository interface manages.
func (a *javaAnalyzer) repository(jt *javaType, memo map[*javaType]bool) {
	if memo[jt] || !jt.isInterface() {
		return
	}
	memo[jt] = true
	for _, r := range jt.superRefs {
		st, ext, _ := a.resolveType(jt.unit, jt.outer, r.Name)
		base := ""
		switch {
		case st != nil:
			a.repository(st, memo)
			if st.repoEntity == nil && st.repoBase == "" {
				continue
			}
			base = st.repoBase
		case ext != "" && springDataBases[simple(ext)]:
			base = simple(ext)
		default:
			continue
		}
		jt.repoBase = base
		if jt.stereotype == "" {
			jt.stereotype = "repository"
			jt.beanName = decapitalize(jt.t.Name)
		}
		if len(r.Args) > 0 {
			if et, _, _ := a.resolveType(jt.unit, jt.outer, r.Args[0].Name); et != nil {
				jt.repoEntity = et
			}
		}
		if jt.repoEntity == nil && st != nil {
			jt.repoEntity = st.repoEntity
		}
		return
	}
}

func isSecurityConfig(jt *javaType) bool {
	for _, n := range []string{"EnableWebSecurity", "EnableMethodSecurity", "EnableGlobalMethodSecurity", "EnableWebFluxSecurity"} {
		if parse.Annotation(jt.t.Annotations, n) != nil {
			return true
		}
	}
	for _, e := range jt.external {
		if simple(e) == "WebSecurityConfigurerAdapter" {
			return true
		}
	}
	for _, m := range jt.t.Methods {
		if simple(m.Return.Name) == "SecurityFilterChain" || simple(m.Return.Name) == "SecurityWebFilterChain" {
			return true
		}
	}
	return false
}

func decapitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	// Spring keeps names like "URLService" as they are.
	if len(r) > 1 && unicode.IsUpper(r[0]) && unicode.IsUpper(r[1]) {
		return s
	}
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// snakeCase is Spring Boot's default physical naming: OrderItem -> order_item.
func snakeCase(s string) string {
	var b strings.Builder
	r := []rune(s)
	for i, c := range r {
		if unicode.IsUpper(c) {
			if i > 0 && (unicode.IsLower(r[i-1]) || (i+1 < len(r) && unicode.IsLower(r[i+1]) && unicode.IsUpper(r[i-1]))) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(c))
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

// --- dependency injection ---------------------------------------------------

type injectionPoint struct {
	name string
	ref  parse.JavaTypeRef
	anns []parse.JavaAnnotation
	how  string
	line int
	from string // node the dependency belongs to
}

func (a *javaAnalyzer) emitInjection() {
	for _, jt := range a.types {
		if jt.unit.isTest || jt.testClass || jt.entity {
			continue
		}
		var points []injectionPoint
		managed := jt.stereotype != ""

		var ctors []*javaMethod
		for _, m := range jt.methods {
			if m.m.Constructor {
				ctors = append(ctors, m)
			}
		}
		if managed {
			var chosen []*javaMethod
			if len(ctors) == 1 {
				chosen = ctors
			}
			for _, c := range ctors {
				if parse.Annotation(c.m.Annotations, "Autowired") != nil || parse.Annotation(c.m.Annotations, "Inject") != nil {
					chosen = []*javaMethod{c}
				}
			}
			for _, c := range chosen {
				for _, p := range c.m.Params {
					points = append(points, injectionPoint{p.Name, p.Type, p.Annotations, "constructor", c.m.Line, jt.id})
				}
			}
			if len(ctors) == 0 {
				required := parse.Annotation(jt.t.Annotations, "RequiredArgsConstructor") != nil
				all := parse.Annotation(jt.t.Annotations, "AllArgsConstructor") != nil
				for _, f := range jt.t.Fields {
					if hasMod(f.Modifiers, "static") || f.HasInit {
						continue
					}
					if all || (required && hasMod(f.Modifiers, "final")) {
						points = append(points, injectionPoint{f.Name, f.Type, f.Annotations, "lombok-constructor", f.Line, jt.id})
					}
				}
			}
		}
		for _, f := range jt.t.Fields {
			for _, n := range []string{"Autowired", "Inject", "Resource"} {
				if parse.Annotation(f.Annotations, n) != nil {
					points = append(points, injectionPoint{f.Name, f.Type, f.Annotations, "field", f.Line, jt.id})
					break
				}
			}
		}
		for _, m := range jt.methods {
			if m.m.Constructor {
				continue
			}
			autowired := parse.Annotation(m.m.Annotations, "Autowired") != nil
			bean := parse.Annotation(m.m.Annotations, "Bean") != nil
			if !autowired && !bean {
				continue
			}
			how, from := "setter", jt.id
			if bean {
				how, from = "bean-method", m.id
			}
			for _, p := range m.m.Params {
				points = append(points, injectionPoint{p.Name, p.Type, p.Annotations, how, m.m.Line, from})
			}
		}

		var external []string
		for _, p := range points {
			if parse.Annotation(p.anns, "Value") != nil {
				continue // configuration, not a bean
			}
			dt, ext, how, container := a.resolveRef(jt.unit, jt, p.ref)
			if dt == nil {
				if ext != "" {
					external = append(external, p.name+": "+p.ref.String())
				}
				continue
			}
			meta := map[string]string{"resolution": how, "injection": p.how, "name": p.name}
			if container {
				meta["collection"] = "true"
			}
			if q := parse.Annotation(p.anns, "Qualifier"); q != nil {
				meta["qualifier"] = q.Args["value"]
			}
			if dt.isInterface() || hasMod(dt.t.Modifiers, "abstract") {
				var beans []string
				for _, d := range dt.descendants() {
					if d.stereotype != "" && !d.isInterface() {
						beans = append(beans, d.t.Qualified)
					}
				}
				meta["implementations"] = strings.Join(beans, ", ")
				if len(beans) == 1 {
					meta["bean"] = beans[0]
				}
			}
			a.edges = append(a.edges, Edge{
				SourceID: p.from, TargetID: dt.id, Kind: EdgeDependsOn, Evidence: EvidenceDirect,
				LocationFile: jt.unit.path, LocationLine: p.line, Confidence: confResolved, Metadata: meta,
			})
		}
		if len(external) > 0 {
			a.nodeMeta(jt.id)["external_dependencies"] = strings.Join(external, ", ")
		}
	}
}

func hasMod(mods []string, m string) bool {
	for _, x := range mods {
		if x == m {
			return true
		}
	}
	return false
}

// --- JPA ---------------------------------------------------------------------

var jpaRelations = []string{"OneToMany", "ManyToOne", "OneToOne", "ManyToMany", "Embedded", "EmbeddedId", "ElementCollection"}

var (
	jpqlEntityRe = regexp.MustCompile(`(?i)\b(?:from|join|update|into)\s+([A-Za-z_][\w.]*)`)
	sqlTableRe   = regexp.MustCompile(`(?i)\b(?:from|join|update|into)\s+([A-Za-z_][\w.]*)`)
)

func (a *javaAnalyzer) emitEntities() {
	entities := map[string]*javaType{} // JPQL entity name -> type
	tables := map[string]*javaType{}   // lower-case table -> entity
	for _, jt := range a.types {
		if jt.entity {
			entities[jt.entityName] = jt
			tables[strings.ToLower(jt.table)] = jt
		}
	}
	for _, jt := range a.types {
		if jt.entity {
			tableID := "db:table:" + strings.ToLower(jt.table)
			a.addNode(Node{ID: tableID, Kind: KindDatabase, Label: "Table: " + strings.ToLower(jt.table), FilePath: jt.unit.path,
				LineNumber: jt.t.Line, Metadata: map[string]string{"table": strings.ToLower(jt.table), "type": "Database Table"}})
			e := Edge{SourceID: jt.id, TargetID: tableID, Kind: EdgeReferences, Evidence: EvidenceDirect,
				LocationFile: jt.unit.path, LocationLine: jt.t.Line, Confidence: confResolved,
				Metadata: map[string]string{"relation": "maps_to_table", "resolution": ResolutionAnnotation}}
			if parse.Annotation(jt.t.Annotations, "Table") == nil && parse.Annotation(jt.t.Annotations, "Document") == nil {
				// Spring Boot's default naming strategy; a custom one would differ.
				e.Evidence, e.Confidence = EvidenceInferred, confNaming
				e.Metadata["resolution"] = ResolutionNaming
			}
			a.edges = append(a.edges, e)
			for _, f := range jt.t.Fields {
				for _, rel := range jpaRelations {
					an := parse.Annotation(f.Annotations, rel)
					if an == nil {
						continue
					}
					var target *javaType
					how := ""
					if te := strings.TrimSuffix(an.Args["targetEntity"], ".class"); te != "" {
						target, _, how = a.resolveType(jt.unit, jt, te)
					}
					if target == nil {
						target, _, how, _ = a.resolveRef(jt.unit, jt, f.Type)
					}
					if target == nil {
						continue
					}
					meta := map[string]string{"relation": rel, "field": f.Name, "resolution": how}
					if mb := an.Args["mappedBy"]; mb != "" {
						meta["mapped_by"] = mb
					}
					a.edges = append(a.edges, Edge{SourceID: jt.id, TargetID: target.id, Kind: EdgeReferences, Evidence: EvidenceDirect,
						LocationFile: jt.unit.path, LocationLine: f.Line, Confidence: confResolved, Metadata: meta})
				}
			}
		}
		if jt.repoEntity == nil {
			continue
		}
		a.edges = append(a.edges, Edge{SourceID: jt.id, TargetID: jt.repoEntity.id, Kind: EdgeReferences, Evidence: EvidenceDirect,
			LocationFile: jt.unit.path, LocationLine: jt.t.Line, Confidence: confResolved,
			Metadata: map[string]string{"relation": "manages_entity", "resolution": ResolutionTypeResolved, "repository_base": jt.repoBase}})
		for _, jm := range jt.methods {
			if jm.m.HasBody {
				continue
			}
			if q := parse.Annotation(jm.m.Annotations, "Query"); q != nil {
				a.queryEdges(jt, jm, q, entities, tables)
				continue
			}
			if kind, ok := repositoryAccess(jm.m.Name); ok {
				a.edges = append(a.edges, Edge{SourceID: jm.id, TargetID: jt.repoEntity.id, Kind: kind, Evidence: EvidenceDirect,
					LocationFile: jt.unit.path, LocationLine: jm.m.Line, Confidence: confDerivedQuery,
					Metadata: map[string]string{"resolution": ResolutionDerivedQuery, "entity": jt.repoEntity.t.Qualified}})
			}
		}
	}
}

func (a *javaAnalyzer) queryEdges(repo *javaType, jm *javaMethod, q *parse.JavaAnnotation, entities, tables map[string]*javaType) {
	query := q.Args["value"]
	native := q.Args["nativeQuery"] == "true"
	kind := EdgeReadsFrom
	switch first := strings.ToLower(strings.Fields(query + " x")[0]); first {
	case "update", "delete", "insert":
		kind = EdgeWritesTo
	}
	if parse.Annotation(jm.m.Annotations, "Modifying") != nil {
		kind = EdgeWritesTo
	}
	how, re := ResolutionJPQL, jpqlEntityRe
	if native {
		how, re = ResolutionNativeQuery, sqlTableRe
	}
	seen := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(query, -1) {
		name := m[1]
		if strings.Contains(name, ".") && !native {
			continue // a path such as o.items in a JPQL join
		}
		var target string
		if native {
			t := strings.ToLower(simple(name))
			if et := tables[t]; et != nil {
				target = et.id
			} else if isUserTable(t) {
				target = "db:table:" + t
				a.addNode(Node{ID: target, Kind: KindDatabase, Label: "Table: " + t, FilePath: repo.unit.path, LineNumber: jm.m.Line,
					Metadata: map[string]string{"table": t, "type": "Database Table"}})
			}
		} else if et := entities[name]; et != nil {
			target = et.id
		}
		if target == "" || seen[target] {
			continue
		}
		seen[target] = true
		a.edges = append(a.edges, Edge{SourceID: jm.id, TargetID: target, Kind: kind, Evidence: EvidenceDirect,
			LocationFile: repo.unit.path, LocationLine: q.Line, Confidence: confResolved,
			Metadata: map[string]string{"resolution": how, "query": shortQuery(query)}})
	}
}

func shortQuery(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if len(q) > 160 {
		return q[:157] + "..."
	}
	return q
}

// --- endpoints -------------------------------------------------------------

type javaEndpoint struct {
	id      string
	verb    string
	path    string
	handler *javaMethod
}

func (a *javaAnalyzer) emitEndpoints() {
	for _, jt := range a.types {
		classMap := parse.Annotation(jt.t.Annotations, "RequestMapping")
		if jt.stereotype != "rest-controller" && jt.stereotype != "controller" && classMap == nil {
			continue
		}
		if jt.isInterface() {
			continue // its mappings are served by the controllers implementing it
		}
		for _, jm := range jt.methods {
			if jm.m.Constructor {
				continue
			}
			an, verb, owner := mappingOf(jm.m), "", jt
			if an == nil {
				// A mapping declared on an interface method the controller implements.
				for _, anc := range jt.ancestors() {
					for _, sm := range anc.methods {
						if sm.m.Name == jm.m.Name && len(sm.m.Params) == len(jm.m.Params) {
							if x := mappingOf(sm.m); x != nil {
								an, owner = x, anc
							}
						}
					}
					if an != nil {
						break
					}
				}
			}
			if an == nil {
				continue
			}
			verbs := []string{mappingVerbs[simple(an.Name)]}
			if verbs[0] == "" {
				verbs = requestMethods(an.Args["method"])
			}
			prefixes := []string{""}
			cm := classMap
			if cm == nil && owner != jt {
				cm = parse.Annotation(owner.t.Annotations, "RequestMapping")
			}
			if cm != nil {
				prefixes = mappingPaths(cm)
			}
			sec := methodSecurity(jm.m.Annotations)
			if sec == "" {
				sec = methodSecurity(jt.t.Annotations)
			}
			for _, prefix := range prefixes {
				for _, p := range mappingPaths(an) {
					full := springRoute(prefix, p)
					for _, verb = range verbs {
						id := fmt.Sprintf("endpoint:%s:%s", verb, full)
						meta := map[string]string{
							"method": verb, "path": full, "handler": jm.label(), "controller": jt.t.Qualified, "framework": "spring-mvc",
						}
						if sec != "" {
							meta["method_security"] = sec
						}
						a.addNode(Node{ID: id, Kind: KindEndpoint, Label: verb + " " + full, FilePath: jt.unit.path,
							LineNumber: an.Line, Language: "Java", Metadata: meta})
						a.edges = append(a.edges, Edge{SourceID: id, TargetID: jm.id, Kind: EdgeRoutesTo, Evidence: EvidenceDirect,
							LocationFile: jt.unit.path, LocationLine: an.Line, Confidence: 1,
							Metadata: map[string]string{"resolution": ResolutionAnnotation}})
						a.endpoints = append(a.endpoints, &javaEndpoint{id: id, verb: verb, path: full, handler: jm})
					}
				}
			}
		}
	}
}

func mappingOf(m *parse.JavaMethod) *parse.JavaAnnotation {
	for i := range m.Annotations {
		if _, ok := mappingVerbs[simple(m.Annotations[i].Name)]; ok {
			return &m.Annotations[i]
		}
	}
	return nil
}

func mappingPaths(an *parse.JavaAnnotation) []string {
	v := an.Args["value"]
	if v == "" {
		v = an.Args["path"]
	}
	if v == "" {
		return []string{""}
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func requestMethods(v string) []string {
	if v == "" {
		return []string{"ANY"}
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.ToUpper(simple(strings.Trim(strings.TrimSpace(p), "{}"))); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{"ANY"}
	}
	return out
}

func springRoute(prefix, p string) string {
	full := "/" + strings.Trim(prefix, "/") + "/" + strings.Trim(p, "/")
	for strings.Contains(full, "//") {
		full = strings.ReplaceAll(full, "//", "/")
	}
	if len(full) > 1 {
		full = strings.TrimSuffix(full, "/")
	}
	return full
}

func methodSecurity(anns []parse.JavaAnnotation) string {
	for _, n := range []string{"PreAuthorize", "Secured", "RolesAllowed", "PostAuthorize"} {
		if an := parse.Annotation(anns, n); an != nil {
			return "@" + n + "(" + an.Args["value"] + ")"
		}
	}
	return ""
}

// --- security --------------------------------------------------------------

var (
	matcherCalls = map[string]bool{"requestMatchers": true, "antMatchers": true, "mvcMatchers": true, "pathMatchers": true, "regexMatchers": true}
	accessCalls  = map[string]bool{
		"permitAll": true, "authenticated": true, "denyAll": true, "anonymous": true, "fullyAuthenticated": true,
		"hasRole": true, "hasAnyRole": true, "hasAuthority": true, "hasAnyAuthority": true, "access": true, "rememberMe": true,
	}
)

type securityRule struct {
	patterns []string
	access   string
	method   *javaMethod
	line     int
}

func (a *javaAnalyzer) emitSecurity() {
	var rules []securityRule
	for _, jt := range a.types {
		if !isSecurityConfig(jt) {
			continue
		}
		for _, jm := range jt.methods {
			for _, c := range jm.m.Calls {
				if !accessCalls[c.Name] || c.Receiver == nil || c.Receiver.Kind != parse.ExprCall || c.Receiver.Call == nil {
					continue
				}
				inner := c.Receiver.Call
				access := c.Name
				if len(c.StringArgs) > 0 {
					access += "(" + strings.Join(c.StringArgs, ", ") + ")"
				}
				switch {
				case matcherCalls[inner.Name] && len(inner.StringArgs) > 0:
					rules = append(rules, securityRule{inner.StringArgs, access, jm, inner.Line})
				case inner.Name == "anyRequest" || inner.Name == "anyExchange":
					rules = append(rules, securityRule{[]string{"/**"}, access, jm, inner.Line})
				}
			}
		}
	}
	if len(rules) == 0 {
		return
	}
	// Spring applies the first matching rule in declaration order.
	sort.SliceStable(rules, func(i, j int) bool {
		if rules[i].method.owner.unit.path != rules[j].method.owner.unit.path {
			return rules[i].method.owner.unit.path < rules[j].method.owner.unit.path
		}
		return rules[i].line < rules[j].line
	})
	for _, ep := range a.endpoints {
		for _, r := range rules {
			matched := ""
			for _, p := range r.patterns {
				if antMatch(p, ep.path) {
					matched = p
					break
				}
			}
			if matched == "" {
				continue
			}
			rule := fmt.Sprintf("%s (pattern %s, %s:%d)", r.access, matched, r.method.owner.unit.path, r.line)
			a.nodeMeta(ep.id)["security_rule"] = rule
			a.edges = append(a.edges, Edge{SourceID: r.method.id, TargetID: ep.id, Kind: EdgeReferences, Evidence: EvidenceInferred,
				LocationFile: r.method.owner.unit.path, LocationLine: r.line, Confidence: confPathPattern,
				Metadata: map[string]string{"relation": "secures", "resolution": ResolutionPathPattern, "pattern": matched, "access": r.access}})
			break
		}
	}
}

// antMatch matches a Spring path pattern against an endpoint template. A
// template variable ({id}) can take any value, so it matches any one
// pattern segment.
func antMatch(pattern, route string) bool {
	ps := splitPath(pattern)
	rs := splitPath(route)
	var match func(i, j int) bool
	match = func(i, j int) bool {
		if i == len(ps) {
			return j == len(rs)
		}
		if ps[i] == "**" {
			for k := j; k <= len(rs); k++ {
				if match(i+1, k) {
					return true
				}
			}
			return false
		}
		if j == len(rs) {
			return false
		}
		if strings.HasPrefix(rs[j], "{") || strings.HasPrefix(ps[i], "{") || ps[i] == "*" {
			return match(i+1, j+1)
		}
		if ok, _ := path.Match(ps[i], rs[j]); !ok {
			return false
		}
		return match(i+1, j+1)
	}
	return match(0, 0)
}

func splitPath(p string) []string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// templateMatch matches a concrete request path from a test against an
// endpoint template.
func templateMatch(template, request string) bool {
	if i := strings.IndexAny(request, "?#"); i >= 0 {
		request = request[:i]
	}
	ts, rs := splitPath(template), splitPath(request)
	if len(ts) != len(rs) {
		return false
	}
	for i := range ts {
		if strings.HasPrefix(ts[i], "{") || strings.HasPrefix(rs[i], "{") {
			continue
		}
		if ts[i] != rs[i] {
			return false
		}
	}
	return true
}

// --- configuration ---------------------------------------------------------

type configDef struct {
	file string
	line int
	key  string
}

var springConfigFileRe = regexp.MustCompile(`^(application|bootstrap)(-[\w.-]+)?\.(properties|ya?ml)$`)

// loadSpringConfig reads the keys (never the values) defined in Spring
// configuration files, keyed by their relaxed form.
func loadSpringConfig(rootDir string, allFiles map[string]db.FileRecord) map[string][]configDef {
	out := map[string][]configDef{}
	var files []string
	for p := range allFiles {
		clean := filepath.ToSlash(p)
		if springConfigFileRe.MatchString(path.Base(clean)) && !isExamplePath(clean) {
			files = append(files, clean)
		}
	}
	sort.Strings(files)
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(f)))
		if err != nil || len(data) > maxJavaFileBytes {
			continue
		}
		var keys []configDef
		if strings.HasSuffix(f, ".properties") {
			keys = propertiesKeys(data)
		} else {
			keys = yamlKeys(data)
		}
		for _, k := range keys {
			k.file = f
			out[relaxedKey(k.key)] = append(out[relaxedKey(k.key)], k)
		}
	}
	return out
}

func propertiesKeys(data []byte) []configDef {
	var out []configDef
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	n, cont := 0, false
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		wasCont := cont
		cont = strings.HasSuffix(line, `\`)
		if wasCont || line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		i := strings.IndexAny(line, "=: \t")
		if i <= 0 {
			continue
		}
		out = append(out, configDef{line: n, key: strings.TrimSpace(line[:i])})
	}
	return out
}

// yamlKeys flattens a YAML file's mapping keys into dotted keys. It handles
// the block style Spring configuration is written in, not all of YAML.
func yamlKeys(data []byte) []configDef {
	type level struct {
		indent int
		key    string
	}
	var out []configDef
	var stack []level
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	n := 0
	for sc.Scan() {
		n++
		raw := sc.Text()
		trimmed := strings.TrimSpace(raw)
		if trimmed == "---" {
			stack = nil
			continue
		}
		if trimmed == "" || trimmed[0] == '#' || strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
			continue
		}
		i := strings.Index(trimmed, ":")
		if i <= 0 || (i+1 < len(trimmed) && trimmed[i+1] != ' ') {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		key := strings.Trim(trimmed[:i], `"'`)
		var parts []string
		for _, l := range stack {
			parts = append(parts, l.key)
		}
		full := strings.Join(append(parts, key), ".")
		value := strings.TrimSpace(trimmed[i+1:])
		if value == "" || value[0] == '#' {
			stack = append(stack, level{indent, key})
		}
		out = append(out, configDef{line: n, key: full})
	}
	return out
}

// relaxedKey is the form Spring's relaxed binding compares keys in.
func relaxedKey(k string) string {
	k = strings.ToLower(k)
	k = strings.ReplaceAll(k, "-", "")
	return strings.ReplaceAll(k, "_", "")
}

var placeholderRe = regexp.MustCompile(`\$\{([^}:]+)`)

func (a *javaAnalyzer) emitConfig() {
	use := func(from string, file string, line int, key, via string) {
		key = strings.TrimSpace(key)
		if key == "" {
			return
		}
		id := "config:" + key
		defs := a.config[relaxedKey(key)]
		meta := map[string]string{"key": key}
		node := Node{ID: id, Kind: KindConfig, Label: key, Metadata: meta}
		how := ResolutionAnnotation
		if len(defs) > 0 {
			var where []string
			for _, d := range defs {
				where = append(where, fmt.Sprintf("%s:%d", d.file, d.line))
			}
			meta["defined_in"] = strings.Join(where, ", ")
			node.FilePath, node.LineNumber = defs[0].file, defs[0].line
			how = ResolutionPropertyKey
		} else {
			meta["defined_in"] = "not found in application*.properties/yml (may come from the environment, a profile file outside the index, or a default)"
		}
		a.addNode(node)
		a.edges = append(a.edges, Edge{SourceID: from, TargetID: id, Kind: EdgeReferences, Evidence: EvidenceDirect,
			LocationFile: file, LocationLine: line, Confidence: confResolved,
			Metadata: map[string]string{"relation": "reads_config", "via": via, "resolution": how}})
	}
	valueKeys := func(from, file string, anns []parse.JavaAnnotation, line int) {
		if an := parse.Annotation(anns, "Value"); an != nil {
			for _, m := range placeholderRe.FindAllStringSubmatch(an.Args["value"], -1) {
				use(from, file, line, m[1], "@Value")
			}
		}
		if an := parse.Annotation(anns, "ConditionalOnProperty"); an != nil {
			names := an.Args["name"]
			if names == "" {
				names = an.Args["value"]
			}
			for _, n := range strings.Split(names, ",") {
				if n = strings.TrimSpace(n); n != "" {
					if p := an.Args["prefix"]; p != "" {
						n = p + "." + n
					}
					use(from, file, line, n, "@ConditionalOnProperty")
				}
			}
		}
	}
	for _, jt := range a.types {
		file := jt.unit.path
		valueKeys(jt.id, file, jt.t.Annotations, jt.t.Line)
		for _, f := range jt.t.Fields {
			valueKeys(jt.id, file, f.Annotations, f.Line)
		}
		if an := parse.Annotation(jt.t.Annotations, "ConfigurationProperties"); an != nil {
			prefix := an.Args["prefix"]
			if prefix == "" {
				prefix = an.Args["value"]
			}
			for _, f := range jt.t.Fields {
				if !hasMod(f.Modifiers, "static") {
					use(jt.id, file, f.Line, prefix+"."+kebab(f.Name), "@ConfigurationProperties")
				}
			}
		}
		for _, jm := range jt.methods {
			valueKeys(jm.id, file, jm.m.Annotations, jm.m.Line)
			for _, p := range jm.m.Params {
				valueKeys(jm.id, file, p.Annotations, jm.m.Line)
			}
			for _, c := range jm.m.Calls {
				if (c.Name == "getProperty" || c.Name == "getRequiredProperty" || c.Name == "containsProperty") && len(c.StringArgs) > 0 && c.Receiver != nil {
					if v := a.exprType(callScope{unit: jt.unit, owner: jt, method: jm}, c.Receiver, c.Line, 0); simple(v.external) == "Environment" {
						use(jm.id, file, c.Line, c.StringArgs[0], "Environment.getProperty")
					}
				}
			}
		}
	}
}

// kebab is the canonical property form of a field name: maxItems -> max-items.
func kebab(s string) string { return strings.ReplaceAll(snakeCase(s), "_", "-") }

// --- tests -------------------------------------------------------------------

var testHTTPCalls = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "delete": "DELETE", "patch": "PATCH",
	"getForObject": "GET", "getForEntity": "GET", "postForObject": "POST", "postForEntity": "POST",
	"postForLocation": "POST", "patchForObject": "PATCH", "exchange": "ANY", "request": "ANY",
}

func (a *javaAnalyzer) emitTests() {
	calls := map[string][]Edge{} // source -> CALLS edges
	for _, e := range a.edges {
		if e.Kind == EdgeCalls {
			calls[e.SourceID] = append(calls[e.SourceID], e)
		}
	}
	for _, jt := range a.types {
		if !jt.unit.isTest && !jt.testClass {
			continue
		}
		for _, jm := range jt.methods {
			if !jm.test {
				continue
			}
			// What the test calls, directly or through helpers in test code.
			seen := map[string]bool{jm.id: true}
			queue := []string{jm.id}
			for depth := 0; depth < 3 && len(queue) > 0; depth++ {
				var next []string
				for _, src := range queue {
					for _, e := range calls[src] {
						if seen[e.TargetID] {
							continue
						}
						seen[e.TargetID] = true
						if target := a.byID[e.TargetID]; target != nil && (target.owner.unit.isTest || target.owner.testClass) {
							next = append(next, e.TargetID)
							continue
						}
						a.edges = append(a.edges, Edge{SourceID: jm.id, TargetID: e.TargetID, Kind: EdgeTests, Evidence: e.Evidence,
							LocationFile: e.LocationFile, LocationLine: e.LocationLine, Confidence: e.Confidence,
							Metadata: map[string]string{"resolution": ResolutionCalls, "call_resolution": EdgeResolution(e)}})
					}
				}
				queue = next
			}
			a.testRequests(jm)
		}
		a.testClassTargets(jt)
	}
}

// testRequests links a test to the endpoints its HTTP requests hit.
func (a *javaAnalyzer) testRequests(jm *javaMethod) {
	for _, c := range jm.m.Calls {
		if len(c.StringArgs) == 0 || !strings.HasPrefix(c.StringArgs[0], "/") {
			continue
		}
		verb, ok := testHTTPCalls[c.Name]
		if c.Name == "uri" && c.Receiver != nil && c.Receiver.Kind == parse.ExprCall && c.Receiver.Call != nil {
			verb, ok = testHTTPCalls[c.Receiver.Call.Name]
		}
		if !ok {
			continue
		}
		for _, ep := range a.endpoints {
			if (verb == "ANY" || ep.verb == "ANY" || ep.verb == verb) && templateMatch(ep.path, c.StringArgs[0]) {
				a.edges = append(a.edges, Edge{SourceID: jm.id, TargetID: ep.id, Kind: EdgeTests, Evidence: EvidenceInferred,
					LocationFile: jm.owner.unit.path, LocationLine: c.Line, Confidence: confURLMatch,
					Metadata: map[string]string{"resolution": ResolutionURLMatch, "request": verb + " " + c.StringArgs[0]}})
			}
		}
	}
}

// testClassTargets links a test class to the classes it is declared to
// test: @WebMvcTest(X.class), @InjectMocks X, and FooTest -> Foo.
func (a *javaAnalyzer) testClassTargets(jt *javaType) {
	link := func(target *javaType, how string, conf float64, ev EvidenceType, line int) {
		if target == nil || target == jt || target.unit.isTest {
			return
		}
		a.edges = append(a.edges, Edge{SourceID: jt.id, TargetID: target.id, Kind: EdgeTests, Evidence: ev,
			LocationFile: jt.unit.path, LocationLine: line, Confidence: conf, Metadata: map[string]string{"resolution": how}})
	}
	for _, n := range []string{"WebMvcTest", "WebFluxTest"} {
		if an := parse.Annotation(jt.t.Annotations, n); an != nil {
			v := an.Args["value"]
			if v == "" {
				v = an.Args["controllers"]
			}
			for _, cls := range strings.Split(v, ",") {
				if cls = strings.TrimSuffix(strings.TrimSpace(cls), ".class"); cls != "" {
					t, _, _ := a.resolveType(jt.unit, jt, cls)
					link(t, ResolutionAnnotation, confResolved, EvidenceDirect, an.Line)
				}
			}
		}
	}
	var mocks []string
	for _, f := range jt.t.Fields {
		if parse.Annotation(f.Annotations, "InjectMocks") != nil {
			t, _, _ := a.resolveType(jt.unit, jt, f.Type.Name)
			link(t, ResolutionAnnotation, confResolved, EvidenceDirect, f.Line)
		}
		if jt.mocks[f.Name] {
			mocks = append(mocks, f.Type.String())
		}
	}
	if len(mocks) > 0 {
		a.nodeMeta(jt.id)["mocks"] = strings.Join(mocks, ", ")
	}
	base := jt.t.Name
	for _, suf := range []string{"IntegrationTest", "ITCase", "Tests", "Test", "IT"} {
		if strings.HasSuffix(base, suf) && len(base) > len(suf) {
			base = strings.TrimSuffix(base, suf)
			break
		}
	}
	if base == jt.t.Name {
		return
	}
	// Prefer the class in the test's own package.
	if t := a.byFQN[qualify(jt.unit.file.Package, base)]; t != nil {
		link(t, ResolutionNaming, confNaming, EvidenceInferred, jt.t.Line)
		return
	}
	var cands []*javaType
	for _, t := range a.types {
		if t.t.Name == base && !t.unit.isTest {
			cands = append(cands, t)
		}
	}
	if len(cands) == 1 {
		link(cands[0], ResolutionNaming, confNaming, EvidenceInferred, jt.t.Line)
	}
}

// --- scheduling and messaging -------------------------------------------------

func (a *javaAnalyzer) emitMessaging() {
	for _, jt := range a.types {
		for _, jm := range jt.methods {
			if an := parse.Annotation(jm.m.Annotations, "Scheduled"); an != nil {
				id := fmt.Sprintf("scheduler:%s:%d", jt.unit.path, an.Line)
				spec := an.Args["cron"]
				for _, k := range []string{"fixedRate", "fixedDelay", "fixedRateString", "fixedDelayString"} {
					if spec == "" && an.Args[k] != "" {
						spec = k + "=" + an.Args[k]
					}
				}
				a.addNode(Node{ID: id, Kind: KindScheduler, Label: "@Scheduled " + jm.label(), FilePath: jt.unit.path, LineNumber: an.Line,
					Language: "Java", Metadata: map[string]string{"type": "Spring @Scheduled", "schedule": spec}})
				a.edges = append(a.edges, Edge{SourceID: id, TargetID: jm.id, Kind: EdgeSchedules, Evidence: EvidenceDirect,
					LocationFile: jt.unit.path, LocationLine: an.Line, Confidence: 1, Metadata: map[string]string{"resolution": ResolutionAnnotation}})
			}
			for _, n := range []string{"KafkaListener", "RabbitListener", "JmsListener"} {
				an := parse.Annotation(jm.m.Annotations, n)
				if an == nil {
					continue
				}
				topics := an.Args["topics"]
				if topics == "" {
					topics = an.Args["queues"]
				}
				if topics == "" {
					topics = an.Args["destination"]
				}
				for _, topic := range strings.Split(topics, ",") {
					if topic = strings.TrimSpace(topic); topic == "" {
						continue
					}
					id := "broker:kafka:" + topic
					if n != "KafkaListener" {
						id = "broker:" + strings.ToLower(strings.TrimSuffix(n, "Listener")) + ":" + topic
					}
					a.addNode(Node{ID: id, Kind: KindBroker, Label: "Topic: " + topic, FilePath: jt.unit.path, LineNumber: an.Line,
						Metadata: map[string]string{"type": n, "topic": topic}})
					a.edges = append(a.edges, Edge{SourceID: jm.id, TargetID: id, Kind: EdgeConsumesFrom, Evidence: EvidenceDirect,
						LocationFile: jt.unit.path, LocationLine: an.Line, Confidence: 1, Metadata: map[string]string{"resolution": ResolutionAnnotation}})
				}
			}
		}
	}
}
