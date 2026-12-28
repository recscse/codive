package cmd

import (
	"slices"
	"testing"
)

func TestParseAffectedSymbolName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"[function] BrandNew (L3)", "BrandNew"},
		{"[method] OrderServiceImpl.placeOrder (L28)", "OrderServiceImpl.placeOrder"},
		{"plainSym", "plainSym"},
	}
	for _, tc := range cases {
		if got := parseAffectedSymbolName(tc.in); got != tc.want {
			t.Errorf("parseAffectedSymbolName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSuggestTestCommands(t *testing.T) {
	got := suggestTestCommands([]string{
		"internal/db/db_test.go",
		"internal/db/fts_path_index_test.go",
		"root_test.go",
		"src/test/java/com/acme/OrderServiceImplTest.java",
		"src/test/java/com/acme/OrderIT.java",
	})
	want := []string{
		"go test . ./internal/db",
		"mvn test -Dtest=OrderIT,OrderServiceImplTest",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("suggestTestCommands = %v, want %v", got, want)
	}
}
