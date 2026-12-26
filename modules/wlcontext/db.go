package wlcontext

import (
	"context"

	"github.com/viccon/sturdyc"
)

// DatabaseContext provides access to the query caches of the database.
type DatabaseContext interface {
	context.Context
	GetCache(cacheName string) *sturdyc.Client[any]
}
