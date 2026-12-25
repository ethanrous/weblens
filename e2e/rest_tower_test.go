package e2e_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/job"
	"github.com/ethanrous/weblens/models/session"
	"github.com/ethanrous/weblens/models/task"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/models/usermodel"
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

			params := openapi.WlstructsInitServerParams{
				Name:     "core",
				Role:     string(tower.RoleCore),
				Username: "admin",
				Password: "short",
			}

			_, resp, err := client.TowersAPI.InitializeTower(t.Context()).Request(params).Execute()
			require.Error(t, err)

			if !allowPublic {
				assert.Equal(t, http.StatusForbidden, resp.StatusCode)

				return
			}

			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

			// A rejected password does not use up the setup
			params.Password = "adminadmin1"
			towerInfo, _, err := client.TowersAPI.InitializeTower(t.Context()).Request(params).Execute()
			require.NoError(t, err)
			assert.Equal(t, string(tower.RoleCore), towerInfo.GetRole())

			owner, err := usermodel.GetServerOwner(setup.ctx)
			require.NoError(t, err)

			_, err = setup.ctx.FileService.GetFileByID(setup.ctx, owner.HomeID)
			assert.NoError(t, err)
		})
	}
}

func TestInitializeTowerSessionError(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start core test server")

	// The core accepts this key, but not to add a backup
	require.NoError(t, usermodel.SaveUser(coreSetup.ctx, &usermodel.User{Username: "basicuser", Password: "TestPass123", Activated: true, UserPerms: usermodel.UserPermissionBasic}))
	basicKey, err := auth.GenerateNewToken(coreSetup.ctx, "basic-key", "basicuser", coreSetup.ctx.LocalTowerID)
	require.NoError(t, err)

	basicToken := base64.StdEncoding.EncodeToString(basicKey.Token[:])

	for remoteCount, role := range []tower.Role{tower.RoleCore, tower.RoleBackup} {
		t.Run(string(role), func(t *testing.T) {
			setup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleUninitialized)})
			require.NoError(t, err, "Failed to start test server")

			setSessionValidator := func(validator bson.M) {
				err := setup.ctx.DB.RunCommand(t.Context(), bson.D{{Key: "collMod", Value: session.CollectionKey}, {Key: "validator", Value: validator}}).Err()
				require.NoError(t, err)
			}

			assertRemoteCount := func(s setupResult, count int) {
				remotes, err := tower.GetRemotes(s.ctx)
				require.NoError(t, err)
				assert.Len(t, remotes, count)
			}

			client := getAPIClientFromConfig(setup.cnf, "")
			params := openapi.WlstructsInitServerParams{
				Name:        "new server",
				Role:        string(role),
				Username:    "admin",
				Password:    "adminadmin1",
				CoreAddress: &coreSetup.address,
				CoreKey:     &coreSetup.token,
			}

			requireAccount := func(password string) {
				users, err := usermodel.GetAllUsers(setup.ctx)
				require.NoError(t, err)
				require.Len(t, users, 1)
				assert.Equal(t, "admin", users[0].Username)
				assert.False(t, users[0].IsOwner())
				assert.True(t, users[0].CheckLogin(password))
			}

			// The server has an account and knows the core from before a reset
			require.NoError(t, usermodel.SaveUser(setup.ctx, &usermodel.User{Username: "admin", Password: "OldPass123", Activated: true, UserPerms: usermodel.UserPermissionAdmin}))

			knownCore := tower.Instance{TowerID: coreSetup.ctx.LocalTowerID, Name: "old name", Role: tower.RoleCore}
			require.NoError(t, tower.SaveTower(setup.ctx, &knownCore))

			// If the core refuses the backup, the account does not change
			if role == tower.RoleBackup {
				params.CoreKey = &basicToken
				_, _, err = client.TowersAPI.InitializeTower(t.Context()).Request(params).Execute()
				require.Error(t, err)
				requireAccount("OldPass123")

				params.CoreKey = &coreSetup.token
			}

			// The new owner cannot be saved, because the password is too long for bcrypt
			longPassword := params
			longPassword.Password = strings.Repeat("a1", 40)
			_, _, err = client.TowersAPI.InitializeTower(t.Context()).Request(longPassword).Execute()
			require.Error(t, err)
			requireAccount("OldPass123")

			// Make Mongo reject every new session
			setSessionValidator(bson.M{"never": true})

			// The failed setup keeps an account that it replaced, but not a new one
			for _, username := range []string{"admin", "new-admin"} {
				params.Username = username
				_, resp, err := client.TowersAPI.InitializeTower(t.Context()).Request(params).Execute()
				require.Error(t, err)

				body, err := io.ReadAll(resp.Body)
				require.NoError(t, err)
				assert.Truef(t, json.Valid(body), "the response must be a single error: %s", body)
				assert.Contains(t, string(body), "session")
				requireAccount(params.Password)
			}

			// Nothing else changed on this server, so the setup can run again. The core keeps its record of the backup, which the next setup replaces.
			remotes, err := tower.GetRemotes(setup.ctx)
			require.NoError(t, err)
			assert.Equal(t, []tower.Instance{knownCore}, remotes)
			assertRemoteCount(coreSetup, remoteCount)
			setSessionValidator(bson.M{})

			params.Username = "other-admin"
			_, _, err = client.TowersAPI.InitializeTower(t.Context()).Request(params).Execute()
			require.NoError(t, err)

			owner, err := usermodel.GetServerOwner(setup.ctx)
			require.NoError(t, err)
			assert.Equal(t, params.Username, owner.Username)

			assertRemoteCount(setup, 1)
			assertRemoteCount(coreSetup, remoteCount)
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

	t.Run("the local tower is not a remote that can be deleted", func(t *testing.T) {
		resp, err := client.TowersAPI.DeleteRemote(t.Context(), coreSetup.ctx.LocalTowerID).Execute()
		require.Error(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)

		_, _, err = client.TowersAPI.GetServerInfo(t.Context()).Execute()
		assert.NoError(t, err)
	})

	t.Run("a tower with the ID of the local tower is refused", func(t *testing.T) {
		role, name := string(tower.RoleCore), "copy"

		_, resp, err := client.TowersAPI.CreateRemote(t.Context()).Request(openapi.NewServerParams{
			Role: &role, Name: &name, CoreAddress: &coreSetup.address, UsingKey: &coreSetup.token,
		}).Execute()
		require.Error(t, err)
		assert.Equal(t, http.StatusConflict, resp.StatusCode)
	})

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

	ctx := coreSetup.ctx
	blockingJob := func(tsk *task.Task) {
		tsk.SetResult(task.Result{})
		<-tsk.Ctx.Done()
	}

	connect := func(t *testing.T, token string) *websocket.Conn {
		header := http.Header{"Authorization": {"Bearer " + token}}
		conn, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://localhost:"+coreSetup.cnf.Port+"/api/v1/ws", header)
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })

		return conn
	}

	requireCancel := func(t *testing.T, conn *websocket.Conn, tsk *task.Task) {
		require.NoError(t, conn.WriteJSON(websocket_mod.WsResponseInfo{
			Action: websocket_mod.CancelTask, Content: websocket_mod.WsData{"taskID": tsk.ID()},
		}))
		require.Eventually(t, func() bool {
			exited, _ := tsk.Status()

			return exited
		}, 5*time.Second, 10*time.Millisecond)
	}

	t.Run("canceling a task does not wait for stalled notifications", func(t *testing.T) {
		conn := connect(t, coreSetup.token)

		require.Eventually(t, func() bool { return len(ctx.ClientService.GetAllClients()) == 1 }, 5*time.Second, time.Millisecond)

		ctx.TaskService.RegisterJob("blocking-job", blockingJob)

		tsk, err := ctx.TaskService.DispatchJob(ctx, "blocking-job", task.NewTestMetadata("blocking-job"), nil)
		require.NoError(t, err)

		// The client never reads, and this message is too large for the socket buffers, so its delivery stalls.
		ctx.Notify(ctx, notify.NewSystemNotification(websocket_mod.StartupProgressEvent, websocket_mod.WsData{"data": strings.Repeat("x", 32<<20)}))

		requireCancel(t, conn, tsk)

		// The stalled delivery does not delay a disconnect either
		start := time.Now()

		require.NoError(t, ctx.ClientService.DisconnectAll(ctx))
		assert.Less(t, time.Since(start), 5*time.Second)
	})

	t.Run("a canceled scan sends no events about its files", func(t *testing.T) {
		home, err := ctx.FileService.GetFileByFilepath(ctx, file_model.UsersRootPath.Child("admin", true))
		require.NoError(t, err)

		photo, err := ctx.FileService.CreateFile(ctx, home, "photo.jpg", []byte("photo"))
		require.NoError(t, err)
		photo.SetContentID("photo")

		started, reported := make(chan struct{}), make(chan struct{})

		ctx.TaskService.RegisterJob(job.IndexFileTask, func(tsk *task.Task) {
			tsk.SetCleanup(func(*task.Task) { close(reported) })
			close(started)
			blockingJob(tsk)
		})

		conn := connect(t, coreSetup.token)
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(20*time.Second)))

		events := ""

		awaitEvent := func(want websocket_mod.WsEvent) (msg websocket_mod.WsResponseInfo) {
			for msg.EventTag != want {
				require.NoError(t, conn.ReadJSON(&msg), "no %s event", want)

				events += string(msg.EventTag) + " "
			}

			return msg
		}

		require.NoError(t, conn.WriteJSON(websocket_mod.WsResponseInfo{
			Action: websocket_mod.ScanDirectory, Content: websocket_mod.WsData{"folderID": home.ID()},
		}))

		scanID := awaitEvent(websocket_mod.TaskCreatedEvent).SubscribeKey

		<-started
		requireCancel(t, conn, ctx.TaskService.GetTask(scanID))
		<-reported

		ctx.Notify(ctx, notify.NewSystemNotification(websocket_mod.ServerGoingDownEvent, nil))
		awaitEvent(websocket_mod.ServerGoingDownEvent)

		assert.NotContains(t, events, "fileScan")
	})

	t.Run("a user can only reach tasks they started or that scan their files", func(t *testing.T) {
		autoActivate := true
		_, err := client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
			Username: "scanner", Password: "TestPass123", FullName: "Scanner", AutoActivate: &autoActivate,
		}).Execute()
		require.NoError(t, err)

		token, err := auth.GenerateNewToken(ctx, "scanner-token", "scanner", ctx.LocalTowerID)
		require.NoError(t, err)

		encodedToken := base64.StdEncoding.EncodeToString(token.Token[:])
		conn, scannerClient := connect(t, encodedToken), getAPIClientFromConfig(coreSetup.cnf, encodedToken)

		scan := func(folderID string) *task.Task {
			folder, err := ctx.FileService.GetFileByID(ctx, folderID)
			require.NoError(t, err)

			tsk, err := ctx.TaskService.DispatchJob(ctx, job.ScanDirectoryTask, job.IndexMeta{File: folder}, nil)
			require.NoError(t, err)

			return tsk
		}

		scanHome := func(owner *openapi.APIClient) (homeID string, tsk *task.Task) {
			user, _, err := owner.UsersAPI.GetUser(t.Context()).Execute()
			require.NoError(t, err)

			return user.GetHomeID(), scan(user.GetHomeID())
		}

		// A client that subscribes after the end of a scan gets these results
		_, endedScan := scanHome(scannerClient)
		endedScan.Wait()
		assert.Contains(t, endedScan.GetResults(), "runtime")

		ctx.TaskService.RegisterJob(job.ScanDirectoryTask, blockingJob)
		ctx.TaskService.RegisterJob(job.CreateZipTask, blockingJob)

		adminHomeID, adminTask := scanHome(client)

		folder, _, err := client.FolderAPI.CreateFolder(t.Context()).Request(openapi.CreateFolderBody{ParentFolderID: adminHomeID, NewFolderName: "shared"}).Execute()
		require.NoError(t, err)

		share, _, err := client.ShareAPI.CreateFileShare(t.Context()).Request(openapi.FileShareParams{FileID: folder.Id, Users: []string{"scanner"}}).Execute()
		require.NoError(t, err)

		sharedTask := scan(folder.GetId())
		throughShare := websocket_mod.WsData{"taskID": sharedTask.ID(), "shareID": share.GetShareID()}

		for _, msg := range []websocket_mod.WsResponseInfo{
			{Action: websocket_mod.CancelTask, Content: websocket_mod.WsData{"taskID": adminTask.ID()}},
			{Action: websocket_mod.ActionSubscribe, BroadcastType: websocket_mod.TaskSubscribe, SubscribeKey: adminTask.ID()},
			{Action: websocket_mod.ActionSubscribe, BroadcastType: websocket_mod.TaskSubscribe, SubscribeKey: adminTask.ID(), Content: throughShare},
			{Action: websocket_mod.CancelTask, Content: throughShare},
		} {
			require.NoError(t, conn.WriteJSON(msg))
			require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

			var res websocket_mod.WsResponseInfo
			require.NoError(t, conn.ReadJSON(&res))
			assert.NotEmpty(t, res.Error)
		}

		for _, tsk := range []*task.Task{adminTask, sharedTask} {
			exited, _ := tsk.Status()
			assert.False(t, exited)
		}

		require.NoError(t, conn.WriteJSON(websocket_mod.WsResponseInfo{
			Action: websocket_mod.ActionSubscribe, BroadcastType: websocket_mod.TaskSubscribe, SubscribeKey: sharedTask.ID(), Content: throughShare,
		}))
		require.Eventually(t, func() bool {
			return len(ctx.ClientService.GetSubscribers(ctx, websocket_mod.TaskSubscribe, sharedTask.ID())) == 1
		}, 5*time.Second, 10*time.Millisecond)

		// The next tasks need a free worker
		adminTask.Cancel()
		sharedTask.Cancel()

		homeID, homeTask := scanHome(scannerClient)
		requireCancel(t, conn, homeTask)

		takeout, _, err := scannerClient.FilesAPI.CreateTakeout(t.Context()).Request(openapi.FilesListParams{FileIDs: []string{homeID}}).Execute()
		require.NoError(t, err)
		requireCancel(t, conn, ctx.TaskService.GetTask(takeout.GetTaskID()))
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
