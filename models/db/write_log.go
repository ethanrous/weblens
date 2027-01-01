package db

import (
	"strings"
	"sync"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/bsontype"
	"go.mongodb.org/mongo-driver/x/bsonx/bsoncore"
)

const (
	// anyDocument is the target of a write that can change every document of the collection.
	anyDocument = ""
	// newDocument is the target of an insert, which changes no document that a query has found before.
	newDocument = "new"
	// maxTargets limits the memory of a writeLog.
	maxTargets = 10_000
)

// writeLog numbers the writes to a collection, to find out which cached results are older than a write that can change them.
type writeLog struct {
	mu        sync.RWMutex
	last      uint64            // the last write
	lastToAny uint64            // the last write to anyDocument
	lastTo    map[string]uint64 // the last write to each other target
}

// writeLogs has the writeLog of each collection.
var writeLogs sync.Map

// transactionWritesKey is the context key of the functions that log the writes of a transaction.
type transactionWritesKey struct{}

func writeLogOf(collectionName string) *writeLog {
	log, _ := writeLogs.LoadOrStore(collectionName, &writeLog{lastTo: map[string]uint64{}})

	return log.(*writeLog)
}

func (l *writeLog) add(target string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.last++

	if target != anyDocument && len(l.lastTo) < maxTargets {
		l.lastTo[target] = l.last

		return
	}

	l.lastToAny = l.last
	clear(l.lastTo)
}

func (l *writeLog) lastWrite() uint64 {
	l.mu.RLock()
	defer l.mu.RUnlock()

	return l.last
}

// isStale tells if a write after the query can have changed its result.
func (l *writeLog) isStale(result queryResult) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()

	if result.lastWrite == l.last {
		return false
	}

	// Any write can add the missing document, or one that comes first in the sort order of the options
	if result.err != nil || result.hasOptions || result.lastWrite < l.lastToAny {
		return true
	}

	elements, err := result.doc.Elements()
	if err != nil {
		return true
	}

	for _, element := range elements {
		if l.lastTo[string(element)] > result.lastWrite {
			return true
		}

		// A filter with one value also matches an array that contains it
		array, _ := element.Value().ArrayOK()
		values, _ := array.Values()

		for _, value := range values {
			item := bsoncore.AppendValueElement(nil, element.Key(), bsoncore.Value{Type: value.Type, Data: value.Value})
			if l.lastTo[string(item)] > result.lastWrite {
				return true
			}
		}
	}

	return false
}

// targetOf returns a field with its value, as BSON, that all documents have which match the filter.
func targetOf(filter any) string {
	filterBytes, err := bson.Marshal(filter)
	if err != nil {
		return anyDocument
	}

	elements, err := bson.Raw(filterBytes).Elements()
	if err != nil {
		return anyDocument
	}

	for _, element := range elements {
		isField := !strings.ContainsAny(element.Key(), "$.")

		// Values of other types can be operators, or match values with other bytes
		if isField && (element.Value().Type == bsontype.String || element.Value().Type == bsontype.ObjectID) {
			return string(element)
		}
	}

	return anyDocument
}
