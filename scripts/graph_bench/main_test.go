package main

import (
	"reflect"
	"testing"

	"github.com/recscse/codive/internal/graph"
)

func TestNodeKindsCountsEveryKind(t *testing.T) {
	nodes := []graph.Node{
		{Kind: graph.KindFile},
		{Kind: graph.KindFunction},
		{Kind: graph.KindFunction},
	}
	got := nodeKinds(nodes)
	want := map[string]int{"file": 1, "function": 2}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nodeKinds() = %#v, want %#v", got, want)
	}
}

func TestEdgeKindsCountsEveryKind(t *testing.T) {
	edges := []graph.Edge{
		{Kind: graph.EdgeCalls},
		{Kind: graph.EdgeContains},
		{Kind: graph.EdgeCalls},
	}
	got := edgeKinds(edges)
	want := map[string]int{"CALLS": 2, "CONTAINS": 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("edgeKinds() = %#v, want %#v", got, want)
	}
}

func TestSortedCountsReturnsIndependentMap(t *testing.T) {
	input := map[string]int{"z": 2, "a": 1}
	got := sortedCounts(input)
	got["a"] = 99
	if input["a"] != 1 {
		t.Fatal("sortedCounts modified its input")
	}
	if !reflect.DeepEqual(sortedCounts(input), input) {
		t.Fatalf("sortedCounts() = %#v, want %#v", sortedCounts(input), input)
	}
}
