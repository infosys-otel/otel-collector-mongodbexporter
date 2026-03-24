// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package index

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ── buildLogsIndexModels ─────────────────────────────────────────────────────

func TestBuildLogsIndexModels_AllFlagsOff(t *testing.T) {
	models, err := buildLogsIndexModels(LogsIndexConfig{}, 0)
	require.NoError(t, err)
	assert.Empty(t, models)
}

func TestBuildLogsIndexModels_AllFlagsOn(t *testing.T) {
	cfg := LogsIndexConfig{
		TimeRange:                 true,
		ServiceSeverityTime:       true,
		SeverityTime:              true,
		TraceID:                   true,
		AttributeWildcard:         true,
		ResourceAttributeWildcard: true,
		TTL:                       true,
	}
	models, err := buildLogsIndexModels(cfg, 3600)
	require.NoError(t, err)
	assert.Len(t, models, 7)
}

func TestBuildLogsIndexModels_TTLZeroSkipped(t *testing.T) {
	cfg := LogsIndexConfig{TTL: true}
	models, err := buildLogsIndexModels(cfg, 0)
	require.NoError(t, err)
	assert.Empty(t, models, "TTL index must not be created when ttlSecs==0")
}

func TestBuildLogsIndexModels_CustomIndexError(t *testing.T) {
	cfg := LogsIndexConfig{
		Custom: []CustomIndexSpec{{Name: "bad", Keys: nil}},
	}
	_, err := buildLogsIndexModels(cfg, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad")
}

func TestBuildLogsIndexModels_WithCustom(t *testing.T) {
	cfg := LogsIndexConfig{
		Custom: []CustomIndexSpec{
			{Name: "my_idx", Keys: []IndexKey{{Field: "foo", Order: 1}}},
		},
	}
	models, err := buildLogsIndexModels(cfg, 0)
	require.NoError(t, err)
	assert.Len(t, models, 1)
}

// ── buildTracesIndexModels ───────────────────────────────────────────────────

func TestBuildTracesIndexModels_AllFlagsOff(t *testing.T) {
	models, err := buildTracesIndexModels(TracesIndexConfig{}, 0)
	require.NoError(t, err)
	assert.Empty(t, models)
}

func TestBuildTracesIndexModels_AllFlagsOn(t *testing.T) {
	cfg := TracesIndexConfig{
		TraceID:              true,
		SpanID:               true,
		ServiceTime:          true,
		ServiceOperationTime: true,
		StatusTime:           true,
		Duration:             true,
		RootSpans:            true,
		AttributeWildcard:    true,
		TTL:                  true,
	}
	models, err := buildTracesIndexModels(cfg, 3600)
	require.NoError(t, err)
	assert.Len(t, models, 9)
}

func TestBuildTracesIndexModels_TTLZeroSkipped(t *testing.T) {
	cfg := TracesIndexConfig{TTL: true}
	models, err := buildTracesIndexModels(cfg, 0)
	require.NoError(t, err)
	assert.Empty(t, models)
}

func TestBuildTracesIndexModels_CustomIndexError(t *testing.T) {
	cfg := TracesIndexConfig{
		Custom: []CustomIndexSpec{{Name: "bad_trace", Keys: nil}},
	}
	_, err := buildTracesIndexModels(cfg, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad_trace")
}

// ── buildMetricsIndexModels ──────────────────────────────────────────────────

func TestBuildMetricsIndexModels_AllFlagsOff(t *testing.T) {
	models, err := buildMetricsIndexModels(MetricsIndexConfig{})
	require.NoError(t, err)
	assert.Empty(t, models)
}

func TestBuildMetricsIndexModels_AllFlagsOn(t *testing.T) {
	cfg := MetricsIndexConfig{
		MetricNameTime:    true,
		ServiceMetricTime: true,
		AttributeWildcard: true,
	}
	models, err := buildMetricsIndexModels(cfg)
	require.NoError(t, err)
	assert.Len(t, models, 3)
}

func TestBuildMetricsIndexModels_CustomIndexError(t *testing.T) {
	cfg := MetricsIndexConfig{
		Custom: []CustomIndexSpec{{Name: "bad_metrics", Keys: nil}},
	}
	_, err := buildMetricsIndexModels(cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "bad_metrics")
}

// ── EnsureXxxIndexes (empty-config early-return path, no MongoDB needed) ─────

func TestEnsureLogsIndexes_EmptyConfig_ReturnsNilWithoutCollection(t *testing.T) {
	// When config produces no models the function returns nil before touching coll.
	err := EnsureLogsIndexes(t.Context(), nil, LogsIndexConfig{}, 0)
	require.NoError(t, err)
}

func TestEnsureLogsIndexes_InvalidCustom_ReturnsError(t *testing.T) {
	cfg := LogsIndexConfig{
		Custom: []CustomIndexSpec{{Name: "bad", Keys: nil}},
	}
	err := EnsureLogsIndexes(t.Context(), nil, cfg, 0)
	require.Error(t, err)
}

func TestEnsureTracesIndexes_EmptyConfig_ReturnsNilWithoutCollection(t *testing.T) {
	err := EnsureTracesIndexes(t.Context(), nil, TracesIndexConfig{}, 0)
	require.NoError(t, err)
}

func TestEnsureTracesIndexes_InvalidCustom_ReturnsError(t *testing.T) {
	cfg := TracesIndexConfig{
		Custom: []CustomIndexSpec{{Name: "bad", Keys: nil}},
	}
	err := EnsureTracesIndexes(t.Context(), nil, cfg, 0)
	require.Error(t, err)
}

func TestEnsureMetricsIndexes_EmptyConfig_ReturnsNilWithoutCollection(t *testing.T) {
	err := EnsureMetricsIndexes(t.Context(), nil, MetricsIndexConfig{})
	require.NoError(t, err)
}

func TestEnsureMetricsIndexes_InvalidCustom_ReturnsError(t *testing.T) {
	cfg := MetricsIndexConfig{
		Custom: []CustomIndexSpec{{Name: "bad", Keys: nil}},
	}
	err := EnsureMetricsIndexes(t.Context(), nil, cfg)
	require.Error(t, err)
}

// ── buildCustomModels ────────────────────────────────────────────────────────

func TestBuildCustomModels_Empty(t *testing.T) {
	models, err := buildCustomModels(nil)
	require.NoError(t, err)
	assert.Empty(t, models)
}

func TestBuildCustomModels_NoKeys(t *testing.T) {
	_, err := buildCustomModels([]CustomIndexSpec{{Name: "idx", Keys: nil}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"idx" must have at least one key`)
}

func TestBuildCustomModels_BasicSpec(t *testing.T) {
	specs := []CustomIndexSpec{
		{
			Name: "my_index",
			Keys: []IndexKey{{Field: "field1", Order: 1}, {Field: "field2", Order: -1}},
		},
	}
	models, err := buildCustomModels(specs)
	require.NoError(t, err)
	require.Len(t, models, 1)
	assert.NotNil(t, models[0].Keys)
}

func TestBuildCustomModels_AllOptions(t *testing.T) {
	specs := []CustomIndexSpec{
		{
			Name:               "full_index",
			Keys:               []IndexKey{{Field: "ts", Order: -1}},
			Unique:             true,
			Sparse:             true,
			ExpireAfterSeconds: 3600,
		},
	}
	models, err := buildCustomModels(specs)
	require.NoError(t, err)
	assert.Len(t, models, 1)
}

func TestBuildCustomModels_PartialFilter(t *testing.T) {
	specs := []CustomIndexSpec{
		{
			Name:          "partial",
			Keys:          []IndexKey{{Field: "status", Order: 1}},
			PartialFilter: `{"status": {"$eq": "active"}}`,
		},
	}
	models, err := buildCustomModels(specs)
	require.NoError(t, err)
	assert.Len(t, models, 1)
}

func TestBuildCustomModels_InvalidPartialFilter(t *testing.T) {
	specs := []CustomIndexSpec{
		{
			Name:          "bad_filter",
			Keys:          []IndexKey{{Field: "f", Order: 1}},
			PartialFilter: `{not valid json`,
		},
	}
	_, err := buildCustomModels(specs)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid partial_filter")
}

func TestBuildCustomModels_NoName(t *testing.T) {
	specs := []CustomIndexSpec{
		{Keys: []IndexKey{{Field: "x", Order: 1}}},
	}
	models, err := buildCustomModels(specs)
	require.NoError(t, err)
	assert.Len(t, models, 1)
}

func TestBuildCustomModels_MultipleSpecs(t *testing.T) {
	specs := []CustomIndexSpec{
		{Name: "idx1", Keys: []IndexKey{{Field: "a", Order: 1}}},
		{Name: "idx2", Keys: []IndexKey{{Field: "b", Order: -1}}},
		{Name: "idx3", Keys: []IndexKey{{Field: "c", Order: 1}, {Field: "d", Order: -1}}},
	}
	models, err := buildCustomModels(specs)
	require.NoError(t, err)
	assert.Len(t, models, 3)
}
