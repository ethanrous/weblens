package tower_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"syscall"
	"testing"
	"time"

	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/config"
	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/modules/wlstructs"
	"github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/tower"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestDownloadContentFromCore(t *testing.T) {
	firstPart, secondPart := []byte("first part, "), []byte("second part")
	received := make(chan struct{})

	// The core only sends the second part once the first one has arrived
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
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

	go func() {
		_ = writer.CloseWithError(tower.DownloadContentFromCore(appCtx, tower_model.Instance{Address: core.URL}, "content-id", writer))
	}()

	content := make([]byte, len(firstPart))
	_, err := io.ReadFull(reader, content)
	require.NoError(t, err)
	close(received)

	rest, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, append(firstPart, secondPart...), append(content, rest...))
}

func TestBackUpDocuments_UnreachableCore(t *testing.T) {
	appCtx := ctxservice.NewAppContext(ctxservice.NewBasicContext(t.Context(), wlog.NewZeroLogger()))
	core := tower_model.Instance{TowerID: "core", Address: "http://127.0.0.1:1"}
	require.ErrorIs(t, tower.BackUpDocuments(appCtx, core), syscall.ECONNREFUSED)
}

func TestSendBackup_TargetDoesNotAnswer(t *testing.T) {
	stalled := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer stalled.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	appCtx := ctxservice.NewAppContext(ctxservice.NewBasicContext(ctx, wlog.NewZeroLogger()))

	_, err := tower.SendBackup(appCtx, tower_model.Instance{}, tower_model.Instance{Address: stalled.URL}, nil)
	require.Error(t, err)
	assert.NoError(t, ctx.Err())
}
