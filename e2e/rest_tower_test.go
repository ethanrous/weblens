package e2e_test

import (
	"net/http"
	"testing"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetServerInfo(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get server info - no auth required
	serverInfo, resp, err := client.TowersAPI.GetServerInfo(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotEmpty(t, serverInfo.GetId())
	assert.Equal(t, "core", serverInfo.GetRole())
}

func TestInitializeTowerFromPublicAddress(t *testing.T) {
	for name, allowPublic := range map[string]bool{"forbidden by default": false, "allowed by config": true} {
		t.Run(name, func(t *testing.T) {
			setup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleUninitialized), AllowPublicConnectionSetup: allowPublic})
			require.NoError(t, err, "Failed to start test server")

			client := getAPIClientFromConfig(setup.cnf, "")
			client.GetConfig().AddDefaultHeader("X-Forwarded-For", "203.0.113.7")

			// The handler rejects the unsupported role, so a request that passes the guard changes nothing.
			_, resp, err := client.TowersAPI.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{Role: "unsupported"}).Execute()
			require.Error(t, err)
			assert.Equal(t, !allowPublic, resp.StatusCode == http.StatusForbidden, "got status %d", resp.StatusCode)
		})
	}
}

func TestGetRemotes(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get remotes (admin only) - should return empty list for fresh server
	remotes, resp, err := client.TowersAPI.GetRemotes(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	// Fresh server should have no remotes
	assert.Equal(t, 0, len(remotes))
}

func TestEnableTraceLogging(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Enable trace logging (admin only)
	resp, err := client.TowersAPI.EnableTraceLogging(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestGetRunningTasks(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Default: running tasks only.
	tasks, resp, err := client.TowersAPI.GetRunningTasks(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotNil(t, tasks)

	// includeExited=true is accepted and still returns a valid (possibly larger) list.
	allTasks, resp, err := client.TowersAPI.GetRunningTasks(t.Context()).IncludeExited(true).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotNil(t, allTasks)
	assert.GreaterOrEqual(t, len(allTasks), len(tasks))
}

func TestFlushCache(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Flush cache (admin only)
	respBody, resp, err := client.TowersAPI.FlushCache(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "Cache flushed successfully", respBody.GetMessage())
}

func TestGetConfig(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get config (admin only)
	cfg, resp, err := client.FeatureFlagsAPI.GetFlags(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.NotNil(t, cfg)
}

// Note: TestSetConfig is skipped because the OpenAPI interface for ConfigValue
// doesn't match the server's expected format (map vs direct bool value)
