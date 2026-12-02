package main

import (
	"testing"
)

func TestParseSizesSortsAndRejectsDuplicates(t *testing.T) {
	got, err := parseSizes("50000,10000,100000")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{10000, 50000, 100000}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parseSizes() = %v, want %v", got, want)
		}
	}
	if _, err := parseSizes("100,100"); err == nil {
		t.Fatal("parseSizes accepted duplicate counts")
	}
	if _, err := parseSizes("0"); err == nil {
		t.Fatal("parseSizes accepted zero")
	}
}

func TestFixtureSourceHasRequestedSizeAndSearchTerm(t *testing.T) {
	for _, size := range []int{256, 257, 512, 1024} {
		source := fixtureSource(7, size)
		if len(source) != size {
			t.Fatalf("fixtureSource size = %d, want %d", len(source), size)
		}
		if !contains(source, "codivebenchmark") {
			t.Fatalf("fixtureSource(%d) is missing search term", size)
		}
	}
}

func contains(value, part string) bool {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part {
			return true
		}
	}
	return false
}

func TestPercentileUsesNearestRank(t *testing.T) {
	values := []float64{1, 2, 3, 4, 5}
	if got := percentile(values, 0.50); got != 3 {
		t.Fatalf("median = %v, want 3", got)
	}
	if got := percentile(values, 0.95); got != 5 {
		t.Fatalf("p95 = %v, want 5", got)
	}
}
