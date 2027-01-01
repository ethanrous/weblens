# models

Data types and all MongoDB access. Each package owns its collections and hides the driver behind its functions.

- `models/db` is only the driver. It works for any collection and does not know what the documents are. Queries for one kind of data belong in the package of that data.
- `db.GetCollection[T](ctx, key)` binds the collection to its context. The methods ignore the context that they get, so pass the context of the transaction to `GetCollection`.
- `db.WithTransaction` inside of another transaction runs the callback in the outer one. MongoDB can run a callback again, so it must be safe to repeat.
- `FindOne` caches the result if the filter is a `bson.M` with one field, outside of a transaction. The cache key does not contain the options, so do not use the same filter with different options.
- `FindOneAs` never uses the cache. Sessions and API keys are read with it, so that a deleted one ends at once.
- Write through the methods of the collection. They clear the query cache, the driver collection from `col.GetCollection()` does not.
- A write keeps the cached documents that its filter cannot match. This needs a top-level field with a string or an `ObjectID` in the filter, such as `_id`. Any other filter, `BulkWrite` and `Drop` clear all results of the collection.
- A cached "not found", and the result of a query with options, ends at any write to the collection.
- Tests run with the cache off. Use `db.SetupTestDBWithCache` in place of `db.SetupTestDB` to test with it.
- `UpdateOne` returns an error if no document matches. `ReplaceOne`, `UpdateMany` and `DeleteOne` do not, so check the counts, as `tower.InitializeLocal` does.
- Pass driver errors to `db.WrapError`. A missing document becomes a `db.NotFoundError` with the status 404. Callers check it with `db.IsNotFound`.
- A duplicate key becomes a `db.AlreadyExistsError`, which has no status. Check it with `db.IsAlreadyExists` and answer with a 409.
- `tower.GetRemote`, `auth.GetTokenByID` and `session.GetByID` return their own `Err...NotFound`.
- Declare indexes in `IndexModels` and pass them to `db.RegisterIndexes` in `init`, which creates them in a startup hook. A new definition needs a new name: MongoDB refuses another index with the same name, and `NewSearchIndex` does not change one that exists.
- Give a collection the type of its documents, `db.GetCollection[*User]`, never `any`. `bson.Raw` stays inside of `models/db`. Older code still has `any`.
- `backup.GetChangedIDs` reads the change stream of MongoDB from a position to its end. The position is opaque. If MongoDB cannot continue from it, for example because its log no longer goes back that far, the answer has all IDs.
- `backup.Save` keeps documents of the cores that this server backs up, in a collection of their own such as `backup.users`. Each row has the ID of its core and the ID that the document has there, with a unique index on both.
- Some models do not have the `_id` of their document. `backup.Save` saves them under the ID that `backup.GetByIDs` returns for them.
- So `users` has only accounts of this server. Backup servers of older versions also saved users of their cores there.
- `usermodel.SaveUser` inserts a new user and hashes the password. Change an existing user with the `Update...` methods.
- The usernames `PUBLIC`, `UNKNOWN` and `WEBLENS` stand for requesters without an account. `usermodel.ValidateUser` refuses them for new users.
