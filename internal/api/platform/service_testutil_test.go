package platform

import (
	"sync/atomic"
)

// Split from service_test.go; test bodies moved verbatim.

// platformTestDBSeq hands out uniquely named in-memory databases per call
// (leftover rows from -count=3 would collide on UNIQUE constraints).
var platformTestDBSeq atomic.Int64
