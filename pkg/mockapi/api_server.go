// Package mockapi provides mocks of the HTTP API for use in integration tests.
package mockapi

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

var TestPhoneVerificationCode = "123456"

type Handler struct {
	*chi.Mux

	t *testing.T

	store

	stepUpAMR      []string
	rejectedTokens []string
	requests       []Request
	faults         []fault
}

// RejectAccessToken makes requests with an access token fail with a 401 error, as if it were revoked.
func (h *Handler) RejectAccessToken(token string) {
	h.Lock()
	defer h.Unlock()
	h.rejectedTokens = append(h.rejectedTokens, token)
}

// RequireStepUp makes every request fail with a step-up authentication challenge (RFC 9470).
func (h *Handler) RequireStepUp(amr []string) {
	h.Lock()
	defer h.Unlock()
	h.stepUpAMR = amr
}

func NewHandler(t *testing.T) *Handler {
	h := &Handler{t: t}
	// The legacy CLI needs the current user's ID, e.g. to namespace its cache.
	h.myUser = &User{ID: "my-user-id", Username: "my-user", Email: "my-user@example.com"}
	h.Mux = chi.NewRouter()

	h.Use(RequestLogger(t))
	h.Use(h.recordRequests)

	h.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			authHeader := req.Header.Get("Authorization")
			require.NotEmpty(t, authHeader)
			require.True(t, strings.HasPrefix(authHeader, "Bearer "))
			h.RLock()
			stepUp := h.stepUpAMR
			rejected := slices.Contains(h.rejectedTokens, strings.TrimPrefix(authHeader, "Bearer "))
			h.RUnlock()
			if rejected {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_token"})
				return
			}
			if stepUp != nil {
				w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_user_authentication"`)
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"amr": stepUp})
				return
			}
			next.ServeHTTP(w, req)
		})
	})

	h.Use(h.injectFaults)
	h.Use(validateOpenAPI(t))

	h.Get("/users/me", h.handleUsersMe)
	h.Get("/me", h.handleMe)
	h.Get("/users/{user_id}/extended-access", h.handleUserExtendedAccess)
	h.Get("/users/{user_id}", h.handleGetUser)
	h.Get("/ref/users", h.handleUserRefs)
	h.Post("/me/verification", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"state": false, "type": ""})
	})

	var (
		phoneVerifyMu      sync.Mutex
		pendingPhoneCode   = TestPhoneVerificationCode
		phoneVerifyPending bool
	)

	// Phone verification endpoints — match the actual Upsun API (same paths the PHP CLI calls).
	const phoneSID = "test-sid-1"
	h.Post("/users/{user_id}/phonenumber", func(w http.ResponseWriter, _ *http.Request) {
		phoneVerifyMu.Lock()
		phoneVerifyPending = true
		phoneVerifyMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"sid": phoneSID})
	})
	h.Post("/users/{user_id}/phonenumber/{sid}", func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Code string `json:"code"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		phoneVerifyMu.Lock()
		pending := phoneVerifyPending
		phoneVerifyMu.Unlock()
		if !pending || body.Code != pendingPhoneCode {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid code"})
			return
		}
		phoneVerifyMu.Lock()
		phoneVerifyPending = false
		phoneVerifyMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "verified"})
	})

	h.Get("/organizations", h.handleListOrgs)
	h.Post("/organizations", h.handleCreateOrg)
	h.Get("/organizations/{organization_id}", h.handleGetOrg)
	h.Patch("/organizations/{organization_id}", h.handlePatchOrg)
	h.Delete("/organizations/{organization_id}", h.handleDeleteOrg)
	h.Get("/users/{user_id}/organizations", h.handleListOrgs)
	h.Get("/ref/organizations", h.handleOrgRefs)
	h.Get("/organizations/{organization_id}/projects", h.handleListOrgProjects)
	h.Get("/organizations/{organization_id}/projects/{project_id}", h.handleGetOrgProject)
	h.Patch("/organizations/{organization_id}/projects/{project_id}", h.handlePatchOrgProject)
	h.Delete("/organizations/{organization_id}/projects/{project_id}", h.handleDeleteOrgProject)
	h.Get("/organizations/{organization_id}/projects/{project_id}/addons", h.handleListProjectAddons)
	h.Post("/organizations/{organization_id}/projects/{project_id}/addons", h.handleCreateProjectAddon)
	h.Patch("/organizations/{organization_id}/projects/{project_id}/addons/{addon_id}", h.handlePatchProjectAddon)

	h.Post("/organizations/{organization_id}/subscriptions", h.handleCreateSubscription)
	h.Get("/organizations/{organization_id}/subscriptions", h.handleListOrgSubscriptions)
	h.Get("/subscriptions/{subscription_id}", h.handleGetSubscription)
	h.Get("/organizations/{organization_id}/subscriptions/{subscription_id}", h.handleGetSubscription)
	h.Delete("/subscriptions/{subscription_id}", h.handleDeleteSubscription)
	h.Delete("/organizations/{organization_id}/subscriptions/{subscription_id}", h.handleDeleteSubscription)
	h.Get("/organizations/{organization_id}/subscriptions/can-create", h.handleCanCreateSubscriptions)
	h.Get("/organizations/{organization_id}/setup/options", func(w http.ResponseWriter, _ *http.Request) {
		type options struct {
			Plans   []string `json:"plans"`
			Regions []string `json:"regions"`
		}
		_ = json.NewEncoder(w).Encode(options{[]string{"development"}, []string{"test-region"}})
	})
	h.Get("/organizations/{organization_id}/subscriptions/estimate", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"total": "$1,000 USD"})
	})

	h.Get("/billing/profiles/{billing_profile_id}", h.handleGetBillingProfile)
	h.Patch("/billing/profiles/{billing_profile_id}", h.handlePatchBillingProfile)

	h.Get("/projects/{project_id}", h.handleGetProject)
	h.Patch("/projects/{project_id}", h.handlePatchProject)
	h.Post("/projects/{project_id}/clear_build_cache", h.handleClearBuildCache)
	h.Get("/projects/{project_id}/settings", h.handleGetProjectSettings)
	h.Get("/projects/{project_id}/environments", h.handleListEnvironments)
	h.Get("/projects/{project_id}/environments/{environment_id}", h.handleGetEnvironment)
	h.Patch("/projects/{project_id}/environments/{environment_id}", h.handlePatchEnvironment)
	h.Get("/projects/{project_id}/environments/{environment_id}/settings", h.handleGetEnvironmentSettings)
	h.Patch("/projects/{project_id}/environments/{environment_id}/settings", h.handleSetEnvironmentSettings)
	h.Delete("/projects/{project_id}/environments/{environment_id}", h.handleDeleteEnvironment)
	for _, action := range []string{
		"deploy", "activate", "pause", "resume", "redeploy", "merge", "synchronize", "initialize",
	} {
		h.Post(
			"/projects/{project_id}/environments/{environment_id}/"+action,
			h.handleEnvironmentAction("environment."+action),
		)
	}
	h.Post("/projects/{project_id}/environments/{environment_id}/maintenance-redeploy", h.handleMaintenanceRedeploy)
	h.Post("/projects/{project_id}/maintenance-redeploy", h.handleProjectMaintenanceRedeploy)
	h.Post("/projects/{project_id}/environments/{environment_id}/branch", h.handleBranchEnvironment)
	h.Post("/projects/{project_id}/environments/{environment_id}/deactivate", h.handleDeactivateEnvironment)
	h.Get("/projects/{project_id}/environments/{environment_id}/backups", h.handleListBackups)
	h.Post("/projects/{project_id}/environments/{environment_id}/backups", h.handleCreateBackup)
	h.Get("/projects/{project_id}/environments/{environment_id}/deployments/current", h.handleGetCurrentDeployment)
	h.Get("/projects/{project_id}/environments/{environment_id}/deployments/next", h.handleGetNextDeployment)
	h.Patch("/projects/{project_id}/environments/{environment_id}/deployments/next", h.handlePatchNextDeployment)
	h.Get("/projects/{project_id}/environments/{environment_id}/autoscaling/settings", h.handleGetAutoscalingSettings)
	h.Get("/projects/{project_id}/domains", h.handleListProjectDomains)
	h.Get("/projects/{project_id}/domains/{name}", h.handleGetProjectDomain)
	h.Get("/projects/{project_id}/integrations", h.handleListProjectIntegrations)
	h.Get("/projects/{project_id}/integrations/{integration_id}", h.handleGetProjectIntegration)
	h.Get("/projects/{project_id}/integrations/{integration_id}/activities", h.handleListIntegrationActivities)
	h.Get("/projects/{project_id}/certificates", h.handleListProjectCertificates)
	h.Get("/projects/{project_id}/certificates/{certificate_id}", h.handleGetProjectCertificate)
	h.Get("/projects/{project_id}/user-access", h.handleProjectUserAccess)
	h.registerUserAccessRoutes()
	h.registerTeamRoutes()
	h.Get("/ref/projects", h.handleProjectRefs)

	h.Get("/regions", h.handleListRegions)
	h.Get("/regions/{region_id}", h.handleGetRegion)

	h.Get("/projects/{project_id}/activities", h.handleListProjectActivities)
	h.Get("/projects/{project_id}/activities/{id}", h.handleGetProjectActivity)
	h.Get("/projects/{project_id}/activities/{id}/log", h.handleGetProjectActivityLog)
	h.Post("/projects/{project_id}/activities/{id}/cancel", h.handleCancelProjectActivity)
	h.Get("/projects/{project_id}/environments/{environment_id}/activities", h.handleListEnvironmentActivities)
	h.Get("/projects/{project_id}/environments/{environment_id}/activities/{id}", h.handleGetEnvironmentActivity)

	h.Get("/projects/{project_id}/variables", h.handleListProjectVariables)
	h.Post("/projects/{project_id}/variables", h.handleCreateProjectVariable)
	h.Get("/projects/{project_id}/variables/{name}", h.handleGetProjectVariable)
	h.Patch("/projects/{project_id}/variables/{name}", h.handlePatchProjectVariable)
	h.Delete("/projects/{project_id}/variables/{name}", h.handleDeleteProjectVariable)
	h.Get("/projects/{project_id}/environments/{environment_id}/variables", h.handleListEnvLevelVariables)
	h.Post("/projects/{project_id}/environments/{environment_id}/variables", h.handleCreateEnvLevelVariable)
	h.Get("/projects/{project_id}/environments/{environment_id}/variables/{name}", h.handleGetEnvLevelVariable)
	h.Patch("/projects/{project_id}/environments/{environment_id}/variables/{name}", h.handlePatchEnvLevelVariable)
	h.Delete("/projects/{project_id}/environments/{environment_id}/variables/{name}", h.handleDeleteEnvLevelVariable)

	h.routeProjectResources()
	h.routeSSHKeys()

	return h
}
