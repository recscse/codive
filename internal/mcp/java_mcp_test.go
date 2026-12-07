package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/recscse/codive/internal/db"
	"github.com/recscse/codive/internal/indexer"
)

// springServer indexes the Spring Boot fixture and serves it over MCP.
func springServer(t *testing.T) *Server {
	t.Helper()
	root := t.TempDir()
	// A git root keeps workspace resolution on the fixture.
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join("..", "graph", "testdata", "springshop")
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(root, rel), 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(root, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(filepath.Join(root, ".codive", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := indexer.Rebuild(context.Background(), database, root, nil); err != nil {
		t.Fatal(err)
	}
	s := NewServer(root, database, "test-version")
	t.Cleanup(func() {
		s.Close()
		database.Close()
	})
	return s
}

// callTool sends one tools/call and returns the text and whether it failed.
func callTool(t *testing.T, s *Server, name string, args map[string]any) (string, bool) {
	t.Helper()
	req, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	var out strings.Builder
	if err := s.Serve(strings.NewReader(string(req)+"\n"), &out); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var resp struct {
		Result *struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out.String()), &resp); err != nil {
		t.Fatalf("%s: bad response %q: %v", name, out.String(), err)
	}
	if resp.Error != nil {
		return resp.Error.Message, true
	}
	if resp.Result == nil || len(resp.Result.Content) == 0 {
		t.Fatalf("%s: empty result %s", name, out.String())
	}
	return resp.Result.Content[0].Text, resp.Result.IsError
}

func mustContain(t *testing.T, label, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("%s: missing %q in:\n%s", label, p, text)
		}
	}
}

func TestJavaSpringOverMCP(t *testing.T) {
	s := springServer(t)

	// Discovery: the new tool is listed with its schema.
	var out strings.Builder
	if err := s.Serve(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	mustContain(t, "tools/list", out.String(), `"get_relationships"`, `"implementations"`, `"format"`)

	// Acceptance 1: trace a REST endpoint, by a concrete request path.
	text, failed := callTool(t, s, "get_execution_flow", map[string]any{"node_id": "GET /api/orders/42", "format": "text"})
	if failed {
		t.Fatalf("flow failed: %s", text)
	}
	mustContain(t, "flow", text,
		"OrderController.getOrder", "OrderService.findOrder", "OrderServiceImpl.findOrder [method]", "OrderRepository.findById",
		"Order [model", "interface-dispatch", "OrderControllerTest.getsAnOrder", "[url-match]")
	t.Logf("get_execution_flow:\n%s", text)

	// JSON stays the default, for existing clients.
	text, _ = callTool(t, s, "get_execution_flow", map[string]any{"node_id": "POST /api/orders"})
	var flow map[string]any
	if err := json.Unmarshal([]byte(text), &flow); err != nil {
		t.Fatalf("default flow output is not JSON: %v", err)
	}
	if u, _ := flow["unresolved"].([]any); len(u) == 0 {
		t.Errorf("POST flow should list unresolved calls: %s", text)
	}

	// Acceptance 2: impact of changing a service method.
	text, _ = callTool(t, s, "blast_radius", map[string]any{"symbol": "OrderServiceImpl.placeOrder"})
	mustContain(t, "blast", text, "1 definition(s)", "OrderController.create", "Affected entry points", "POST /api/orders",
		"OrderServiceImplTest.placeOrderSavesAndCharges", "Java callers come from the syntax tree")
	t.Logf("blast_radius:\n%s", text)

	for _, c := range []struct {
		args  map[string]any
		parts []string
	}{
		{map[string]any{"relation": "implementations", "symbol": "PaymentClient"}, []string{"2 implementations", "StripePaymentClient", "FakePaymentClient"}},
		{map[string]any{"relation": "subclasses", "symbol": "BaseEntity"}, []string{"Order", "OrderItem", "Customer"}},
		{map[string]any{"relation": "dependencies", "symbol": "OrderServiceImpl"}, []string{"OrderRepository", "injection=lombok-constructor", "ModelMapper", "shop.orders.max-items"}},
		{map[string]any{"relation": "dependents", "symbol": "OrderService"}, []string{"OrderController", "injection=constructor"}},
		{map[string]any{"relation": "endpoints"}, []string{"GET /api/orders/{id}", "handler=OrderController.getOrder", "security_rule=hasRole(USER)"}},
		{map[string]any{"relation": "components", "symbol": "service"}, []string{"OrderServiceImpl"}},
		{map[string]any{"relation": "entities"}, []string{"Order", "table=orders", "OrderItem", "table=order_item"}},
		{map[string]any{"relation": "dependencies", "symbol": "Order"}, []string{"ManyToOne", "OneToMany", "maps_to_table"}},
		{map[string]any{"relation": "config"}, []string{"shop.orders.max-items", "application.yml"}},
		{map[string]any{"relation": "tests", "symbol": "OrderController"}, []string{"OrderControllerTest", "annotation"}},
	} {
		text, failed := callTool(t, s, "get_relationships", c.args)
		if failed {
			t.Errorf("get_relationships %v failed: %s", c.args, text)
			continue
		}
		mustContain(t, fmt.Sprint(c.args), text, c.parts...)
	}

	text, _ = callTool(t, s, "find_callees", map[string]any{"symbol": "OrderServiceImpl.placeOrder"})
	mustContain(t, "find_callees", text, "Java call graph", "OrderServiceImpl.validate", "same-class", "OrderRepository.save", "framework-inherited",
		"PaymentClient.charge", "Calls not resolved", "2 implementations")

	text, _ = callTool(t, s, "find_tests_for", map[string]any{"target": "OrderServiceImpl.placeOrder"})
	mustContain(t, "find_tests_for", text, "OrderServiceImplTest.placeOrderSavesAndCharges", "calls")

	// An interface method without modifiers is now a symbol.
	text, _ = callTool(t, s, "find_symbol", map[string]any{"query": "findByCustomerEmail"})
	mustContain(t, "find_symbol", text, "OrderRepository.java")

	// Errors are explicit.
	text, failed = callTool(t, s, "get_relationships", map[string]any{"relation": "callers-of-everything", "symbol": "X"})
	if !failed || !strings.Contains(text, "unknown relation") {
		t.Errorf("bad relation: %v %s", failed, text)
	}
	text, failed = callTool(t, s, "get_execution_flow", map[string]any{"node_id": "/api/orders/{id}"})
	if !failed || !strings.Contains(text, "give the HTTP method") {
		t.Errorf("ambiguous endpoint: %v %s", failed, text)
	}
	text, failed = callTool(t, s, "get_relationships", map[string]any{"relation": "implementations"})
	if !failed || !strings.Contains(text, "needs a symbol") {
		t.Errorf("missing symbol: %v %s", failed, text)
	}
}
