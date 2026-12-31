package tests

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/upsun/cli/pkg/mockapi"
)

// TestVariableGetLongValue checks that long values are not changed, except by wrapping to the terminal width in tables.
func TestVariableGetLongValue(t *testing.T) {
	t.Parallel()
	s := setupVariableTest(t)
	s.apiHandler.SetEnvironments([]*mockapi.Environment{s.mainEnv})
	f, p := s.factory, s.projectID
	f.extraEnv = append(f.extraEnv, "COLUMNS=500")

	values := map[string]string{
		"ascii":     strings.Repeat("0123456789", 20),
		"spaces":    strings.TrimSpace(strings.Repeat("word ", 40)),
		"multibyte": "a" + strings.Repeat("é", 60),
	}
	variables := make([]*mockapi.Variable, 0, len(values))
	for name, value := range values {
		variables = append(variables, &mockapi.Variable{Name: name, Value: value})
	}
	s.apiHandler.SetProjectVariables(p, variables)

	for name, value := range values {
		for format, want := range map[string]string{
			"csv":   "\nvalue," + value + "\n",
			"tsv":   "\nvalue\t" + value + "\n",
			"plain": "\nvalue\t" + value + "\n",
			"table": " " + value + " ",
		} {
			t.Run(name+"/"+format, func(t *testing.T) {
				f := f.forSubtest(t)
				assert.Contains(t, f.Run("variable:get", name, "-p", p, "-l", "project", "--format", format), want)
			})
		}
	}

	t.Run("narrow table", func(t *testing.T) {
		f := f.forSubtest(t)
		f.extraEnv = append(f.extraEnv, "COLUMNS=60")
		out := f.Run("variable:get", "multibyte", "-p", p, "-l", "project", "--format", "table")
		assert.NotContains(t, out, values["multibyte"])
		assert.Equal(t, 60, strings.Count(out, "é"))
	})
}
