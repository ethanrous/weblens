package ctxservice_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/services/ctxservice"
	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewBasicContext(t *testing.T) {
	t.Run("creates basic context with logger", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		ctx := ctxservice.NewBasicContext(context.Background(), logger)

		assert.NotNil(t, ctx)
		assert.NotNil(t, ctx.Log())
	})
}

func TestBasicContext_Log(t *testing.T) {
	t.Run("returns logger from context", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		ctx := ctxservice.NewBasicContext(context.Background(), logger)

		retrieved := ctx.Log()
		assert.NotNil(t, retrieved)
	})
}

func TestBasicContext_WithValue(t *testing.T) {
	t.Run("adds value to context", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		ctx := ctxservice.NewBasicContext(context.Background(), logger)

		key := "testKey"
		value := "testValue"
		newCtx := ctx.WithValue(key, value)

		assert.Equal(t, value, newCtx.Value(key))
	})

	t.Run("preserves original context", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		ctx := ctxservice.NewBasicContext(context.Background(), logger)

		key := "testKey"
		value := "testValue"
		_ = ctx.WithValue(key, value)

		// Original context should not have the value
		assert.Nil(t, ctx.Value(key))
	})
}

func TestNewAppContext(t *testing.T) {
	t.Run("creates app context from basic context", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)

		appCtx := ctxservice.NewAppContext(basicCtx)

		assert.NotNil(t, appCtx)
		assert.NotNil(t, appCtx.Log())
	})
}

func TestFromContext(t *testing.T) {
	t.Run("extracts app context", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		// Use the app context as a regular context
		extracted, ok := ctxservice.FromContext(appCtx)

		assert.True(t, ok)
		assert.NotNil(t, extracted)
	})

	t.Run("returns false for non-app context", func(t *testing.T) {
		ctx := context.Background()

		_, ok := ctxservice.FromContext(ctx)

		assert.False(t, ok)
	})

	t.Run("returns false for nil context", func(t *testing.T) {
		_, ok := ctxservice.FromContext(t.Context())

		assert.False(t, ok)
	})
}

func TestAppContext_WithValue(t *testing.T) {
	t.Run("adds value to app context", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		key := "appKey"
		value := "appValue"
		newAppCtx := appCtx.WithValue(key, value)

		assert.Equal(t, value, newAppCtx.Value(key))
	})
}

func TestAppContext_Database(t *testing.T) {
	t.Run("returns nil database when not set", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		db := appCtx.Database()
		assert.Nil(t, db)
	})
}

func TestAppContext_GetCache(t *testing.T) {
	t.Run("creates cache for collection", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		cache := appCtx.GetCache("testCollection")
		assert.NotNil(t, cache)
	})

	t.Run("returns same cache for same collection", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		cache1 := appCtx.GetCache("testCollection")
		cache2 := appCtx.GetCache("testCollection")

		assert.Same(t, cache1, cache2)
	})

	t.Run("returns different caches for different collections", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		cache1 := appCtx.GetCache("collection1")
		cache2 := appCtx.GetCache("collection2")

		assert.NotSame(t, cache1, cache2)
	})
}

func TestAppContext_ClearCache(t *testing.T) {
	t.Run("clears all caches", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		// Create some caches
		appCtx.GetCache("collection1")
		appCtx.GetCache("collection2")

		// Clear all caches
		appCtx.ClearCache()

		// New caches should be created
		newCache1 := appCtx.GetCache("collection1")
		assert.NotNil(t, newCache1)
	})
}

func TestAppContext_GetTowerID(t *testing.T) {
	t.Run("returns empty tower ID when not set", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		towerID := appCtx.GetTowerID()
		assert.Empty(t, towerID)
	})
}

func TestAppContext_GetFileService(t *testing.T) {
	t.Run("returns nil file service when not set", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		fs := appCtx.GetFileService()
		assert.Nil(t, fs)
	})
}

func TestAppContext_WithContext(t *testing.T) {
	t.Run("combines app context with new context", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		newBaseCtx := context.WithValue(context.Background(), "newKey", "newValue") //nolint:revive
		combined := appCtx.WithContext(newBaseCtx)

		// The combined context should be usable
		assert.NotNil(t, combined)
	})
}

func TestAppContext_LoggerIntegration(t *testing.T) {
	t.Run("logger can be used for logging", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		// This should not panic
		require.NotPanics(t, func() {
			appCtx.Log().Debug().Msg("test message")
		})
	})
}

func TestAppContext_Value(t *testing.T) {
	t.Run("returns app context for appContextKey", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		basicCtx := ctxservice.NewBasicContext(context.Background(), logger)
		appCtx := ctxservice.NewAppContext(basicCtx)

		// The context should return itself for the appContextKey
		extracted, ok := ctxservice.FromContext(appCtx)
		assert.True(t, ok)
		assert.NotNil(t, extracted)
	})
}

func TestNewZeroLogger(t *testing.T) {
	t.Run("creates valid zerolog logger", func(t *testing.T) {
		logger := wlog.NewZeroLogger()
		assert.IsType(t, &zerolog.Logger{}, logger)
	})
}

func TestRequestContext_ContentRange(t *testing.T) {
	tests := []struct {
		name, header string
		want         []int64 // start, end and total, or nil if the header is invalid
	}{
		{"last chunk", "bytes=3-9/10", []int64{3, 9, 10}},
		{"empty file", "bytes=0-0/0", []int64{0, 0, 0}},
		{"missing header", "", nil},
		{"start after end", "bytes=9-0/10", nil},
		{"end equal to total", "bytes=0-10/10", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/", http.NoBody)
			req.Header.Set("Content-Range", tt.header)

			start, end, total, err := ctxservice.RequestContext{Req: req}.ContentRange()
			if tt.want == nil {
				assert.Error(t, err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, []int64{start, end, total})
		})
	}
}

func TestRequestContext_Path(t *testing.T) {
	var got string

	appCtx := ctxservice.NewAppContext(ctxservice.NewBasicContext(t.Context(), wlog.NewZeroLogger()))
	router := chi.NewRouter()
	router.Get("/{name}", func(w http.ResponseWriter, r *http.Request) {
		got = ctxservice.RequestContext{AppContext: appCtx, Req: r, W: w}.Path("name")
	})

	for target, want := range map[string]string{
		"/photo.jpg":      "photo.jpg",
		"/my%20photo.jpg": "my photo.jpg",
		"/..":             "",
		"/a%2Fb":          "",
		"/a%252Fb":        "",
		"/a%255Cb":        "",
	} {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, target, nil))
		assert.Equal(t, want, got, target)
	}
}
