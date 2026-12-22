package tests

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/upsun/cli/pkg/mockapi"
)

const (
	subInfoProjectID = "subinfoproject"
	subInfoPath      = "/organizations/org-id/projects/" + subInfoProjectID
)

// subscriptionInfoProject returns a project whose plan includes an amount of storage, in MiB.
func subscriptionInfoProject(storage int) *mockapi.Project {
	created := time.Date(2014, 4, 1, 10, 0, 0, 0, time.UTC)
	return &mockapi.Project{
		ID:           subInfoProjectID,
		Title:        "My Project",
		Region:       "region-1",
		Organization: "org-id",
		Vendor:       "test-vendor",
		Plan:         "medium",
		ProjectUI:    "https://console.example.com/acme/" + subInfoProjectID,
		CreatedAt:    created,
		UpdatedAt:    created,
		Links:        mockapi.MakeHALLinks("self=/projects/" + subInfoProjectID),
		Subscription: mockapi.ProjectSubscriptionInfo{
			LicenseURI: "/licenses/123456", Environments: 3, Storage: storage, UserLicenses: 4,
		},
		SubscriptionID: "123456",
	}
}

// newSubscriptionInfoAPI returns a mock API with a project, in a fixed organization and a green region.
func newSubscriptionInfoAPI(t *testing.T) *mockapi.Handler {
	apiHandler := mockapi.NewHandler(t)
	apiHandler.SetMyUser(&mockapi.User{ID: "my-user-id"})
	apiHandler.SetOrgs([]*mockapi.Org{makeOrg("org-id", "acme", "ACME", "my-user-id", "fixed")})
	apiHandler.SetRegions([]*mockapi.Region{{
		ID:                  "region-1",
		Label:               "Region 1",
		Endpoint:            "https://region-1.example.com/api",
		EnvironmentalImpact: mockapi.EnvironmentalImpact{Green: true},
	}})
	apiHandler.SetProjects([]*mockapi.Project{subscriptionInfoProject(5120)})
	apiHandler.SetUserGrants([]*mockapi.UserGrant{{
		ResourceID: subInfoProjectID, ResourceType: "project", OrganizationID: "org-id", UserID: "my-user-id",
		Permissions: []string{"admin"},
	}})
	apiHandler.SetProjectAddons(subInfoProjectID, []*mockapi.ProjectAddon{
		{ID: "a1", Type: "storage", Status: "active", Quantity: 10240},
		{ID: "a2", Type: "environments", Status: "active", Quantity: 6,
			PlanOptions: map[string][]int{"medium": {3, 6}}},
		{ID: "a3", Type: "backups", Status: "active", SKU: "BACKUPS_PREMIUM"},
	})
	return apiHandler
}

func TestSubscriptionInfoRead(t *testing.T) {
	t.Parallel()
	apiHandler := newSubscriptionInfoAPI(t)
	f := serveAPI(t, apiHandler)

	output := f.Run("subscription:info", "-p", subInfoProjectID, "--format", "plain", "--no-header")
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for _, line := range []string{
		"id\t123456",
		"project_id\t" + subInfoProjectID,
		"project_title\tMy Project",
		"project_region\tregion-1",
		"project_region_label\tRegion 1",
		"project_endpoint\thttps://region-1.example.com/api/projects/" + subInfoProjectID,
		"project_ui\thttps://console.example.com/acme/" + subInfoProjectID,
		"organization_id\torg-id",
		"owner\torg-id",
		"owner_info\ttype: organization",
		"vendor\ttest-vendor",
		"status\tactive",
		"plan\tmedium",
		"is_trial_plan\tfalse",
		"created_at\t2014-04-01T10:00:00+00:00",
		"storage\t10240",
		"environments\t6",
		"user_licenses\t4",
		"backups\tBACKUPS_PREMIUM",
		"hipaa\tfalse",
		// The region is green, even if the organization has no discount for it.
		"green\ttrue",
	} {
		assert.Contains(t, lines, line)
	}
	for _, name := range []string{"title", "region", "subscription_id", "trial_plan", "invoiced", "services"} {
		assert.NotContains(t, output, "\n"+name+"\t")
	}

	cases := []struct{ property, want string }{
		{"id", "123456"},
		{"status", "active"},
		{"plan", "medium"},
		{"storage", "10240"},
		{"environments", "6"},
		{"environment_options.medium.1", "6"},
		{"owner_info.type", "organization"},
		{"green", "true"},
	}
	for _, c := range cases {
		t.Run(c.property, func(t *testing.T) {
			f := f.forSubtest(t)
			assert.Equal(t, c.want+"\n", f.Run("subscription:info", "-p", subInfoProjectID, c.property))
			assert.Equal(t, c.want+"\n", f.Run("subscription:info", "--id", "123456", c.property))
		})
	}
	assert.True(t, strings.HasSuffix(f.Run("subscription:info", "-p", subInfoProjectID, "url"), subInfoPath+"\n"))

	for _, property := range []string{"invoiced", "services", "services.fastly"} {
		_, stderr, err := f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID, property)
		assertExitCode(t, 1, err)
		assert.Contains(t, stderr, "The property is no longer available: "+property)
	}
	_, stderr, err := f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID, "nonexistent")
	assert.Error(t, err)
	assert.Contains(t, stderr, "Property not found: nonexistent")
	_, stderr, err = f.RunCombinedOutput("subscription:info", "--id", "999")
	assertExitCode(t, 1, err)
	assert.Contains(t, stderr, "Subscription not found: 999")

	// The user licenses are not read from the cached project.
	project := subscriptionInfoProject(5120)
	project.Subscription.UserLicenses = 5
	apiHandler.SetProjects([]*mockapi.Project{project})
	assert.Equal(t, "5\n", f.Run("subscription:info", "-p", subInfoProjectID, "user_licenses"))

	assert.Empty(t, apiHandler.Requests("GET", "/subscriptions/*"))
	assert.Empty(t, apiHandler.Requests("GET", "/organizations/*/subscriptions/*"))
}

func TestSubscriptionInfoPlanAllowance(t *testing.T) {
	t.Parallel()
	apiHandler := newSubscriptionInfoAPI(t)
	apiHandler.SetProjectAddons(subInfoProjectID, nil)
	// The region may not be visible to the user.
	apiHandler.SetRegions([]*mockapi.Region{})
	f := serveAPI(t, apiHandler)

	assert.Equal(t, "5120\n", f.Run("subscription:info", "-p", subInfoProjectID, "storage"))
	assert.Equal(t, "3\n", f.Run("subscription:info", "-p", subInfoProjectID, "environments"))

	// The allowance is not read from the cached project, as the plan may have changed.
	apiHandler.SetProjects([]*mockapi.Project{subscriptionInfoProject(6144)})
	assert.Equal(t, "6144\n", f.Run("subscription:info", "-p", subInfoProjectID, "storage"))
	output := f.Run("subscription:info", "-p", subInfoProjectID, "--format", "plain")
	assert.Contains(t, output, "\nstorage\t6144\n")
	assert.NotContains(t, output, "\ngreen\t")
}

func TestSubscriptionInfoReadErrors(t *testing.T) {
	t.Parallel()
	apiHandler := newSubscriptionInfoAPI(t)
	f := serveAPI(t, apiHandler)
	const warning = "the properties that depend on add-ons could not be loaded"

	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		apiHandler.FailNext("GET", subInfoPath+"/addons", status, mockapi.Problem(status, "add-ons error"))
		stdout, stderr, err := f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID, "--format", "plain")
		require.NoError(t, err, stderr)
		assert.Contains(t, stderr, warning)
		assert.Contains(t, stdout, "\nplan\tmedium\n")
		assert.NotContains(t, stdout, "\nstorage\t")

		// Requesting or updating an add-on property is an error.
		for _, args := range [][]string{{"storage"}, {"storage", "20480", "--yes"}} {
			apiHandler.FailNext("GET", subInfoPath+"/addons", status, mockapi.Problem(status, "add-ons error"))
			_, stderr, err = f.RunCombinedOutput(append([]string{"subscription:info", "-p", subInfoProjectID}, args...)...)
			assert.Error(t, err)
			assert.Contains(t, stderr, "add-ons error")
		}
	}
	assert.Equal(t, 10240, apiHandler.ProjectAddon(subInfoProjectID, "storage").Quantity)

	// Failing to reload the project is not reported as an add-ons error.
	apiHandler.FailNext("GET", "/projects/"+subInfoProjectID, http.StatusForbidden,
		mockapi.Problem(http.StatusForbidden, "project error"))
	_, stderr, err := f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID)
	assert.Error(t, err)
	assert.Contains(t, stderr, "project error")
	assert.NotContains(t, stderr, warning)

	apiHandler.FailNext("GET", subInfoPath, http.StatusNotFound, mockapi.Problem(http.StatusNotFound, "not found"))
	_, stderr, err = f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID)
	assertExitCode(t, 1, err)
	assert.Contains(t, stderr, "Project not found: "+subInfoProjectID)
}

func TestSubscriptionInfoUpdate(t *testing.T) {
	t.Parallel()

	t.Run("plan", func(t *testing.T) {
		t.Parallel()
		apiHandler := newSubscriptionInfoAPI(t)
		f := serveAPI(t, apiHandler)
		_, stderr, err := f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID, "plan", "large", "--yes")
		require.NoError(t, err, stderr)
		assert.Contains(t, stderr, "Property plan set to: large")
		assert.Equal(t, "large\n", f.Run("subscription:info", "-p", subInfoProjectID, "plan"))
		assert.Len(t, apiHandler.Requests("PATCH", subInfoPath), 1)

		_, stderr, err = f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID, "plan", "large", "--yes")
		require.NoError(t, err, stderr)
		assert.Contains(t, stderr, "Property plan already set as: large")
		assert.Len(t, apiHandler.Requests("PATCH", subInfoPath), 1)
	})

	addonCases := []struct {
		name     string
		property string
		status   string // The status of the existing add-on, if any.
		quantity int    // The quantity of the existing add-on.
		method   string
		path     string
	}{
		{"storage", "storage", "active", 10240, "PATCH", subInfoPath + "/addons/a1"},
		{"environments", "environments", "active", 10240, "PATCH", subInfoPath + "/addons/a1"},
		{"no add-on", "storage", "", 0, "POST", subInfoPath + "/addons"},
		{"failed add-on", "storage", "failed", 20480, "POST", subInfoPath + "/addons"},
	}
	for _, c := range addonCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			apiHandler := newSubscriptionInfoAPI(t)
			var addons []*mockapi.ProjectAddon
			if c.status != "" {
				addons = append(addons, &mockapi.ProjectAddon{ID: "a1", Type: c.property, Status: c.status, Quantity: c.quantity})
			}
			apiHandler.SetProjectAddons(subInfoProjectID, addons)
			f := serveAPI(t, apiHandler)
			_, stderr, err := f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID, c.property, "20480", "--yes")
			require.NoError(t, err, stderr)
			assert.Contains(t, stderr, "Property "+c.property+" set to: 20480")
			addon := apiHandler.ProjectAddon(subInfoProjectID, c.property)
			require.NotNil(t, addon)
			assert.Equal(t, 20480, addon.Quantity)
			assert.NotEqual(t, "failed", addon.Status)
			assert.Len(t, apiHandler.Requests(c.method, c.path), 1)
		})
	}

	t.Run("errors", func(t *testing.T) {
		t.Parallel()
		apiHandler := newSubscriptionInfoAPI(t)
		f := serveAPI(t, apiHandler)

		_, stderr, err := f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID, "green", "false", "--yes")
		assertExitCode(t, 1, err)
		assert.Contains(t, stderr, "Property not writable: green")

		apiHandler.FailNext("PATCH", subInfoPath+"/addons/*", http.StatusBadRequest,
			mockapi.Problem(http.StatusBadRequest, "the storage amount must be a multiple of 5120"))
		_, stderr, err = f.RunCombinedOutput("subscription:info", "-p", subInfoProjectID, "storage", "20481", "--yes")
		assert.Error(t, err)
		assert.Contains(t, stderr, "the storage amount must be a multiple of 5120")
		assert.NotContains(t, stderr, "set to")
		assert.Equal(t, 10240, apiHandler.ProjectAddon(subInfoProjectID, "storage").Quantity)
	})
}

// TestSubscriptionInfoWithoutOrganizations checks that the subscriptions API is used without the Organizations API.
func TestSubscriptionInfoWithoutOrganizations(t *testing.T) {
	t.Parallel()
	apiHandler := newSubscriptionInfoAPI(t)
	f := serveAPI(t, apiHandler)
	baseConfig, err := os.ReadFile("config.yaml")
	require.NoError(t, err)
	configFile := filepath.Join(t.TempDir(), "config.yaml")
	config := strings.Replace(string(baseConfig), "  organizations: true\n", "  organizations: false\n", 1)
	require.NoError(t, os.WriteFile(configFile, []byte(config), 0o600))
	f.useConfig(configFile)

	assert.Equal(t, "My Project\n", f.Run("subscription:info", "-p", subInfoProjectID, "project_title"))
	assert.Len(t, apiHandler.Requests("GET", "/subscriptions/123456"), 1)
	assert.Empty(t, apiHandler.Requests("GET", "/organizations/*/projects/*"))
}
