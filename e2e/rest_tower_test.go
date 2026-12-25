package e2e_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/gorilla/websocket"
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

			towerInfo, resp, err := client.TowersAPI.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{
				Name:     "core",
				Role:     string(tower.RoleCore),
				Username: "admin",
				Password: "adminadmin1",
			}).Execute()
			if !allowPublic {
				require.Error(t, err)
				assert.Equal(t, http.StatusForbidden, resp.StatusCode)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, string(tower.RoleCore), towerInfo.GetRole())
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

	t.Run("a basic user cannot refresh a tower over the websocket", func(t *testing.T) {
		autoActivate := true
		_, err := client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
			Username: "basicuser", Password: "TestPass123", FullName: "Basic User", AutoActivate: &autoActivate,
		}).Execute()
		require.NoError(t, err)

		_, login, err := client.UsersAPI.LoginUser(t.Context()).LoginParams(openapi.LoginBody{Username: "basicuser", Password: "TestPass123"}).Execute()
		require.NoError(t, err)

		header := http.Header{"Cookie": login.Header.Values("Set-Cookie")}
		conn, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://localhost:"+coreSetup.cnf.Port+"/api/v1/ws", header)
		require.NoError(t, err)

		defer conn.Close() //nolint:errcheck

		require.NoError(t, conn.WriteJSON(websocket_mod.WsResponseInfo{
			Action: websocket_mod.RefreshTower, Content: websocket_mod.WsData{"towerID": coreSetup.ctx.LocalTowerID},
		}))
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

		var res websocket_mod.WsResponseInfo
		require.NoError(t, conn.ReadJSON(&res))
		assert.NotEmpty(t, res.Error)
	})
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

	t.Run("canceling a task does not wait for stalled notifications", func(t *testing.T) {
		header := http.Header{"Authorization": {"Bearer " + coreSetup.token}}
		conn, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://localhost:"+coreSetup.cnf.Port+"/api/v1/ws", header)
		require.NoError(t, err)

		defer conn.Close() //nolint:errcheck

		ctx := coreSetup.ctx

		require.Eventually(t, func() bool { return len(ctx.ClientService.GetAllClients()) == 1 }, 5*time.Second, time.Millisecond)

		ctx.TaskService.RegisterJob("blocking-job", func(tsk *task.Task) { <-tsk.Ctx.Done() })

		tsk, err := ctx.TaskService.DispatchJob(ctx, "blocking-job", task.NewTestMetadata("blocking-job"), nil)
		require.NoError(t, err)

		// The client never reads, and this message is too large for the socket buffers, so its delivery stalls.
		ctx.Notify(ctx, notify.NewSystemNotification(websocket_mod.StartupProgressEvent, websocket_mod.WsData{"data": strings.Repeat("x", 32<<20)}))

		require.NoError(t, conn.WriteJSON(websocket_mod.WsResponseInfo{
			Action: websocket_mod.CancelTask, Content: websocket_mod.WsData{"taskID": tsk.ID()},
		}))

		assert.Eventually(t, func() bool {
			exited, _ := tsk.Status()

			return exited
		}, 5*time.Second, 10*time.Millisecond)
	})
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
