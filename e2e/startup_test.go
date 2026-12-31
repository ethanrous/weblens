package e2e_test

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/session"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/startup"
	file_service "github.com/ethanrous/weblens/services/file"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestServerStartup(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{
		InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true, DoAutomaticBackup: true, BackupInterval: 10 * time.Millisecond,
	})
	require.NoError(t, err, "Failed to start test server")

	for _, role := range []tower.Role{
		tower.RoleUninitialized,
		tower.RoleCore,
	} {
		t.Run(string(role), func(t *testing.T) {
			setup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(role)})
			require.NoError(t, err, "Failed to start test server")

			client := getAPIClientFromConfig(setup.cnf, "")

			apiTowerInfo, _, err := client.TowersAPI.GetServerInfo(t.Context()).Execute()
			require.NoError(t, err, "Failed to get server info")

			assert.Equal(t, string(role), apiTowerInfo.GetRole())

			// The generated client has no websocket support
			_, resp, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://localhost:"+setup.cnf.Port+"/api/v1/ws", nil)
			require.ErrorIs(t, err, websocket.ErrBadHandshake, "anonymous websocket must be rejected")
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		})
	}

	t.Run("with a database error", func(t *testing.T) {
		towers := coreSetup.ctx.DB.Collection(tower.TowerCollectionKey)
		setName := func(name any) {
			_, err := towers.UpdateOne(t.Context(), bson.M{"isThisTower": true}, bson.M{"$set": bson.M{"name": name}})
			require.NoError(t, err)
		}

		// A tower cannot read a document with this name
		setName(1)

		_, err := startTestServer(t.Context(), t.Name(), coreSetup.cnf)
		require.Error(t, err)

		count, err := towers.CountDocuments(t.Context(), bson.M{"isThisTower": true})
		require.NoError(t, err)
		assert.EqualValues(t, 1, count)
		assert.Never(t, func() bool { return countRunning(t, "jobs.BackupD(") != 1 }, 100*time.Millisecond, 10*time.Millisecond)
		setName("core")
	})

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

		// The file can exist, so a backup must not take it for a deleted one
		_, err = coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Children("admin", "some-file"))
		require.Error(t, err)
		require.NotErrorIs(t, err, file.ErrFileNotFound)
	})
}

func TestResetTower(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true, DoAutomaticBackup: true})
	require.NoError(t, err, "Failed to start test server")

	requireLoops := func(want int) {
		t.Helper()

		for _, loop := range []string{"jobs.BackupD(", "embed.WatchHealth(", "websocket.ConnectToCores("} {
			assert.Equal(t, want, countRunning(t, loop), loop)
		}
	}

	requireLoops(1)

	home, err := coreSetup.ctx.FileService.GetFileByFilepath(coreSetup.ctx, file.UsersRootPath.Child("admin", true))
	require.NoError(t, err)
	_, err = coreSetup.ctx.FileService.CreateFile(coreSetup.ctx, home, "file", []byte("content"))
	require.NoError(t, err)

	files := getFiles(t, coreSetup)
	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	userSession, err := session.Create(coreSetup.ctx, "resetuser")
	require.NoError(t, err)

	openSockets(t, coreSetup, client)

	_, err = client.TowersAPI.ResetTower(t.Context()).Execute()
	require.NoError(t, err)

	_, err = session.GetByID(coreSetup.ctx, userSession.ID)
	require.ErrorIs(t, err, session.ErrSessionNotFound)

	apiKeys, err := auth.GetTokensByUser(coreSetup.ctx, "admin")
	require.NoError(t, err)
	assert.Empty(t, apiKeys)
	assert.Empty(t, coreSetup.ctx.ClientService.GetAllClients())

	// Only a new tower sets itself up
	cnf := coreSetup.cnf
	cnf.GenerateAdminAPIToken = false

	restarted, err := startTestServer(t.Context(), t.Name(), cnf)
	require.NoError(t, err)

	info, _, err := getAPIClientFromConfig(restarted.cnf, "").TowersAPI.GetServerInfo(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, string(tower.RoleUninitialized), info.GetRole())

	_, _, err = client.TowersAPI.InitializeTower(t.Context()).Request(openapi.WlstructsInitServerParams{Name: "tower", Username: "admin", Password: "newpassword1"}).Execute()
	require.NoError(t, err)

	assert.Equal(t, files, getFiles(t, coreSetup))

	// Each of the two running towers has its own
	requireLoops(2)
}

// countRunning returns how many goroutines of all towers are in a function.
func countRunning(t *testing.T, function string) int {
	t.Helper()

	stacks := strings.Builder{}
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&stacks, 2))

	return strings.Count(stacks.String(), function)
}
