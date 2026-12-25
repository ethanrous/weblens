package media

import (
	"math"

	"github.com/ethanrous/agno/bindings/go/agno"
	file_model "github.com/ethanrous/weblens/models/file"
	media_model "github.com/ethanrous/weblens/models/media"
	"github.com/ethanrous/weblens/modules/wlerrors"
	context_service "github.com/ethanrous/weblens/services/ctxservice"
)

// HandleCacheCreation creates media cache files (thumbs and highres) for the given media and file.
func HandleCacheCreation(ctx context_service.AppContext, m *media_model.Media, file *file_model.WeblensFileImpl) (thumbBytes []byte, err error) {
	mType := GetMediaType(m)

	if !mType.IsVideo {
		if mType.IsMultiPage() {
			return handleMultiPageCache(ctx, m, file)
		}

		img, err := loadImageFromFile(file, mType)
		if err != nil {
			return nil, err
		}

		return nil, writeImageCaches(ctx, m, img)
	}

	thumb, err := ctx.FileService.NewCacheFile(m.ID(), string(media_model.LowRes), 0)
	if err != nil && !wlerrors.Is(err, file_model.ErrFileAlreadyExists) {
		return nil, wlerrors.WithStack(err)
	} else if err == nil {
		thumbBytes, err = generateVideoThumbnail(file.GetPortablePath().ToAbsolute())
		if err != nil {
			return nil, err
		}

		_, err = thumb.Write(thumbBytes)
		if err != nil {
			return nil, err
		}

		m.SetLowresCacheFile(thumb)
	}

	return thumbBytes, nil
}

// writeImageCaches writes the high-res and low-res cache files for a
// single-page image. Takes ownership of img, including any image returned by
// the resize chain, and frees it before returning.
func writeImageCaches(ctx context_service.AppContext, m *media_model.Media, img *agno.Image) (err error) {
	defer func() {
		if img != nil {
			img.Close() //nolint:errcheck
		}
	}()

	m.PageCount = 1

	// Read image dimensions
	m.Width, m.Height = img.Dimensions()

	// Reassign only on non-nil results so the deferred Close keeps the
	// original image if a resize step fails.
	highresImg, err := handleNewHighRes(ctx, m, img, 0)
	if highresImg != nil {
		img = highresImg
	}

	if err != nil {
		return err
	}

	thumbImg, err := resizeToFit(img, ThumbMaxSize)
	if thumbImg != nil {
		img = thumbImg
	}

	if err != nil {
		return wlerrors.WithStack(err)
	}

	// Create and write thumb cache file
	thumb, err := ctx.FileService.NewCacheFile(m.ID(), string(media_model.LowRes), 0)
	if err != nil && !wlerrors.Is(err, file_model.ErrFileAlreadyExists) {
		return wlerrors.WithStack(err)
	} else if err == nil {
		err = img.WriteWebP(thumb.GetPortablePath().ToAbsolute())
		if err != nil {
			return err
		}

		m.SetLowresCacheFile(thumb)
	}

	return nil
}

// handleMultiPageCache creates cache files for all pages of a multi-page document (e.g., PDF).
// High-res WebP files are created for every page. The thumbnail is generated from page 0.
func handleMultiPageCache(ctx context_service.AppContext, m *media_model.Media, file *file_model.WeblensFileImpl) ([]byte, error) {
	filePath := file.GetPortablePath().ToAbsolute()

	img, err := agno.OpenPage(filePath, 0, 0, 0)
	if err != nil {
		return nil, wlerrors.Errorf("failed to load page 0 of %s: %w", file.GetPortablePath(), err)
	}

	defer func() {
		if img != nil {
			img.Close() //nolint:errcheck
		}
	}()

	m.Width, m.Height = img.Dimensions()
	m.PageCount = img.PageCount()

	ctx.Log().Debug().Msgf(
		"Loaded multi-page media %s: %dx%d (%d pages)",
		file.GetPortablePath(), m.Width, m.Height, m.PageCount,
	)

	// Reassign only on non-nil results so the deferred Close keeps the
	// original image if a resize step fails.
	highresImg, err := handleNewHighRes(ctx, m, img, 0)
	if highresImg != nil {
		img = highresImg
	}

	if err != nil {
		return nil, err
	}

	thumbImg, err := resizeToFit(img, ThumbMaxSize)
	if thumbImg != nil {
		img = thumbImg
	}

	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	thumb, err := ctx.FileService.NewCacheFile(m.ID(), string(media_model.LowRes), 0)
	if err != nil && !wlerrors.Is(err, file_model.ErrFileAlreadyExists) {
		return nil, wlerrors.WithStack(err)
	} else if err == nil {
		err = img.WriteWebP(thumb.GetPortablePath().ToAbsolute())
		if err != nil {
			return nil, err
		}

		m.SetLowresCacheFile(thumb)
	}

	img.Close() //nolint:errcheck
	img = nil

	for page := 1; page < m.PageCount; page++ {
		pageImg, err := agno.OpenPage(filePath, page, 0, 0)
		if err != nil {
			return nil, wlerrors.Errorf("failed to load page %d of %s: %w", page, file.GetPortablePath(), err)
		}

		resultImg, err := handleNewHighRes(ctx, m, pageImg, page)
		if resultImg != nil {
			resultImg.Close() //nolint:errcheck
		}

		if err != nil {
			return nil, err
		}
	}

	return nil, nil
}

func handleNewHighRes(ctx context_service.AppContext, m *media_model.Media, img *agno.Image, page int) (*agno.Image, error) {
	var err error

	img, err = resizeToFit(img, HighresMaxSize)
	if err != nil {
		return nil, wlerrors.WithStack(err)
	}

	highres, err := ctx.FileService.NewCacheFile(m.ID(), string(media_model.HighRes), page)
	if err != nil && !wlerrors.Is(err, file_model.ErrFileAlreadyExists) {
		return img, err
	} else if err == nil {
		err = img.WriteWebP(highres.GetPortablePath().ToAbsolute())
		if err != nil {
			return img, err
		}
	}

	return img, nil
}

// resizeToFit scales img so its largest dimension fits within maxSize, preserving aspect ratio.
// The short side stays at 1 pixel or more, so the long side of a very thin image can exceed maxSize.
// Returns the original img unchanged if it already fits. The receiver is consumed if resizing occurs.
func resizeToFit(img *agno.Image, maxSize int) (*agno.Image, error) {
	w, h := img.Dimensions()
	if w <= maxSize && h <= maxSize {
		return img, nil
	}

	// The next float up, because x * (1 / x) can be just below 1.
	minScale := math.Nextafter(1/float64(min(w, h)), 1)

	return img.Resize(max(float64(maxSize)/float64(max(w, h)), minScale))
}

// GetCacheFile returns the cached thumbnail file for a media at the given quality and page.
func GetCacheFile(ctx context_service.AppContext, m *media_model.Media, quality media_model.Quality, pageNum int) (*file_model.WeblensFileImpl, error) {
	return getCacheFile(ctx, m, quality, pageNum)
}

func getCacheFile(ctx context_service.AppContext, m *media_model.Media, quality media_model.Quality, pageNum int) (*file_model.WeblensFileImpl, error) {
	filename, err := media_model.FmtCacheFileName(m.ID(), quality, pageNum)
	if err != nil {
		return nil, err
	}

	cacheFile, err := ctx.FileService.GetMediaCacheByFilename(ctx, filename)
	if err != nil {
		return nil, err
	}

	return cacheFile, nil
}
