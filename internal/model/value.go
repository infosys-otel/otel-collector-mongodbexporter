// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package model converts OpenTelemetry pdata types into BSON documents
// suitable for insertion into MongoDB.
package model

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

// valueToDoc converts a pcommon.Value to a Go value that BSON can marshal.
func valueToDoc(v pcommon.Value) any {
	switch v.Type() {
	case pcommon.ValueTypeStr:
		return v.Str()
	case pcommon.ValueTypeInt:
		return v.Int()
	case pcommon.ValueTypeDouble:
		return v.Double()
	case pcommon.ValueTypeBool:
		return v.Bool()
	case pcommon.ValueTypeBytes:
		return bson.Binary{Subtype: 0x00, Data: v.Bytes().AsRaw()}
	case pcommon.ValueTypeMap:
		return mapToDoc(v.Map())
	case pcommon.ValueTypeSlice:
		s := v.Slice()
		arr := make(bson.A, 0, s.Len())
		for i := 0; i < s.Len(); i++ {
			arr = append(arr, valueToDoc(s.At(i)))
		}
		return arr
	default:
		return nil
	}
}

// mapToDoc converts a pcommon.Map to a bson.D document preserving insertion order.
func mapToDoc(m pcommon.Map) bson.D {
	doc := make(bson.D, 0, m.Len())
	m.Range(func(k string, v pcommon.Value) bool {
		doc = append(doc, bson.E{Key: k, Value: valueToDoc(v)})
		return true
	})
	return doc
}
