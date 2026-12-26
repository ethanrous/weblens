# modules/wlerrors

Errors with a stack trace and an optional HTTP status. Use it in place of `errors` and `fmt.Errorf`. For `errors.Join` and `errors.Unwrap` there is no counterpart here.

- `os.IsNotExist` and `os.IsExist` do not look into wrapped errors. Use `wlerrors.Is(err, os.ErrNotExist)`.
- `Wrap`, `Wrapf` and `WithStack` return nil for a nil error. `Errorf`, `Statusf` and `WrapStatus` always return an error.
- Give an error its status where it is made, with `Statusf` for a shared error value or with `WrapStatus`. Then every route answers it in the same way.
- `AsStatus` takes the outermost status in the chain. The client gets the text of that error and of what is inside of it. Text that wraps it only goes to the log.
- Without a status in the chain, the client gets the whole text. Name files by their portable path in it, and replace errors of the `os` package as `services/file/file_system.go` does.
- Return a shared error value with `WithStack` or `Errorf("...: %w")`, so that the log has the place where it happened.
