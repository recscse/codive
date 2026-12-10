package change

import "testing"

func TestParseAffectedSymbol(t *testing.T) {
	tests := []struct {
		input string
		kind string
		name string
		line int
		ok bool
	}{
		{"[function] Serve (L12)", "function", "Serve", 12, true},
		{"[method] OrderService.placeOrder (L41)", "method", "OrderService.placeOrder", 41, true},
		{"[class] PaymentClient (L3)", "class", "PaymentClient", 3, true},
		{"[function] bad (L0)", "", "", 0, false},
		{"function Serve (L12)", "", "", 0, false},
		{"[function] Serve", "", "", 0, false},
		{"[function]  (L12)", "", "", 0, false},
	}
	for _, tt := range tests {
		kind, name, line, ok := parseAffectedSymbol(tt.input)
		if kind != tt.kind || name != tt.name || line != tt.line || ok != tt.ok {
			t.Errorf("parseAffectedSymbol(%q) = (%q, %q, %d, %v), want (%q, %q, %d, %v)",
				tt.input, kind, name, line, ok, tt.kind, tt.name, tt.line, tt.ok)
		}
	}
}
