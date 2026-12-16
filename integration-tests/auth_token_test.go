package tests

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/upsun/cli/pkg/mockapi"
)

func TestAuthToken_PrintsToken(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	defer authServer.Close()
	apiServer := httptest.NewServer(mockapi.NewHandler(t))
	defer apiServer.Close()

	f := newCommandFactory(t, apiServer.URL, authServer.URL)
	out := f.Run("auth:token", "--no-warn")
	assert.Equal(t, "access-token-1", strings.TrimSpace(out))
}

func TestAuthToken_HeaderFlag(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	defer authServer.Close()
	apiServer := httptest.NewServer(mockapi.NewHandler(t))
	defer apiServer.Close()

	f := newCommandFactory(t, apiServer.URL, authServer.URL)
	out := f.Run("auth:token", "--no-warn", "--header")
	assert.Equal(t, "Authorization: Bearer access-token-1", strings.TrimSpace(out))
}

func TestAuthToken_WarnsByDefault(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	defer authServer.Close()
	apiServer := httptest.NewServer(mockapi.NewHandler(t))
	defer apiServer.Close()

	f := newCommandFactory(t, apiServer.URL, authServer.URL)
	_, stderr, err := f.RunCombinedOutput("auth:token")
	require.NoError(t, err)
	assert.Contains(t, stderr, "Warning")
}

func TestAuthToken_Resource(t *testing.T) {
	t.Parallel()
	authServer := mockapi.NewAuthServer(t)
	defer authServer.Close()
	apiHandler := mockapi.NewHandler(t)
	apiHandler.SetMyUser(&mockapi.User{ID: "u1", Username: "testuser", Email: "test@example.com"})
	apiServer := httptest.NewServer(apiHandler)
	defer apiServer.Close()
	const resource = "https://mcp.example.com/mcp"

	t.Run("configured API token", func(t *testing.T) {
		f := newGoAuthCommandFactory(t, apiServer.URL, authServer.URL)
		before := authServer.APITokenExchanges()
		assert.Equal(t, "access-token-1", f.Run("auth:token", "-W"))
		revokedBefore := len(authServer.RevokedTokens())
		// The resource token is not stored: each run exchanges the API token, and the normal token is kept.
		for range 2 {
			assert.Equal(t, "access-token-1-for-resource", f.Run("auth:token", "-W", "--resource", resource))
		}
		assert.Equal(t, "access-token-1", f.Run("auth:token", "-W"))
		assert.Equal(t, before+3, authServer.APITokenExchanges())
		// The refresh tokens from the resource exchanges are revoked.
		assert.Len(t, authServer.RevokedTokens(), revokedBefore+2)
	})

	t.Run("invalid API token", func(t *testing.T) {
		f := newGoAuthCommandFactory(t, apiServer.URL, authServer.URL)
		f.extraEnv = append(f.extraEnv, EnvPrefix+"TOKEN=invalid")
		_, stderr, err := f.RunCombinedOutput("auth:token", "-W", "--resource", resource)
		assert.Error(t, err)
		assert.Contains(t, stderr, "the API token is invalid")
	})

	t.Run("stored API token", func(t *testing.T) {
		f := newGoAuthCommandFactory(t, apiServer.URL, authServer.URL)
		f.extraEnv = append(f.extraEnv, EnvPrefix+"TOKEN=", EnvPrefix+"API_WRITE_USER_SSH_CONFIG=0")
		_, stderr, err := f.RunInteractive(mockapi.ValidAPITokens[1]+"\n", "auth:api-token-login")
		require.NoError(t, err, "stderr: %s", stderr)
		assert.Equal(t, "access-token-2-for-resource", f.Run("auth:token", "-W", "--resource", resource))
	})

	t.Run("no API token", func(t *testing.T) {
		f := newGoAuthCommandFactory(t, apiServer.URL, authServer.URL)
		f.extraEnv = append(f.extraEnv, EnvPrefix+"TOKEN=")
		_, stderr, err := f.RunCombinedOutput("auth:token", "-W", "--resource", resource)
		assert.Error(t, err)
		assert.Contains(t, stderr, "can only be obtained with an API token")
	})

	t.Run("access token", func(t *testing.T) {
		f := newGoAuthCommandFactory(t, apiServer.URL, authServer.URL)
		f.extraEnv = append(f.extraEnv, EnvPrefix+"TOKEN=", EnvPrefix+"API_TOKEN=from-env")
		_, stderr, err := f.RunCombinedOutput("auth:token", "-W", "--resource", resource)
		assert.Error(t, err)
		assert.Contains(t, stderr, "can only be obtained with an API token")
	})

	t.Run("invalid resource", func(t *testing.T) {
		f := newGoAuthCommandFactory(t, apiServer.URL, authServer.URL)
		_, stderr, err := f.RunCombinedOutput("auth:token", "-W", "--resource", "mcp.example.com")
		assert.Error(t, err)
		assert.Contains(t, stderr, "invalid resource")
	})

	for _, r := range authServer.APITokenResources() {
		assert.Equal(t, resource, r)
	}
	assert.Len(t, authServer.APITokenResources(), 4)
}
