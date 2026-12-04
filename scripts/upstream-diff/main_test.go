package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/upsun/cli/pkg/registry"
)

func TestClassifyRegistry(t *testing.T) {
	img := func(runtime bool, supported, retired []string) registry.Image {
		return registry.Image{IsRuntime: runtime, Versions: registry.VersionInfo{Supported: supported, Retired: retired}}
	}
	oldReg := registry.Registry{
		"php":     img(true, []string{"8.4", "8.3"}, []string{"8.1"}),
		"redis":   img(false, []string{"7.2", "7.0"}, []string{"6.2", "6.0"}),
		"varnish": img(false, []string{"7.6"}, nil),
	}
	newReg := registry.Registry{
		"php":     img(true, []string{"8.5", "8.4"}, []string{"8.3"}),
		"redis":   img(false, []string{"7.2", "7.1", "7.0"}, []string{"6.2", "5.0"}),
		"varnish": img(false, []string{"7.6"}, nil),
		"valkey":  img(false, []string{"8.0"}, nil),
	}

	c := classifyRegistry(oldReg, newReg)
	assert.Equal(t, []versionList{{"redis", []string{"7.1"}}, {"valkey", []string{"8.0"}}}, c.rejected)
	assert.Equal(t, []versionList{{"php", []string{"8.5"}}}, c.warned)
	assert.Equal(t, []versionList{{"php", []string{"8.3"}}, {"redis", []string{"5.0"}}}, c.retired)
	assert.Equal(t, []versionList{{"php", []string{"8.1"}}, {"redis", []string{"6.0"}}}, c.removed)
	assert.Empty(t, c.other)
}

func TestDiffJSON(t *testing.T) {
	old := map[string]any{
		"a":   map[string]any{"b": 1.0, "c": []any{"x"}},
		"d/e": "same",
		"f":   true,
	}
	cur := map[string]any{
		"a":   map[string]any{"b": 2.0, "c": []any{"x", "y"}},
		"d/e": "same",
		"g":   false,
	}
	var changes []string
	diffJSON(old, cur, "", &changes)
	assert.Equal(t, []string{"changed `/a/b`", "changed `/a/c`", "removed `/f`", "added `/g`"}, changes)
}

func TestClassifySpec(t *testing.T) {
	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/components/schemas/" + name} }
	response := func(schema map[string]any) map[string]any {
		return map[string]any{"responses": map[string]any{"200": map[string]any{"schema": schema}}}
	}
	doc := func(projectFields, ticketDesc string, extraPaths bool) map[string]any {
		paths := map[string]any{
			"/projects/{projectId}": map[string]any{"get": response(ref("Project"))},
			"/tickets":              map[string]any{"get": map[string]any{}, "servers": []any{ticketDesc}},
			"/regions":              map[string]any{"get": response(ref("Region"))},
		}
		if extraPaths {
			paths["/projects/{projectId}/edge"] = map[string]any{"get": map[string]any{}}
		}
		return map[string]any{
			"paths": paths,
			"components": map[string]any{"schemas": map[string]any{
				"Project": map[string]any{"properties": map[string]any{"owner": ref("Owner")}},
				"Owner":   map[string]any{"description": projectFields},
				"Region":  map[string]any{},
			}},
		}
	}
	routes := map[string]bool{
		"GET /projects/{}": true,
		"GET /regions":     true,
	}

	changes := classifySpec(doc("a", "a", false), doc("b", "b", true), routes)
	assert.Equal(t, []specChange{
		{key: "GET /projects/{projectId}", kind: "changed", served: true},
		{key: "GET /projects/{projectId}/edge", kind: "added"},
		{key: "GET /tickets", kind: "changed"},
	}, changes)
}

func TestGlobalChanges(t *testing.T) {
	doc := func(scheme string) map[string]any {
		return map[string]any{
			"info":       map[string]any{"version": scheme},
			"security":   []any{map[string]any{"oauth": []any{}}},
			"components": map[string]any{"securitySchemes": map[string]any{"oauth": map[string]any{"type": scheme}}},
		}
	}
	assert.Empty(t, globalChanges(doc("a"), doc("a")))
	assert.Equal(t, []string{"changed `/components/securitySchemes/oauth/type`"}, globalChanges(doc("a"), doc("b")))
	assert.Equal(t, []string{"changed `/servers`"},
		globalChanges(doc("a"), map[string]any{"servers": []any{"x"}, "security": doc("a")["security"],
			"components": doc("a")["components"], "info": map[string]any{}}))
}

func TestNormalizeRoute(t *testing.T) {
	assert.Equal(t, "GET /projects/{}/environments/{}",
		normalizeRoute("GET /projects/{project_id}/environments/{environmentId}/"))
}

func TestMockRoutes(t *testing.T) {
	routes, err := mockRoutes()
	assert.NoError(t, err)
	assert.True(t, routes["GET /projects/{}/settings"])
}
