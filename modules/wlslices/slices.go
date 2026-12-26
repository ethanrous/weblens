// Package wlslices provides utility functions for working with slices in Go.
package wlslices

import (
	"cmp"
	"slices"
)

// AddToSet adds elements to a set (slice with unique values) if they don't already exist.
func AddToSet[T comparable](set []T, add ...T) []T {
	for _, a := range add {
		if !slices.Contains(set, a) {
			set = append(set, a)
		}
	}

	return set
}

// Contains returns true if the slice contains the given element.
func Contains[S ~[]T, T comparable](ts S, t T) bool {
	return slices.Contains(ts, t) // find slot
}

// Map transforms each element of a slice using the provided function.
func Map[T, V any](ts []T, fn func(T) V) []V {
	result := make([]V, len(ts))
	for i, t := range ts {
		result[i] = fn(t)
	}

	return result
}

// Sort sorts a slice in place.
func Sort[S ~[]E, E cmp.Ordered](x S) {
	slices.Sort(x)
}

// SortFunc sorts a slice in place using a comparison function and returns it.
func SortFunc[S ~[]T, T any](ts S, cmp func(a T, b T) int) S {
	slices.SortFunc(ts, cmp)

	return ts
}

// Filter returns elements that satisfy the predicate function.
func Filter[S ~[]T, T any](ts S, fn func(t T) bool) []T {
	var result []T

	for _, t := range ts {
		if fn(t) {
			result = append(result, t)
		}
	}

	return result
}

// FilterMap transforms and filters elements in a single pass.
func FilterMap[T, V any](ts []T, fn func(T) (V, bool)) []V {
	result := make([]V, 0)

	for _, t := range ts {
		res, y := fn(t)
		if y {
			result = append(result, res)
		}
	}

	return result
}

// Reduce applies a function to each element, accumulating a single result.
func Reduce[T, A any](ts []T, fn func(T, A) A, acc A) A {
	for _, t := range ts {
		acc = fn(t, acc)
	}

	return acc
}

// Delete removes the elements in s from index i to j.
func Delete[S ~[]E, E any](s S, i, j int) S {
	return slices.Delete(s, i, j)
}

// IndexFunc returns the index of the first element satisfying f(e), or -1 if none do.
func IndexFunc[S ~[]E, E any](s S, f func(E) bool) int {
	return slices.IndexFunc(s, f)
}
