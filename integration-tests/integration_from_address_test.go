package tests

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/upsun/cli/pkg/mockapi"
)

const fromAddressWarning = "DEPRECATED The option --from-address is deprecated. " +
	"It will stop having any effect on March 2, 2027."

func TestIntegrationFromAddressDeprecated(t *testing.T) {
	t.Parallel()
	f, apiHandler, projectID := setUpIntegrationProject(t)
	add := []string{"integration:add", "-p", projectID, "--no-wait", "--type", "health.email"}
	path := "/projects/" + projectID + "/integrations/mail"
	update := []string{"integration:update", "-p", projectID, "--no-wait", "mail"}

	cases := []struct {
		name        string
		args        []string
		stdin       string // If set, the command is interactive.
		method      string
		wantBody    string
		wantWarning bool
	}{
		{
			name:   "add with the option",
			args:   append(add, "--recipients", "a@example.com", "--from-address", "alerts@example.com"),
			method: "POST",
			wantBody: `{"type": "health.email", "recipients": ["a@example.com"],
				"from_address": "alerts@example.com"}`,
			wantWarning: true,
		},
		{
			name:     "add without the option",
			args:     append(add, "--recipients", "a@example.com"),
			method:   "POST",
			wantBody: `{"type": "health.email", "recipients": ["a@example.com"]}`,
		},
		{
			name:     "add interactively",
			args:     add,
			stdin:    "a@example.com\n",
			method:   "POST",
			wantBody: `{"type": "health.email", "recipients": ["a@example.com"]}`,
		},
		{
			name:        "update with the option",
			args:        append(update, "--from-address", "alerts@example.com"),
			method:      "PATCH",
			wantBody:    `{"from_address": "alerts@example.com"}`,
			wantWarning: true,
		},
		{
			name:     "update without the option",
			args:     append(update, "--recipients", "b@example.com"),
			method:   "PATCH",
			wantBody: `{"recipients": ["b@example.com"]}`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := f.forSubtest(t)
			apiHandler.SetProjectIntegrations(projectID, []*mockapi.Integration{{
				ID: "mail", Type: "health.email", Links: mockapi.MakeHALLinks("self="+path, "#edit="+path),
			}})

			var stderr string
			var err error
			if c.stdin != "" {
				_, stderr, err = f.RunInteractive(c.stdin, c.args...)
				assert.Contains(t, stderr, "Recipients (--recipients)")
				assert.NotContains(t, stderr, "From address")
			} else {
				_, stderr, err = f.RunCombinedOutput(c.args...)
			}
			require.NoError(t, err, stderr)

			pattern := "/projects/*/integrations"
			if c.method == "PATCH" {
				pattern += "/*"
			}
			assert.JSONEq(t, c.wantBody, lastRequest(t, apiHandler, c.method, pattern).Body)
			if c.wantWarning {
				assert.Contains(t, stderr, fromAddressWarning)
			} else {
				assert.NotContains(t, stderr, "DEPRECATED")
			}
		})
	}
}
