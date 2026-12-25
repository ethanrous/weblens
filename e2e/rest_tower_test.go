package e2e_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/session"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	"github.com/ethanrous/weblens/services/notify"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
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

func TestInitializeTowerSessionError(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start core test server")

	setup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleUninitialized)})
	require.NoError(t, err, "Failed to start test server")

	// Make Mongo reject every new session
	err = setup.ctx.DB.RunCommand(t.Context(), bson.D{{Key: "collMod", Value: session.CollectionKey}, {Key: "validator", Value: bson.M{"never": true}}}).Err()
	require.NoError(t, err)

	_, resp, err := getAPIClientFromConfig(setup.cnf, "").TowersAPI.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{
		Name:        "backup",
		Role:        string(tower.RoleBackup),
		Username:    "admin",
		Password:    "adminadmin1",
		CoreAddress: &coreSetup.address,
		CoreKey:     &coreSetup.token,
	}).Execute()
	require.Error(t, err)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Truef(t, json.Valid(body), "the response must be a single error: %s", body)
	assert.Contains(t, string(body), "session")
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
