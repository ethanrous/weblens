package option_test

import (
	"testing"

	"github.com/ethanrous/weblens/modules/option"
	"github.com/stretchr/testify/assert"
)

func TestOf(t *testing.T) {
	t.Run("creates option with string value", func(t *testing.T) {
		opt := option.Of("hello")
		assert.True(t, opt.Has())

		val, ok := opt.Get()
		assert.True(t, ok)
		assert.Equal(t, "hello", val)
	})

	t.Run("creates option with int value", func(t *testing.T) {
		opt := option.Of(42)
		assert.True(t, opt.Has())

		val, ok := opt.Get()
		assert.True(t, ok)
		assert.Equal(t, 42, val)
	})

	t.Run("creates option with zero value", func(t *testing.T) {
		opt := option.Of(0)
		assert.True(t, opt.Has())

		val, ok := opt.Get()
		assert.True(t, ok)
		assert.Equal(t, 0, val)
	})

	t.Run("creates option with nil pointer", func(t *testing.T) {
		var ptr *string

		opt := option.Of(ptr)
		assert.True(t, opt.Has())

		val, ok := opt.Get()
		assert.True(t, ok)
		assert.Nil(t, val)
	})
}

func TestHas(t *testing.T) {
	t.Run("returns true for present value", func(t *testing.T) {
		opt := option.Of("test")
		assert.True(t, opt.Has())
	})

	t.Run("returns false for absent value", func(t *testing.T) {
		opt := option.Option[string]{}
		assert.False(t, opt.Has())
	})
}

func TestGet(t *testing.T) {
	t.Run("returns value and true for present", func(t *testing.T) {
		opt := option.Of("value")
		val, ok := opt.Get()
		assert.True(t, ok)
		assert.Equal(t, "value", val)
	})

	t.Run("returns zero and false for absent", func(t *testing.T) {
		opt := option.Option[int]{}
		val, ok := opt.Get()
		assert.False(t, ok)
		assert.Equal(t, 0, val)
	})
}

func TestGetOr(t *testing.T) {
	t.Run("returns value when present", func(t *testing.T) {
		opt := option.Of("actual")
		val := opt.GetOr("fallback")
		assert.Equal(t, "actual", val)
	})

	t.Run("returns fallback when absent", func(t *testing.T) {
		opt := option.Option[string]{}
		val := opt.GetOr("fallback")
		assert.Equal(t, "fallback", val)
	})

	t.Run("returns zero value fallback", func(t *testing.T) {
		opt := option.Option[int]{}
		val := opt.GetOr(0)
		assert.Equal(t, 0, val)
	})
}
