package db

import (
	"go.mongodb.org/mongo-driver/bson"
)

// Decoder provides an interface for decoding database results into typed values.
type Decoder[T any] interface {
	Decode(v T) error
	Err() error
}

// queryResult is the raw document that a query found, or the error of the query.
type queryResult struct {
	doc bson.Raw
	err error
}

type decoder[T any] struct {
	queryResult
}

func (d *decoder[T]) Decode(v T) error {
	if d.err != nil {
		return d.err
	}

	return bson.Unmarshal(d.doc, v)
}

func (d *decoder[T]) Err() error {
	return d.err
}
