package tower

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"

	backup_model "github.com/ethanrous/weblens/models/backup"
	file_model "github.com/ethanrous/weblens/models/file"
	"github.com/ethanrous/weblens/models/history"
	tower_model "github.com/ethanrous/weblens/models/tower"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlslices"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
	"github.com/ethanrous/weblens/services/journal"
	"go.mongodb.org/mongo-driver/bson"
)

// WriteRestoreDBContent replaces the documents of this tower with those from readDocuments, and can be repeated.
// It returns the lost tower itself without saving it, because that turns this tower into the lost one.
func WriteRestoreDBContent(ctx context.Context, src io.Reader) (local *tower_model.Instance, err error) {
	// The users leave last and come first, because a restart without users makes this tower blank
	for _, c := range slices.Backward(backupCollections) {
		if c.name != tower_model.TowerCollectionKey {
			err = backup_model.DeleteAll(ctx, c.name)
			if err != nil {
				return nil, err
			}
		}
	}

	towers := map[string]*tower_model.Instance{}
	decoder := json.NewDecoder(src)

	for {
		chunk := documentChunk{}

		err = decoder.Decode(&chunk)
		if err == io.EOF { //nolint:errorlint // Other errors can wrap it
			break
		} else if err != nil {
			return nil, wlerrors.Statusf(http.StatusBadRequest, "could not read the documents: %w", err)
		}

		c, err := getBackupCollection(chunk.Collection)
		if err != nil {
			return nil, err
		}

		if c.name == tower_model.TowerCollectionKey {
			err = bson.UnmarshalExtJSON(chunk.Documents, false, &towers)
		} else {
			err = c.save(ctx, "", nil, chunk.Documents)
		}

		if err != nil {
			return nil, wlerrors.WithStack(err)
		}
	}

	remotes := slices.Collect(maps.Values(towers))

	i := slices.IndexFunc(remotes, func(t *tower_model.Instance) bool { return t.IsThisTower })
	if i == -1 {
		return nil, wlerrors.Statusf(http.StatusBadRequest, "the documents of the server are not complete")
	}

	local = remotes[i]

	return local, tower_model.ReplaceRemotes(ctx, slices.Delete(remotes, i, i+1))
}

// LinkRestoredFiles creates the files and folders that the file history has, with links to the contents that arrived. Idempotent.
// It returns the paths of those that it cannot create.
func LinkRestoredFiles(ctx context_service.AppContext) (missing []string, err error) {
	lifetimes, err := history.GetLifetimes(ctx, history.GetLifetimesOptions{ActiveOnly: true})
	if err != nil {
		return nil, err
	}

	files := wlslices.Map(lifetimes, func(lt history.FileLifetime) history.FileAction {
		file := lt.Actions[len(lt.Actions)-1]
		for _, a := range slices.Backward(lt.Actions) {
			file.ContentID = cmp.Or(file.ContentID, a.ContentID)
		}

		return file
	})

	// Folders come before what is in them
	slices.SortFunc(files, func(a, b history.FileAction) int {
		return cmp.Compare(a.GetDestinationPath().String(), b.GetDestinationPath().String())
	})

	missing = []string{}

	for _, file := range files {
		err = linkRestoredFile(ctx, file)
		if wlerrors.Ignore(err, file_model.ErrFileNotFound, file_model.ErrInvalidFilename, file_model.ErrDirectoryRequired) != nil {
			return nil, err
		} else if err != nil {
			ctx.Log().Warn().Err(err).Msgf("Cannot restore [%s]", file.GetDestinationPath())

			missing = append(missing, file.GetDestinationPath().String())
		}
	}

	return missing, nil
}

func linkRestoredFile(ctx context_service.AppContext, file history.FileAction) error {
	path := file.GetDestinationPath()

	parent, err := ctx.FileService.GetFileByFilepath(ctx, path.Dir())
	if err != nil {
		return err
	}

	fileCtx := journal.WithRestoredFile(ctx, file.FileID)

	switch {
	case path.IsDir():
		_, err = ctx.FileService.CreateFolder(fileCtx, parent, path.Filename())
	case file.Size == 0 && file_model.IsEmptyContentID(file.ContentID):
		_, err = ctx.FileService.CreateFile(fileCtx, parent, path.Filename(), []byte{})
	default:
		_, err = ctx.FileService.LinkContent(fileCtx, parent, path.Filename(), file.ContentID)
	}

	// An earlier request can have created it. If not, a disk that ignores case has another file with this name.
	if wlerrors.Is(err, file_model.ErrFileAlreadyExists) || wlerrors.Is(err, file_model.ErrDirectoryAlreadyExists) {
		_, err = ctx.FileService.GetFileByFilepath(ctx, path)
	}

	return err
}
