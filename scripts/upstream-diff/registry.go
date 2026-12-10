package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/upsun/cli/pkg/lint"
	"github.com/upsun/cli/pkg/registry"
)

// versionList is a list of versions of an image type.
type versionList struct {
	typ      string
	versions []string
}

// categories groups version lists by how the change affects the current CLI.
type categories struct {
	rejected, warned, retired, removed, other []versionList
}

func (c *categories) add(list *[]versionList, typ, version string) {
	if n := len(*list); n > 0 && (*list)[n-1].typ == typ {
		(*list)[n-1].versions = append((*list)[n-1].versions, version)
		return
	}
	*list = append(*list, versionList{typ: typ, versions: []string{version}})
}

// classifyRegistry compares registries by version status, and checks new versions with the old registry, as the
// current CLI's linter would.
func classifyRegistry(oldReg, newReg registry.Registry) categories {
	var c categories
	types := slices.Sorted(maps.Keys(oldReg))
	for t := range newReg {
		if _, ok := oldReg[t]; !ok {
			types = append(types, t)
		}
	}
	slices.Sort(types)

	for _, t := range types {
		oldImg, newImg := oldReg[t], newReg[t]
		oldStatus, newStatus := versionStatuses(&oldImg), versionStatuses(&newImg)
		versions := slices.Collect(maps.Keys(oldStatus))
		for v := range newStatus {
			if _, ok := oldStatus[v]; !ok {
				versions = append(versions, v)
			}
		}
		slices.SortFunc(versions, func(a, b string) int { return registry.CompareVersions(b, a) })

		for _, v := range versions {
			o, n := oldStatus[v], newStatus[v]
			switch {
			case o == n:
			case o == "" && n == "retired":
				c.add(&c.retired, t, v)
			case o == "":
				warning, err := lint.CheckType(t+":"+v, oldReg, newReg[t].IsRuntime)
				switch {
				case err != nil:
					c.add(&c.rejected, t, v)
				case warning != "":
					c.add(&c.warned, t, v)
				default:
					c.add(&c.other, t, fmt.Sprintf("%s (new, %s)", v, n))
				}
			case n == "":
				c.add(&c.removed, t, v)
			case n == "retired":
				c.add(&c.retired, t, v)
			default:
				c.add(&c.other, t, fmt.Sprintf("%s (%s → %s)", v, o, n))
			}
		}
	}
	return c
}

// versionStatuses maps an image's versions to their status: supported, legacy or retired.
func versionStatuses(img *registry.Image) map[string]string {
	m := make(map[string]string)
	for status, versions := range map[string][]string{
		"supported": img.Versions.Supported,
		"legacy":    img.Versions.Legacy,
		"retired":   img.Versions.Retired,
	} {
		for _, v := range versions {
			m[v] = status
		}
	}
	return m
}

func summarizeRegistry(oldData, newData []byte) (string, error) {
	oldReg, err := registry.Parse(oldData)
	if err != nil {
		return "", err
	}
	newReg, err := registry.Parse(newData)
	if err != nil {
		return "", err
	}
	c := classifyRegistry(oldReg, newReg)

	var b strings.Builder
	b.WriteString("## Image registry\n\n")
	writeList := func(heading string, lists []versionList) {
		if len(lists) == 0 {
			return
		}
		b.WriteString(heading + "\n\n")
		for _, l := range lists {
			fmt.Fprintf(&b, "- `%s`: %s\n", l.typ, strings.Join(l.versions, ", "))
		}
		b.WriteString("\n")
	}
	writeList("**Urgent:** new types or versions that the current CLI's `lint` reports as errors:", c.rejected)
	writeList("New versions that the current CLI's `lint` warns about:", c.warned)
	writeList("Retired versions (the current CLI's `lint` does not warn about them, or rejects new ones):", c.retired)
	writeList("Decommissioned versions (the current CLI's `lint` still accepts them):", c.removed)
	writeList("Other changes:", c.other)
	if len(c.rejected)+len(c.warned)+len(c.retired)+len(c.removed)+len(c.other) == 0 {
		b.WriteString("No version changes (only names or other details).\n\n")
	}
	return b.String(), nil
}
