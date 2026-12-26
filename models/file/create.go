// Package file provides file management functionality for the Weblens system.
package file

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"hash"
	"io"
	"time"

	"github.com/ethanrous/weblens/modules/option"
	"github.com/ethanrous/weblens/modules/wlerrors"
	file_system "github.com/ethanrous/weblens/modules/wlfs"
	"github.com/ethanrous/weblens/modules/wlog"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// NewFileOptions represents configuration options for creating a new WeblensFile.
type NewFileOptions struct {
	Path file_system.Filepath

	FileID    string
	ContentID string

	IsPastFile bool

	Size int64

	MemOnly bool

	// Not directly used, but controls the creation of the file

	// CreateNow will create the file if it doesn't exist
	CreateNow bool

	// GenerateID will generate a new ID for the file
	GenerateID bool

	ModifiedDate option.Option[time.Time]
}

// NewWeblensFile creates and initializes a new WeblensFileImpl with the provided options.
func NewWeblensFile(params NewFileOptions) *WeblensFileImpl {
	// TODO: make this return an error instead of panicking
	if params.Path.IsZero() {
		panic("Path cannot be empty")
	}

	f := &WeblensFileImpl{
		portablePath: params.Path,
		isDir:        option.Of(params.Path.IsDir()),

		id:         params.FileID,
		contentID:  params.ContentID,
		pastFile:   params.IsPastFile,
		memOnly:    params.MemOnly,
		modifyDate: params.ModifiedDate.GetOr(time.Now()),
	}

	// The size of a past file cannot be loaded from disk later.
	if params.Size > 0 || params.IsPastFile {
		f.size.Store(params.Size)
	} else {
		f.size.Store(-1)
	}

	if params.CreateNow {
		err := f.CreateSelf()
		if wlerrors.Ignore(err, ErrFileAlreadyExists) != nil {
			wlog.GlobalLogger().Error().Err(err).Msgf("Failed to create file %s", params.Path.ToAbsolute())

			return nil
		}
	}

	if params.GenerateID {
		if params.Path.RelPath == "" {
			f.id = params.Path.RootName()
		} else {
			f.id = primitive.NewObjectID().Hex()
		}
	}

	return f
}

// HashToContentID returns the content ID for the SHA-256 hash of a content.
func HashToContentID(contentHash hash.Hash) string {
	return base64.URLEncoding.EncodeToString(contentHash.Sum(nil))[:20]
}

// IsEmptyContentID returns true if a file with this content ID had no content when it was recorded.
func IsEmptyContentID(contentID string) bool {
	return contentID == "" || contentID == HashToContentID(sha256.New())
}

// GenerateContentID computes and returns a content hash for the file.
func GenerateContentID(ctx context.Context, f *WeblensFileImpl) (string, error) {
	l := wlog.FromContext(ctx)

	if f.IsDir() {
		return "", wlerrors.Errorf("cannot hash directory")
	}

	if f.GetContentID() != "" {
		return f.GetContentID(), nil
	}

	l.Trace().Msgf("Generating content id for [%s]", f.GetPortablePath())

	newHash := sha256.New()

	fp, err := f.Readable()
	if err != nil {
		return "", wlerrors.WithStack(err)
	}

	if closer, ok := fp.(io.Closer); ok {
		defer func(fp io.Closer) {
			_ = fp.Close()
		}(closer)
	}

	_, err = io.Copy(newHash, fp)
	if err != nil {
		return "", PortableError(err, f.GetPortablePath())
	}

	contentID := HashToContentID(newHash)
	f.SetContentID(contentID)

	return contentID, nil
}
