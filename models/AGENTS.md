# models

Data types and all MongoDB access. Each package owns its collections and hides the driver behind its functions.

- `db.GetCollection[T](ctx, key)` binds the collection to its context. The methods ignore the context that they get, so pass the context of the transaction to `GetCollection`.
- `db.WithTransaction` inside of another transaction runs the callback in the outer one. MongoDB can run a callback again, so it must be safe to repeat.
- `FindOne` caches the result if the filter is a `bson.M` with one field or a `bson.D`, outside of a transaction. The cache key does not contain the options, so do not use the same filter with different options.
- `FindOneAs` never uses the cache. Sessions and API keys are read with it, so that a deleted one ends at once.
- Write through the methods of the collection. They clear the query cache, the driver collection from `col.GetCollection()` does not.
- Tests run with the cache off. Use `db.SetupTestDBWithCache` in place of `db.SetupTestDB` to test with it.
- `UpdateOne` returns an error if no document matches. `ReplaceOne`, `UpdateMany` and `DeleteOne` do not, so check the counts, as `tower.InitializeLocal` does.
- Pass driver errors to `db.WrapError`. A missing document becomes a `db.NotFoundError` with the status 404. Callers check it with `db.IsNotFound`.
- A duplicate key becomes a `db.AlreadyExistsError`, which has no status. Check it with `db.IsAlreadyExists` and answer with a 409.
- `tower.GetTowerByID`, `auth.GetTokenByID` and `session.GetByID` return their own `Err...NotFound`.
- Declare indexes in `IndexModels` and create them in a startup hook with `col.NewIndex`. An index that has the same name is not changed, so a new definition needs a new name. The same goes for `NewSearchIndex`.
- `usermodel.SaveUser` inserts a new user and hashes the password. Change an existing user with the `Update...` methods. Only a user with a `TowerID`, from the core of a backup, is saved as it is and replaces the stored one.
- The usernames `PUBLIC`, `UNKNOWN` and `WEBLENS` stand for requesters without an account. `usermodel.ValidateUser` refuses them for new users.
- `models/filetree` is commented out. The file tree is in `models/file` and `services/file`.
