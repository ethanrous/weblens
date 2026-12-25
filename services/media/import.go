// Package media provides functionalities related to media processing and management.
package media

import (
	"time"

	"github.com/ethanrous/agno/bindings/go/agno"
	file_model "github.com/ethanrous/weblens/models/file"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/modules/wlerrors"
	"github.com/ethanrous/weblens/modules/wlog"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

func newMedia(ctx context_service.AppContext, f *file_model.WeblensFileImpl) (*media_model.Media, error) {
	if f.GetContentID() == "" {
		return nil, wlerrors.WithStack(file_model.ErrNoContentID)
	}

	mType := media_model.ParseExtension(f.GetPortablePath().Ext())
	if !mType.IsSupported() {
		return nil, media_model.ErrMediaBadMimeType
	}

	ownerName, err := file_model.GetFileOwnerName(ctx, f)
	if err != nil {
		return nil, err
	}

	return &media_model.Media{
		ContentID: f.GetContentID(),
		Owner:     ownerName,
		FileIDs:   []string{f.ID()},
		LikedBy:   []string{},
		Enabled:   true,
		MimeType:  mType.Mime,
		PageCount: 1,
	}, nil
}

// ImportMediaFromFile creates a new Media object and its thumbnail cache files.
func ImportMediaFromFile(ctx context_service.AppContext, f *file_model.WeblensFileImpl) (*media_model.Media, error) {
	m, err := newMedia(ctx, f)
	if err != nil {
		return nil, err
	}

	if GetMediaType(m).IsVideo {
		err = importVideo(ctx, m, f)
	} else {
		err = importImage(ctx, m, f)
	}

	if err != nil {
		return nil, err
	}

	return m, nil
}

func importVideo(ctx context_service.AppContext, m *media_model.Media, f *file_model.WeblensFileImpl) error {
	m.CreateDate = f.ModTime()

	err := readVideoMetadata(m, f.GetPortablePath().ToAbsolute())
	if err != nil {
		return err
	}

	_, err = HandleCacheCreation(ctx, m, f)

	return err
}

// importImage reuses one decode of the source for single-page images. Multi-page
// types regenerate their caches from the source file via HandleCacheCreation.
func importImage(ctx context_service.AppContext, m *media_model.Media, f *file_model.WeblensFileImpl) error {
	mType := GetMediaType(m)

	img, err := loadImageFromFile(f, mType)
	if err != nil {
		return err
	}
	// Close is idempotent; safe even after cache creation consumes the image.
	defer img.Close() //nolint:errcheck

	m.CreateDate, err = getCreateDateFromExif(img, f)
	if err != nil {
		return err
	}

	if loc, err := img.GPSCoordinates(); err == nil {
		m.Location = loc
	}

	if mType.IsMultiPage() {
		_, err = HandleCacheCreation(ctx, m, f)

		return err
	}

	return writeImageCaches(ctx, m, img)
}

func loadImageFromFile(f *file_model.WeblensFileImpl, _ media_model.MType) (*agno.Image, error) {
	filePath := f.GetPortablePath().ToAbsolute()

	img, err := agno.Open(filePath)
	if err != nil {
		return nil, err
	}

	return img, nil
}

func getCreateDateFromExif(img *agno.Image, file *file_model.WeblensFileImpl) (createDate time.Time, err error) {
	r, err := agno.ExifValue[string](img, agno.CreateDate)
	if err != nil {
		r, err = agno.ExifValue[string](img, agno.DateTimeOriginal)
	}

	if err != nil {
		r, err = agno.ExifValue[string](img, agno.ModifyDate)
	}

	if err != nil {
		wlog.GlobalLogger().Warn().Msgf("failed to get date from EXIF for file %s: %v", file.ID(), err)

		return file.ModTime(), nil
	}

	offset, _ := agno.ExifValue[string](img, agno.OffsetTime)

	dateFormats := []string{
		"2006:01:02 15:04:05.000-07:00",
		"2006:01:02 15:04:05.00-07:00",
		"2006:01:02 15:04:05-07:00",
		// Some EXIF data may not include timezone information, so we try parsing without it as well, and then apply the offset time if available
		"2006:01:02 15:04:05",
	}

	for _, format := range dateFormats {
		createDate, err = time.Parse(format, r)
		if err == nil {
			return createDate, nil
		}

		if offset != "" {
			createDate, err = time.Parse(format, r+offset)
			if err == nil {
				return createDate, nil
			}
		}
	}

	return file.ModTime(), nil
}
