package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/recscse/codive/internal/db"
)

// minTraversalConfidence keeps ambiguous guesses, such as an interface method
// with several implementers, out of traced flows and blast radius results.
const minTraversalConfidence = 0.5

func isFlowEdge(e Edge) bool {
	switch e.Kind {
	case EdgeCalls, EdgeRoutesTo, EdgeReadsFrom, EdgeWritesTo:
		return e.Confidence >= minTraversalConfidence
	}
	return false
}

func isCallerEdge(e Edge) bool {
	switch e.Kind {
	case EdgeCalls, EdgeReferences, EdgeRoutesTo:
		return e.Confidence >= minTraversalConfidence
	}
	return false
}

// TraverseExecutionFlow follows forward calls from a starting node (such as an endpoint,
// main, or handler) up to maxDepth hops, keeping track of branches, alternative paths,
// and associated unit tests.
func TraverseExecutionFlow(ctx context.Context, database *sql.DB, startID string, maxDepth int) (*ExecutionFlow, error) {
	if maxDepth <= 0 {
		maxDepth = 6
	}

	startNode, err := getNodeByID(ctx, database, startID)
	if err != nil {
		return nil, fmt.Errorf("starting node not found: %w", err)
	}

	visited := make(map[string]bool)
	var steps []FlowStep
	stepIndex := 0
	branchPoints := 0

	type queueItem struct {
		nodeID   string
		depth    int
		callEdge *Edge
	}

	queue := []queueItem{{nodeID: startID, depth: 0, callEdge: nil}}
	visited[startID] = true

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]

		node, err := getNodeByID(ctx, database, curr.nodeID)
		if err != nil {
			continue
		}

		// Find outgoing call/route edges
		outgoingEdges, err := getOutgoingEdges(ctx, database, curr.nodeID)
		if err != nil {
			outgoingEdges = nil
		}

		var branchIDs []string
		for _, edge := range outgoingEdges {
			if isFlowEdge(edge) {
				branchIDs = append(branchIDs, edge.TargetID)
			}
		}

		if len(branchIDs) > 1 {
			branchPoints++
		}

		steps = append(steps, FlowStep{
			StepIndex: stepIndex,
			Node:      *node,
			CallEdge:  curr.callEdge,
			Depth:     curr.depth,
			Branches:  branchIDs,
		})
		stepIndex++

		if curr.depth < maxDepth {
			for _, edge := range outgoingEdges {
				if isFlowEdge(edge) && !visited[edge.TargetID] {
					visited[edge.TargetID] = true
					eCopy := edge
					queue = append(queue, queueItem{
						nodeID:   edge.TargetID,
						depth:    curr.depth + 1,
						callEdge: &eCopy,
					})
				}
			}
		}
	}

	// Tests of the entry point, then tests with explicit evidence for any step.
	// Explicit links carry how they were established; name matching is the fallback.
	relatedTests, _ := explicitTests(ctx, database, startNode.ID)
	if len(relatedTests) == 0 {
		relatedTests, _ = findTestsForNode(ctx, database, *startNode)
	}
	for i := range relatedTests {
		annotate(&relatedTests[i], "covers", stepName(*startNode))
	}
	for _, st := range steps[min(1, len(steps)):] {
		tests, _ := explicitTests(ctx, database, st.Node.ID)
		for _, t := range tests {
			if !containsNode(relatedTests, t.ID) {
				annotate(&t, "covers", stepName(st.Node))
				relatedTests = append(relatedTests, t)
			}
		}
	}

	// Calls along the path the graph could not follow.
	var unresolved []string
	for _, st := range steps {
		if u := st.Node.Metadata["unresolved_calls"]; u != "" {
			for _, line := range strings.Split(u, "\n") {
				unresolved = append(unresolved, fmt.Sprintf("%s (%s): %s", stepName(st.Node), st.Node.FilePath, line))
			}
		}
	}

	return &ExecutionFlow{
		EntryPoint:   *startNode,
		Steps:        steps,
		TotalSteps:   len(steps),
		MaxDepth:     maxDepth,
		BranchPoints: branchPoints,
		RelatedTests: relatedTests,
		Unresolved:   unresolved,
	}, nil
}

// stepName is a node's label qualified by its class when it has one.
func stepName(n Node) string {
	if c := n.Metadata["class"]; c != "" && n.Kind != KindEndpoint {
		return c + "." + n.Label
	}
	return n.Label
}

func annotate(n *Node, key, value string) {
	if n.Metadata == nil {
		n.Metadata = map[string]string{}
	}
	n.Metadata[key] = value
}

// explicitTests returns the tests linked to a node by a TESTS edge, with how
// each link was established.
func explicitTests(ctx context.Context, database *sql.DB, id string) ([]Node, error) {
	rows, err := database.QueryContext(ctx, `
		SELECT gn.id, gn.kind, gn.label, gn.file_path, gn.line_number, gn.end_line_number, gn.language, gn.signature, gn.metadata_json,
			ge.evidence, ge.confidence, ge.metadata_json
		FROM graph_edges ge
		JOIN graph_nodes gn ON ge.source_id = gn.id
		WHERE ge.target_id = ? AND ge.kind = 'TESTS'
		ORDER BY ge.confidence DESC, gn.file_path, gn.line_number;
	`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Node
	for rows.Next() {
		var t Node
		var kind, meta, evid, edgeMeta string
		var conf float64
		if err := rows.Scan(&t.ID, &kind, &t.Label, &t.FilePath, &t.LineNumber, &t.EndLineNumber, &t.Language, &t.Signature, &meta, &evid, &conf, &edgeMeta); err != nil {
			return nil, err
		}
		t.Kind = NodeKind(kind)
		if meta != "" {
			_ = json.Unmarshal([]byte(meta), &t.Metadata)
		}
		e := Edge{Evidence: EvidenceType(evid)}
		if edgeMeta != "" {
			_ = json.Unmarshal([]byte(edgeMeta), &e.Metadata)
		}
		annotate(&t, "test_link", EdgeResolution(e))
		annotate(&t, "test_link_confidence", fmt.Sprintf("%.2f", conf))
		out = append(out, t)
	}
	return out, rows.Err()
}

// maxImpactHops bounds the upward search for entry points and the tests that
// reach the target through its callers.
const maxImpactHops = 6

// AnalyzeImpact generates an interactive blast radius sub-graph for a target symbol.
func AnalyzeImpact(ctx context.Context, database *sql.DB, targetID string) (*ImpactReport, error) {
	targetNode, err := getNodeByID(ctx, database, targetID)
	if err != nil {
		return nil, fmt.Errorf("target node not found: %w", err)
	}

	// Direct callers, including callers of the supertype methods the target
	// implements: a call through the interface can reach it.
	directEdges, err := getIncomingEdges(ctx, database, targetID)
	if err != nil {
		return nil, err
	}
	viaSuper := make(map[string]string) // caller id -> supertype method label
	var superIDs []string
	if out, err := getOutgoingEdges(ctx, database, targetID); err == nil {
		for _, e := range out {
			if e.Kind != EdgeImplements || e.Confidence < minTraversalConfidence {
				continue
			}
			super, err := getNodeByID(ctx, database, e.TargetID)
			if err != nil || super.Kind == KindClass || super.Kind == KindInterface {
				continue
			}
			superIDs = append(superIDs, e.TargetID)
			superEdges, _ := getIncomingEdges(ctx, database, e.TargetID)
			for _, se := range superEdges {
				if se.Kind == EdgeCalls && se.SourceID != targetID {
					se.Metadata = map[string]string{"resolution": "via-supertype"}
					directEdges = append(directEdges, se)
					viaSuper[se.SourceID] = stepName(*super)
				}
			}
		}
	}

	var directCallers []Node
	callerResolutions := make(map[string]int)
	counted := make(map[string]bool)
	directMap := make(map[string]bool)
	impactedFilesMap := make(map[string]bool)
	if targetNode.FilePath != "" {
		impactedFilesMap[targetNode.FilePath] = true
	}

	// Callers in test code are tests to run, not production code at risk.
	var callingTests []Node
	seenTests := make(map[string]bool)
	classify := func(sourceID string, reason string) (*Node, bool) {
		caller, err := getNodeByID(ctx, database, sourceID)
		if err != nil {
			return nil, false
		}
		if isTestPath(caller.FilePath) {
			if !seenTests[caller.ID] {
				seenTests[caller.ID] = true
				annotate(caller, "reason", reason)
				callingTests = append(callingTests, *caller)
			}
			return nil, false
		}
		directMap[caller.ID] = true
		if caller.FilePath != "" {
			impactedFilesMap[caller.FilePath] = true
		}
		return caller, true
	}

	for _, e := range directEdges {
		if isCallerEdge(e) && !directMap[e.SourceID] {
			if caller, ok := classify(e.SourceID, "calls "+stepName(*targetNode)); ok {
				if !counted[e.SourceID] {
					counted[e.SourceID] = true
					callerResolutions[EdgeResolution(e)]++
				}
				if s := viaSuper[caller.ID]; s != "" {
					annotate(caller, "reason", "calls "+s+", which this implements")
				}
				directCallers = append(directCallers, *caller)
			}
		}
	}

	// Transitive callers (depth 2)
	var transitiveCallers []Node
	for _, dc := range directCallers {
		secondHopEdges, _ := getIncomingEdges(ctx, database, dc.ID)
		for _, e2 := range secondHopEdges {
			if isCallerEdge(e2) && !directMap[e2.SourceID] && e2.SourceID != targetID {
				if caller, ok := classify(e2.SourceID, "calls "+stepName(dc)+", which reaches "+stepName(*targetNode)); ok {
					transitiveCallers = append(transitiveCallers, *caller)
				}
			}
		}
	}

	// Risk level heuristic
	riskLevel := "LOW"
	totalCallers := len(directCallers) + len(transitiveCallers)
	if totalCallers > 10 || len(impactedFilesMap) > 5 {
		riskLevel = "HIGH"
	} else if totalCallers > 3 || len(impactedFilesMap) > 2 {
		riskLevel = "MEDIUM"
	}

	// Convert file map to slice
	var impactedFiles []string
	for f := range impactedFilesMap {
		impactedFiles = append(impactedFiles, f)
	}
	sort.Strings(impactedFiles)

	// Tests
	tests, _ := findTestsForNode(ctx, database, *targetNode)
	for i := range tests {
		if tests[i].Metadata["reason"] == "" {
			annotate(&tests[i], "reason", "linked to "+stepName(*targetNode))
		}
	}
	for _, t := range callingTests {
		if !containsNode(tests, t.ID) {
			tests = append(tests, t)
		}
	}

	// Entry points and the tests of everything on the way up to them.
	entryPoints, upTests := upstream(ctx, database, append([]string{targetID}, superIDs...))
	for _, t := range upTests {
		if !containsNode(tests, t.ID) {
			tests = append(tests, t)
		}
	}

	return &ImpactReport{
		TargetNode:    *targetNode,
		RiskLevel:     riskLevel,
		DirectCallers: directCallers,
		Transitive:    transitiveCallers,
		ImpactedFiles: impactedFiles,
		TestsToRun:    tests,

		CallerResolutions: callerResolutions,
		EntryPoints:       entryPoints,
		PossibleCallers:   possibleCallers(ctx, database, *targetNode),
	}, nil
}

// upstream walks caller edges up from start, at most maxImpactHops, and
// returns the entry points reached (endpoints, schedulers) and the tests
// explicitly linked to any node on the way, each with the reason.
func upstream(ctx context.Context, database *sql.DB, start []string) (entries, tests []Node) {
	seen := make(map[string]bool)
	frontier := start
	for _, id := range start {
		seen[id] = true
	}
	seenTest := make(map[string]bool)
	for hop := 0; hop <= maxImpactHops && len(frontier) > 0; hop++ {
		var next []string
		for _, id := range frontier {
			node, err := getNodeByID(ctx, database, id)
			if err != nil {
				continue
			}
			if node.Kind == KindEndpoint || node.Kind == KindScheduler {
				entries = append(entries, *node)
			}
			if hop > 0 {
				ts, _ := explicitTests(ctx, database, id)
				for _, t := range ts {
					if !seenTest[t.ID] {
						seenTest[t.ID] = true
						annotate(&t, "reason", fmt.Sprintf("tests %s, which reaches the target (%d hop(s))", stepName(*node), hop))
						tests = append(tests, t)
					}
				}
			}
			in, _ := getIncomingEdges(ctx, database, id)
			for _, e := range in {
				if (isCallerEdge(e) || e.Kind == EdgeSchedules) && !seen[e.SourceID] {
					seen[e.SourceID] = true
					next = append(next, e.SourceID)
				}
			}
		}
		frontier = next
	}
	return entries, tests
}

// possibleCallers lists call sites recorded as unresolved whose method name
// is the target's: the graph cannot say whether they call it.
func possibleCallers(ctx context.Context, database *sql.DB, target Node) []string {
	if target.Kind != KindMethod && target.Kind != KindFunction {
		return nil
	}
	pattern := "%." + target.Label + "()%"
	rows, err := database.QueryContext(ctx, `
		SELECT label, file_path, metadata_json FROM graph_nodes
		WHERE metadata_json LIKE '%unresolved_calls%' AND metadata_json LIKE ?;`, pattern)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var label, file, meta string
		if rows.Scan(&label, &file, &meta) != nil {
			continue
		}
		var md map[string]string
		if json.Unmarshal([]byte(meta), &md) != nil {
			continue
		}
		for _, line := range strings.Split(md["unresolved_calls"], "\n") {
			if strings.Contains(line, "."+target.Label+"()") {
				name := label
				if c := md["class"]; c != "" {
					name = c + "." + label
				}
				out = append(out, fmt.Sprintf("%s (%s) %s", name, file, line))
			}
		}
	}
	return out
}

// EdgeResolution says how an edge was established. Edges from the tree-sitter
// pass carry it in their metadata. The rest come from the Go type checker:
// "type-checked" when the target is certain, "inferred" for guesses such as
// interface implementers.
func EdgeResolution(e Edge) string {
	if r := e.Metadata["resolution"]; r != "" {
		return r
	}
	if e.Evidence == EvidenceDirect {
		return "type-checked"
	}
	return "inferred"
}

func containsNode(nodes []Node, id string) bool {
	for _, n := range nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}

func getNodeByID(ctx context.Context, database *sql.DB, id string) (*Node, error) {
	row := database.QueryRowContext(ctx, `
		SELECT id, kind, label, file_path, line_number, end_line_number, language, signature, metadata_json
		FROM graph_nodes WHERE id = ?;
	`, id)

	var n Node
	var kindStr, metaStr string
	if err := row.Scan(&n.ID, &kindStr, &n.Label, &n.FilePath, &n.LineNumber, &n.EndLineNumber, &n.Language, &n.Signature, &metaStr); err != nil {
		return nil, err
	}
	n.Kind = NodeKind(kindStr)
	if metaStr != "" {
		_ = json.Unmarshal([]byte(metaStr), &n.Metadata)
	}
	return &n, nil
}

func getOutgoingEdges(ctx context.Context, database *sql.DB, sourceID string) ([]Edge, error) {
	rows, err := database.QueryContext(ctx, `
		SELECT 0 AS id, source_id, target_id, kind, evidence, location_file, location_line, confidence, metadata_json
		FROM graph_edges WHERE source_id = ?;
	`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []Edge
	for rows.Next() {
		var e Edge
		var kindStr, evidStr, metaStr string
		if err := rows.Scan(&e.ID, &e.SourceID, &e.TargetID, &kindStr, &evidStr, &e.LocationFile, &e.LocationLine, &e.Confidence, &metaStr); err != nil {
			return nil, err
		}
		e.Kind = EdgeKind(kindStr)
		e.Evidence = EvidenceType(evidStr)
		if metaStr != "" {
			_ = json.Unmarshal([]byte(metaStr), &e.Metadata)
		}
		edges = append(edges, e)
	}
	return edges, nil
}

func getIncomingEdges(ctx context.Context, database *sql.DB, targetID string) ([]Edge, error) {
	rows, err := database.QueryContext(ctx, `
		SELECT 0 AS id, source_id, target_id, kind, evidence, location_file, location_line, confidence, metadata_json
		FROM graph_edges WHERE target_id = ?;
	`, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []Edge
	for rows.Next() {
		var e Edge
		var kindStr, evidStr, metaStr string
		if err := rows.Scan(&e.ID, &e.SourceID, &e.TargetID, &kindStr, &evidStr, &e.LocationFile, &e.LocationLine, &e.Confidence, &metaStr); err != nil {
			return nil, err
		}
		e.Kind = EdgeKind(kindStr)
		e.Evidence = EvidenceType(evidStr)
		if metaStr != "" {
			_ = json.Unmarshal([]byte(metaStr), &e.Metadata)
		}
		edges = append(edges, e)
	}
	return edges, nil
}

func findTestsForNode(ctx context.Context, database *sql.DB, n Node) ([]Node, error) {
	// Look up explicit TESTS edges
	rows, err := database.QueryContext(ctx, `
		SELECT gn.id, gn.kind, gn.label, gn.file_path, gn.line_number, gn.end_line_number, gn.language, gn.signature, gn.metadata_json
		FROM graph_edges ge
		JOIN graph_nodes gn ON ge.source_id = gn.id
		WHERE ge.target_id = ? AND ge.kind = 'TESTS';
	`, n.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tests []Node
	for rows.Next() {
		var t Node
		var kindStr, metaStr string
		if err := rows.Scan(&t.ID, &kindStr, &t.Label, &t.FilePath, &t.LineNumber, &t.EndLineNumber, &t.Language, &t.Signature, &metaStr); err == nil {
			t.Kind = NodeKind(kindStr)
			if metaStr != "" {
				_ = json.Unmarshal([]byte(metaStr), &t.Metadata)
			}
			tests = append(tests, t)
		}
	}

	// Fallback: query db.FindTestsFor if no explicit edge
	if len(tests) == 0 && n.Label != "" {
		testLocations, err := db.FindTestsFor(ctx, database, n.Label)
		if err == nil {
			for _, tl := range testLocations {
				tests = append(tests, Node{
					ID:       "file:" + tl.TestFilePath,
					Kind:     KindTest,
					Label:    filepath.Base(tl.TestFilePath),
					FilePath: tl.TestFilePath,
				})
			}
		}
	}

	return tests, nil
}
