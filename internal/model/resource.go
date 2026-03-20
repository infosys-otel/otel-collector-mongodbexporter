// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package model

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.opentelemetry.io/collector/pdata/pcommon"
)

// resourceToDoc converts a pcommon.Resource to a bson.D document.
func resourceToDoc(r pcommon.Resource) bson.D {
	return bson.D{
		{Key: "schema_url", Value: ""},
		{Key: "attributes", Value: mapToDoc(r.Attributes())},
		{Key: "dropped_attributes_count", Value: int32(r.DroppedAttributesCount())},
	}
}

// scopeToDoc converts a pcommon.InstrumentationScope to a bson.D document.
func scopeToDoc(s pcommon.InstrumentationScope) bson.D {
	return bson.D{
		{Key: "name", Value: s.Name()},
		{Key: "version", Value: s.Version()},
		{Key: "schema_url", Value: ""},
		{Key: "attributes", Value: mapToDoc(s.Attributes())},
		{Key: "dropped_attributes_count", Value: int32(s.DroppedAttributesCount())},
	}
}
