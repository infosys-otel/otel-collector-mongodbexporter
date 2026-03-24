// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

// dget returns the value for key in a bson.D, or nil if not present.
func dget(doc bson.D, key string) (any, bool) {
	for _, e := range doc {
		if e.Key == key {
			return e.Value, true
		}
	}
	return nil, false
}

func mustGet(t *testing.T, doc bson.D, key string) any {
	t.Helper()
	v, ok := dget(doc, key)
	require.True(t, ok, "key %q not found in %v", key, doc)
	return v
}

func hasKey(doc bson.D, key string) bool {
	_, ok := dget(doc, key)
	return ok
}

// ── valueToDoc ───────────────────────────────────────────────────────────────

func TestValueToDoc_String(t *testing.T) {
	v := pcommon.NewValueStr("hello")
	assert.Equal(t, "hello", valueToDoc(v))
}

func TestValueToDoc_Int(t *testing.T) {
	v := pcommon.NewValueInt(42)
	assert.Equal(t, int64(42), valueToDoc(v))
}

func TestValueToDoc_Double(t *testing.T) {
	v := pcommon.NewValueDouble(3.14)
	assert.InDelta(t, 3.14, valueToDoc(v), 1e-9)
}

func TestValueToDoc_Bool(t *testing.T) {
	v := pcommon.NewValueBool(true)
	assert.Equal(t, true, valueToDoc(v))
}

func TestValueToDoc_Bytes(t *testing.T) {
	v := pcommon.NewValueBytes()
	v.Bytes().FromRaw([]byte{1, 2, 3})
	result, ok := valueToDoc(v).(bson.Binary)
	require.True(t, ok)
	assert.Equal(t, []byte{1, 2, 3}, result.Data)
}

func TestValueToDoc_Map(t *testing.T) {
	v := pcommon.NewValueMap()
	v.Map().PutStr("k", "v")
	result, ok := valueToDoc(v).(bson.D)
	require.True(t, ok)
	assert.Len(t, result, 1)
	assert.Equal(t, "k", result[0].Key)
	assert.Equal(t, "v", result[0].Value)
}

func TestValueToDoc_Slice(t *testing.T) {
	v := pcommon.NewValueSlice()
	v.Slice().AppendEmpty().SetStr("a")
	v.Slice().AppendEmpty().SetInt(1)
	result, ok := valueToDoc(v).(bson.A)
	require.True(t, ok)
	assert.Len(t, result, 2)
	assert.Equal(t, "a", result[0])
	assert.Equal(t, int64(1), result[1])
}

func TestValueToDoc_Empty(t *testing.T) {
	v := pcommon.NewValueEmpty()
	assert.Nil(t, valueToDoc(v))
}

// ── mapToDoc ─────────────────────────────────────────────────────────────────

func TestMapToDoc_Empty(t *testing.T) {
	m := pcommon.NewMap()
	doc := mapToDoc(m)
	assert.Empty(t, doc)
}

func TestMapToDoc_WithEntries(t *testing.T) {
	m := pcommon.NewMap()
	m.PutStr("service.name", "svc")
	m.PutInt("count", 5)
	doc := mapToDoc(m)
	assert.Len(t, doc, 2)
}

// ── LogsToDocuments ──────────────────────────────────────────────────────────

func TestLogsToDocuments_Empty(t *testing.T) {
	docs := LogsToDocuments(plog.NewLogs())
	assert.Empty(t, docs)
}

func TestLogsToDocuments_Basic(t *testing.T) {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("service.name", "svc")

	sl := rl.ScopeLogs().AppendEmpty()
	sl.Scope().SetName("scope")

	lr := sl.LogRecords().AppendEmpty()
	lr.SetSeverityNumber(plog.SeverityNumberInfo)
	lr.SetSeverityText("INFO")
	lr.Body().SetStr("test message")
	lr.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	lr.Attributes().PutStr("key", "val")

	docs := LogsToDocuments(ld)
	require.Len(t, docs, 1)

	doc := docs[0]
	assert.Equal(t, "test message", mustGet(t, doc, "body"))
	assert.Equal(t, int32(plog.SeverityNumberInfo), mustGet(t, doc, "severity_number"))
	assert.Equal(t, "INFO", mustGet(t, doc, "severity_text"))
	// No trace/span IDs — should be empty strings.
	assert.Empty(t, mustGet(t, doc, "trace_id"))
	assert.Empty(t, mustGet(t, doc, "span_id"))
}

func TestLogsToDocuments_WithTraceContext(t *testing.T) {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	sl := rl.ScopeLogs().AppendEmpty()
	lr := sl.LogRecords().AppendEmpty()

	traceID := pcommon.TraceID([16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	spanID := pcommon.SpanID([8]byte{1, 2, 3, 4, 5, 6, 7, 8})
	lr.SetTraceID(traceID)
	lr.SetSpanID(spanID)

	docs := LogsToDocuments(ld)
	require.Len(t, docs, 1)

	assert.NotEmpty(t, mustGet(t, docs[0], "trace_id"))
	assert.NotEmpty(t, mustGet(t, docs[0], "span_id"))
}

func TestLogsToDocuments_MultipleRecords(t *testing.T) {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	sl := rl.ScopeLogs().AppendEmpty()
	for range 3 {
		lr := sl.LogRecords().AppendEmpty()
		lr.Body().SetStr("msg")
	}
	docs := LogsToDocuments(ld)
	assert.Len(t, docs, 3)
}

// ── TracesToDocuments ────────────────────────────────────────────────────────

func TestTracesToDocuments_Empty(t *testing.T) {
	docs := TracesToDocuments(ptrace.NewTraces())
	assert.Empty(t, docs)
}

func TestTracesToDocuments_RootSpan(t *testing.T) {
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	rs.Resource().Attributes().PutStr("service.name", "svc")

	ss := rs.ScopeSpans().AppendEmpty()
	ss.Scope().SetName("tracer")

	span := ss.Spans().AppendEmpty()
	span.SetName("op")
	span.SetKind(ptrace.SpanKindServer)
	span.SetStartTimestamp(pcommon.NewTimestampFromTime(time.Now().Add(-100 * time.Millisecond)))
	span.SetEndTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	span.Status().SetCode(ptrace.StatusCodeOk)
	span.Attributes().PutStr("http.method", "GET")

	docs := TracesToDocuments(td)
	require.Len(t, docs, 1)

	doc := docs[0]
	assert.Equal(t, "op", mustGet(t, doc, "name"))
	assert.Empty(t, mustGet(t, doc, "parent_span_id"), "root span has no parent")
	durationNs, ok := mustGet(t, doc, "duration_ns").(int64)
	require.True(t, ok)
	assert.Positive(t, durationNs)
}

func TestTracesToDocuments_ChildSpan(t *testing.T) {
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	ss := rs.ScopeSpans().AppendEmpty()

	parent := ss.Spans().AppendEmpty()
	parentSpanID := pcommon.SpanID([8]byte{0x11, 0x22, 0x33, 0x44, 1, 2, 3, 4})
	parent.SetSpanID(parentSpanID)
	parent.SetName("parent")
	parent.SetStartTimestamp(1000)
	parent.SetEndTimestamp(2000)

	child := ss.Spans().AppendEmpty()
	child.SetParentSpanID(parentSpanID)
	child.SetName("child")
	child.SetStartTimestamp(1100)
	child.SetEndTimestamp(1900)

	docs := TracesToDocuments(td)
	require.Len(t, docs, 2)

	// Find child doc.
	var childDoc bson.D
	for _, d := range docs {
		if mustGet(t, d, "name") == "child" {
			childDoc = d
		}
	}
	require.NotNil(t, childDoc)
	assert.NotEmpty(t, mustGet(t, childDoc, "parent_span_id"))
}

func TestTracesToDocuments_WithEventsAndLinks(t *testing.T) {
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	ss := rs.ScopeSpans().AppendEmpty()
	span := ss.Spans().AppendEmpty()
	span.SetName("op")
	span.SetStartTimestamp(1000)
	span.SetEndTimestamp(2000)

	// Add event.
	ev := span.Events().AppendEmpty()
	ev.SetName("exception")
	ev.SetTimestamp(1500)
	ev.Attributes().PutStr("exception.type", "RuntimeError")

	// Add link.
	link := span.Links().AppendEmpty()
	link.SetTraceID(pcommon.TraceID([16]byte{1}))
	linkSpanID := pcommon.SpanID([8]byte{0xAA})
	link.SetSpanID(linkSpanID)

	docs := TracesToDocuments(td)
	require.Len(t, docs, 1)

	eventsVal := mustGet(t, docs[0], "events")
	events, ok := eventsVal.(bson.A)
	require.True(t, ok)
	assert.Len(t, events, 1)

	linksVal := mustGet(t, docs[0], "links")
	links, ok := linksVal.(bson.A)
	require.True(t, ok)
	assert.Len(t, links, 1)
}

func TestTracesToDocuments_LinkSpanIDEmpty(t *testing.T) {
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	ss := rs.ScopeSpans().AppendEmpty()
	span := ss.Spans().AppendEmpty()
	span.SetStartTimestamp(1000)
	span.SetEndTimestamp(2000)

	// Link with empty span ID — should emit empty string.
	link := span.Links().AppendEmpty()
	link.SetTraceID(pcommon.TraceID([16]byte{2}))
	// SpanID left empty.

	docs := TracesToDocuments(td)
	require.Len(t, docs, 1)
	links := mustGet(t, docs[0], "links").(bson.A)
	require.Len(t, links, 1)
	linkDoc := links[0].(bson.D)
	assert.Empty(t, mustGet(t, linkDoc, "span_id"))
}

// ── MetricsToDocuments ───────────────────────────────────────────────────────

func TestMetricsToDocuments_Empty(t *testing.T) {
	result := MetricsToDocuments(pmetric.NewMetrics())
	for _, docs := range result {
		assert.Empty(t, docs)
	}
}

func TestMetricsToDocuments_Gauge_DoubleValue(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()

	m := sm.Metrics().AppendEmpty()
	m.SetName("cpu.usage")
	m.SetUnit("%")
	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetDoubleValue(42.5)
	dp.Attributes().PutStr("cpu", "0")

	result := MetricsToDocuments(md)
	gauges := result[MetricTypeGauge]
	require.Len(t, gauges, 1)

	doc := gauges[0]
	assert.Equal(t, "cpu.usage", mustGet(t, mustGet(t, doc, "meta").(bson.D), "metric_name"))
	assert.InDelta(t, 42.5, mustGet(t, doc, "value"), 1e-9)
}

func TestMetricsToDocuments_Gauge_IntValue(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	m := sm.Metrics().AppendEmpty()
	m.SetName("requests")
	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetIntValue(100)

	result := MetricsToDocuments(md)
	require.Len(t, result[MetricTypeGauge], 1)
	assert.Equal(t, int64(100), mustGet(t, result[MetricTypeGauge][0], "value"))
}

func TestMetricsToDocuments_Sum(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	m := sm.Metrics().AppendEmpty()
	m.SetName("http.requests")

	sum := m.SetEmptySum()
	sum.SetIsMonotonic(true)
	sum.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	dp := sum.DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetIntValue(1000)

	result := MetricsToDocuments(md)
	require.Len(t, result[MetricTypeSum], 1)
	doc := result[MetricTypeSum][0]
	assert.True(t, mustGet(t, doc, "is_monotonic").(bool))
}

func TestMetricsToDocuments_Histogram_WithOptionals(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	m := sm.Metrics().AppendEmpty()
	m.SetName("latency")

	hist := m.SetEmptyHistogram()
	hist.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	dp := hist.DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetCount(100)
	dp.SetSum(5000)
	dp.SetMin(1.0)
	dp.SetMax(100.0)
	dp.BucketCounts().FromRaw([]uint64{10, 40, 40, 10})
	dp.ExplicitBounds().FromRaw([]float64{10, 50, 90})

	result := MetricsToDocuments(md)
	require.Len(t, result[MetricTypeHistogram], 1)
	doc := result[MetricTypeHistogram][0]
	assert.True(t, hasKey(doc, "sum"))
	assert.True(t, hasKey(doc, "min"))
	assert.True(t, hasKey(doc, "max"))
	assert.True(t, hasKey(doc, "bucket_counts"))
	assert.True(t, hasKey(doc, "explicit_bounds"))
}

func TestMetricsToDocuments_Histogram_WithoutOptionals(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	m := sm.Metrics().AppendEmpty()
	m.SetName("latency")

	hist := m.SetEmptyHistogram()
	dp := hist.DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetCount(10)
	// No sum/min/max set.

	result := MetricsToDocuments(md)
	require.Len(t, result[MetricTypeHistogram], 1)
	doc := result[MetricTypeHistogram][0]
	assert.False(t, hasKey(doc, "sum"))
	assert.False(t, hasKey(doc, "min"))
	assert.False(t, hasKey(doc, "max"))
}

func TestMetricsToDocuments_ExpHistogram_WithOptionals(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	m := sm.Metrics().AppendEmpty()
	m.SetName("latency_exp")

	expHist := m.SetEmptyExponentialHistogram()
	expHist.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	dp := expHist.DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetCount(50)
	dp.SetSum(1000)
	dp.SetMin(0.5)
	dp.SetMax(200.0)
	dp.SetScale(1)
	dp.SetZeroCount(2)
	dp.Positive().SetOffset(0)
	dp.Positive().BucketCounts().FromRaw([]uint64{5, 10, 15})
	dp.Negative().SetOffset(0)
	dp.Negative().BucketCounts().FromRaw([]uint64{3, 7})

	result := MetricsToDocuments(md)
	require.Len(t, result[MetricTypeExpHistogram], 1)
	doc := result[MetricTypeExpHistogram][0]
	assert.True(t, hasKey(doc, "sum"))
	assert.True(t, hasKey(doc, "min"))
	assert.True(t, hasKey(doc, "max"))
	assert.True(t, hasKey(doc, "positive"))
	assert.True(t, hasKey(doc, "negative"))
}

func TestMetricsToDocuments_ExpHistogram_WithoutOptionals(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	m := sm.Metrics().AppendEmpty()
	m.SetName("exp_hist")

	expHist := m.SetEmptyExponentialHistogram()
	dp := expHist.DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetCount(10)
	// No sum/min/max.

	result := MetricsToDocuments(md)
	require.Len(t, result[MetricTypeExpHistogram], 1)
	doc := result[MetricTypeExpHistogram][0]
	assert.False(t, hasKey(doc, "sum"))
	assert.False(t, hasKey(doc, "min"))
	assert.False(t, hasKey(doc, "max"))
}

func TestMetricsToDocuments_Summary(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	m := sm.Metrics().AppendEmpty()
	m.SetName("request.duration")

	smry := m.SetEmptySummary()
	dp := smry.DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetCount(200)
	dp.SetSum(8000)
	qv := dp.QuantileValues().AppendEmpty()
	qv.SetQuantile(0.99)
	qv.SetValue(42.0)

	result := MetricsToDocuments(md)
	require.Len(t, result[MetricTypeSummary], 1)
	doc := result[MetricTypeSummary][0]
	qvs, ok := mustGet(t, doc, "quantile_values").(bson.A)
	require.True(t, ok)
	assert.Len(t, qvs, 1)
}

func TestMetricsToDocuments_WithExemplars(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	m := sm.Metrics().AppendEmpty()
	m.SetName("metric_with_exemplars")

	// Gauge with double exemplar.
	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetDoubleValue(1.0)
	ex := dp.Exemplars().AppendEmpty()
	ex.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	ex.SetDoubleValue(1.0)
	ex.SetTraceID(pcommon.TraceID([16]byte{1}))
	ex.SetSpanID(pcommon.SpanID([8]byte{1}))

	result := MetricsToDocuments(md)
	require.Len(t, result[MetricTypeGauge], 1)
	exemplars, ok := mustGet(t, result[MetricTypeGauge][0], "exemplars").(bson.A)
	require.True(t, ok)
	assert.Len(t, exemplars, 1)
}

func TestMetricsToDocuments_Exemplar_IntValue(t *testing.T) {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	m := sm.Metrics().AppendEmpty()
	m.SetName("m")

	dp := m.SetEmptyGauge().DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetIntValue(5)
	ex := dp.Exemplars().AppendEmpty()
	ex.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	ex.SetIntValue(5)
	// Empty trace/span IDs → empty strings.

	result := MetricsToDocuments(md)
	require.Len(t, result[MetricTypeGauge], 1)
	exemplars := mustGet(t, result[MetricTypeGauge][0], "exemplars").(bson.A)
	require.Len(t, exemplars, 1)
	exDoc := exemplars[0].(bson.D)
	assert.Empty(t, mustGet(t, exDoc, "trace_id"))
	assert.Empty(t, mustGet(t, exDoc, "span_id"))
}
