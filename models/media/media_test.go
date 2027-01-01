package media_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/ethanrous/weblens/models/db"
	"github.com/ethanrous/weblens/models/media"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestMedia(contentID, owner string) *media.Media {
	return &media.Media{
		ContentID:  contentID,
		Owner:      owner,
		Enabled:    true,
		CreateDate: time.Now(),
	}
}

func TestSaveMediaUpsert(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	m := newTestMedia("A", "alice")
	m.FileIDs = []string{"f1"}
	m.LikedBy = []string{"alice"}
	m.Hidden = true
	require.NoError(t, media.SaveMedia(ctx, m))

	// Upsert with same contentID, different owner and file
	m = newTestMedia("A", "bob")
	m.FileIDs = []string{"f2"}
	require.NoError(t, media.SaveMedia(ctx, m))

	got, err := media.GetMediaByContentID(ctx, "A")
	require.NoError(t, err)
	assert.Equal(t, "bob", got.Owner)
	assert.ElementsMatch(t, []string{"f1", "f2"}, got.FileIDs)
	assert.Equal(t, []string{"alice"}, got.LikedBy)
	assert.True(t, got.Hidden)

	// Verify only 1 document exists (upsert, not duplicate)
	all, err := media.GetMediasByContentIDs(ctx, "A")
	require.NoError(t, err)
	assert.Len(t, all, 1)
}

func TestGetMediasByContentIDs(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	for _, id := range []string{"c1", "c2", "c3"} {
		require.NoError(t, media.SaveMedia(ctx, newTestMedia(id, "alice")))
	}

	t.Run("returns matching subset", func(t *testing.T) {
		got, err := media.GetMediasByContentIDs(ctx, "c1", "c3")
		require.NoError(t, err)
		assert.Len(t, got, 2)
	})

	t.Run("non-existent ID mixed with real", func(t *testing.T) {
		got, err := media.GetMediasByContentIDs(ctx, "c2", "no-such-id")
		require.NoError(t, err)
		assert.Len(t, got, 1)
	})

	t.Run("no IDs returns error", func(t *testing.T) {
		_, err := media.GetMediasByContentIDs(ctx)
		assert.Error(t, err)
	})
}

func TestGetMediasByFileIDs(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	m1 := newTestMedia("c1", "alice")
	m1.FileIDs = []string{"f1", "f2"}
	require.NoError(t, media.SaveMedia(ctx, m1))

	m2 := newTestMedia("c2", "alice")
	m2.FileIDs = []string{"f3"}
	require.NoError(t, media.SaveMedia(ctx, m2))

	t.Run("find by f1", func(t *testing.T) {
		got, err := media.GetMediasByFileIDs(ctx, "f1")
		require.NoError(t, err)
		assert.Len(t, got, 1)
		assert.Equal(t, "c1", got[0].ID())
	})

	t.Run("find by f3", func(t *testing.T) {
		got, err := media.GetMediasByFileIDs(ctx, "f3")
		require.NoError(t, err)
		assert.Len(t, got, 1)
		assert.Equal(t, "c2", got[0].ID())
	})

	t.Run("find by f1 and f3", func(t *testing.T) {
		got, err := media.GetMediasByFileIDs(ctx, "f1", "f3")
		require.NoError(t, err)
		assert.Len(t, got, 2)
	})

	t.Run("non-existent fileID", func(t *testing.T) {
		got, err := media.GetMediasByFileIDs(ctx, "no-such-file")
		require.NoError(t, err)
		assert.Empty(t, got)
	})
}

func TestGetMediaByOwner(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	require.NoError(t, media.SaveMedia(ctx, newTestMedia("a1", "alice")))
	require.NoError(t, media.SaveMedia(ctx, newTestMedia("a2", "alice")))
	require.NoError(t, media.SaveMedia(ctx, newTestMedia("b1", "bob")))

	t.Run("alice has 2", func(t *testing.T) {
		got, err := media.GetMediaByOwner(ctx, "alice")
		require.NoError(t, err)
		assert.Len(t, got, 2)
	})

	t.Run("bob has 1", func(t *testing.T) {
		got, err := media.GetMediaByOwner(ctx, "bob")
		require.NoError(t, err)
		assert.Len(t, got, 1)
	})

	t.Run("charlie has 0", func(t *testing.T) {
		got, err := media.GetMediaByOwner(ctx, "charlie")
		require.NoError(t, err)
		assert.Empty(t, got)
	})
}

func TestGetMedia(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	// Non-hidden alice media with fileIDs and varying dates
	for i, id := range []string{"m1", "m2", "m3"} {
		m := newTestMedia(id, "alice")
		m.FileIDs = []string{"f-" + id}
		m.CreateDate = base.Add(time.Duration(i) * time.Hour)
		require.NoError(t, media.SaveMedia(ctx, m))
	}

	// Hidden alice media
	hidden := newTestMedia("m-hidden", "alice")
	hidden.FileIDs = []string{"f-hidden"}
	hidden.Hidden = true
	hidden.CreateDate = base.Add(4 * time.Hour)
	require.NoError(t, media.SaveMedia(ctx, hidden))

	// Alice media with empty fileIDs array (should be excluded by $ne:[])
	noFiles := newTestMedia("m-nofiles", "alice")
	noFiles.FileIDs = []string{}
	noFiles.CreateDate = base.Add(5 * time.Hour)
	require.NoError(t, media.SaveMedia(ctx, noFiles))

	// Bob's media
	bobM := newTestMedia("m-bob", "bob")
	bobM.FileIDs = []string{"f-bob"}
	require.NoError(t, media.SaveMedia(ctx, bobM))

	t.Run("non-hidden descending", func(t *testing.T) {
		got, err := media.GetMedia(ctx, "alice", "createDate", -1, nil, false, false)
		require.NoError(t, err)
		assert.Len(t, got, 3)
		// Descending order: m3, m2, m1
		assert.Equal(t, "m3", got[0].ID())
		assert.Equal(t, "m2", got[1].ID())
		assert.Equal(t, "m1", got[2].ID())
	})

	t.Run("allow hidden includes hidden", func(t *testing.T) {
		got, err := media.GetMedia(ctx, "alice", "createDate", -1, nil, false, true)
		require.NoError(t, err)
		assert.Len(t, got, 4)
	})

	t.Run("empty fileIDs excluded", func(t *testing.T) {
		got, err := media.GetMedia(ctx, "alice", "createDate", 1, nil, false, true)
		require.NoError(t, err)

		for _, m := range got {
			assert.NotEqual(t, "m-nofiles", m.ID())
		}
	})
}

func TestGetPagedMedias(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	base := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	// 5 image media (duration=0), the first 4 with the same date
	ids := []string{"p1", "p2", "p3", "p4", "p5"}
	for i, id := range ids {
		m := newTestMedia(id, "alice")
		m.MimeType = "image/jpeg"
		m.CreateDate = base.Add(time.Duration(i/4) * time.Hour)
		require.NoError(t, media.SaveMedia(ctx, m))
	}

	// 1 video (duration > 0) - should be excluded
	vid := newTestMedia("vid1", "alice")
	vid.MimeType = "video/mp4"
	vid.Duration = 5000
	vid.CreateDate = base.Add(6 * time.Hour)
	require.NoError(t, media.SaveMedia(ctx, vid))

	// 1 raw media
	raw := newTestMedia("raw1", "alice")
	raw.MimeType = "image/x-sony-arw"
	raw.CreateDate = base.Add(7 * time.Hour)
	require.NoError(t, media.SaveMedia(ctx, raw))

	allIDs := append(ids, "vid1", "raw1")

	t.Run("page 0 limit 2 ascending", func(t *testing.T) {
		got, err := media.GetPagedMedias(ctx, 2, 0, 1, true, allIDs...)
		require.NoError(t, err)
		assert.Len(t, got, 2)
		assert.Equal(t, "p1", got[0].ID())
		assert.Equal(t, "p2", got[1].ID())
	})

	t.Run("page 1 limit 2 ascending", func(t *testing.T) {
		got, err := media.GetPagedMedias(ctx, 2, 1, 1, true, allIDs...)
		require.NoError(t, err)
		assert.Len(t, got, 2)
		assert.Equal(t, "p3", got[0].ID())
		assert.Equal(t, "p4", got[1].ID())
	})

	t.Run("excludes video", func(t *testing.T) {
		got, err := media.GetPagedMedias(ctx, 100, 0, 1, true, allIDs...)
		require.NoError(t, err)

		for _, m := range got {
			assert.NotEqual(t, "vid1", m.ID())
		}
	})

	t.Run("includeRaw false excludes raw", func(t *testing.T) {
		got, err := media.GetPagedMedias(ctx, 100, 0, 1, false, allIDs...)
		require.NoError(t, err)

		for _, m := range got {
			assert.NotEqual(t, "raw1", m.ID())
		}
	})

	t.Run("includeRaw true includes raw", func(t *testing.T) {
		got, err := media.GetPagedMedias(ctx, 100, 0, 1, true, allIDs...)
		require.NoError(t, err)

		hasRaw := false

		for _, m := range got {
			if m.ID() == "raw1" {
				hasRaw = true
			}
		}

		assert.True(t, hasRaw)
	})

	t.Run("does not read all media for one page", func(t *testing.T) {
		for _, direction := range []int{1, -1} {
			examined := db.DocumentsExamined(ctx, t, media.MediaCollectionKey, func() {
				_, err := media.GetPagedMedias(ctx, 2, 0, direction, true, allIDs...)
				require.NoError(t, err)
			})
			assert.Less(t, examined, len(allIDs))
		}
	})
}

func TestGetRandomMedias(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	// Insert 10 non-hidden media with fileIDs
	for i := range 10 {
		m := newTestMedia(fmt.Sprintf("rand-%d", i), "alice")
		m.FileIDs = []string{fmt.Sprintf("f-%d", i)}
		m.MimeType = "image/jpeg"
		require.NoError(t, media.SaveMedia(ctx, m))
	}

	t.Run("returns requested count", func(t *testing.T) {
		got, err := media.GetRandomMedias(ctx, media.RandomMediaOptions{Count: 3, Owner: "alice"})
		require.NoError(t, err)
		assert.Len(t, got, 3)
	})

	t.Run("no results for unknown owner", func(t *testing.T) {
		got, err := media.GetRandomMedias(ctx, media.RandomMediaOptions{Count: 3, Owner: "nobody"})
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("NoRaws excludes raw", func(t *testing.T) {
		raw := newTestMedia("raw-rand", "alice")
		raw.FileIDs = []string{"f-raw"}
		raw.MimeType = "image/x-sony-arw"
		require.NoError(t, media.SaveMedia(ctx, raw))

		got, err := media.GetRandomMedias(ctx, media.RandomMediaOptions{Count: 100, Owner: "alice", NoRaws: true})
		require.NoError(t, err)

		for _, m := range got {
			assert.NotEqual(t, "image/x-sony-arw", m.MimeType)
		}
	})
}

func TestDropMediaByOwner(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	require.NoError(t, media.SaveMedia(ctx, newTestMedia("a1", "alice")))
	require.NoError(t, media.SaveMedia(ctx, newTestMedia("a2", "alice")))
	require.NoError(t, media.SaveMedia(ctx, newTestMedia("b1", "bob")))

	t.Run("drops only alice media", func(t *testing.T) {
		ids, err := media.DropMediaByOwner(ctx, "alice")
		require.NoError(t, err)
		assert.Len(t, ids, 2)

		// Alice gone
		got, err := media.GetMediaByOwner(ctx, "alice")
		require.NoError(t, err)
		assert.Empty(t, got)

		// Bob still there
		got, err = media.GetMediaByOwner(ctx, "bob")
		require.NoError(t, err)
		assert.Len(t, got, 1)
	})
}

func TestDropMediaByOwnerAll(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	require.NoError(t, media.SaveMedia(ctx, newTestMedia("x1", "alice")))
	require.NoError(t, media.SaveMedia(ctx, newTestMedia("x2", "bob")))

	ids, err := media.DropMediaByOwner(ctx, "")
	require.NoError(t, err)
	assert.Nil(t, ids)

	// Everything gone
	got, err := media.GetMediasByContentIDs(ctx, "x1", "x2")
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestRemoveFileFromMedia(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	m := newTestMedia("rf-test", "alice")
	m.FileIDs = []string{"f1", "f2", "f3"}
	require.NoError(t, media.SaveMedia(ctx, m))

	t.Run("removes existing file", func(t *testing.T) {
		require.NoError(t, media.RemoveFileFromMedia(ctx, m, "f2"))

		got, err := media.GetMediaByContentID(ctx, "rf-test")
		require.NoError(t, err)
		assert.Equal(t, []string{"f1", "f3"}, got.GetFiles())
	})

	t.Run("removing non-existent file is no-op", func(t *testing.T) {
		require.NoError(t, media.RemoveFileFromMedia(ctx, m, "no-such"))

		got, err := media.GetMediaByContentID(ctx, "rf-test")
		require.NoError(t, err)
		assert.Equal(t, []string{"f1", "f3"}, got.GetFiles())
	})
}

func TestAddFileToMedia(t *testing.T) {
	ctx := db.SetupTestDB(t, media.MediaCollectionKey, media.IndexModels...)

	m := newTestMedia("af-test", "alice")
	m.FileIDs = []string{"f1"}
	require.NoError(t, media.SaveMedia(ctx, m))

	t.Run("adds new file", func(t *testing.T) {
		require.NoError(t, m.AddFileToMedia(ctx, "f2"))

		got, err := media.GetMediaByContentID(ctx, "af-test")
		require.NoError(t, err)
		assert.Contains(t, got.GetFiles(), "f1")
		assert.Contains(t, got.GetFiles(), "f2")
	})

	t.Run("addToSet prevents duplicates in DB", func(t *testing.T) {
		require.NoError(t, m.AddFileToMedia(ctx, "f1"))

		got, err := media.GetMediaByContentID(ctx, "af-test")
		require.NoError(t, err)
		// DB should have no duplicate thanks to $addToSet
		count := 0

		for _, f := range got.GetFiles() {
			if f == "f1" {
				count++
			}
		}

		assert.Equal(t, 1, count)
	})

	t.Run("in-memory struct also updated", func(t *testing.T) {
		assert.Contains(t, m.GetFiles(), "f2")
	})
}

func TestIsSufficentlyProcessed(t *testing.T) {
	newMedia := func(mime string) *media.Media {
		return &media.Media{
			ContentID: "isp-" + mime,
			FileIDs:   []string{"f1"},
			MimeType:  mime,
			Location:  [2]float64{1, 1},
		}
	}

	t.Run("non-image-recognition media needs no image embedding", func(t *testing.T) {
		// application/pdf and video/mp4 report SupportsImgRecog()==false, so no image embedding is written.
		assert.True(t, newMedia("application/pdf").IsSufficentlyProcessed(true, false))
		assert.True(t, newMedia("video/mp4").IsSufficentlyProcessed(true, false))
	})

	t.Run("image media requires an image embedding when embed is enabled", func(t *testing.T) {
		img := newMedia("image/jpeg")
		assert.False(t, img.IsSufficentlyProcessed(true, false))
		assert.True(t, img.IsSufficentlyProcessed(true, true))
	})

	t.Run("embed disabled requires no image embedding", func(t *testing.T) {
		assert.True(t, newMedia("image/jpeg").IsSufficentlyProcessed(false, false))
	})

	t.Run("media without a location is not processed", func(t *testing.T) {
		m := newMedia("image/jpeg")
		m.Location = [2]float64{0, 0}
		assert.False(t, m.IsSufficentlyProcessed(false, true))
	})
}

func TestEmbedEligible(t *testing.T) {
	t.Run("image types are eligible", func(t *testing.T) {
		assert.True(t, media.EmbedEligible("png"))
		assert.True(t, media.EmbedEligible("jpeg"))
	})

	t.Run("image-recognizable types are eligible", func(t *testing.T) {
		for _, ext := range []string{"gif", "webp", "nef", "arw", "cr2"} {
			assert.True(t, media.EmbedEligible(ext), "%s should be embed-eligible", ext)
		}
	})

	t.Run("document types are eligible", func(t *testing.T) {
		assert.True(t, media.EmbedEligible("pdf"))
	})

	t.Run("unknown types are not eligible", func(t *testing.T) {
		assert.False(t, media.EmbedEligible("exe"))
	})

	t.Run("normalizes case and leading dot", func(t *testing.T) {
		assert.True(t, media.EmbedEligible(".PNG"))
		assert.True(t, media.EmbedEligible("TXT"))
	})
}

func TestTextEmbedEligible(t *testing.T) {
	t.Run("photo types are excluded, they embed visually", func(t *testing.T) {
		assert.False(t, media.TextEmbedEligible("jpeg"))
		assert.False(t, media.TextEmbedEligible("png"))

		for _, ext := range []string{"gif", "webp", "nef", "arw", "cr2"} {
			assert.False(t, media.TextEmbedEligible(ext), "%s embeds visually, not via text extraction", ext)
		}
	})

	t.Run("document types are eligible", func(t *testing.T) {
		assert.True(t, media.TextEmbedEligible("pdf"))
		assert.True(t, media.TextEmbedEligible("txt"))
	})

	t.Run("unknown types are not eligible", func(t *testing.T) {
		assert.False(t, media.TextEmbedEligible("exe"))
	})

	t.Run("normalizes case and leading dot", func(t *testing.T) {
		assert.False(t, media.TextEmbedEligible(".JPG"))
		assert.True(t, media.TextEmbedEligible(".PDF"))
	})
}

func TestFmtCacheFileName(t *testing.T) {
	tests := []struct {
		name     string
		mediaID  string
		quality  media.Quality
		pageNum  int
		expected string
	}{
		{
			name:     "single page thumbnail",
			mediaID:  "abc123",
			quality:  media.LowRes,
			pageNum:  0,
			expected: "abc123-thumbnail.webp",
		},
		{
			name:     "single page fullres",
			mediaID:  "abc123",
			quality:  media.HighRes,
			pageNum:  0,
			expected: "abc123-fullres.webp",
		},
		{
			name:     "multi-page fullres page 1",
			mediaID:  "abc123",
			quality:  media.HighRes,
			pageNum:  1,
			expected: "abc123-fullres_1.webp",
		},
		{
			name:     "multi-page fullres page 2",
			mediaID:  "abc123",
			quality:  media.HighRes,
			pageNum:  2,
			expected: "abc123-fullres_2.webp",
		},
		{
			name:     "thumbnail ignores page number",
			mediaID:  "abc123",
			quality:  media.LowRes,
			pageNum:  5,
			expected: "abc123-thumbnail.webp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := media.FmtCacheFileName(tt.mediaID, tt.quality, tt.pageNum)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestParseCacheFileName(t *testing.T) {
	tests := []struct {
		name        string
		filename    string
		wantID      string
		wantQuality media.Quality
		wantPage    int
	}{
		{
			name:        "thumbnail",
			filename:    "abc123-thumbnail.webp",
			wantID:      "abc123",
			wantQuality: media.LowRes,
			wantPage:    0,
		},
		{
			name:        "fullres no page",
			filename:    "abc123-fullres.webp",
			wantID:      "abc123",
			wantQuality: media.HighRes,
			wantPage:    0,
		},
		{
			name:        "fullres page 1",
			filename:    "abc123-fullres_1.webp",
			wantID:      "abc123",
			wantQuality: media.HighRes,
			wantPage:    1,
		},
		{
			name:        "fullres page 2",
			filename:    "abc123-fullres_2.webp",
			wantID:      "abc123",
			wantQuality: media.HighRes,
			wantPage:    2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotID, gotQ, gotPage, err := media.ParseCacheFileName(tt.filename)
			require.NoError(t, err)
			assert.Equal(t, tt.wantID, gotID)
			assert.Equal(t, tt.wantQuality, gotQ)
			assert.Equal(t, tt.wantPage, gotPage)
		})
	}
}

func TestCacheFileNameRoundTrip(t *testing.T) {
	cases := []struct {
		quality media.Quality
		page    int
	}{
		{media.LowRes, 0},
		{media.HighRes, 0},
		{media.HighRes, 1},
		{media.HighRes, 5},
	}

	for _, c := range cases {
		name := fmt.Sprintf("%s_page%d", c.quality, c.page)
		t.Run(name, func(t *testing.T) {
			filename, err := media.FmtCacheFileName("test-id", c.quality, c.page)
			require.NoError(t, err)

			gotID, gotQ, gotPage, err := media.ParseCacheFileName(filename)
			require.NoError(t, err)
			assert.Equal(t, "test-id", gotID)
			assert.Equal(t, c.quality, gotQ)

			// LowRes always parses page as 0 (no page suffix)
			if c.quality == media.HighRes {
				assert.Equal(t, c.page, gotPage)
			} else {
				assert.Equal(t, 0, gotPage)
			}
		})
	}
}
