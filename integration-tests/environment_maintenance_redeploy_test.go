package tests

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/upsun/cli/pkg/mockapi"
)

const maintenanceRedeployType = "environment.maintenance.redeploy"

// setUpMaintenanceRedeploy configures a project with two active environments and an inactive one.
func setUpMaintenanceRedeploy(t *testing.T, admin bool) *testProject {
	main := makeEnv(layoutProjectID, "main", "production", "active", nil)
	main.AddOperations("maintenance-redeploy")
	staging := makeEnv(layoutProjectID, "staging", "staging", "active", "main")
	staging.AddOperations("maintenance-redeploy")
	p := setUpProject(t, main, staging, makeEnv(layoutProjectID, "old", "development", "inactive", "main"))
	links := []string{
		"self=/projects/" + layoutProjectID,
		"environments=/projects/" + layoutProjectID + "/environments",
	}
	if admin {
		links = append(links, "#maintenance-redeploy=/projects/"+layoutProjectID+"/maintenance-redeploy")
	}
	p.api.SetProjects([]*mockapi.Project{{
		ID: layoutProjectID, Title: "Test Project", DefaultBranch: "main", Links: mockapi.MakeHALLinks(links...),
	}})
	return p
}

// scheduleMaintenance adds a maintenance activity for an environment, which has not started yet.
func scheduleMaintenance(p *testProject, id, environmentID, state string) {
	now := time.Now()
	p.api.SetProjectActivities(layoutProjectID, []*mockapi.Activity{{
		ID: id, Type: maintenanceRedeployType, State: state,
		Project: layoutProjectID, Environments: []string{environmentID},
		Description: "Scheduled maintenance", Text: "Scheduled maintenance", CreatedAt: now, UpdatedAt: now,
	}})
}

func TestEnvironmentMaintenanceRedeploy(t *testing.T) {
	t.Parallel()
	p := setUpMaintenanceRedeploy(t, false)

	_, stdErr, err := p.f.RunCombinedOutput("environment:maintenance-redeploy", "-p", layoutProjectID, "-e", "main")
	require.NoError(t, err)
	assert.Contains(t, stdErr, "Are you sure you want to redeploy the environment main with the latest image updates?")
	assert.Contains(t, stdErr, "Mock log for "+maintenanceRedeployType)
	assert.Equal(t, []mockapi.EnvironmentAction{
		{Type: maintenanceRedeployType, Body: map[string]any{"safe": true}},
	}, p.actions("main"))
	assert.Empty(t, p.actions("staging"))

	p.api.SetActivityResult(mockapi.ActivityResultFailure)
	_, _, err = p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "-e", "main")
	assertExitCode(t, 1, err)

	_, stdErr, err = p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "-e", "main", "--no-wait")
	require.NoError(t, err)
	assert.NotContains(t, stdErr, "Waiting for")
	assert.Len(t, p.actions("main"), 3)
}

func TestEnvironmentMaintenanceRedeployAlreadyScheduled(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"scheduled", "pending"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			p := setUpMaintenanceRedeploy(t, false)
			scheduleMaintenance(p, "scheduled1", "main", state)
			p.api.SetActivityResult(mockapi.ActivityResultFailure)

			_, stdErr, err := p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "-e", "main")
			assertExitCode(t, 1, err)
			assert.Contains(t, stdErr, "Waiting for the activity: [scheduled1] Scheduled maintenance")
			assert.Len(t, p.api.ProjectActivities(layoutProjectID), 1)
		})
	}
}

func TestEnvironmentMaintenanceRedeployMultipleScheduled(t *testing.T) {
	t.Parallel()
	p := setUpMaintenanceRedeploy(t, false)
	scheduleMaintenance(p, "scheduled1", "main", "scheduled")
	scheduleMaintenance(p, "scheduled2", "main", "scheduled")

	// Only one of the activities is started. Checking which is retried after a temporary error.
	p.api.FailNext("GET", "/projects/*/activities/scheduled1", http.StatusBadGateway, "<html>Bad gateway</html>")
	_, stdErr, err := p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "-e", "main")
	require.NoError(t, err)
	assert.Contains(t, stdErr, "Waiting for the activity: [scheduled")
	assert.Contains(t, stdErr, "maintenance that was not started now (activities: 1)")
}

func TestEnvironmentMaintenanceRedeployErrors(t *testing.T) {
	t.Parallel()
	p := setUpMaintenanceRedeploy(t, false)

	_, stdErr, err := p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "-e", "old")
	assertExitCode(t, 1, err)
	assert.Contains(t, stdErr, "can't be redeployed")
	assert.Contains(t, stdErr, "The environment is not active.")

	_, stdErr, err = p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "--all")
	assertExitCode(t, 1, err)
	assert.Contains(t, stdErr, "This requires project admin access.")

	_, stdErr, err = p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "--all", "-e", "main")
	assertExitCode(t, 1, err)
	assert.Contains(t, stdErr, "cannot be used together")

	p.api.FailNext("POST", "/projects/*/environments/main/maintenance-redeploy", http.StatusBadRequest,
		mockapi.Problem(http.StatusBadRequest, "Environment is paused"))
	_, stdErr, err = p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "-e", "main")
	assert.Error(t, err)
	assert.Contains(t, stdErr, "Environment is paused")

	assert.Empty(t, p.api.ProjectActivities(layoutProjectID))
}

func TestEnvironmentMaintenanceRedeployAll(t *testing.T) {
	t.Parallel()
	p := setUpMaintenanceRedeploy(t, true)

	_, stdErr, err := p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "--all")
	require.NoError(t, err)
	assert.Contains(t, stdErr, "Are you sure you want to redeploy all active environments on the project")
	assert.Contains(t, stdErr, "activity:list --project "+layoutProjectID+" --all --type "+maintenanceRedeployType)
	assert.NotContains(t, stdErr, "Waiting for")
	requests := p.api.Requests("POST", "/projects/*/maintenance-redeploy")
	require.Len(t, requests, 1)
	assert.JSONEq(t, `{"safe": true}`, requests[0].Body)
	assert.Len(t, p.api.ProjectActivities(layoutProjectID), 2)
}

func TestEnvironmentMaintenanceRedeployAllWait(t *testing.T) {
	t.Parallel()
	p := setUpMaintenanceRedeploy(t, true)
	scheduleMaintenance(p, "scheduled1", "main", "scheduled")
	// The API does not start this one, so the command must not wait for it.
	scheduleMaintenance(p, "scheduled2", "old", "scheduled")

	_, stdErr, err := p.f.RunCombinedOutput("maintenance-redeploy", "-p", layoutProjectID, "--all", "--wait")
	require.NoError(t, err)
	assert.Contains(t, stdErr, "Waiting for 2 activities:")
	assert.Contains(t, stdErr, "scheduled1")
	assert.NotContains(t, stdErr, "scheduled2")
	assert.Contains(t, stdErr, "maintenance that was not started now (activities: 1)")
}
