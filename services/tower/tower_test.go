package tower_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/db"
	file_model "github.com/ethanrous/weblens/models/file"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/tower"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo"
)

func TestInitialize_Validation(t *testing.T) {
	t.Run("returns error when name is empty", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		params := wlstructs.InitServerParams{
			Name:     "",
			Username: "admin",
			Password: "password123",
		}

		err := tower.Initialize(appCtx, params, config.Provider{})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "missing required fields")
	})

	t.Run("returns error when username is empty", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		params := wlstructs.InitServerParams{
			Name:     "Test Server",
			Username: "",
			Password: "password123",
		}

		err := tower.Initialize(appCtx, params, config.Provider{})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "missing required fields")
	})

	t.Run("returns error when password is empty", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		params := wlstructs.InitServerParams{
			Name:     "Test Server",
			Username: "admin",
			Password: "",
		}

		err := tower.Initialize(appCtx, params, config.Provider{})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "missing required fields")
	})

	t.Run("returns error when all fields are empty", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		params := wlstructs.InitServerParams{}

		err := tower.Initialize(appCtx, params, config.Provider{})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "missing required fields")
	})
}

func TestDownloadFileFromCore(t *testing.T) {
	firstPart, secondPart := []byte("first part, "), []byte("second part")
	received := make(chan struct{})

	// The core only sends the second part once the first one has arrived
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Last-Modified", time.Unix(1700000000, 0).UTC().Format(http.TimeFormat))
		w.Header().Set("Content-Length", strconv.Itoa(len(firstPart)+len(secondPart)))

		_, _ = w.Write(firstPart)
		_ = http.NewResponseController(w).Flush()

		select {
		case <-received:
			_, _ = w.Write(secondPart)
		case <-time.After(time.Second):
			panic(http.ErrAbortHandler)
		}
	}))
	defer core.Close()

	appCtx := ctxservice.NewAppContext(ctxservice.NewBasicContext(t.Context(), wlog.NewZeroLogger()))
	reader, writer := io.Pipe()

	var version time.Time

	go func() {
		var err error

		version, err = tower.DownloadFileFromCore(appCtx, tower_model.Instance{Address: core.URL}, "file-id", nil, writer)
		_ = writer.CloseWithError(err)
	}()

	content := make([]byte, len(firstPart))
	_, err := io.ReadFull(reader, content)
	require.NoError(t, err)
	close(received)

	rest, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, append(firstPart, secondPart...), append(content, rest...))

	// The same version is not downloaded again
	path := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(path, append(content, rest...), 0o600))
	require.NoError(t, os.Chtimes(path, version, version))

	current, err := os.Stat(path)
	require.NoError(t, err)

	downloaded := &bytes.Buffer{}
	_, err = tower.DownloadFileFromCore(appCtx, tower_model.Instance{Address: core.URL}, "file-id", current, downloaded)
	require.ErrorIs(t, err, file_model.ErrFileNotModified)
	assert.Zero(t, downloaded.Len())
}

func TestBackUpDocuments_UnreachableCore(t *testing.T) {
	dbCtx := db.SetupTestDB(t, tower_model.TowerCollectionKey)
	appCtx := ctxservice.NewAppContext(ctxservice.NewBasicContext(dbCtx, wlog.NewZeroLogger()))
	appCtx.DB = dbCtx.Value(db.DatabaseContextKey).(*mongo.Database)

	require.NoError(t, tower_model.SaveTower(appCtx, &tower_model.Instance{TowerID: "core", Name: "core", Role: tower_model.RoleCore, Address: "http://127.0.0.1:1"}))

	_, err := tower.BackUpDocuments(appCtx, "core")
	require.ErrorIs(t, err, syscall.ECONNREFUSED)
}
