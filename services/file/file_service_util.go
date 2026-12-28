package file

import (
	"context"
	"fmt"
	"net/http"

	file_model "github.com/ethanrous/weblens/models/file"
	user_model "github.com/ethanrous/weblens/models/usermodel"
	"github.com/ethanrous/weblens/modules/wlerrors"
	file_system "github.com/ethanrous/weblens/modules/wlfs"
)

// GetFileOwner retrieves the user who owns the specified file.
func GetFileOwner(ctx context.Context, file *file_model.WeblensFileImpl) (*user_model.User, error) {
	username, err := file_model.GetFileOwnerName(ctx, file)
	if err != nil {
		return nil, err
	}

	return user_model.GetUserByUsername(ctx, username)
}

// refuseUserDirectories returns an error if one of the files is the home or trash directory of a user, or a folder that the server needs.
func refuseUserDirectories(files ...*file_model.WeblensFileImpl) error {
	for _, f := range files {
		path := f.GetPortablePath()
		if path.Dir() == file_model.UsersRootPath || path.IsDir() && path.Dir().IsRoot() || path.Filename() == file_model.UserTrashDirName {
			return wlerrors.Statusf(http.StatusForbidden, "cannot move, rename or delete user directory [%s]", path)
		}
	}

	return nil
}

const maxDupeCount = 100

// MakeUniqueChildName generates a unique filename within the parent directory by appending a number suffix if necessary.
func MakeUniqueChildName(parent file_system.Filepath, childName string, childIsDir bool) (childPath file_system.Filepath, err error) {
	dupeCount := 0

	if !exists(parent) {
		return childPath, wlerrors.New("parent does not exist")
	}

	// Check if the child already exists
	childPath = parent.Child(childName, childIsDir)
	for isTaken(childPath) {
		dupeCount++
		tmpName := fmt.Sprintf("%s (%d)", childName, dupeCount)
		childPath = parent.Child(tmpName, childIsDir)

		if dupeCount > maxDupeCount {
			return childPath, wlerrors.New("too many duplicates")
		}
	}

	return childPath, nil
}
