package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// maxListed is the maximum number of changes listed in a section.
const maxListed = 50

func summarizeSchema(oldData, newData []byte) (string, error) {
	var oldDoc, newDoc any
	if err := json.Unmarshal(oldData, &oldDoc); err != nil {
		return "", err
	}
	if err := json.Unmarshal(newData, &newDoc); err != nil {
		return "", err
	}
	var changes []string
	diffJSON(oldDoc, newDoc, "", &changes)

	var b strings.Builder
	b.WriteString("## Flex config schema\n\n")
	b.WriteString("Changes affect `lint`, for Flex and Fixed config. The current CLI may report new keys as errors.\n\n")
	writeLimited(&b, changes)
	return b.String(), nil
}

// diffJSON appends the JSON Pointers where old and new differ, recursing into objects but not arrays.
func diffJSON(oldDoc, newDoc any, ptr string, out *[]string) {
	oldMap, oldIsMap := oldDoc.(map[string]any)
	newMap, newIsMap := newDoc.(map[string]any)
	if !oldIsMap || !newIsMap {
		if !reflect.DeepEqual(oldDoc, newDoc) {
			*out = append(*out, fmt.Sprintf("changed %#q", pointerOrRoot(ptr)))
		}
		return
	}
	keys := slices.Sorted(maps.Keys(oldMap))
	for k := range newMap {
		if _, ok := oldMap[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		child := ptr + "/" + escapePointer(k)
		o, inOld := oldMap[k]
		n, inNew := newMap[k]
		switch {
		case !inOld:
			*out = append(*out, fmt.Sprintf("added %#q", child))
		case !inNew:
			*out = append(*out, fmt.Sprintf("removed %#q", child))
		default:
			diffJSON(o, n, child, out)
		}
	}
}

func escapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func pointerOrRoot(ptr string) string {
	if ptr == "" {
		return "/"
	}
	return ptr
}

// writeLimited writes items as a Markdown list, with at most maxListed items.
func writeLimited(b *strings.Builder, items []string) {
	for i, item := range items {
		if i == maxListed {
			fmt.Fprintf(b, "- and %d more\n", len(items)-maxListed)
			break
		}
		fmt.Fprintf(b, "- %s\n", item)
	}
	b.WriteString("\n")
}
