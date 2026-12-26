package e2e_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/session"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/startup"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServerStartup(t *testing.T) {
	// Setup a core server for the backup to connect to
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	for _, role := range []tower.Role{
		tower.RoleUninitialized,
		tower.RoleCore,
		tower.RoleBackup,
	} {
		t.Run(string(role), func(t *testing.T) {
			setup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(role), CoreAddress: coreSetup.address, CoreToken: coreSetup.token})
			require.NoError(t, err, "Failed to start test server")

			client := getAPIClientFromConfig(setup.cnf, "")

			apiTowerInfo, _, err := client.TowersAPI.GetServerInfo(t.Context()).Execute()
			require.NoError(t, err, "Failed to get server info")

			if apiTowerInfo.GetRole() != string(role) {
				t.Fatalf("Expected server role to be '%s', got '%s'", role, apiTowerInfo.GetRole())
			}

			// The generated client has no websocket support
			_, resp, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://localhost:"+setup.cnf.Port+"/api/v1/ws", nil)
			require.ErrorIs(t, err, websocket.ErrBadHandshake, "anonymous websocket must be rejected")
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		})
	}

	t.Run("with an unreadable home folder", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores directory permissions")
		}

		homePath := filepath.Join(coreSetup.cnf.DataPath, "users", "admin")

		require.NoError(t, os.Chmod(homePath, 0o000))
		t.Cleanup(func() { _ = os.Chmod(homePath, 0o755) })

		// Nothing is in memory after a restart
		coreSetup.ctx.ClearCache()

		coreSetup.ctx.FileService, err = file_service.NewFileService(coreSetup.ctx)
		require.NoError(t, err)
		require.NoError(t, startup.RunStartups(coreSetup.ctx, coreSetup.cnf))
	})
}

func TestResetTowerRevokesCredentials(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	userSession, err := session.Create(coreSetup.ctx, "resetuser")
	require.NoError(t, err)

	openSockets(t, coreSetup, client)

	_, err = client.TowersAPI.ResetTower(t.Context()).Execute()
	require.NoError(t, err)

	_, err = session.GetByID(coreSetup.ctx, userSession.ID)
	require.ErrorIs(t, err, session.ErrSessionNotFound)

	apiKeys, err := auth.GetAllTokensByTowerID(coreSetup.ctx, coreSetup.ctx.LocalTowerID)
	require.NoError(t, err)
	assert.Empty(t, apiKeys)
	assert.Empty(t, coreSetup.ctx.ClientService.GetAllClients())

	// The config still has the role, but only a new server sets itself up with the default password
	cnf := coreSetup.cnf
	cnf.GenerateAdminAPIToken = false

	restarted, err := startTestServer(t.Context(), t.Name(), cnf)
	require.NoError(t, err)

	local, err := tower.GetLocal(restarted.ctx)
	require.NoError(t, err)
	assert.Equal(t, tower.RoleUninitialized, local.Role)
}
