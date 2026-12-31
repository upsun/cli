package tests

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/upsun/cli/pkg/mockapi"
)

// taggedValues look like the legacy CLI's console markup, and must be kept as they are.
var taggedValues = map[string]string{
	"style tag":          "<info>abc</info>",
	"color tag":          "<fg=red>abc</>",
	"unknown color":      "<fg=nosuch>abc</>",
	"link tag":           "<href=https://example.com>abc</>",
	"unclosed tag":       "<comment>abc",
	"escaped tag":        `\<info>abc`,
	"trailing backslash": `abc\`,
}

// TestExactVariableOutput checks that machine-readable output contains variables' exact values.
func TestExactVariableOutput(t *testing.T) {
	t.Parallel()
	for name, value := range taggedValues {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := setupVariableTest(t)
			s.apiHandler.SetEnvironments([]*mockapi.Environment{s.mainEnv})
			s.apiHandler.SetProjectVariables(s.projectID, []*mockapi.Variable{{Name: "test", Value: value}})

			for _, ansi := range []string{"--ansi", "--no-ansi"} {
				get := []string{"variable:get", "-p", s.projectID, "-l", "p", "test", ansi}
				assert.Equal(t, value+"\n", s.factory.Run(append(get, "-P", "value")...))
				assert.Equal(t, value+"\n", s.factory.Run(append(get, "--pipe")...))
				for format, delimiter := range map[string]string{"csv": ",", "tsv": "\t", "plain": "\t"} {
					assert.Contains(t, s.factory.Run(append(get, "--format", format)...), "\nvalue"+delimiter+value+"\n")
					assert.Equal(t, "test"+delimiter+value+"\n", s.factory.Run("variable:list", "-p", s.projectID, "-l", "p",
						"--format", format, "--columns", "name,value", "--no-header", ansi))
				}
			}
		})
	}
}

// TestExactPropertyOutput checks that commands displaying a single property, or a plain list, output exact values.
func TestExactPropertyOutput(t *testing.T) {
	t.Parallel()
	for name, value := range taggedValues {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := setupVariableTest(t)
			s.apiHandler.SetProjects([]*mockapi.Project{{
				ID:    s.projectID,
				Title: value,
				Links: mockapi.MakeHALLinks(
					"self=/projects/"+s.projectID,
					"environments=/projects/"+s.projectID+"/environments",
				),
				DefaultBranch: "main",
			}})
			s.mainEnv.Title = value
			s.mainEnv.SetCurrentDeployment(&mockapi.Deployment{
				WebApps:  map[string]mockapi.App{value: {Name: value, Type: "golang:1.23", Size: "AUTO"}},
				Services: map[string]mockapi.Service{},
				Routes:   map[string]any{},
				Workers:  map[string]mockapi.Worker{},
				Links:    mockapi.MakeHALLinks("self=/projects/" + s.projectID + "/environments/main/deployment/current"),
			})
			s.apiHandler.SetEnvironments([]*mockapi.Environment{s.mainEnv})

			encoded := base64.StdEncoding.EncodeToString([]byte(`{"key":"` + strings.ReplaceAll(value, `\`, `\\`) + `"}`))
			for _, args := range [][]string{
				{"project:info", "-p", s.projectID, "title"},
				{"environment:info", "-p", s.projectID, "-e", "main", "title"},
				{"environment:list", "-p", s.projectID, "--format", "plain", "--columns", "title", "--no-header"},
				{"app:list", "-p", s.projectID, "-e", "main", "--pipe"},
				{"decode", encoded, "-P", "key"},
			} {
				assert.Equal(t, value+"\n", s.factory.Run(append(args, "--ansi")...), args[0])
			}
		})
	}
}

// TestExactCurlOutput checks that API responses are not changed.
func TestExactCurlOutput(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	t.Cleanup(authServer.Close)
	for name, value := range taggedValues {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(value))
			}))
			t.Cleanup(apiServer.Close)
			f := newCommandFactory(t, apiServer.URL, authServer.URL)
			// The response is buffered, unless retrying is disabled.
			assert.Equal(t, value, f.Run("api:curl", "/test", "--ansi"))
			assert.Equal(t, value, f.Run("api:curl", "/test", "--ansi", "--no-retry-401"))
		})
	}
}

// TestMachineReadableOutputNotStyled checks that the CLI's own formatting is only used in tables.
func TestMachineReadableOutputNotStyled(t *testing.T) {
	t.Parallel()

	t.Run("metrics", func(t *testing.T) {
		t.Parallel()
		f, _, projectID := setupMetricsTest(t, metricsTestOptions{storage: true})
		run := func(format string) string {
			return f.Run("metrics:disk-usage", "-p", projectID, "-e", "main", "--columns", "service,storage_percent",
				"--no-header", "--ansi", "--format", format)
		}
		assert.Contains(t, run("table"), "\x1b[31;1m92.0%\x1b[39;22m")
		for format, delimiter := range map[string]string{"csv": ",", "tsv": "\t", "plain": "\t"} {
			stdOut := run(format)
			assert.Contains(t, stdOut, "app"+delimiter+"92.0%\n")
			assert.NotContains(t, stdOut, "\x1b")
			assert.NotContains(t, stdOut, "<")
		}
	})

	t.Run("sensitive variable", func(t *testing.T) {
		t.Parallel()
		s := setupVariableTest(t)
		s.apiHandler.SetEnvironments([]*mockapi.Environment{s.mainEnv})
		s.apiHandler.SetProjectVariables(s.projectID, []*mockapi.Variable{{Name: "test", IsSensitive: true}})
		run := func(format string) string {
			return s.factory.Run("variable:list", "-p", s.projectID, "-l", "p", "--columns", "name,value",
				"--no-header", "--ansi", "--format", format)
		}
		assert.Contains(t, run("table"), "\x1b[33m[Hidden: sensitive value]\x1b[39m")
		assert.Equal(t, "test,\n", run("csv"))
	})
}
