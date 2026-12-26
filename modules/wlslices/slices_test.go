package wlslices_test

import (
	"cmp"
	"testing"

	"github.com/ethanrous/weblens/modules/wlslices"
	"github.com/stretchr/testify/assert"
)

func TestAddToSet(t *testing.T) {
	t.Run("adds new elements", func(t *testing.T) {
		s := []int{1, 2, 3}
		result := wlslices.AddToSet(s, 4, 5)
		assert.Equal(t, []int{1, 2, 3, 4, 5}, result)
	})

	t.Run("does not add duplicates", func(t *testing.T) {
		s := []int{1, 2, 3}
		result := wlslices.AddToSet(s, 2, 3, 4)
		assert.Equal(t, []int{1, 2, 3, 4}, result)
	})

	t.Run("adds to empty slice", func(t *testing.T) {
		var s []string

		result := wlslices.AddToSet(s, "a", "b")
		assert.Equal(t, []string{"a", "b"}, result)
	})

	t.Run("handles all duplicates", func(t *testing.T) {
		s := []int{1, 2, 3}
		result := wlslices.AddToSet(s, 1, 2, 3)
		assert.Equal(t, []int{1, 2, 3}, result)
	})
}

func TestContains(t *testing.T) {
	t.Run("returns true when element exists", func(t *testing.T) {
		s := []int{1, 2, 3, 4, 5}
		assert.True(t, wlslices.Contains(s, 3))
	})

	t.Run("returns false when element not found", func(t *testing.T) {
		s := []int{1, 2, 3, 4, 5}
		assert.False(t, wlslices.Contains(s, 6))
	})

	t.Run("returns false for empty slice", func(t *testing.T) {
		var s []string
		assert.False(t, wlslices.Contains(s, "a"))
	})
}

func TestMap(t *testing.T) {
	t.Run("transforms elements", func(t *testing.T) {
		s := []int{1, 2, 3}
		result := wlslices.Map(s, func(i int) int { return i * 2 })
		assert.Equal(t, []int{2, 4, 6}, result)
	})

	t.Run("changes type", func(t *testing.T) {
		s := []int{1, 2, 3}
		result := wlslices.Map(s, func(i int) string {
			return string(rune('a' + i - 1))
		})
		assert.Equal(t, []string{"a", "b", "c"}, result)
	})

	t.Run("handles empty slice", func(t *testing.T) {
		var s []int

		result := wlslices.Map(s, func(i int) int { return i * 2 })
		assert.Equal(t, []int{}, result)
	})
}

func TestSortFunc(t *testing.T) {
	t.Run("sorts in ascending order", func(t *testing.T) {
		s := []int{3, 1, 4, 1, 5, 9, 2, 6}
		result := wlslices.SortFunc(s, cmp.Compare)
		assert.Equal(t, []int{1, 1, 2, 3, 4, 5, 6, 9}, result)
	})

	t.Run("sorts in descending order", func(t *testing.T) {
		s := []int{3, 1, 4}
		result := wlslices.SortFunc(s, func(a, b int) int { return cmp.Compare(b, a) })
		assert.Equal(t, []int{4, 3, 1}, result)
	})

	t.Run("sorts strings", func(t *testing.T) {
		s := []string{"banana", "apple", "cherry"}
		result := wlslices.SortFunc(s, cmp.Compare)
		assert.Equal(t, []string{"apple", "banana", "cherry"}, result)
	})
}

func TestFilter(t *testing.T) {
	t.Run("filters even numbers", func(t *testing.T) {
		s := []int{1, 2, 3, 4, 5, 6}
		result := wlslices.Filter(s, func(i int) bool { return i%2 == 0 })
		assert.Equal(t, []int{2, 4, 6}, result)
	})

	t.Run("filters nothing", func(t *testing.T) {
		s := []int{1, 3, 5}
		result := wlslices.Filter(s, func(i int) bool { return i%2 == 0 })
		assert.Empty(t, result)
	})

	t.Run("filters all", func(t *testing.T) {
		s := []int{2, 4, 6}
		result := wlslices.Filter(s, func(i int) bool { return i%2 == 0 })
		assert.Equal(t, []int{2, 4, 6}, result)
	})

	t.Run("handles empty slice", func(t *testing.T) {
		var s []int

		result := wlslices.Filter(s, func(_ int) bool { return true })
		assert.Empty(t, result)
	})
}

func TestFilterMap(t *testing.T) {
	t.Run("filters and transforms", func(t *testing.T) {
		s := []int{1, 2, 3, 4, 5}
		result := wlslices.FilterMap(s, func(i int) (string, bool) {
			if i%2 == 0 {
				return string(rune('a' + i)), true
			}

			return "", false
		})
		assert.Equal(t, []string{"c", "e"}, result)
	})

	t.Run("filters all out", func(t *testing.T) {
		s := []int{1, 3, 5}
		result := wlslices.FilterMap(s, func(i int) (int, bool) {
			if i%2 == 0 {
				return i * 2, true
			}

			return 0, false
		})
		assert.Empty(t, result)
	})
}

func TestReduce(t *testing.T) {
	t.Run("sums numbers", func(t *testing.T) {
		s := []int{1, 2, 3, 4, 5}
		result := wlslices.Reduce(s, func(v int, acc int) int { return acc + v }, 0)
		assert.Equal(t, 15, result)
	})

	t.Run("concatenates strings", func(t *testing.T) {
		s := []string{"a", "b", "c"}
		result := wlslices.Reduce(s, func(v string, acc string) string { return acc + v }, "")
		assert.Equal(t, "abc", result)
	})

	t.Run("handles empty slice", func(t *testing.T) {
		var s []int

		result := wlslices.Reduce(s, func(v int, acc int) int { return acc + v }, 10)
		assert.Equal(t, 10, result)
	})
}

func TestIndexFunc(t *testing.T) {
	t.Run("finds first match", func(t *testing.T) {
		s := []int{1, 2, 3, 4, 5}
		idx := wlslices.IndexFunc(s, func(i int) bool { return i > 3 })
		assert.Equal(t, 3, idx)
	})

	t.Run("returns -1 for no match", func(t *testing.T) {
		s := []int{1, 2, 3}
		idx := wlslices.IndexFunc(s, func(i int) bool { return i > 10 })
		assert.Equal(t, -1, idx)
	})

	t.Run("handles empty slice", func(t *testing.T) {
		var s []int

		idx := wlslices.IndexFunc(s, func(_ int) bool { return true })
		assert.Equal(t, -1, idx)
	})
}
