package graph

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

// ResolveNodeRef turns what a person or agent would write into a graph node
// ID. It accepts a node ID, an endpoint ("GET /api/orders/{id}", a concrete
// "GET /api/orders/42", or a path alone), or a symbol ("getOrder",
// "OrderController.getOrder", "path/File.java:getOrder"). An ambiguous
// reference is an error that lists the candidates.
func ResolveNodeRef(ctx context.Context, database *sql.DB, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("empty reference")
	}
	if _, err := getNodeByID(ctx, database, ref); err == nil {
		return ref, nil
	}
	if id, ok, err := resolveEndpointRef(ctx, database, ref); ok || err != nil {
		return id, err
	}
	return resolveSymbolRef(ctx, database, ref)
}

var httpVerbs = map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true, "ANY": true, "HEAD": true, "OPTIONS": true}

func resolveEndpointRef(ctx context.Context, database *sql.DB, ref string) (string, bool, error) {
	verb, p := "", ref
	if f := strings.Fields(ref); len(f) == 2 && httpVerbs[strings.ToUpper(f[0])] {
		verb, p = strings.ToUpper(f[0]), f[1]
	}
	if !strings.HasPrefix(p, "/") {
		return "", false, nil
	}
	rows, err := database.QueryContext(ctx, `SELECT id, label FROM graph_nodes WHERE kind = 'endpoint';`)
	if err != nil {
		return "", true, err
	}
	defer rows.Close()
	type ep struct{ id, label, verb, path string }
	var exact, matched []ep
	for rows.Next() {
		var e ep
		if err := rows.Scan(&e.id, &e.label); err != nil {
			return "", true, err
		}
		f := strings.Fields(e.label)
		if len(f) != 2 {
			continue
		}
		e.verb, e.path = f[0], f[1]
		if verb != "" && e.verb != verb && e.verb != "ANY" {
			continue
		}
		if e.path == p {
			exact = append(exact, e)
		} else if templateMatch(e.path, p) {
			matched = append(matched, e)
		}
	}
	if err := rows.Err(); err != nil {
		return "", true, err
	}
	cands := exact
	if len(cands) == 0 {
		cands = matched
	}
	switch len(cands) {
	case 0:
		return "", true, fmt.Errorf("no endpoint matches %q; list endpoints with get_relationships relation=endpoints", ref)
	case 1:
		return cands[0].id, true, nil
	}
	var labels []string
	for _, c := range cands {
		labels = append(labels, c.label)
	}
	sort.Strings(labels)
	return "", true, fmt.Errorf("%q matches %d endpoints; give the HTTP method: %s", ref, len(cands), strings.Join(labels, "; "))
}

func resolveSymbolRef(ctx context.Context, database *sql.DB, ref string) (string, error) {
	name, file, qual := ref, "", ""
	if i := strings.LastIndex(name, ":"); i >= 0 {
		file, name = strings.ReplaceAll(name[:i], "\\", "/"), name[i+1:]
	}
	if i := strings.LastIndex(name, "."); i >= 0 {
		qual, name = name[:i], name[i+1:]
	}
	rows, err := database.QueryContext(ctx, `
		SELECT id, file_path, line_number, signature FROM graph_nodes
		WHERE label = ? AND kind IN ('function', 'method', 'test', 'class', 'interface', 'struct', 'model')
		ORDER BY file_path, line_number;`, name)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	type cand struct {
		id, file, sig string
		line          int
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if err := rows.Scan(&c.id, &c.file, &c.line, &c.sig); err != nil {
			return "", err
		}
		if file != "" && c.file != file && !strings.HasSuffix(c.file, "/"+file) {
			continue
		}
		if qual != "" && !qualifierMatches(c.sig, c.id, qual) {
			continue
		}
		cands = append(cands, c)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	// A bare class name means the class, not its constructors (Order.Order(...)).
	if len(cands) > 1 {
		var nonCtor []cand
		for _, c := range cands {
			if !strings.HasPrefix(c.sig, name+"."+name+"(") {
				nonCtor = append(nonCtor, c)
			}
		}
		if len(nonCtor) > 0 && len(nonCtor) < len(cands) {
			cands = nonCtor
		}
	}
	switch len(cands) {
	case 0:
		return "", fmt.Errorf("no node found for %q (try find_symbol, or an endpoint such as \"GET /api/...\")", ref)
	case 1:
		return cands[0].id, nil
	}
	var lines []string
	for i, c := range cands {
		if i == 10 {
			lines = append(lines, fmt.Sprintf("... and %d more", len(cands)-10))
			break
		}
		lines = append(lines, fmt.Sprintf("%s:%d %s", c.file, c.line, firstNonEmpty(c.sig, c.id)))
	}
	return "", fmt.Errorf("%q matches %d definitions; qualify it (Class.method or path/File:method):\n  %s", ref, len(cands), strings.Join(lines, "\n  "))
}

// qualifierMatches reports whether a qualified reference ("OrderService" in
// "OrderService.placeOrder") names the node's class or receiver.
func qualifierMatches(sig, id, qual string) bool {
	// Java signatures start with Class.method( and Go method IDs carry the receiver.
	if strings.HasPrefix(sig, qual+".") || strings.Contains(sig, "."+qual+".") {
		return true
	}
	return strings.Contains(sig, "("+qual+")") || strings.Contains(sig, "*"+qual+")") || strings.Contains(id, ":"+qual+".")
}
