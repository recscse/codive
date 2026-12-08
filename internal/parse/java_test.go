package parse

import (
	"testing"
)

const javaSample = `package com.acme.orders;

import com.acme.users.UserRepository;
import java.util.*;
import static org.junit.Assert.assertEquals;

@RestController
@RequestMapping(value = {"/api/orders", "/v1/orders"})
public class OrderController extends Base<String> implements Api, Other<Long> {
    private final OrderService orderService;
    @Autowired private UserRepository users;
    @Value("${app.limit:10}") int limit;
    private static final int MAX = 3;

    public OrderController(OrderService s) { this.orderService = s; }

    @GetMapping(value = "/{id}", produces = "x")
    @PreAuthorize("hasRole('ADMIN')")
    public ResponseEntity<Order> get(@PathVariable Long id, List<String> xs) {
        var o = orderService.find(id);
        Order other = new Order();
        this.orderService.save(other).getId();
        helper(1);
        xs.forEach(this::helper);
        for (String x : xs) { x.trim(); }
        return ResponseEntity.ok(o);
    }

    void helper(int n) {}

    static class Inner { void deep() {} }
}

interface Api extends A, B {
    Optional<Order> findByEmail(String email);
}

enum Color { RED; void paint() {} }

record Point(int x, int y) {}
`

func TestExtractJavaStructure(t *testing.T) {
	f, err := ExtractJava([]byte(javaSample))
	if err != nil {
		t.Fatal(err)
	}
	if f.HasErrors {
		t.Fatal("sample parsed with errors")
	}
	if f.Package != "com.acme.orders" {
		t.Errorf("package = %q", f.Package)
	}
	if len(f.Imports) != 3 {
		t.Fatalf("imports = %+v", f.Imports)
	}
	if f.Imports[0].Path != "com.acme.users.UserRepository" || f.Imports[0].Static || f.Imports[0].Wildcard {
		t.Errorf("single import = %+v", f.Imports[0])
	}
	if f.Imports[1].Path != "java.util" || !f.Imports[1].Wildcard {
		t.Errorf("wildcard import = %+v", f.Imports[1])
	}
	if f.Imports[2].Path != "org.junit.Assert.assertEquals" || !f.Imports[2].Static {
		t.Errorf("static import = %+v", f.Imports[2])
	}

	byName := map[string]*JavaType{}
	for _, ty := range f.Types {
		byName[ty.Qualified] = ty
	}
	for name, kind := range map[string]string{"OrderController": "class", "OrderController.Inner": "class", "Api": "interface", "Color": "enum", "Point": "record"} {
		if byName[name] == nil || byName[name].Kind != kind {
			t.Errorf("type %s: got %+v, want kind %s", name, byName[name], kind)
		}
	}

	c := byName["OrderController"]
	if c.Line != 9 {
		t.Errorf("class line = %d, want 9 (the name's line)", c.Line)
	}
	if len(c.Extends) != 1 || c.Extends[0].Name != "Base" || c.Extends[0].Args[0].Name != "String" {
		t.Errorf("extends = %+v", c.Extends)
	}
	if len(c.Implements) != 2 || c.Implements[1].Name != "Other" {
		t.Errorf("implements = %+v", c.Implements)
	}
	rm := Annotation(c.Annotations, "RequestMapping")
	if rm == nil || rm.Args["value"] != "/api/orders,/v1/orders" {
		t.Errorf("@RequestMapping = %+v", rm)
	}
	if len(c.Fields) != 4 {
		t.Fatalf("fields = %+v", c.Fields)
	}
	if c.Fields[0].Type.Name != "OrderService" || c.Fields[0].Modifiers[1] != "final" {
		t.Errorf("field 0 = %+v", c.Fields[0])
	}
	if Annotation(c.Fields[1].Annotations, "Autowired") == nil {
		t.Errorf("@Autowired missing on %+v", c.Fields[1])
	}
	if v := Annotation(c.Fields[2].Annotations, "Value"); v == nil || v.Args["value"] != "${app.limit:10}" {
		t.Errorf("@Value = %+v", v)
	}
	if !c.Fields[3].HasInit {
		t.Errorf("MAX should have an initializer")
	}

	var ctor, get *JavaMethod
	for i := range c.Methods {
		switch {
		case c.Methods[i].Constructor:
			ctor = &c.Methods[i]
		case c.Methods[i].Name == "get":
			get = &c.Methods[i]
		}
	}
	if ctor == nil || ctor.Name != "OrderController" || len(ctor.Params) != 1 || ctor.Params[0].Type.Name != "OrderService" {
		t.Fatalf("constructor = %+v", ctor)
	}
	if get == nil {
		t.Fatal("method get not found")
	}
	if get.Return.String() != "ResponseEntity<Order>" || len(get.Params) != 2 || get.Params[1].Type.String() != "List<String>" {
		t.Errorf("get signature: %s %+v", get.Return.String(), get.Params)
	}
	if !get.HasBody || get.Line != 19 || get.EndLine != 27 {
		t.Errorf("get body/lines: %v %d-%d", get.HasBody, get.Line, get.EndLine)
	}
	if gm := Annotation(get.Annotations, "GetMapping"); gm == nil || gm.Args["value"] != "/{id}" || gm.Args["produces"] != "x" {
		t.Errorf("@GetMapping = %+v", gm)
	}

	calls := map[string]JavaCall{}
	for _, cl := range get.Calls {
		if cl.Kind != "ref" {
			calls[cl.Name] = cl
		}
	}
	if cl := calls["find"]; cl.Receiver == nil || cl.Receiver.Kind != ExprName || cl.Receiver.Name != "orderService" || cl.Args != 1 {
		t.Errorf("find call = %+v", cl)
	}
	if cl := calls["getId"]; cl.Receiver == nil || cl.Receiver.Kind != ExprCall || cl.Receiver.Call.Name != "save" {
		t.Errorf("chained call = %+v", cl)
	}
	if cl := calls["save"]; cl.Receiver == nil || cl.Receiver.Kind != ExprField || cl.Receiver.Object.Kind != ExprThis {
		t.Errorf("this.field call = %+v", cl)
	}
	if cl := calls["helper"]; cl.Receiver != nil || cl.Args != 1 {
		t.Errorf("unqualified call = %+v", cl)
	}
	if cl := calls["Order"]; cl.Kind != "new" {
		t.Errorf("constructor call = %+v", cl)
	}
	refs := 0
	for _, cl := range get.Calls {
		if cl.Kind == "ref" && cl.Name == "helper" && cl.Receiver.Kind == ExprThis {
			refs++
		}
	}
	if refs != 1 {
		t.Errorf("method reference this::helper not found in %+v", get.Calls)
	}

	locals := map[string]JavaLocal{}
	for _, l := range get.Locals {
		locals[l.Name] = l
	}
	if l := locals["o"]; l.Type.Name != "var" || l.Init == nil || l.Init.Kind != ExprCall {
		t.Errorf("var local = %+v", l)
	}
	if l := locals["other"]; l.Type.Name != "Order" {
		t.Errorf("typed local = %+v", l)
	}
	if l := locals["x"]; l.Type.Name != "String" {
		t.Errorf("enhanced-for variable = %+v", l)
	}

	api := byName["Api"]
	if len(api.Extends) != 2 || len(api.Methods) != 1 || api.Methods[0].HasBody || api.Methods[0].Return.String() != "Optional<Order>" {
		t.Errorf("interface = %+v", api)
	}
	if p := byName["Point"]; len(p.Fields) != 2 || p.Fields[1].Name != "y" {
		t.Errorf("record components = %+v", p.Fields)
	}
	if e := byName["Color"]; len(e.Methods) != 1 || e.Methods[0].Name != "paint" {
		t.Errorf("enum methods = %+v", e.Methods)
	}
}

func TestExtractJavaRecoversFromSyntaxErrors(t *testing.T) {
	f, err := ExtractJava([]byte("package p;\nclass A {\n  void ok() {}\n  void broken( {\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !f.HasErrors {
		t.Error("a file with a syntax error should report HasErrors")
	}
}

func TestExtractJavaConcurrent(t *testing.T) {
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			f, err := ExtractJava([]byte(javaSample))
			if err == nil && len(f.Types) != 5 {
				err = errTypes(len(f.Types))
			}
			done <- err
		}()
	}
	for i := 0; i < 8; i++ {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

type errTypes int

func (e errTypes) Error() string { return "unexpected type count" }
