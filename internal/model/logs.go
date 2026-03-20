// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package model

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.opentelemetry.io/collector/pdata/plog"
)

// LogsToDocuments converts a plog.Logs batch into a slice of BSON documents
// ready for insertion into MongoDB.
func LogsToDocuments(ld plog.Logs) []bson.D {
	docs := make([]bson.D, 0, ld.LogRecordCount())

	rls := ld.ResourceLogs()
	for i := 0; i < rls.Len(); i++ {
		rl := rls.At(i)
		resourceDoc := resourceToDoc(rl.Resource())

		sls := rl.ScopeLogs()
		for j := 0; j < sls.Len(); j++ {
			sl := sls.At(j)
			scopeDoc := scopeToDoc(sl.Scope())

			lrs := sl.LogRecords()
			for k := 0; k < lrs.Len(); k++ {
				lr := lrs.At(k)

				traceID := ""
				if !lr.TraceID().IsEmpty() {
					traceID = lr.TraceID().String()
				}
				spanID := ""
				if !lr.SpanID().IsEmpty() {
					spanID = lr.SpanID().String()
				}

				doc := bson.D{
					{Key: "timestamp", Value: bson.NewDateTimeFromTime(lr.Timestamp().AsTime())},
					{Key: "observed_timestamp", Value: bson.NewDateTimeFromTime(lr.ObservedTimestamp().AsTime())},
					{Key: "severity_number", Value: int32(lr.SeverityNumber())},
					{Key: "severity_text", Value: lr.SeverityText()},
					{Key: "body", Value: valueToDoc(lr.Body())},
					{Key: "attributes", Value: mapToDoc(lr.Attributes())},
					{Key: "dropped_attributes_count", Value: int32(lr.DroppedAttributesCount())},
					{Key: "flags", Value: int32(lr.Flags())},
					{Key: "trace_id", Value: traceID},
					{Key: "span_id", Value: spanID},
					{Key: "resource", Value: resourceDoc},
					{Key: "scope", Value: scopeDoc},
				}

				docs = append(docs, doc)
			}
		}
	}

	return docs
}
