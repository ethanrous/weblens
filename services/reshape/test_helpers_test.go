package reshape_test

import (
	"context"
	"sync"
	"testing"

	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/services/ctxservice"
	"github.com/viccon/sturdyc"
)

// newTestAppContext creates an AppContext for testing, without a database.
func newTestAppContext(t *testing.T) context.Context {
	t.Helper()

	// Create a logger for the test
	logger := wlog.NewZeroLogger()

	// Create basic context with logger
	basicCtx := ctxservice.NewBasicContext(context.Background(), logger)

	// Create AppContext with mock services
	appCtx := ctxservice.AppContext{
		BasicContext:  basicCtx,
		ClientService: nil,
		Cache:         make(map[string]*sturdyc.Client[any]),
		WG:            &sync.WaitGroup{},
	}

	// Return as a context that can be extracted via FromContext
	return appCtx.WithContext(context.Background())
}
