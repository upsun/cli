package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/upsun/cli/pkg/mockapi"
)

var httpMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

// operation is an OpenAPI operation, with its path item's other fields (e.g. parameters).
type operation struct {
	key  string // "METHOD /path"
	node map[string]any
}

// specChange is a changed operation.
type specChange struct {
	key, kind string // kind is "added", "changed" or "removed"
	served    bool   // whether the mock API serves the operation
}

func summarizeSpec(oldData, newData []byte) (string, error) {
	var oldDoc, newDoc map[string]any
	if err := json.Unmarshal(oldData, &oldDoc); err != nil {
		return "", err
	}
	if err := json.Unmarshal(newData, &newDoc); err != nil {
		return "", err
	}
	routes, err := mockRoutes()
	if err != nil {
		return "", err
	}
	changes := classifySpec(oldDoc, newDoc, routes)
	global := globalChanges(oldDoc, newDoc)

	var served, other []string
	counts := map[string]int{}
	for _, c := range changes {
		item := fmt.Sprintf("%s %#q", c.kind, c.key)
		if c.served {
			served = append(served, item)
		} else {
			other = append(other, item)
			counts[c.kind]++
		}
	}

	var b strings.Builder
	b.WriteString("## OpenAPI spec\n\n")
	if len(global) > 0 {
		b.WriteString("Parts that apply to all operations:\n\n")
		writeLimited(&b, global)
	}
	if len(served) > 0 {
		b.WriteString("Operations served by the mock API's default routes " +
			"(tests validate requests and responses against them):\n\n")
		writeLimited(&b, served)
	} else {
		b.WriteString("No operations served by the mock API's default routes changed.\n\n")
	}
	if len(other) > 0 {
		var summary []string
		for _, kind := range []string{"added", "changed", "removed"} {
			if counts[kind] > 0 {
				summary = append(summary, fmt.Sprintf("%d %s", counts[kind], kind))
			}
		}
		fmt.Fprintf(&b, "<details><summary>Other operations (integration tests may add routes for some): "+
			"%s</summary>\n\n",
			strings.Join(summary, ", "))
		writeLimited(&b, other)
		b.WriteString("</details>\n\n")
	} else if len(served) == 0 && len(global) == 0 {
		b.WriteString("Only parts of the spec that no operation uses changed.\n\n")
	}
	return b.String(), nil
}

// classifySpec lists added, removed and changed operations. An operation has changed if it differs, or if any
// component that it references (directly or not) differs.
func classifySpec(oldDoc, newDoc map[string]any, routes map[string]bool) []specChange {
	oldOps, newOps := operations(oldDoc), operations(newDoc)
	oldRefs, newRefs := componentRefs(oldDoc), componentRefs(newDoc)

	changedComponents := map[string]bool{}
	for ref := range oldRefs {
		if !reflect.DeepEqual(resolveRef(oldDoc, ref), resolveRef(newDoc, ref)) {
			changedComponents[ref] = true
		}
	}
	for ref := range newRefs {
		if _, ok := oldRefs[ref]; !ok {
			changedComponents[ref] = true
		}
	}

	var keys []string
	for k := range oldOps {
		keys = append(keys, k)
	}
	for k := range newOps {
		if _, ok := oldOps[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)

	changes := make([]specChange, 0, len(keys))
	for _, k := range keys {
		o, inOld := oldOps[k]
		n, inNew := newOps[k]
		c := specChange{key: k, served: routes[normalizeRoute(k)]}
		switch {
		case !inOld:
			c.kind = "added"
		case !inNew:
			c.kind = "removed"
		case !reflect.DeepEqual(o.node, n.node) ||
			reachesChanged(o.node, oldRefs, changedComponents) ||
			reachesChanged(n.node, newRefs, changedComponents):
			c.kind = "changed"
		default:
			continue
		}
		changes = append(changes, c)
	}
	return changes
}

// globalChanges lists changes to the parts of a spec that apply to all operations without a $ref.
func globalChanges(oldDoc, newDoc map[string]any) []string {
	pick := func(doc map[string]any) map[string]any {
		components, _ := doc["components"].(map[string]any)
		return map[string]any{
			"security":   doc["security"],
			"servers":    doc["servers"],
			"components": map[string]any{"securitySchemes": components["securitySchemes"]},
		}
	}
	var out []string
	diffJSON(pick(oldDoc), pick(newDoc), "", &out)
	return out
}

// operations maps "METHOD /path" to each operation in an OpenAPI document.
func operations(doc map[string]any) map[string]operation {
	ops := map[string]operation{}
	paths, _ := doc["paths"].(map[string]any)
	for p, item := range paths {
		itemMap, _ := item.(map[string]any)
		pathFields := map[string]any{}
		for k, v := range itemMap {
			if !slices.Contains(httpMethods, k) {
				pathFields[k] = v
			}
		}
		for _, m := range httpMethods {
			op, ok := itemMap[m].(map[string]any)
			if !ok {
				continue
			}
			key := strings.ToUpper(m) + " " + p
			ops[key] = operation{key: key, node: map[string]any{"operation": op, "path": pathFields}}
		}
	}
	return ops
}

// componentRefs maps each component's reference ("#/components/kind/name") to the references it contains.
func componentRefs(doc map[string]any) map[string][]string {
	refs := map[string][]string{}
	components, _ := doc["components"].(map[string]any)
	for kind, group := range components {
		groupMap, _ := group.(map[string]any)
		for name, node := range groupMap {
			ref := "#/components/" + escapePointer(kind) + "/" + escapePointer(name)
			refs[ref] = collectRefs(node, nil)
		}
	}
	return refs
}

func collectRefs(node any, out []string) []string {
	switch v := node.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			out = append(out, ref)
		}
		for _, child := range v {
			out = collectRefs(child, out)
		}
	case []any:
		for _, child := range v {
			out = collectRefs(child, out)
		}
	}
	return out
}

func resolveRef(doc map[string]any, ref string) any {
	var node any = doc
	for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		node = m[strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")]
	}
	return node
}

// reachesChanged reports whether node references a changed component, directly or through other components.
func reachesChanged(node any, refs map[string][]string, changed map[string]bool) bool {
	seen := map[string]bool{}
	queue := collectRefs(node, nil)
	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]
		if seen[ref] {
			continue
		}
		seen[ref] = true
		if changed[ref] {
			return true
		}
		queue = append(queue, refs[ref]...)
	}
	return false
}

var pathParam = regexp.MustCompile(`\{[^}]*\}`)

// normalizeRoute replaces path parameters with "{}", so that routes match whatever the parameters are named.
func normalizeRoute(key string) string {
	return pathParam.ReplaceAllString(strings.TrimSuffix(key, "/"), "{}")
}

// mockRoutes lists the normalized routes that the mock API serves by default. Integration tests can add others.
func mockRoutes() (routes map[string]bool, err error) {
	// The handler only uses its *testing.T to report failures, e.g. if it cannot load the spec.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("failed to create the mock API handler: %v", r)
		}
	}()
	h := mockapi.NewHandler(nil)
	routes = map[string]bool{}
	err = chi.Walk(h.Mux, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		routes[normalizeRoute(method+" "+route)] = true
		return nil
	})
	return routes, err
}
