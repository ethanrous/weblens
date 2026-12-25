// Package e2e_test provides common utilities and configurations for end-to-end tests.
package e2e_test

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"

	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	openapi "github.com/ethanrous/weblens/api"
	"github.com/ethanrous/weblens/models/auth"
	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/cryptography"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/routers"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/rs/zerolog"
)

var logLevel = zerolog.DebugLevel

type setupResult struct {
	cnf     config.Provider
	address string
	ctx     context_service.AppContext

	// token is the base64 encoded token string that can be used for API authentication in tests.
	// Only set if the server was initialized as a core tower, with an admin token.
	token string
}

// safeTestName replaces characters that are not safe for filesystem paths or mongo database names
func safeTestName(name string) string {
	name = strings.ReplaceAll(name, "/", "-")
	strings.ReplaceAll(name, ".", "-")

	return name
}

// buildTestConfig creates a test configuration based on the provided test name and any optional overrides. It sets up unique data and log paths for each test to ensure isolation.
func buildTestConfig(testName string, override ...config.Provider) config.Provider {
	cnf := config.GetConfig()
	for _, o := range override {
		cnf = cnf.Merge(o)
	}

	testName = safeTestName(testName)
	if cnf.InitRole != "" {
		testName = testName + "-" + cnf.InitRole
	}

	cnf.MongoDBName = testName

	cwd, err := os.Getwd()
	if err != nil {
		panic(err)
	}

	repoRoot := filepath.Dir(cwd)
	testRoot := repoRoot + "/_build/fs/test/" + testName
	cnf.DataPath = testRoot + "/data"
	cnf.CachePath = testRoot + "/cache"
	cnf.UIPath = repoRoot + "/weblens-vue/weblens-nuxt/.output/public/"

	logPath := "../_build/logs/e2e-test-backends/" + safeTestName(testName) + ".log"
	if err := os.MkdirAll(filepath.Dir(logPath), 0755); err != nil {
		panic(err)
	}

	cnf.LogPath = logPath

	err = os.RemoveAll(testRoot)
	if err != nil {
		panic(err)
	}

	// Only use 2 workers for the worker pool in tests to lessen goroutine stack traces adding noise to the logs if tests fail.
	cnf.WorkerCount = 2

	return cnf
}

// waitForHealthy polls the server's health endpoint until it returns a healthy status or times out after 10 attempts.
func waitForHealthy(appCtx context_service.AppContext, cnf config.Provider, token string) error {
	client := getAPIClientFromConfig(cnf, token)

	retries := 0
	for retries < 10 {
		_, resp, err := client.TowersAPI.GetServerHealthStatus(appCtx).Execute()
		if err == nil && resp.StatusCode == http.StatusOK {
			break
		}

		appCtx.Log().Warn().Err(err).Msgf("API not ready yet, retrying... (%d/10)", retries+1)

		retries++
		if retries == 10 {
			break
		}

		time.Sleep(1 * time.Second)
	}

	if retries == 10 {
		return wlerrors.Errorf("API did not become healthy in time (logs: %s)", cnf.LogPath)
	} else if token != "" {
		appCtx.Log().Debug().Msg("API is healthy, got token, checking if admin user exists...")

		// Now that the server is healthy, this should work fine. If it doesn't, there's an issue
		_, _, err := client.UsersAPI.GetUser(appCtx).Execute()
		if err != nil {
			return wlerrors.Errorf("Failed to get server health status (logs: %s): %w", cnf.LogPath, err)
		}
	}

	return nil
}

// setupTestServer starts a test server with the given configuration and an empty database, and waits for it to become healthy before returning.
func setupTestServer(ctx context.Context, name string, settings ...config.Provider) (setupResult, error) {
	cnf := buildTestConfig(name, settings...)

	logger := wlog.NewZeroLogger(wlog.CreateOpts{Level: logLevel, LogFile: cnf.LogPath}).With().Str("test", name).Logger()
	appCtx := context_service.NewAppContext(context_service.NewBasicContext(ctx, &logger))

	testDB, err := db.ConnectToMongo(appCtx, cnf.MongoDBUri, cnf.MongoDBName)
	if err != nil {
		return setupResult{}, wlerrors.Wrapf(err, "failed to connect to test database [%s]", cnf.MongoDBName)
	}

	err = testDB.Drop(appCtx)
	if err != nil {
		return setupResult{}, wlerrors.Wrapf(err, "failed to drop mongo test db: [%s]", cnf.MongoDBName)
	}

	context.AfterFunc(ctx, func() {
		logger.Info().Msgf("Cleaning up test database [%s]", cnf.MongoDBName)

		appCtx := context_service.NewAppContext(context_service.NewBasicContext(context.Background(), &logger))

		testDB, err := db.ConnectToMongo(appCtx, cnf.MongoDBUri, cnf.MongoDBName)
		if err != nil {
			logger.Error().Stack().Err(err).Msgf("failed to connect to mongo test db during cleanup: [%s]", cnf.MongoDBName)

			return
		}

		err = testDB.Drop(appCtx)
		if err != nil {
			logger.Error().Stack().Err(err).Msgf("failed to drop mongo test db during cleanup: [%s]", cnf.MongoDBName)
		}
	})

	return startTestServer(ctx, name, cnf)
}

// startTestServer starts a test server on the database and files that cnf refers to.
func startTestServer(ctx context.Context, name string, cnf config.Provider) (setupResult, error) {
	// The server takes over this open listener, so nothing else can bind the port first.
	listener, err := net.Listen("tcp", net.JoinHostPort(cnf.Host, "0"))
	if err != nil {
		return setupResult{}, wlerrors.Wrap(err, "failed to listen on a free port")
	}

	cnf.Port = strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)

	ctx, cancel := context.WithCancel(ctx)
	startedChan := make(chan context_service.AppContext)
	failedChan := make(chan error, 1)

	ctx = context.WithValue(ctx, cryptography.BcryptDifficultyCtxKey, bcrypt.MinCost)

	logger := wlog.NewZeroLogger(wlog.CreateOpts{Level: logLevel, LogFile: cnf.LogPath}).With().Str("test", name).Logger()

	go func() {
		err := routers.Start(routers.StartupOpts{
			Ctx:        ctx,
			Cnf:        cnf,
			Logger:     &logger,
			CancelFunc: cancel,
			Started:    startedChan,
			Listener:   listener,
		})
		failedChan <- err
	}()

	var appCtx context_service.AppContext

	select {
	case err := <-failedChan:
		return setupResult{}, wlerrors.Errorf("%s test server failed to start (logs: %s): %w", cnf.InitRole, cnf.LogPath, err)
	case appCtx = <-startedChan:
	}

	ret := setupResult{
		cnf:     cnf,
		address: "http://localhost:" + cnf.Port,
		ctx:     appCtx,
	}

	if cnf.InitRole == string(tower.RoleCore) && cnf.GenerateAdminAPIToken {
		tokens, err := auth.GetTokensByUser(appCtx, "admin")
		if err != nil {
			return setupResult{}, wlerrors.Errorf("failed to get admin tokens: %w", err)
		}

		if len(tokens) == 0 {
			return setupResult{}, wlerrors.New("no admin tokens found after initialization")
		}

		ret.token = base64.StdEncoding.EncodeToString(tokens[0].Token[:])
	}

	err = waitForHealthy(appCtx, cnf, ret.token)
	if err != nil {
		return setupResult{}, err
	}

	logger.Info().Msgf("Test server for test [%s] started on port %s", name, cnf.Port)

	return ret, nil
}

// getAPIClientFromConfig creates a new API client configured to connect to the test server with the given configuration and token.
func getAPIClientFromConfig(cnf config.Provider, token string) *openapi.APIClient {
	apiConfig := openapi.NewConfiguration()
	apiConfig.Host = "localhost:" + cnf.Port
	apiConfig.DefaultHeader = make(map[string]string)
	apiConfig.UserAgent = "Weblens-Client-Go"

	if token != "" {
		apiConfig.AddDefaultHeader("Authorization", "Bearer "+string(token))
	}

	client := openapi.NewAPIClient(apiConfig)

	return client
}
