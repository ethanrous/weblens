package db

import (
	"context"
	"time"

	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	"go.mongodb.org/mongo-driver/mongo"
)

// TransactionHook modifies the context before a transaction callback is executed.
type TransactionHook func(context.Context) context.Context

var transactionHooks = []TransactionHook{}

// InstallTransactionHook registers a hook to be called before each transaction callback.
func InstallTransactionHook(hook TransactionHook) {
	transactionHooks = append(transactionHooks, hook)
}

func hasTransaction(ctx context.Context) bool {
	return mongo.SessionFromContext(ctx) != nil
}

// WithTransaction executes a function within a database transaction.
func WithTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	db, err := getDbFromContext(ctx)
	if err != nil {
		return err
	}

	l := wlog.FromContext(ctx)

	if hasTransaction(ctx) {
		// return errors.Errorf("Already in a transaction")
		l.Debug().Msg("Already in a transaction, skipping straight to callback function")

		return fn(ctx)
	}

	session, err := db.Client().StartSession()
	if err != nil {
		return wlerrors.WithStack(err)
	}

	defer session.EndSession(ctx)

	writes := []func(){}

	defer func() {
		for _, logAgain := range writes {
			logAgain()
		}
	}()

	l.Trace().CallerSkipFrame(1).Msg("Starting transaction")

	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (any, error) {
		ctx := context.WithValue(sessCtx, transactionWritesKey{}, &writes)

		for _, hook := range transactionHooks {
			ctx = hook(ctx)
		}

		start := time.Now()

		err := fn(ctx)
		if err != nil {
			l.Error().Stack().Err(err).Msg("Transaction func returned error, aborting")

			return nil, err
		}

		l.Trace().Msgf("Transaction complete in %s, committing", time.Since(start))

		err = sessCtx.CommitTransaction(sessCtx)
		if err != nil {
			return nil, wlerrors.WithStack(err)
		}

		return nil, nil
	})

	return err
}
