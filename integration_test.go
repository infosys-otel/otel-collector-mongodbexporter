// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

//go:build integration

package mongodbexporter

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"

	"github.com/infosys-otel/otel-collector-mongodbexporter/internal/metadata"
)

// mongoURI returns the MongoDB connection URI from the MONGODB_URI environment variable.
// Falls back to a local default for convenience during development.
func mongoURI() string {
	if uri := os.Getenv("MONGODB_URI"); uri != "" {
		return uri
	}
	return "mongodb://localhost:27017"
}

// integrationDB is an isolated database used only by these tests.
const integrationDB = "otel_integration_test"

// integrationConfig builds a Config pointing at the test MongoDB instance.
func integrationConfig() *Config {
	cfg := createDefaultConfig()
	cfg.Endpoint = mongoURI()
	cfg.Database = integrationDB
	cfg.Indexes.CreateOnStart = true
	return cfg
}

// directClient returns a raw mongo.Client connected to the integration instance,
// used to query/drop data independently of the exporter under test.
func directClient(t *testing.T) *mongo.Client {
	t.Helper()
	client, err := mongo.Connect(options.Client().ApplyURI(mongoURI()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Disconnect(t.Context()) })
	return client
}

// startExporter creates, starts, and returns a mongodbExporter.
// The caller must call shutdown().
func startExporter(t *testing.T, cfg *Config) *mongodbExporter {
	t.Helper()
	set := exportertest.NewNopSettings(metadata.Type)
	exp := newMongoDBExporter(cfg, set)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	require.NoError(t, exp.start(ctx, componenttest.NewNopHost()))
	return exp
}

// ────────────────────────────────────────────────────────────────────────────
// Logs
// ────────────────────────────────────────────────────────────────────────────

// makeLogs constructs a synthetic plog.Logs with two log records.
func makeLogs() plog.Logs {
	ld := plog.NewLogs()
	rl := ld.ResourceLogs().AppendEmpty()
	rl.Resource().Attributes().PutStr("service.name", "integration-test-svc")
	rl.Resource().Attributes().PutStr("host.name", "test-host")

	sl := rl.ScopeLogs().AppendEmpty()
	sl.Scope().SetName("integration-test-scope")
	sl.Scope().SetVersion("v1.0.0")

	// Record 1 — INFO
	lr1 := sl.LogRecords().AppendEmpty()
	lr1.SetTimestamp(pcommon.NewTimestampFromTime(time.Now().UTC()))
	lr1.SetObservedTimestamp(pcommon.NewTimestampFromTime(time.Now().UTC()))
	lr1.SetSeverityNumber(plog.SeverityNumberInfo)
	lr1.SetSeverityText("INFO")
	lr1.Body().SetStr("hello from integration test")
	lr1.Attributes().PutStr("http.method", "GET")
	lr1.Attributes().PutStr("http.url", "/api/v1/health")
	lr1.Attributes().PutInt("http.status_code", 200)

	// Record 2 — ERROR with trace context
	lr2 := sl.LogRecords().AppendEmpty()
	lr2.SetTimestamp(pcommon.NewTimestampFromTime(time.Now().UTC()))
	lr2.SetObservedTimestamp(pcommon.NewTimestampFromTime(time.Now().UTC()))
	lr2.SetSeverityNumber(plog.SeverityNumberError)
	lr2.SetSeverityText("ERROR")
	lr2.Body().SetStr("something went wrong")
	lr2.Attributes().PutStr("error.type", "RuntimeException")
	traceID := pcommon.TraceID([16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	spanID := pcommon.SpanID([8]byte{1, 2, 3, 4, 5, 6, 7, 8})
	lr2.SetTraceID(traceID)
	lr2.SetSpanID(spanID)

	return ld
}

func TestIntegration_Logs(t *testing.T) {
	cfg := integrationConfig()
	client := directClient(t)

	exp := startExporter(t, cfg)
	defer func() {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_ = exp.shutdown(ctx)
	}()

	le := &logsExporter{exp: exp}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	require.NoError(t, le.pushLogsData(ctx, makeLogs()))

	// ── Verify ───────────────────────────────────────────────────────────────
	coll := client.Database(integrationDB).Collection(cfg.Collections.Logs)
	count, err := coll.CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 2, count, "expected 2 log documents")

	// Check INFO record content.
	var infoDoc bson.D
	err = coll.FindOne(ctx, bson.D{{Key: "severity_number", Value: int32(plog.SeverityNumberInfo)}}).Decode(&infoDoc)
	require.NoError(t, err)
	assert.Equal(t, "hello from integration test", mustDget(t, infoDoc, "body"))
	assert.Equal(t, int32(plog.SeverityNumberInfo), mustDget(t, infoDoc, "severity_number"))

	resource := mustD(t, mustDget(t, infoDoc, "resource"), "resource")
	attrs := mustD(t, mustDget(t, resource, "attributes"), "resource.attributes")
	svcName, _ := dget(attrs, "service.name")
	assert.Equal(t, "integration-test-svc", svcName)

	// Check ERROR record has trace_id.
	var errDoc bson.D
	err = coll.FindOne(ctx, bson.D{{Key: "severity_number", Value: int32(plog.SeverityNumberError)}}).Decode(&errDoc)
	require.NoError(t, err)
	assert.Equal(t, "something went wrong", mustDget(t, errDoc, "body"))
	traceIDVal, _ := dget(errDoc, "trace_id")
	assert.NotEmpty(t, traceIDVal)

	t.Logf("✓ Logs: inserted 2 documents into %s.%s", integrationDB, cfg.Collections.Logs)
	printDocs(ctx, t, coll, 5)
}

// ────────────────────────────────────────────────────────────────────────────
// Traces
// ────────────────────────────────────────────────────────────────────────────

// makeTraces constructs a synthetic ptrace.Traces with a root span and a child span.
func makeTraces() ptrace.Traces {
	td := ptrace.NewTraces()
	rs := td.ResourceSpans().AppendEmpty()
	rs.Resource().Attributes().PutStr("service.name", "integration-test-svc")
	rs.Resource().Attributes().PutStr("deployment.environment", "integration")

	ss := rs.ScopeSpans().AppendEmpty()
	ss.Scope().SetName("integration-tracer")
	ss.Scope().SetVersion("v1.0.0")

	now := time.Now().UTC()

	// Root span
	root := ss.Spans().AppendEmpty()
	traceID := pcommon.TraceID([16]byte{0xAA, 0xBB, 0xCC, 0xDD, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	rootSpanID := pcommon.SpanID([8]byte{0x11, 0x22, 0x33, 0x44, 1, 2, 3, 4})
	root.SetTraceID(traceID)
	root.SetSpanID(rootSpanID)
	root.SetName("HTTP GET /api/v1/orders")
	root.SetKind(ptrace.SpanKindServer)
	root.SetStartTimestamp(pcommon.NewTimestampFromTime(now.Add(-100 * time.Millisecond)))
	root.SetEndTimestamp(pcommon.NewTimestampFromTime(now))
	root.Attributes().PutStr("http.method", "GET")
	root.Attributes().PutStr("http.route", "/api/v1/orders")
	root.Attributes().PutInt("http.status_code", 200)
	root.Status().SetCode(ptrace.StatusCodeOk)

	// Child span (DB call)
	child := ss.Spans().AppendEmpty()
	childSpanID := pcommon.SpanID([8]byte{0x55, 0x66, 0x77, 0x88, 1, 2, 3, 4})
	child.SetTraceID(traceID)
	child.SetSpanID(childSpanID)
	child.SetParentSpanID(rootSpanID)
	child.SetName("db.query")
	child.SetKind(ptrace.SpanKindClient)
	child.SetStartTimestamp(pcommon.NewTimestampFromTime(now.Add(-80 * time.Millisecond)))
	child.SetEndTimestamp(pcommon.NewTimestampFromTime(now.Add(-10 * time.Millisecond)))
	child.Attributes().PutStr("db.system", "mongodb")
	child.Attributes().PutStr("db.statement", "find orders")
	child.Status().SetCode(ptrace.StatusCodeOk)

	return td
}

func TestIntegration_Traces(t *testing.T) {
	cfg := integrationConfig()
	client := directClient(t)

	exp := startExporter(t, cfg)
	defer func() {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_ = exp.shutdown(ctx)
	}()

	te := &tracesExporter{exp: exp}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	require.NoError(t, te.pushTracesData(ctx, makeTraces()))

	// ── Verify ───────────────────────────────────────────────────────────────
	coll := client.Database(integrationDB).Collection(cfg.Collections.Traces)
	count, err := coll.CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 2, count, "expected 2 span documents")

	// Check root span.
	var rootDoc bson.D
	err = coll.FindOne(ctx, bson.D{{Key: "name", Value: "HTTP GET /api/v1/orders"}}).Decode(&rootDoc)
	require.NoError(t, err)
	assert.Equal(t, "HTTP GET /api/v1/orders", mustDget(t, rootDoc, "name"))
	assert.Empty(t, mustDget(t, rootDoc, "parent_span_id"), "root span must have empty parent_span_id")
	durationVal, hasDuration := dget(rootDoc, "duration_ns")
	assert.True(t, hasDuration && durationVal != nil, "duration_ns must be present")

	status := mustD(t, mustDget(t, rootDoc, "status"), "status")
	assert.Equal(t, int32(ptrace.StatusCodeOk), mustDget(t, status, "code"))

	// Check child span.
	var childDoc bson.D
	err = coll.FindOne(ctx, bson.D{{Key: "name", Value: "db.query"}}).Decode(&childDoc)
	require.NoError(t, err)
	parentID, _ := dget(childDoc, "parent_span_id")
	assert.NotEmpty(t, parentID)

	t.Logf("✓ Traces: inserted 2 documents into %s.%s", integrationDB, cfg.Collections.Traces)
	printDocs(ctx, t, coll, 5)
}

// ────────────────────────────────────────────────────────────────────────────
// Metrics
// ────────────────────────────────────────────────────────────────────────────

// makeMetrics constructs a synthetic pmetric.Metrics with gauge, sum, and histogram.
func makeMetrics() pmetric.Metrics {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	rm.Resource().Attributes().PutStr("service.name", "integration-test-svc")
	rm.Resource().Attributes().PutStr("host.name", "test-host")

	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName("integration-meter")
	sm.Scope().SetVersion("v1.0.0")

	now := pcommon.NewTimestampFromTime(time.Now().UTC())

	// Gauge: system.cpu.usage
	gauge := sm.Metrics().AppendEmpty()
	gauge.SetName("system.cpu.usage")
	gauge.SetUnit("%")
	gauge.SetDescription("CPU usage percentage")
	gdp := gauge.SetEmptyGauge().DataPoints().AppendEmpty()
	gdp.SetTimestamp(now)
	gdp.SetDoubleValue(42.7)
	gdp.Attributes().PutStr("cpu", "0")
	gdp.Attributes().PutStr("state", "user")

	// Sum (monotonic counter): http.server.requests
	sum := sm.Metrics().AppendEmpty()
	sum.SetName("http.server.requests")
	sum.SetUnit("{request}")
	sum.SetDescription("Total HTTP requests served")
	s := sum.SetEmptySum()
	s.SetIsMonotonic(true)
	s.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	sdp := s.DataPoints().AppendEmpty()
	sdp.SetStartTimestamp(pcommon.NewTimestampFromTime(time.Now().UTC().Add(-time.Minute)))
	sdp.SetTimestamp(now)
	sdp.SetIntValue(1234)
	sdp.Attributes().PutStr("http.method", "GET")
	sdp.Attributes().PutStr("http.status_code", "200")

	// Histogram: http.server.duration
	hist := sm.Metrics().AppendEmpty()
	hist.SetName("http.server.duration")
	hist.SetUnit("ms")
	hist.SetDescription("HTTP request duration")
	h := hist.SetEmptyHistogram()
	h.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	hdp := h.DataPoints().AppendEmpty()
	hdp.SetStartTimestamp(pcommon.NewTimestampFromTime(time.Now().UTC().Add(-time.Minute)))
	hdp.SetTimestamp(now)
	hdp.SetCount(100)
	hdp.SetSum(5000)
	hdp.BucketCounts().FromRaw([]uint64{10, 20, 40, 20, 10})
	hdp.ExplicitBounds().FromRaw([]float64{10, 25, 50, 100})
	hdp.Attributes().PutStr("http.method", "GET")

	return md
}

func TestIntegration_Metrics(t *testing.T) {
	cfg := integrationConfig()
	client := directClient(t)

	exp := startExporter(t, cfg)
	defer func() {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_ = exp.shutdown(ctx)
	}()

	me := &metricsExporter{exp: exp}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	require.NoError(t, me.pushMetricsData(ctx, makeMetrics()))

	// ── Verify gauge ─────────────────────────────────────────────────────────
	gaugeColl := client.Database(integrationDB).Collection(cfg.Collections.Metrics.Gauge)
	gaugeCount, err := gaugeColl.CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, gaugeCount, "expected 1 gauge document")

	var gaugeDoc bson.D
	require.NoError(t, gaugeColl.FindOne(ctx, bson.D{}).Decode(&gaugeDoc))
	meta := mustD(t, mustDget(t, gaugeDoc, "meta"), "meta")
	assert.Equal(t, "system.cpu.usage", mustDget(t, meta, "metric_name"))
	assert.Equal(t, "%", mustDget(t, meta, "metric_unit"))
	assert.InDelta(t, 42.7, mustDget(t, gaugeDoc, "value"), 0.001)

	t.Logf("✓ Gauge: inserted 1 document into %s.%s", integrationDB, cfg.Collections.Metrics.Gauge)
	printDocs(ctx, t, gaugeColl, 3)

	// ── Verify sum ───────────────────────────────────────────────────────────
	sumColl := client.Database(integrationDB).Collection(cfg.Collections.Metrics.Sum)
	sumCount, err := sumColl.CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, sumCount, "expected 1 sum document")

	var sumDoc bson.D
	require.NoError(t, sumColl.FindOne(ctx, bson.D{}).Decode(&sumDoc))
	sumMeta := mustD(t, mustDget(t, sumDoc, "meta"), "meta")
	assert.Equal(t, "http.server.requests", mustDget(t, sumMeta, "metric_name"))
	assert.EqualValues(t, int64(1234), mustDget(t, sumDoc, "value"))

	t.Logf("✓ Sum: inserted 1 document into %s.%s", integrationDB, cfg.Collections.Metrics.Sum)
	printDocs(ctx, t, sumColl, 3)

	// ── Verify histogram ─────────────────────────────────────────────────────
	histColl := client.Database(integrationDB).Collection(cfg.Collections.Metrics.Histogram)
	histCount, err := histColl.CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, histCount, "expected 1 histogram document")

	var histDoc bson.D
	require.NoError(t, histColl.FindOne(ctx, bson.D{}).Decode(&histDoc))
	histMeta := mustD(t, mustDget(t, histDoc, "meta"), "meta")
	assert.Equal(t, "http.server.duration", mustDget(t, histMeta, "metric_name"))
	assert.EqualValues(t, uint64(100), mustDget(t, histDoc, "count"))
	assert.InDelta(t, float64(5000), mustDget(t, histDoc, "sum"), 0.001)

	t.Logf("✓ Histogram: inserted 1 document into %s.%s", integrationDB, cfg.Collections.Metrics.Histogram)
	printDocs(ctx, t, histColl, 3)
}

// ────────────────────────────────────────────────────────────────────────────
// Combined: all three signals in one test
// ────────────────────────────────────────────────────────────────────────────

func TestIntegration_AllSignals(t *testing.T) {
	cfg := integrationConfig()
	client := directClient(t)

	exp := startExporter(t, cfg)
	defer func() {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_ = exp.shutdown(ctx)
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	// Push all three signals.
	require.NoError(t, (&logsExporter{exp: exp}).pushLogsData(ctx, makeLogs()))
	require.NoError(t, (&tracesExporter{exp: exp}).pushTracesData(ctx, makeTraces()))
	require.NoError(t, (&metricsExporter{exp: exp}).pushMetricsData(ctx, makeMetrics()))

	db := client.Database(integrationDB)

	logCount, err := db.Collection(cfg.Collections.Logs).CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 2, logCount)

	traceCount, err := db.Collection(cfg.Collections.Traces).CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 2, traceCount)

	gaugeCount, err := db.Collection(cfg.Collections.Metrics.Gauge).CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, gaugeCount)

	sumCount, err := db.Collection(cfg.Collections.Metrics.Sum).CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, sumCount)

	histCount, err := db.Collection(cfg.Collections.Metrics.Histogram).CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, histCount)

	t.Logf("✓ AllSignals: logs=%d  traces=%d  gauge=%d  sum=%d  histogram=%d",
		logCount, traceCount, gaugeCount, sumCount, histCount)
}

// ────────────────────────────────────────────────────────────────────────────
// Idempotency: pushing same data twice must not error (duplicate key ignored)
// ────────────────────────────────────────────────────────────────────────────

func TestIntegration_IdempotentInsert(t *testing.T) {
	cfg := integrationConfig()

	exp := startExporter(t, cfg)
	defer func() {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_ = exp.shutdown(ctx)
	}()

	le := &logsExporter{exp: exp}
	ld := makeLogs()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// First push.
	require.NoError(t, le.pushLogsData(ctx, ld))
	// Second push of the same data — should not fail.
	require.NoError(t, le.pushLogsData(ctx, ld))

	t.Log("✓ IdempotentInsert: second push of same logs did not error")
}

// ────────────────────────────────────────────────────────────────────────────
// Helpers
// ────────────────────────────────────────────────────────────────────────────

// dget retrieves the value for key from a bson.D slice.
// Nested documents decoded into bson.D come back as bson.D, not bson.M.
func dget(d bson.D, key string) (any, bool) {
	for _, e := range d {
		if e.Key == key {
			return e.Value, true
		}
	}
	return nil, false
}

// mustDget is dget but fatally fails the test if key is missing.
func mustDget(t *testing.T, d bson.D, key string) any {
	t.Helper()
	v, ok := dget(d, key)
	require.True(t, ok, "key %q not found in document %v", key, d)
	return v
}

// mustD casts v to bson.D, failing the test if the cast is not possible.
func mustD(t *testing.T, v any, label string) bson.D {
	t.Helper()
	d, ok := v.(bson.D)
	require.True(t, ok, "%s: expected bson.D, got %T: %v", label, v, v)
	return d
}

// printDocs logs up to n documents from coll for visual inspection.
func printDocs(ctx context.Context, t *testing.T, coll *mongo.Collection, n int) {
	t.Helper()
	cursor, err := coll.Find(ctx, bson.D{}, options.Find().SetLimit(int64(n)))
	if err != nil {
		t.Logf("  (could not fetch docs for display: %v)", err)
		return
	}
	defer cursor.Close(ctx)
	t.Logf("  Sample documents from %s:", coll.Name())
	i := 0
	for cursor.Next(ctx) {
		var doc bson.D
		if err := cursor.Decode(&doc); err != nil {
			continue
		}
		t.Logf("  [%d] %s", i, formatDocD(doc))
		i++
	}
}

// formatDocD returns a concise single-line summary of a bson.D document.
func formatDocD(doc bson.D) string {
	parts := []string{}
	for _, key := range []string{"timestamp", "severity_text", "body", "name", "value", "count", "sum"} {
		if v, ok := dget(doc, key); ok {
			parts = append(parts, fmt.Sprintf("%s=%v", key, v))
		}
	}
	if metaRaw, ok := dget(doc, "meta"); ok {
		if meta, ok := metaRaw.(bson.D); ok {
			if mn, ok := dget(meta, "metric_name"); ok {
				parts = append(parts, fmt.Sprintf("meta.metric_name=%v", mn))
			}
		}
	}
	if len(parts) == 0 {
		return doc.String()
	}
	var sb strings.Builder
	for i, p := range parts {
		if i > 0 {
			sb.WriteString("  ")
		}
		sb.WriteString(p)
	}
	return sb.String()
}
