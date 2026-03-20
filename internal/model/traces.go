// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package model

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

// TracesToDocuments converts a ptrace.Traces batch into a slice of BSON documents
// ready for insertion into MongoDB.
func TracesToDocuments(td ptrace.Traces) []bson.D {
	docs := make([]bson.D, 0, td.SpanCount())

	rss := td.ResourceSpans()
	for i := 0; i < rss.Len(); i++ {
		rs := rss.At(i)
		resourceDoc := resourceToDoc(rs.Resource())

		sss := rs.ScopeSpans()
		for j := 0; j < sss.Len(); j++ {
			ss := sss.At(j)
			scopeDoc := scopeToDoc(ss.Scope())

			spans := ss.Spans()
			for k := 0; k < spans.Len(); k++ {
				span := spans.At(k)

				parentSpanID := ""
				if !span.ParentSpanID().IsEmpty() {
					parentSpanID = span.ParentSpanID().String()
				}

				durationNs := int64(span.EndTimestamp() - span.StartTimestamp())

				doc := bson.D{
					{Key: "trace_id", Value: span.TraceID().String()},
					{Key: "span_id", Value: span.SpanID().String()},
					{Key: "parent_span_id", Value: parentSpanID},
					{Key: "trace_state", Value: span.TraceState().AsRaw()},
					{Key: "flags", Value: int32(span.Flags())},
					{Key: "name", Value: span.Name()},
					{Key: "kind", Value: int32(span.Kind())},
					{Key: "start_time", Value: bson.NewDateTimeFromTime(span.StartTimestamp().AsTime())},
					{Key: "end_time", Value: bson.NewDateTimeFromTime(span.EndTimestamp().AsTime())},
					{Key: "duration_ns", Value: durationNs},
					{Key: "status", Value: bson.D{
						{Key: "code", Value: int32(span.Status().Code())},
						{Key: "message", Value: span.Status().Message()},
					}},
					{Key: "attributes", Value: mapToDoc(span.Attributes())},
					{Key: "dropped_attributes_count", Value: int32(span.DroppedAttributesCount())},
					{Key: "events", Value: eventsToDoc(span.Events())},
					{Key: "dropped_events_count", Value: int32(span.DroppedEventsCount())},
					{Key: "links", Value: linksToDoc(span.Links())},
					{Key: "dropped_links_count", Value: int32(span.DroppedLinksCount())},
					{Key: "resource", Value: resourceDoc},
					{Key: "scope", Value: scopeDoc},
				}

				docs = append(docs, doc)
			}
		}
	}

	return docs
}

// eventsToDoc converts a SpanEventSlice to a bson.A.
func eventsToDoc(events ptrace.SpanEventSlice) bson.A {
	arr := make(bson.A, 0, events.Len())
	for i := 0; i < events.Len(); i++ {
		e := events.At(i)
		arr = append(arr, bson.D{
			{Key: "timestamp", Value: bson.NewDateTimeFromTime(e.Timestamp().AsTime())},
			{Key: "name", Value: e.Name()},
			{Key: "attributes", Value: mapToDoc(e.Attributes())},
			{Key: "dropped_attributes_count", Value: int32(e.DroppedAttributesCount())},
		})
	}
	return arr
}

// linksToDoc converts a SpanLinkSlice to a bson.A.
func linksToDoc(links ptrace.SpanLinkSlice) bson.A {
	arr := make(bson.A, 0, links.Len())
	for i := 0; i < links.Len(); i++ {
		l := links.At(i)
		spanID := ""
		if !l.SpanID().IsEmpty() {
			spanID = l.SpanID().String()
		}
		arr = append(arr, bson.D{
			{Key: "trace_id", Value: l.TraceID().String()},
			{Key: "span_id", Value: spanID},
			{Key: "trace_state", Value: l.TraceState().AsRaw()},
			{Key: "attributes", Value: mapToDoc(l.Attributes())},
			{Key: "dropped_attributes_count", Value: int32(l.DroppedAttributesCount())},
			{Key: "flags", Value: int32(l.Flags())},
		})
	}
	return arr
}
