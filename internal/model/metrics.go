// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package model

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

// MetricType identifies the OTel metric type for collection routing.
type MetricType string

const (
	MetricTypeGauge        MetricType = "gauge"
	MetricTypeSum          MetricType = "sum"
	MetricTypeHistogram    MetricType = "histogram"
	MetricTypeExpHistogram MetricType = "exp_histogram"
	MetricTypeSummary      MetricType = "summary"
)

// MetricsToDocuments converts a pmetric.Metrics batch into a map of BSON document
// slices keyed by MetricType, ready for insertion into their respective collections.
func MetricsToDocuments(md pmetric.Metrics) map[MetricType][]bson.D {
	result := map[MetricType][]bson.D{
		MetricTypeGauge:        {},
		MetricTypeSum:          {},
		MetricTypeHistogram:    {},
		MetricTypeExpHistogram: {},
		MetricTypeSummary:      {},
	}

	rms := md.ResourceMetrics()
	for i := 0; i < rms.Len(); i++ {
		rm := rms.At(i)
		resource := rm.Resource()

		sms := rm.ScopeMetrics()
		for j := 0; j < sms.Len(); j++ {
			sm := sms.At(j)
			scope := sm.Scope()

			metrics := sm.Metrics()
			for k := 0; k < metrics.Len(); k++ {
				m := metrics.At(k)

				switch m.Type() {
				case pmetric.MetricTypeGauge:
					dps := m.Gauge().DataPoints()
					for l := 0; l < dps.Len(); l++ {
						result[MetricTypeGauge] = append(result[MetricTypeGauge],
							gaugeDoc(m, dps.At(l), resource, scope))
					}
				case pmetric.MetricTypeSum:
					sum := m.Sum()
					dps := sum.DataPoints()
					for l := 0; l < dps.Len(); l++ {
						result[MetricTypeSum] = append(result[MetricTypeSum],
							sumDoc(m, sum, dps.At(l), resource, scope))
					}
				case pmetric.MetricTypeHistogram:
					hist := m.Histogram()
					dps := hist.DataPoints()
					for l := 0; l < dps.Len(); l++ {
						result[MetricTypeHistogram] = append(result[MetricTypeHistogram],
							histogramDoc(m, hist, dps.At(l), resource, scope))
					}
				case pmetric.MetricTypeExponentialHistogram:
					expHist := m.ExponentialHistogram()
					dps := expHist.DataPoints()
					for l := 0; l < dps.Len(); l++ {
						result[MetricTypeExpHistogram] = append(result[MetricTypeExpHistogram],
							expHistogramDoc(m, expHist, dps.At(l), resource, scope))
					}
				case pmetric.MetricTypeSummary:
					smry := m.Summary()
					dps := smry.DataPoints()
					for l := 0; l < dps.Len(); l++ {
						result[MetricTypeSummary] = append(result[MetricTypeSummary],
							summaryDoc(m, dps.At(l), resource, scope))
					}
				}
			}
		}
	}

	return result
}

// metaDoc builds the meta sub-document for a time-series metric document.
func metaDoc(
	metricName, metricUnit string,
	resource pcommon.Resource,
	scope pcommon.InstrumentationScope,
	dpAttrs any,
) bson.D {
	return bson.D{
		{Key: "metric_name", Value: metricName},
		{Key: "metric_unit", Value: metricUnit},
		{Key: "resource", Value: mapToDoc(resource.Attributes())},
		{Key: "scope_name", Value: scope.Name()},
		{Key: "scope_version", Value: scope.Version()},
		{Key: "attributes", Value: dpAttrs},
	}
}

func gaugeDoc(
	m pmetric.Metric,
	dp pmetric.NumberDataPoint,
	resource pcommon.Resource,
	scope pcommon.InstrumentationScope,
) bson.D {
	var value any
	switch dp.ValueType() {
	case pmetric.NumberDataPointValueTypeInt:
		value = dp.IntValue()
	case pmetric.NumberDataPointValueTypeDouble:
		value = dp.DoubleValue()
	}

	return bson.D{
		{Key: "timestamp", Value: bson.NewDateTimeFromTime(dp.Timestamp().AsTime())},
		{Key: "meta", Value: metaDoc(m.Name(), m.Unit(), resource, scope, mapToDoc(dp.Attributes()))},
		{Key: "metric_description", Value: m.Description()},
		{Key: "value", Value: value},
		{Key: "flags", Value: int32(dp.Flags())},
		{Key: "exemplars", Value: exemplarsToDoc(dp.Exemplars())},
	}
}

func sumDoc(
	m pmetric.Metric,
	sum pmetric.Sum,
	dp pmetric.NumberDataPoint,
	resource pcommon.Resource,
	scope pcommon.InstrumentationScope,
) bson.D {
	var value any
	switch dp.ValueType() {
	case pmetric.NumberDataPointValueTypeInt:
		value = dp.IntValue()
	case pmetric.NumberDataPointValueTypeDouble:
		value = dp.DoubleValue()
	}

	return bson.D{
		{Key: "timestamp", Value: bson.NewDateTimeFromTime(dp.Timestamp().AsTime())},
		{Key: "meta", Value: metaDoc(m.Name(), m.Unit(), resource, scope, mapToDoc(dp.Attributes()))},
		{Key: "metric_description", Value: m.Description()},
		{Key: "start_timestamp", Value: bson.NewDateTimeFromTime(dp.StartTimestamp().AsTime())},
		{Key: "value", Value: value},
		{Key: "is_monotonic", Value: sum.IsMonotonic()},
		{Key: "aggregation_temporality", Value: int32(sum.AggregationTemporality())},
		{Key: "flags", Value: int32(dp.Flags())},
		{Key: "exemplars", Value: exemplarsToDoc(dp.Exemplars())},
	}
}

func histogramDoc(
	m pmetric.Metric,
	hist pmetric.Histogram,
	dp pmetric.HistogramDataPoint,
	resource pcommon.Resource,
	scope pcommon.InstrumentationScope,
) bson.D {
	doc := bson.D{
		{Key: "timestamp", Value: bson.NewDateTimeFromTime(dp.Timestamp().AsTime())},
		{Key: "meta", Value: metaDoc(m.Name(), m.Unit(), resource, scope, mapToDoc(dp.Attributes()))},
		{Key: "metric_description", Value: m.Description()},
		{Key: "start_timestamp", Value: bson.NewDateTimeFromTime(dp.StartTimestamp().AsTime())},
		{Key: "aggregation_temporality", Value: int32(hist.AggregationTemporality())},
		{Key: "count", Value: dp.Count()},
	}
	if dp.HasSum() {
		doc = append(doc, bson.E{Key: "sum", Value: dp.Sum()})
	}
	if dp.HasMin() {
		doc = append(doc, bson.E{Key: "min", Value: dp.Min()})
	}
	if dp.HasMax() {
		doc = append(doc, bson.E{Key: "max", Value: dp.Max()})
	}

	// bucket_counts
	bucketCounts := make(bson.A, dp.BucketCounts().Len())
	for i := 0; i < dp.BucketCounts().Len(); i++ {
		bucketCounts[i] = dp.BucketCounts().At(i)
	}
	doc = append(doc, bson.E{Key: "bucket_counts", Value: bucketCounts})

	// explicit_bounds
	explicitBounds := make(bson.A, dp.ExplicitBounds().Len())
	for i := 0; i < dp.ExplicitBounds().Len(); i++ {
		explicitBounds[i] = dp.ExplicitBounds().At(i)
	}
	doc = append(doc,
		bson.E{Key: "explicit_bounds", Value: explicitBounds},
		bson.E{Key: "flags", Value: int32(dp.Flags())},
		bson.E{Key: "exemplars", Value: exemplarsToDoc(dp.Exemplars())},
	)
	return doc
}

func expHistogramDoc(
	m pmetric.Metric,
	expHist pmetric.ExponentialHistogram,
	dp pmetric.ExponentialHistogramDataPoint,
	resource pcommon.Resource,
	scope pcommon.InstrumentationScope,
) bson.D {
	doc := bson.D{
		{Key: "timestamp", Value: bson.NewDateTimeFromTime(dp.Timestamp().AsTime())},
		{Key: "meta", Value: metaDoc(m.Name(), m.Unit(), resource, scope, mapToDoc(dp.Attributes()))},
		{Key: "metric_description", Value: m.Description()},
		{Key: "start_timestamp", Value: bson.NewDateTimeFromTime(dp.StartTimestamp().AsTime())},
		{Key: "aggregation_temporality", Value: int32(expHist.AggregationTemporality())},
		{Key: "count", Value: dp.Count()},
	}
	if dp.HasSum() {
		doc = append(doc, bson.E{Key: "sum", Value: dp.Sum()})
	}
	if dp.HasMin() {
		doc = append(doc, bson.E{Key: "min", Value: dp.Min()})
	}
	if dp.HasMax() {
		doc = append(doc, bson.E{Key: "max", Value: dp.Max()})
	}

	doc = append(doc,
		bson.E{Key: "scale", Value: dp.Scale()},
		bson.E{Key: "zero_count", Value: dp.ZeroCount()},
		bson.E{Key: "zero_threshold", Value: dp.ZeroThreshold()},
	)

	// positive buckets
	posBuckets := make(bson.A, dp.Positive().BucketCounts().Len())
	for i := 0; i < dp.Positive().BucketCounts().Len(); i++ {
		posBuckets[i] = dp.Positive().BucketCounts().At(i)
	}
	doc = append(doc, bson.E{Key: "positive", Value: bson.D{
		{Key: "offset", Value: dp.Positive().Offset()},
		{Key: "bucket_counts", Value: posBuckets},
	}})

	// negative buckets
	negBuckets := make(bson.A, dp.Negative().BucketCounts().Len())
	for i := 0; i < dp.Negative().BucketCounts().Len(); i++ {
		negBuckets[i] = dp.Negative().BucketCounts().At(i)
	}
	doc = append(doc,
		bson.E{Key: "negative", Value: bson.D{
			{Key: "offset", Value: dp.Negative().Offset()},
			{Key: "bucket_counts", Value: negBuckets},
		}},
		bson.E{Key: "flags", Value: int32(dp.Flags())},
		bson.E{Key: "exemplars", Value: exemplarsToDoc(dp.Exemplars())},
	)
	return doc
}

func summaryDoc(
	m pmetric.Metric,
	dp pmetric.SummaryDataPoint,
	resource pcommon.Resource,
	scope pcommon.InstrumentationScope,
) bson.D {
	quantileValues := make(bson.A, dp.QuantileValues().Len())
	for i := 0; i < dp.QuantileValues().Len(); i++ {
		qv := dp.QuantileValues().At(i)
		quantileValues[i] = bson.D{
			{Key: "quantile", Value: qv.Quantile()},
			{Key: "value", Value: qv.Value()},
		}
	}

	return bson.D{
		{Key: "timestamp", Value: bson.NewDateTimeFromTime(dp.Timestamp().AsTime())},
		{Key: "meta", Value: metaDoc(m.Name(), m.Unit(), resource, scope, mapToDoc(dp.Attributes()))},
		{Key: "metric_description", Value: m.Description()},
		{Key: "start_timestamp", Value: bson.NewDateTimeFromTime(dp.StartTimestamp().AsTime())},
		{Key: "count", Value: dp.Count()},
		{Key: "sum", Value: dp.Sum()},
		{Key: "quantile_values", Value: quantileValues},
		{Key: "flags", Value: int32(dp.Flags())},
	}
}

// exemplarsToDoc converts an ExemplarSlice to a bson.A.
func exemplarsToDoc(exemplars pmetric.ExemplarSlice) bson.A {
	arr := make(bson.A, 0, exemplars.Len())
	for i := 0; i < exemplars.Len(); i++ {
		e := exemplars.At(i)

		var value any
		switch e.ValueType() {
		case pmetric.ExemplarValueTypeInt:
			value = e.IntValue()
		case pmetric.ExemplarValueTypeDouble:
			value = e.DoubleValue()
		}

		traceID := ""
		if !e.TraceID().IsEmpty() {
			traceID = e.TraceID().String()
		}
		spanID := ""
		if !e.SpanID().IsEmpty() {
			spanID = e.SpanID().String()
		}

		arr = append(arr, bson.D{
			{Key: "timestamp", Value: bson.NewDateTimeFromTime(e.Timestamp().AsTime())},
			{Key: "value", Value: value},
			{Key: "filtered_attributes", Value: mapToDoc(e.FilteredAttributes())},
			{Key: "trace_id", Value: traceID},
			{Key: "span_id", Value: spanID},
		})
	}
	return arr
}
