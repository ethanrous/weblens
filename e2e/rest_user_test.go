package e2e_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/cryptography"
	websocket_mod "github.com/ethanrous/weblens/modules/websocket"
	websocket_api "github.com/ethanrous/weblens/routers/api/v1/websocket"
	"github.com/ethanrous/weblens/services/ctxservice"
	tower_service "github.com/ethanrous/weblens/services/tower"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// signIn logs in as the given user and returns a client that sends the resulting session cookie on every request.
func signIn(t *testing.T, cnf config.Provider, username, password string) *openapi.APIClient {
	t.Helper()

	client := getAPIClientFromConfig(cnf, "")

	_, resp, err := client.UsersAPI.LoginUser(t.Context()).LoginParams(openapi.LoginBody{Username: username, Password: password}).Execute()
	require.NoError(t, err)

	for _, cookie := range resp.Cookies() {
		if cookie.Name == cryptography.SessionTokenCookie {
			client.GetConfig().AddDefaultHeader("Cookie", cookie.Name+"="+cookie.Value)
		}
	}

	return client
}

// openSocket opens a websocket on a host with the credentials of the given client.
func openSocket(t *testing.T, host string, client *openapi.APIClient) *websocket.Conn {
	t.Helper()

	return openSocketAt(t, host+"/api/v1/ws", client)
}

func openSocketAt(t *testing.T, address string, client *openapi.APIClient) *websocket.Conn {
	t.Helper()

	header := http.Header{}
	for key, value := range client.GetConfig().DefaultHeader {
		header.Set(key, value)
	}

	conn, _, err := websocket.DefaultDialer.DialContext(t.Context(), "ws://"+address, header)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

// awaitEvent reads events until this one arrives.
func awaitEvent(t *testing.T, conn *websocket.Conn, event websocket_mod.WsEvent) (msg websocket_mod.WsResponseInfo) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

	for msg.EventTag != event {
		require.NoError(t, conn.ReadJSON(&msg))
		require.False(t, event == websocket_mod.ServerGoingDownEvent && strings.HasPrefix(string(msg.EventTag), "backup"))
	}

	return msg
}

// openSockets opens a websocket for each client and waits until the server has registered them.
func openSockets(t *testing.T, server setupResult, clients ...*openapi.APIClient) {
	t.Helper()

	for _, client := range clients {
		openSocket(t, client.GetConfig().Host, client)
	}

	require.Eventually(t, func() bool { return len(server.ctx.ClientService.GetAllClients()) == len(clients) }, 5*time.Second, time.Millisecond)
}

func TestCreateUser(t *testing.T) {
	// Setup a core server for the test
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "testuser",
		Password:     "TestPass123",
		FullName:     "Test User",
		AutoActivate: &autoActivate,
	}).Execute()
	assert.NoError(t, err)

	users, _, err := client.UsersAPI.GetUsers(t.Context()).Execute()
	assert.NoError(t, err)
	assert.Equal(t, 2, len(users))

	// A user who is not an admin cannot create users
	resp, err := signIn(t, coreSetup.cnf, "testuser", "TestPass123").UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "seconduser",
		Password:     "TestPass123",
		FullName:     "Second User",
		AutoActivate: &autoActivate,
	}).Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

// undeclaredLength is a transport that sends the body without its length.
type undeclaredLength struct{}

func (undeclaredLength) RoundTrip(req *http.Request) (*http.Response, error) {
	req.ContentLength = -1

	return http.DefaultTransport.RoundTrip(req)
}

func TestLoginUser(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create a user first
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "loginuser",
		Password:     "TestPass123",
		FullName:     "Login User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Test successful login
	userInfo, resp, err := client.UsersAPI.LoginUser(t.Context()).LoginParams(openapi.LoginBody{
		Username: "loginuser",
		Password: "TestPass123",
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "loginuser", userInfo.GetUsername())

	// Test login with wrong password
	_, resp, err = client.UsersAPI.LoginUser(t.Context()).LoginParams(openapi.LoginBody{
		Username: "loginuser",
		Password: "WrongPassword",
	}).Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// Logout ends only the current session
	first := signIn(t, coreSetup.cnf, "loginuser", "TestPass123")
	second := signIn(t, coreSetup.cnf, "loginuser", "TestPass123")
	openSockets(t, coreSetup, first, second)

	_, err = first.UsersAPI.LogoutUser(t.Context()).Execute()
	require.NoError(t, err)
	assert.Len(t, coreSetup.ctx.ClientService.GetAllClients(), 1)

	_, resp, _ = first.UsersAPI.GetUser(t.Context()).Execute()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	_, resp, _ = second.UsersAPI.GetUser(t.Context()).Execute()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// A signed token without a session is rejected
	token, err := cryptography.GenerateJWT("", time.Now().Add(time.Hour))
	require.NoError(t, err)

	second.GetConfig().AddDefaultHeader("Cookie", cryptography.SessionTokenCookie+"="+token)

	_, resp, _ = second.UsersAPI.GetUser(t.Context()).Execute()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	t.Run("body that is too large", func(t *testing.T) {
		login := openapi.LoginBody{Username: "loginuser", Password: strings.Repeat("a", 100<<10)}
		unknownLength := &http.Client{Transport: undeclaredLength{}}

		for name, tt := range map[string]struct {
			token  string
			client *http.Client
			status int
		}{
			"declared length":        {"", http.DefaultClient, http.StatusRequestEntityTooLarge},
			"no declared length":     {"", unknownLength, http.StatusRequestEntityTooLarge},
			"allowed when logged in": {coreSetup.token, unknownLength, http.StatusUnauthorized},
		} {
			t.Run(name, func(t *testing.T) {
				client := getAPIClientFromConfig(coreSetup.cnf, tt.token)
				client.GetConfig().HTTPClient = tt.client

				_, resp, err := client.UsersAPI.LoginUser(t.Context()).LoginParams(login).Execute()
				require.Error(t, err)
				require.NotNil(t, resp)
				assert.Equal(t, tt.status, resp.StatusCode)
			})
		}
	})
}

func TestCheckUserExists(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create a user first
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "existsuser",
		Password:     "TestPass123",
		FullName:     "Exists User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Check existing user
	resp, err := client.UsersAPI.CheckExists(t.Context(), "existsuser").Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Check non-existing user
	resp, err = client.UsersAPI.CheckExists(t.Context(), "nonexistentuser").Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestGetUser(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Get the admin user (created during setup)
	userInfo, resp, err := client.UsersAPI.GetUser(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "admin", userInfo.GetUsername())
}

func TestUpdatePassword(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create a user first
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "pwduser",
		Password:     "OldPass123",
		FullName:     "Password User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Update password (as admin, no old password needed)
	oldPass := "OldPass123"
	resp, err := client.UsersAPI.UpdateUserPassword(t.Context(), "pwduser").PasswordUpdateParams(openapi.PasswordUpdateParams{
		OldPassword: &oldPass,
		NewPassword: "NewPass456",
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify login works with new password
	userInfo, _, err := client.UsersAPI.LoginUser(t.Context()).LoginParams(openapi.LoginBody{
		Username: "pwduser",
		Password: "NewPass456",
	}).Execute()
	require.NoError(t, err)
	assert.Equal(t, "pwduser", userInfo.GetUsername())
}

func TestSetUserAdmin(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create a user first
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "adminuser",
		Password:     "TestPass123",
		FullName:     "Admin User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Set user as admin
	resp, err := client.UsersAPI.SetUserAdmin(t.Context(), "adminuser").SetAdmin(true).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify user is admin by checking users list
	// Permission level 2 = admin
	users, _, err := client.UsersAPI.GetUsers(t.Context()).Execute()
	require.NoError(t, err)

	for _, u := range users {
		if u.GetUsername() == "adminuser" {
			assert.GreaterOrEqual(t, u.GetPermissionLevel(), int32(2))
		}
	}

	// Connect as the user, and as a tower that has an API key of the user
	userClient := signIn(t, coreSetup.cnf, "adminuser", "TestPass123")
	apiKey, _, err := userClient.APIKeysAPI.CreateAPIKey(t.Context()).Params(openapi.APIKeyParams{Name: "tower-api-key"}).Execute()
	require.NoError(t, err)

	backup := &tower.Instance{TowerID: "backup", Name: "backup", Role: tower.RoleBackup, IncomingKey: apiKey.GetToken()}
	require.NoError(t, tower.SaveTower(coreSetup.ctx, backup))

	towerClient := getAPIClientFromConfig(coreSetup.cnf, apiKey.GetToken())
	towerClient.GetConfig().AddDefaultHeader(tower_service.TowerIDHeader, backup.TowerID)
	openSockets(t, coreSetup, userClient, towerClient)

	// Remove admin status
	resp, err = client.UsersAPI.SetUserAdmin(t.Context(), "adminuser").SetAdmin(false).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, coreSetup.ctx.ClientService.GetAllClients())

	// A websocket is closed if the user lost their admin status or their session while it connected
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		websocket_api.Connect(ctxservice.RequestContext{
			AppContext: coreSetup.ctx, Req: r, ReqCtx: r.Context(), W: w,
			Requester: &usermodel.User{Username: "adminuser", UserPerms: usermodel.UserPermissionAdmin},
		})
	}))
	t.Cleanup(server.Close)

	signedOut := signIn(t, coreSetup.cnf, "adminuser", "TestPass123")
	_, err = signedOut.UsersAPI.LogoutUser(t.Context()).Execute()
	require.NoError(t, err)

	for _, staleClient := range []*openapi.APIClient{userClient, signedOut} {
		conn := openSocket(t, server.Listener.Addr().String(), staleClient)
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))

		_, _, err = conn.ReadMessage()
		assert.True(t, websocket.IsCloseError(err, websocket.CloseAbnormalClosure), "expected a closed websocket, got: %v", err)
	}
}

func TestActivateUser(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create an inactive user
	autoActivate := false
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "inactiveuser",
		Password:     "TestPass123",
		FullName:     "Inactive User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Login should fail for inactive user
	_, resp, err := client.UsersAPI.LoginUser(t.Context()).LoginParams(openapi.LoginBody{
		Username: "inactiveuser",
		Password: "TestPass123",
	}).Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// Activate user
	resp, err = client.UsersAPI.ActivateUser(t.Context(), "inactiveuser").SetActive(true).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// The owner cannot be deactivated, demoted or deleted
	for _, request := range []func() (*http.Response, error){
		client.UsersAPI.ActivateUser(t.Context(), "admin").SetActive(false).Execute,
		client.UsersAPI.SetUserAdmin(t.Context(), "admin").SetAdmin(true).Execute,
		client.UsersAPI.DeleteUser(t.Context(), "admin").Execute,
	} {
		resp, err = request()
		assert.Error(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	}

	// Login should now succeed
	userClients := []*openapi.APIClient{
		signIn(t, coreSetup.cnf, "inactiveuser", "TestPass123"),
		signIn(t, coreSetup.cnf, "inactiveuser", "TestPass123"),
	}

	apiKey, _, err := userClients[0].APIKeysAPI.CreateAPIKey(t.Context()).Params(openapi.APIKeyParams{Name: "test-api-key"}).Execute()
	require.NoError(t, err)

	userClients = append(userClients, getAPIClientFromConfig(coreSetup.cnf, apiKey.GetToken()))
	openSockets(t, coreSetup, userClients...)

	// Deactivate user
	resp, err = client.UsersAPI.ActivateUser(t.Context(), "inactiveuser").SetActive(false).Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Every session and websocket of the user has ended, and their API key is rejected
	assert.Empty(t, coreSetup.ctx.ClientService.GetAllClients())

	for _, userClient := range userClients {
		_, resp, _ = userClient.UsersAPI.GetUser(t.Context()).Execute()
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	}
}

func TestChangeDisplayName(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create a user first
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "displayuser",
		Password:     "TestPass123",
		FullName:     "Original Name",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Change display name
	userInfo, resp, err := client.UsersAPI.ChangeDisplayName(t.Context(), "displayuser").NewFullName("New Display Name").Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "New Display Name", userInfo.GetFullName())
}

func TestDeleteUser(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create a user first
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "deleteuser",
		Password:     "TestPass123",
		FullName:     "Delete User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Verify user exists
	users, _, err := client.UsersAPI.GetUsers(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, 2, len(users)) // admin + deleteuser

	openSockets(t, coreSetup, signIn(t, coreSetup.cnf, "deleteuser", "TestPass123"))

	// Delete user
	resp, err := client.UsersAPI.DeleteUser(t.Context(), "deleteuser").Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// Verify user no longer exists
	users, _, err = client.UsersAPI.GetUsers(t.Context()).Execute()
	require.NoError(t, err)
	assert.Equal(t, 1, len(users)) // only admin
	assert.Empty(t, coreSetup.ctx.ClientService.GetAllClients())
}

func TestSearchUsers(t *testing.T) {
	coreSetup, err := setupTestServer(t.Context(), t.Name(), config.Provider{InitRole: string(tower.RoleCore), GenerateAdminAPIToken: true})
	require.NoError(t, err, "Failed to start test server")

	client := getAPIClientFromConfig(coreSetup.cnf, coreSetup.token)

	// Create multiple users
	autoActivate := true
	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "searchuser1",
		Password:     "TestPass123",
		FullName:     "Search User One",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "searchuser2",
		Password:     "TestPass123",
		FullName:     "Search User Two",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	_, err = client.UsersAPI.CreateUser(t.Context()).NewUserParams(openapi.NewUserParams{
		Username:     "otheruser",
		Password:     "TestPass123",
		FullName:     "Other User",
		AutoActivate: &autoActivate,
	}).Execute()
	require.NoError(t, err)

	// Search for "search" - should find searchuser1 and searchuser2
	results, resp, err := client.UsersAPI.SearchUsers(t.Context()).Search("search").Execute()
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 2, len(results))

	// Search with short query - should fail
	_, resp, err = client.UsersAPI.SearchUsers(t.Context()).Search("a").Execute()
	assert.Error(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}
