// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package index provides helpers for creating and managing MongoDB indexes
// for the OpenTelemetry MongoDB exporter.
package index

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// IndexKey defines a single key in a compound index.
type IndexKey struct {
	// Field is the dot-notation field path (e.g. "attributes.http.method").
	Field string `mapstructure:"field"`
	// Order is 1 for ascending, -1 for descending.
	Order int `mapstructure:"order"`
}

// CustomIndexSpec defines a user-supplied index to create on a collection.
type CustomIndexSpec struct {
	// Name is the index name.
	Name string `mapstructure:"name"`
	// Keys defines the fields and sort orders for the index.
	Keys []IndexKey `mapstructure:"keys"`
	// Unique specifies whether the index should enforce uniqueness.
	Unique bool `mapstructure:"unique"`
	// Sparse specifies whether the index should be sparse.
	Sparse bool `mapstructure:"sparse"`
	// PartialFilter is a JSON string for a partial filter expression.
	PartialFilter string `mapstructure:"partial_filter"`
	// ExpireAfterSeconds sets a TTL on the index.
	ExpireAfterSeconds int32 `mapstructure:"expire_after_seconds"`
}

// LogsIndexConfig controls index creation for the logs collection.
type LogsIndexConfig struct {
	// TimeRange creates a compound index on {timestamp: 1}.
	TimeRange bool `mapstructure:"time_range"`
	// ServiceSeverityTime creates a compound index on resource service.name + severity + timestamp.
	ServiceSeverityTime bool `mapstructure:"service_severity_time"`
	// SeverityTime creates a compound index on {severity_number: 1, timestamp: 1}.
	SeverityTime bool `mapstructure:"severity_time"`
	// TraceID creates an index on {trace_id: 1}.
	TraceID bool `mapstructure:"trace_id"`
	// AttributeWildcard creates a wildcard index on attributes.
	AttributeWildcard bool `mapstructure:"attribute_wildcard"`
	// ResourceAttributeWildcard creates a wildcard index on resource.attributes.
	ResourceAttributeWildcard bool `mapstructure:"resource_attribute_wildcard"`
	// TTL creates a TTL index on {timestamp: 1} with the configured expiry.
	TTL bool `mapstructure:"ttl"`
	// Custom defines user-supplied indexes to create.
	Custom []CustomIndexSpec `mapstructure:"custom"`
}

// TracesIndexConfig controls index creation for the traces collection.
type TracesIndexConfig struct {
	// TraceID creates an index on {trace_id: 1}.
	TraceID bool `mapstructure:"trace_id"`
	// SpanID creates an index on {span_id: 1}.
	SpanID bool `mapstructure:"span_id"`
	// ServiceTime creates a compound index on resource service.name + start_time.
	ServiceTime bool `mapstructure:"service_time"`
	// ServiceOperationTime creates a compound index on service.name + name + start_time.
	ServiceOperationTime bool `mapstructure:"service_operation_time"`
	// StatusTime creates a compound index on {status.code: 1, start_time: 1}.
	StatusTime bool `mapstructure:"status_time"`
	// Duration creates an index on {duration_ns: -1}.
	Duration bool `mapstructure:"duration"`
	// RootSpans creates a partial index for root spans (parent_span_id == "").
	RootSpans bool `mapstructure:"root_spans"`
	// AttributeWildcard creates a wildcard index on attributes.
	AttributeWildcard bool `mapstructure:"attribute_wildcard"`
	// TTL creates a TTL index on {start_time: 1} with the configured expiry.
	TTL bool `mapstructure:"ttl"`
	// Custom defines user-supplied indexes to create.
	Custom []CustomIndexSpec `mapstructure:"custom"`
}

// MetricsIndexConfig controls index creation for metric time-series collections.
type MetricsIndexConfig struct {
	// MetricNameTime creates a compound index on {meta.metric_name: 1, timestamp: 1}.
	MetricNameTime bool `mapstructure:"metric_name_time"`
	// ServiceMetricTime creates a compound index on meta.resource service.name + meta.metric_name + timestamp.
	ServiceMetricTime bool `mapstructure:"service_metric_time"`
	// AttributeWildcard creates a wildcard index on meta.attributes.
	AttributeWildcard bool `mapstructure:"attribute_wildcard"`
	// Custom defines user-supplied indexes to create.
	Custom []CustomIndexSpec `mapstructure:"custom"`
}

// EnsureLogsIndexes creates the configured indexes on the logs collection.
// ttlSecs is the TTL in seconds; 0 means no TTL index is created even if cfg.TTL is true.
func EnsureLogsIndexes(ctx context.Context, coll *mongo.Collection, cfg LogsIndexConfig, ttlSecs int32) error {
	models, err := buildLogsIndexModels(cfg, ttlSecs)
	if err != nil {
		return err
	}
	if len(models) == 0 {
		return nil
	}
	_, err = coll.Indexes().CreateMany(ctx, models)
	return err
}

// buildLogsIndexModels builds the index models for the logs collection without
// requiring a live MongoDB connection.
func buildLogsIndexModels(cfg LogsIndexConfig, ttlSecs int32) ([]mongo.IndexModel, error) {
	var models []mongo.IndexModel

	if cfg.TimeRange {
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "timestamp", Value: -1}},
			Options: options.Index().SetName("otel_logs_time"),
		})
	}

	if cfg.ServiceSeverityTime {
		models = append(models, mongo.IndexModel{
			Keys: bson.D{
				{Key: "resource.attributes.service.name", Value: 1},
				{Key: "severity_number", Value: 1},
				{Key: "timestamp", Value: -1},
			},
			Options: options.Index().SetName("otel_logs_service_severity_time"),
		})
	}

	if cfg.SeverityTime {
		models = append(models, mongo.IndexModel{
			Keys: bson.D{
				{Key: "severity_number", Value: 1},
				{Key: "timestamp", Value: -1},
			},
			Options: options.Index().SetName("otel_logs_severity_time"),
		})
	}

	if cfg.TraceID {
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "trace_id", Value: 1}},
			Options: options.Index().SetName("otel_logs_trace_id").SetSparse(true),
		})
	}

	if cfg.AttributeWildcard {
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "attributes.$**", Value: 1}},
			Options: options.Index().SetName("otel_logs_attr_wildcard"),
		})
	}

	if cfg.ResourceAttributeWildcard {
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "resource.attributes.$**", Value: 1}},
			Options: options.Index().SetName("otel_logs_resource_attr_wildcard"),
		})
	}

	if cfg.TTL && ttlSecs > 0 {
		expiry := ttlSecs
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "timestamp", Value: 1}},
			Options: options.Index().SetName("otel_logs_ttl").SetExpireAfterSeconds(expiry),
		})
	}

	custom, err := buildCustomModels(cfg.Custom)
	if err != nil {
		return nil, fmt.Errorf("failed to build custom log indexes: %w", err)
	}
	return append(models, custom...), nil
}

// EnsureTracesIndexes creates the configured indexes on the traces collection.
func EnsureTracesIndexes(ctx context.Context, coll *mongo.Collection, cfg TracesIndexConfig, ttlSecs int32) error {
	models, err := buildTracesIndexModels(cfg, ttlSecs)
	if err != nil {
		return err
	}
	if len(models) == 0 {
		return nil
	}
	_, err = coll.Indexes().CreateMany(ctx, models)
	return err
}

// buildTracesIndexModels builds the index models for the traces collection without
// requiring a live MongoDB connection.
func buildTracesIndexModels(cfg TracesIndexConfig, ttlSecs int32) ([]mongo.IndexModel, error) {
	var models []mongo.IndexModel

	if cfg.TraceID {
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "trace_id", Value: 1}},
			Options: options.Index().SetName("otel_traces_trace_id"),
		})
	}

	if cfg.SpanID {
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "span_id", Value: 1}},
			Options: options.Index().SetName("otel_traces_span_id"),
		})
	}

	if cfg.ServiceTime {
		models = append(models, mongo.IndexModel{
			Keys: bson.D{
				{Key: "resource.attributes.service.name", Value: 1},
				{Key: "start_time", Value: -1},
			},
			Options: options.Index().SetName("otel_traces_service_time"),
		})
	}

	if cfg.ServiceOperationTime {
		models = append(models, mongo.IndexModel{
			Keys: bson.D{
				{Key: "resource.attributes.service.name", Value: 1},
				{Key: "name", Value: 1},
				{Key: "start_time", Value: -1},
			},
			Options: options.Index().SetName("otel_traces_service_op_time"),
		})
	}

	if cfg.StatusTime {
		models = append(models, mongo.IndexModel{
			Keys: bson.D{
				{Key: "status.code", Value: 1},
				{Key: "start_time", Value: -1},
			},
			Options: options.Index().SetName("otel_traces_status_time"),
		})
	}

	if cfg.Duration {
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "duration_ns", Value: -1}},
			Options: options.Index().SetName("otel_traces_duration"),
		})
	}

	if cfg.RootSpans {
		filter := bson.D{{Key: "parent_span_id", Value: bson.D{{Key: "$eq", Value: ""}}}}
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "start_time", Value: -1}},
			Options: options.Index().SetName("otel_traces_root_spans").SetPartialFilterExpression(filter),
		})
	}

	if cfg.AttributeWildcard {
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "attributes.$**", Value: 1}},
			Options: options.Index().SetName("otel_traces_attr_wildcard"),
		})
	}

	if cfg.TTL && ttlSecs > 0 {
		expiry := ttlSecs
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "start_time", Value: 1}},
			Options: options.Index().SetName("otel_traces_ttl").SetExpireAfterSeconds(expiry),
		})
	}

	custom, err := buildCustomModels(cfg.Custom)
	if err != nil {
		return nil, fmt.Errorf("failed to build custom trace indexes: %w", err)
	}
	return append(models, custom...), nil
}

// EnsureMetricsIndexes creates the configured indexes on a metric time-series collection.
func EnsureMetricsIndexes(ctx context.Context, coll *mongo.Collection, cfg MetricsIndexConfig) error {
	models, err := buildMetricsIndexModels(cfg)
	if err != nil {
		return err
	}
	if len(models) == 0 {
		return nil
	}
	_, err = coll.Indexes().CreateMany(ctx, models)
	return err
}

// buildMetricsIndexModels builds the index models for a metrics collection without
// requiring a live MongoDB connection.
func buildMetricsIndexModels(cfg MetricsIndexConfig) ([]mongo.IndexModel, error) {
	var models []mongo.IndexModel

	if cfg.MetricNameTime {
		models = append(models, mongo.IndexModel{
			Keys: bson.D{
				{Key: "meta.metric_name", Value: 1},
				{Key: "timestamp", Value: -1},
			},
			Options: options.Index().SetName("otel_metrics_name_time"),
		})
	}

	if cfg.ServiceMetricTime {
		models = append(models, mongo.IndexModel{
			Keys: bson.D{
				{Key: "meta.resource.service.name", Value: 1},
				{Key: "meta.metric_name", Value: 1},
				{Key: "timestamp", Value: -1},
			},
			Options: options.Index().SetName("otel_metrics_service_name_time"),
		})
	}

	if cfg.AttributeWildcard {
		models = append(models, mongo.IndexModel{
			Keys:    bson.D{{Key: "meta.attributes.$**", Value: 1}},
			Options: options.Index().SetName("otel_metrics_attr_wildcard"),
		})
	}

	custom, err := buildCustomModels(cfg.Custom)
	if err != nil {
		return nil, fmt.Errorf("failed to build custom metric indexes: %w", err)
	}
	return append(models, custom...), nil
}

// buildCustomModels converts CustomIndexSpec slice into mongo.IndexModel slice.
func buildCustomModels(specs []CustomIndexSpec) ([]mongo.IndexModel, error) {
	models := make([]mongo.IndexModel, 0, len(specs))
	for _, spec := range specs {
		if len(spec.Keys) == 0 {
			return nil, fmt.Errorf("custom index %q must have at least one key", spec.Name)
		}
		keys := make(bson.D, 0, len(spec.Keys))
		for _, k := range spec.Keys {
			keys = append(keys, bson.E{Key: k.Field, Value: k.Order})
		}
		opts := options.Index()
		if spec.Name != "" {
			opts.SetName(spec.Name)
		}
		if spec.Unique {
			opts.SetUnique(true)
		}
		if spec.Sparse {
			opts.SetSparse(true)
		}
		if spec.PartialFilter != "" {
			var filter bson.D
			if err := bson.UnmarshalExtJSON([]byte(spec.PartialFilter), true, &filter); err != nil {
				return nil, fmt.Errorf("invalid partial_filter for index %q: %w", spec.Name, err)
			}
			opts.SetPartialFilterExpression(filter)
		}
		if spec.ExpireAfterSeconds > 0 {
			opts.SetExpireAfterSeconds(spec.ExpireAfterSeconds)
		}
		models = append(models, mongo.IndexModel{Keys: keys, Options: opts})
	}
	return models, nil
}
