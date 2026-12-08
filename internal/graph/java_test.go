package graph

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/indexer"
)

// springShop indexes a copy of testdata/springshop with the real indexer and
// builds its graph.
func springShop(t *testing.T) (*sql.DB, string, *GraphSnapshot) {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join("testdata", "springshop")
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		dst := filepath.Join(root, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(root, ".codive", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	ctx := context.Background()
	if _, err := indexer.Rebuild(ctx, database, root, nil); err != nil {
		t.Fatal(err)
	}
	snap, err := BuildGraph(ctx, database, root)
	if err != nil {
		t.Fatal(err)
	}
	return database, root, snap
}

type graphIndex struct {
	nodes map[string]Node
	edges []Edge
}

func indexSnapshot(s *GraphSnapshot) graphIndex {
	g := graphIndex{nodes: map[string]Node{}, edges: s.Edges}
	for _, n := range s.Nodes {
		g.nodes[n.ID] = n
	}
	return g
}

// node finds a node by its qualified name (Class.member, or a type name).
func (g graphIndex) node(t *testing.T, name string) Node {
	t.Helper()
	var found []Node
	for _, n := range g.nodes {
		if n.Language == "Java" && n.Kind != KindEndpoint && DisplayName(n) == name {
			found = append(found, n)
		}
		if n.Kind == KindEndpoint && n.Label == name {
			found = append(found, n)
		}
	}
	if len(found) != 1 {
		t.Fatalf("node %q: found %d", name, len(found))
	}
	return found[0]
}

func (g graphIndex) edge(from, to string, kind EdgeKind) *Edge {
	for i, e := range g.edges {
		if e.SourceID == from && e.TargetID == to && e.Kind == kind {
			return &g.edges[i]
		}
	}
	return nil
}

func (g graphIndex) mustEdge(t *testing.T, from, to Node, kind EdgeKind, resolution string) Edge {
	t.Helper()
	e := g.edge(from.ID, to.ID, kind)
	if e == nil {
		t.Fatalf("missing %s edge %s -> %s", kind, DisplayName(from), DisplayName(to))
	}
	if resolution != "" && EdgeResolution(*e) != resolution {
		t.Fatalf("%s edge %s -> %s resolved by %q, want %q", kind, DisplayName(from), DisplayName(to), EdgeResolution(*e), resolution)
	}
	return *e
}

func TestJavaHierarchyAndInjection(t *testing.T) {
	_, _, snap := springShop(t)
	g := indexSnapshot(snap)

	impl, svc := g.node(t, "OrderServiceImpl"), g.node(t, "OrderService")
	g.mustEdge(t, impl, svc, EdgeImplements, ResolutionSamePackage)
	g.mustEdge(t, g.node(t, "Order"), g.node(t, "BaseEntity"), EdgeExtends, ResolutionImportResolved)
	g.mustEdge(t, g.node(t, "OrderServiceImpl.placeOrder"), g.node(t, "OrderService.placeOrder"), EdgeImplements, ResolutionOverride)

	if impl.Metadata["stereotype"] != "service" || g.node(t, "OrderController").Metadata["stereotype"] != "rest-controller" {
		t.Errorf("stereotypes: %v / %v", impl.Metadata, g.node(t, "OrderController").Metadata)
	}
	if r := g.node(t, "OrderRepository"); r.Metadata["stereotype"] != "repository" || r.Metadata["repository_base"] != "JpaRepository" {
		t.Errorf("repository without @Repository: %v", r.Metadata)
	}

	// Constructor injection of an interface, narrowed to its only bean.
	e := g.mustEdge(t, g.node(t, "OrderController"), svc, EdgeDependsOn, "")
	if e.Metadata["injection"] != "constructor" || e.Metadata["bean"] != "OrderServiceImpl" {
		t.Errorf("controller injection: %v", e.Metadata)
	}
	// Lombok @RequiredArgsConstructor: final fields are injected.
	e = g.mustEdge(t, impl, g.node(t, "OrderRepository"), EdgeDependsOn, "")
	if e.Metadata["injection"] != "lombok-constructor" {
		t.Errorf("lombok injection: %v", e.Metadata)
	}
	e = g.mustEdge(t, impl, g.node(t, "PaymentClient"), EdgeDependsOn, "")
	if e.Metadata["bean"] != "" || !strings.Contains(e.Metadata["implementations"], "FakePaymentClient") {
		t.Errorf("two beans must not be narrowed to one: %v", e.Metadata)
	}
	if !strings.Contains(impl.Metadata["external_dependencies"], "ModelMapper") {
		t.Errorf("external dependency not recorded: %v", impl.Metadata)
	}
	// Package-private single constructor.
	g.mustEdge(t, g.node(t, "OrderCleanupJob"), g.node(t, "OrderRepository"), EdgeDependsOn, "")
}

func TestJavaCallResolution(t *testing.T) {
	_, _, snap := springShop(t)
	g := indexSnapshot(snap)

	get := g.node(t, "OrderController.getOrder")
	g.mustEdge(t, get, g.node(t, "OrderService.findOrder"), EdgeCalls, ResolutionTypeResolved)
	d := g.mustEdge(t, get, g.node(t, "OrderServiceImpl.findOrder"), EdgeCalls, ResolutionDispatch)
	if d.Confidence != confDispatchUnique || d.Evidence != EvidenceInferred {
		t.Errorf("unique dispatch: %+v", d)
	}

	place := g.node(t, "OrderServiceImpl.placeOrder")
	g.mustEdge(t, place, g.node(t, "OrderServiceImpl.validate"), EdgeCalls, ResolutionSameClass)
	save := g.node(t, "OrderRepository.save")
	if save.Metadata["inherited_from"] != "JpaRepository" {
		t.Errorf("synthetic save: %v", save.Metadata)
	}
	g.mustEdge(t, place, save, EdgeCalls, ResolutionFramework)
	g.mustEdge(t, save, g.node(t, "Order"), EdgeWritesTo, ResolutionFramework)
	g.mustEdge(t, place, g.node(t, "CustomerRepository.findById"), EdgeCalls, ResolutionFramework)
	// Saved is a typed local; order is a var initialised with new Order(customer).
	g.mustEdge(t, place, g.node(t, "Order.total"), EdgeCalls, ResolutionTypeResolved)
	g.mustEdge(t, place, g.node(t, "Order.addItem"), EdgeCalls, ResolutionTypeResolved)
	g.mustEdge(t, place, g.node(t, "Customer.getEmail"), EdgeCalls, ResolutionTypeResolved)

	// new Order(customer) picks the one-argument constructor.
	var ctor Node
	for _, n := range g.nodes {
		if n.Metadata["class"] == "Order" && n.Metadata["constructor"] == "true" && strings.Contains(n.Signature, "Customer") {
			ctor = n
		}
	}
	g.mustEdge(t, place, ctor, EdgeCalls, ResolutionTypeResolved)

	// Two payment clients: the interface call is resolved, the implementation is not chosen.
	charge := g.node(t, "PaymentClient.charge")
	g.mustEdge(t, place, charge, EdgeCalls, ResolutionTypeResolved)
	for _, impl := range []string{"StripePaymentClient.charge", "FakePaymentClient.charge"} {
		e := g.mustEdge(t, place, g.node(t, impl), EdgeCalls, ResolutionDispatch)
		if e.Confidence >= minTraversalConfidence {
			t.Errorf("ambiguous dispatch to %s has confidence %.2f", impl, e.Confidence)
		}
	}
	if !strings.Contains(place.Metadata["unresolved_calls"], "2 implementations") {
		t.Errorf("ambiguity not reported: %q", place.Metadata["unresolved_calls"])
	}

	// A chained call through a framework method's return type.
	cancel := g.node(t, "OrderServiceImpl.cancelOrder")
	g.mustEdge(t, cancel, g.node(t, "Order.getStatus"), EdgeCalls, ResolutionTypeResolved)
	g.mustEdge(t, cancel, g.node(t, "OrderServiceImpl.findOrder"), EdgeCalls, ResolutionSameClass)
	if strings.Contains(cancel.Metadata["unresolved_calls"], "mapper") {
		t.Errorf("a call on a library type is external, not unresolved: %q", cancel.Metadata["unresolved_calls"])
	}

	// A lambda parameter's type is inferred by javac, not by us: unresolved.
	if v := g.node(t, "OrderServiceImpl.validate"); !strings.Contains(v.Metadata["unresolved_calls"], "i.getPriceCents()") {
		t.Errorf("lambda receiver should be unresolved: %v", v.Metadata)
	}
}

func TestSpringEndpointsAndSecurity(t *testing.T) {
	_, _, snap := springShop(t)
	g := indexSnapshot(snap)

	for ep, handler := range map[string]string{
		"GET /api/orders/{id}":    "OrderController.getOrder",
		"POST /api/orders":        "OrderController.create",
		"DELETE /api/orders/{id}": "OrderController.cancel",
	} {
		e := g.mustEdge(t, g.node(t, ep), g.node(t, handler), EdgeRoutesTo, ResolutionAnnotation)
		if e.Evidence != EvidenceDirect || e.Confidence != 1 {
			t.Errorf("%s: %+v", ep, e)
		}
		if r := g.node(t, ep).Metadata["security_rule"]; !strings.HasPrefix(r, "hasRole(USER)") {
			t.Errorf("%s security rule = %q", ep, r)
		}
	}
	if s := g.node(t, "DELETE /api/orders/{id}").Metadata["method_security"]; s != "@PreAuthorize(hasRole('ADMIN'))" {
		t.Errorf("method security = %q", s)
	}
	// The line-pattern route detector must not add prefix-less duplicates.
	for id := range g.nodes {
		if strings.HasPrefix(id, "endpoint:") && !strings.Contains(id, "/api/orders") {
			t.Errorf("unexpected endpoint %s", id)
		}
	}
}

func TestJPAAndSpringData(t *testing.T) {
	_, _, snap := springShop(t)
	g := indexSnapshot(snap)
	order, item, customer := g.node(t, "Order"), g.node(t, "OrderItem"), g.node(t, "Customer")
	if order.Kind != KindModel || order.Metadata["table"] != "orders" || item.Metadata["table"] != "order_item" {
		t.Errorf("entities: %v %v", order.Metadata, item.Metadata)
	}
	g.mustEdge(t, order, Node{ID: "db:table:orders"}, EdgeReferences, ResolutionAnnotation)
	g.mustEdge(t, item, Node{ID: "db:table:order_item"}, EdgeReferences, ResolutionNaming)
	if e := g.mustEdge(t, order, customer, EdgeReferences, ""); e.Metadata["relation"] != "ManyToOne" {
		t.Errorf("Order.customer: %v", e.Metadata)
	}
	if e := g.mustEdge(t, order, item, EdgeReferences, ""); e.Metadata["relation"] != "OneToMany" || e.Metadata["mapped_by"] != "order" {
		t.Errorf("Order.items: %v", e.Metadata)
	}
	repo := g.node(t, "OrderRepository")
	if e := g.mustEdge(t, repo, order, EdgeReferences, ""); e.Metadata["relation"] != "manages_entity" {
		t.Errorf("repository entity: %v", e.Metadata)
	}
	g.mustEdge(t, g.node(t, "OrderRepository.findByCustomerEmail"), order, EdgeReadsFrom, ResolutionDerivedQuery)
	g.mustEdge(t, g.node(t, "OrderRepository.findWithItemsByStatus"), order, EdgeReadsFrom, ResolutionJPQL)
	g.mustEdge(t, g.node(t, "OrderRepository.purgeCancelled"), order, EdgeWritesTo, ResolutionNativeQuery)
}

func TestSpringConfigurationKeys(t *testing.T) {
	_, _, snap := springShop(t)
	g := indexSnapshot(snap)
	cfg := func(key string) Node {
		n, ok := g.nodes["config:"+key]
		if !ok {
			t.Fatalf("config key %s missing", key)
		}
		return n
	}
	if n := cfg("shop.orders.max-items"); n.FilePath != "src/main/resources/application.yml" || n.LineNumber != 11 {
		t.Errorf("max-items defined at %s:%d", n.FilePath, n.LineNumber)
	}
	g.mustEdge(t, g.node(t, "OrderServiceImpl"), cfg("shop.orders.max-items"), EdgeReferences, ResolutionPropertyKey)
	g.mustEdge(t, g.node(t, "ShopProperties"), cfg("shop.orders.default-currency"), EdgeReferences, ResolutionPropertyKey)
	if n := cfg("shop.orders.express-shipping"); !strings.HasPrefix(n.Metadata["defined_in"], "not found") {
		t.Errorf("an undefined key must say so: %v", n.Metadata)
	}
	g.mustEdge(t, g.node(t, "StripePaymentClient"), cfg("payment.stripe.api-key"), EdgeReferences, ResolutionPropertyKey)
	// Values are never copied into the graph.
	for _, n := range g.nodes {
		for _, v := range n.Metadata {
			if strings.Contains(v, "STRIPE_KEY") || strings.Contains(v, "jdbc:") {
				t.Errorf("configuration value leaked into %s: %q", n.ID, v)
			}
		}
	}
}

func TestJavaTestLinks(t *testing.T) {
	_, _, snap := springShop(t)
	g := indexSnapshot(snap)
	unit := g.node(t, "OrderServiceImplTest.placeOrderSavesAndCharges")
	if unit.Kind != KindTest {
		t.Errorf("@Test method kind = %s", unit.Kind)
	}
	g.mustEdge(t, unit, g.node(t, "OrderServiceImpl.placeOrder"), EdgeTests, ResolutionCalls)
	// Stubbing a mock is not testing it.
	if g.edge(unit.ID, g.node(t, "OrderRepository.save").ID, EdgeTests) != nil {
		t.Error("a test that stubs repository.save does not test it")
	}
	g.mustEdge(t, g.node(t, "OrderServiceImplTest"), g.node(t, "OrderServiceImpl"), EdgeTests, ResolutionAnnotation)

	g.mustEdge(t, g.node(t, "OrderControllerTest.getsAnOrder"), g.node(t, "GET /api/orders/{id}"), EdgeTests, ResolutionURLMatch)
	g.mustEdge(t, g.node(t, "OrderControllerTest.cancelNeedsAdmin"), g.node(t, "DELETE /api/orders/{id}"), EdgeTests, ResolutionURLMatch)
	if g.edge(g.node(t, "OrderControllerTest.getsAnOrder").ID, g.node(t, "DELETE /api/orders/{id}").ID, EdgeTests) != nil {
		t.Error("a GET request matched a DELETE endpoint")
	}
	g.mustEdge(t, g.node(t, "OrderControllerTest"), g.node(t, "OrderController"), EdgeTests, ResolutionAnnotation)
	g.mustEdge(t, g.node(t, "OrderRepositoryTest.findsNothingForUnknownEmail"), g.node(t, "OrderRepository.findByCustomerEmail"), EdgeTests, ResolutionCalls)
	g.mustEdge(t, g.node(t, "OrderRepositoryTest"), g.node(t, "OrderRepository"), EdgeTests, ResolutionNaming)
}

func TestSpringScheduledJob(t *testing.T) {
	_, _, snap := springShop(t)
	g := indexSnapshot(snap)
	purge := g.node(t, "OrderCleanupJob.purge")
	found := false
	for _, e := range g.edges {
		if e.Kind == EdgeSchedules && e.TargetID == purge.ID && g.nodes[e.SourceID].Metadata["schedule"] == "0 0 3 * * *" {
			found = true
		}
	}
	if !found {
		t.Error("@Scheduled job not linked")
	}
	g.mustEdge(t, purge, g.node(t, "OrderRepository.purgeCancelled"), EdgeCalls, ResolutionTypeResolved)
}

// TestTraceEndpointExecution is the first acceptance question: trace a REST
// endpoint through controller, service, repository and entity, with tests,
// and say what could not be followed.
func TestTraceEndpointExecution(t *testing.T) {
	database, _, _ := springShop(t)
	ctx := context.Background()
	for _, ref := range []string{"GET /api/orders/{id}", "GET /api/orders/42", "endpoint:GET:/api/orders/{id}"} {
		id, err := ResolveNodeRef(ctx, database, ref)
		if err != nil || id != "endpoint:GET:/api/orders/{id}" {
			t.Fatalf("ResolveNodeRef(%q) = %q, %v", ref, id, err)
		}
	}
	if _, err := ResolveNodeRef(ctx, database, "/api/orders/{id}"); err == nil || !strings.Contains(err.Error(), "give the HTTP method") {
		t.Errorf("a path shared by two verbs should be ambiguous, got %v", err)
	}

	flow, err := TraverseExecutionFlow(ctx, database, "endpoint:GET:/api/orders/{id}", 6)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, s := range flow.Steps {
		steps = append(steps, DisplayName(s.Node))
	}
	want := []string{"OrderController.getOrder", "OrderService.findOrder", "OrderServiceImpl.findOrder", "OrderRepository.findById", "Order"}
	for _, w := range want {
		if !contains(steps, w) {
			t.Errorf("flow misses %s: %v", w, steps)
		}
	}
	var tests []string
	for _, n := range flow.RelatedTests {
		tests = append(tests, DisplayName(n))
	}
	if !contains(tests, "OrderControllerTest.getsAnOrder") {
		t.Errorf("related tests = %v", tests)
	}
	text := FormatFlow(flow)
	for _, s := range []string{"interface-dispatch", "framework-inherited", "hasRole(USER)", "OrderControllerTest.getsAnOrder"} {
		if !strings.Contains(text, s) {
			t.Errorf("formatted flow lacks %q:\n%s", s, text)
		}
	}
	t.Logf("\n%s", text)

	post, err := TraverseExecutionFlow(ctx, database, "endpoint:POST:/api/orders", 6)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(post.Unresolved, "\n")
	if !strings.Contains(joined, "2 implementations") || !strings.Contains(joined, "i.getPriceCents()") {
		t.Errorf("POST flow should report the ambiguous and unresolved calls, got:\n%s", joined)
	}
	t.Logf("\n%s", FormatFlow(post))
}

// TestImpactOfServiceMethod is the second acceptance question: what may be
// affected by changing a service method.
func TestImpactOfServiceMethod(t *testing.T) {
	database, root, _ := springShop(t)
	ctx := context.Background()
	res, err := AnalyzeBlast(ctx, database, root, "OrderServiceImpl.placeOrder")
	if err != nil || res == nil {
		t.Fatalf("blast: %v %v", res, err)
	}
	if res.TotalDefinitions != 1 {
		t.Fatalf("the qualifier should select the implementation only, got %d definitions", res.TotalDefinitions)
	}
	def := res.Definitions[0]
	var callers, entries, tests []string
	for _, n := range def.DirectCallers {
		callers = append(callers, DisplayName(n))
	}
	for _, n := range def.EntryPoints {
		entries = append(entries, n.Label)
	}
	for _, n := range def.TestsToRun {
		tests = append(tests, DisplayName(n))
	}
	if !contains(callers, "OrderController.create") {
		t.Errorf("direct callers = %v", callers)
	}
	if !contains(entries, "POST /api/orders") {
		t.Errorf("entry points = %v", entries)
	}
	if !contains(tests, "OrderServiceImplTest.placeOrderSavesAndCharges") {
		t.Errorf("tests = %v", tests)
	}
	for _, bad := range []string{"OrderControllerTest.getsAnOrder", "OrderControllerTest.cancelNeedsAdmin"} {
		if contains(tests, bad) {
			t.Errorf("%s exercises other endpoints and has no evidence of reaching placeOrder", bad)
		}
	}
	t.Logf("\n%s", res.Format())

	items, err := Relationships(ctx, database, "implementations", "PaymentClient")
	if err != nil || len(items) != 2 {
		t.Errorf("implementations of PaymentClient: %v %v", items, err)
	}
}

// TestJavaIncrementalChanges edits, deletes and renames files and checks the
// graph follows after an incremental sync.
func TestJavaIncrementalChanges(t *testing.T) {
	database, root, _ := springShop(t)
	ctx := context.Background()
	ctrl := filepath.Join(root, "src/main/java/com/acme/shop/order/OrderController.java")
	data, _ := os.ReadFile(ctrl)
	edited := strings.Replace(string(data), "    @PostMapping", "    @GetMapping(\"/recent\")\n    public Order recent() {\n        return orderService.findOrder(1L);\n    }\n\n    @PostMapping", 1)
	if err := os.WriteFile(ctrl, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	payment := filepath.Join(root, "src/main/java/com/acme/shop/payment")
	if err := os.Remove(filepath.Join(payment, "FakePaymentClient.java")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(payment, "stripe"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(payment, "StripePaymentClient.java")
	moved, _ := os.ReadFile(old)
	moved = []byte(strings.Replace(string(moved), "package com.acme.shop.payment;", "package com.acme.shop.payment.stripe;\n\nimport com.acme.shop.payment.PaymentClient;", 1))
	if err := os.WriteFile(filepath.Join(payment, "stripe", "StripePaymentClient.java"), moved, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}

	if _, err := indexer.Sync(ctx, database, root); err != nil {
		t.Fatal(err)
	}
	if stale, err := IsStale(ctx, database); err != nil || !stale {
		t.Fatalf("graph should be stale after the sync: %v %v", stale, err)
	}
	if err := EnsureFresh(ctx, database, root); err != nil {
		t.Fatal(err)
	}
	snap, err := LoadGraph(ctx, database, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	g := indexSnapshot(snap)
	g.mustEdge(t, g.node(t, "GET /api/orders/recent"), g.node(t, "OrderController.recent"), EdgeRoutesTo, ResolutionAnnotation)
	for id, n := range g.nodes {
		if strings.Contains(n.FilePath, "FakePaymentClient") || strings.Contains(id, "payment/StripePaymentClient.java") {
			t.Errorf("node of a deleted or moved file survived: %s", id)
		}
	}
	for _, e := range g.edges {
		if _, ok := g.nodes[e.SourceID]; !ok {
			t.Errorf("dangling edge source %s", e.SourceID)
		}
	}
	// One implementation left, now in another package: dispatch is unique again.
	stripe := g.node(t, "StripePaymentClient.charge")
	if !strings.HasSuffix(stripe.FilePath, "payment/stripe/StripePaymentClient.java") {
		t.Errorf("moved class at %s", stripe.FilePath)
	}
	e := g.mustEdge(t, g.node(t, "OrderServiceImpl.placeOrder"), stripe, EdgeCalls, ResolutionDispatch)
	if e.Confidence != confDispatchUnique {
		t.Errorf("dispatch confidence after removing the other implementation = %.2f", e.Confidence)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
