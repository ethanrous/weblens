package wlcontext

import (
	"context"
	"sync"

	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/viccon/sturdyc"
)

func init() {
	if ToZ == nil {
		ToZ = func(c context.Context) Z {
			if c == nil {
				return nil
			}

			if ctx, ok := c.(Z); ok {
				return ctx
			}

			panic("ToZ: context is not a ContextZ")
		}
	}
}

// ToZ converts a context.Context to a ContextZ, panicking if the conversion fails.
var ToZ func(c context.Context) Z

// Z is a context that consolidates all other context interfaces.
type Z interface {
	context.Context
	LoggerContext

	// GetCache returns the query cache of a collection
	GetCache(cacheName string) *sturdyc.Client[any]

	WithContext(ctx context.Context) context.Context
}

// RequestDoerKey is the context key used to get the username of the user making a request.
const RequestDoerKey = "doer"

// WgKey is the context key used to store a WaitGroup for coordinating goroutines.
const WgKey = "wg"

// AddToWg increments the WaitGroup stored in the context by one.
func AddToWg(ctx context.Context) error {
	if ctx == nil {
		return wlerrors.New("AddToWg: context is nil")
	}

	wg, ok := ctx.Value(WgKey).(*sync.WaitGroup)
	if !ok {
		return wlerrors.New("AddToWg: context does not contain a WaitGroup")
	}

	wg.Add(1)

	return nil
}

// WgDone decrements the WaitGroup stored in the context by one.
func WgDone(ctx context.Context) error {
	if ctx == nil {
		return wlerrors.New("AddToWg: context is nil")
	}

	wg, ok := ctx.Value(WgKey).(*sync.WaitGroup)
	if !ok {
		return wlerrors.New("AddToWg: context does not contain a WaitGroup")
	}

	wg.Done()

	return nil
}
