// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mongodbexporter // import "github.com/infosys-otel/otel-collector-mongodbexporter"

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter"
	"go.uber.org/zap"

	"github.com/infosys-otel/otel-collector-mongodbexporter/internal/index"
	"github.com/infosys-otel/otel-collector-mongodbexporter/internal/model"
)

// MetricCollectionKey maps a model.MetricType to its collection handle.
type MetricCollectionKey = model.MetricType

// mongodbExporter holds a shared mongo.Client and collection handles for all signals.
type mongodbExporter struct {
	config      *Config
	logger      *zap.Logger
	client      *mongo.Client
	logsColl    *mongo.Collection
	tracesColl  *mongo.Collection
	metricColls map[MetricCollectionKey]*mongo.Collection
}

func newMongoDBExporter(cfg *Config, set exporter.Settings) *mongodbExporter {
	return &mongodbExporter{
		config: cfg,
		logger: set.Logger,
	}
}

// start connects to MongoDB, optionally creates time-series collections, and
// optionally creates indexes.
func (e *mongodbExporter) start(ctx context.Context, _ component.Host) error {
	cfg := e.config

	// Build client options.
	clientOpts, err := buildClientOptions(ctx, cfg)
	if err != nil {
		return fmt.Errorf("failed to build MongoDB client options: %w", err)
	}

	client, err := mongo.Connect(clientOpts)
	if err != nil {
		return fmt.Errorf("failed to connect to MongoDB: %w", err)
	}

	// Verify connectivity.
	if err = client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(ctx)
		return fmt.Errorf("failed to ping MongoDB: %w", err)
	}

	e.client = client
	db := client.Database(cfg.Database)

	// Set up regular (non-time-series) collections for logs and traces.
	e.logsColl = db.Collection(cfg.Collections.Logs)
	e.tracesColl = db.Collection(cfg.Collections.Traces)

	// Set up metric time-series collections.
	e.metricColls = make(map[MetricCollectionKey]*mongo.Collection)
	metricCollNames := map[MetricCollectionKey]string{
		model.MetricTypeGauge:        cfg.Collections.Metrics.Gauge,
		model.MetricTypeSum:          cfg.Collections.Metrics.Sum,
		model.MetricTypeHistogram:    cfg.Collections.Metrics.Histogram,
		model.MetricTypeExpHistogram: cfg.Collections.Metrics.ExponentialHistogram,
		model.MetricTypeSummary:      cfg.Collections.Metrics.Summary,
	}

	for mt, collName := range metricCollNames {
		if err := ensureTimeSeriesCollection(ctx, db, collName, cfg.TTL); err != nil {
			return fmt.Errorf("failed to ensure time-series collection %s: %w", collName, err)
		}
		e.metricColls[mt] = db.Collection(collName)
	}

	// Create indexes if configured.
	if cfg.Indexes.CreateOnStart {
		ttlSecs := int32(cfg.TTL.Seconds())
		if err := index.EnsureLogsIndexes(ctx, e.logsColl, cfg.Indexes.Logs, ttlSecs); err != nil {
			e.logger.Warn("failed to create logs indexes", zap.Error(err))
		}
		if err := index.EnsureTracesIndexes(ctx, e.tracesColl, cfg.Indexes.Traces, ttlSecs); err != nil {
			e.logger.Warn("failed to create traces indexes", zap.Error(err))
		}
		for _, coll := range e.metricColls {
			if err := index.EnsureMetricsIndexes(ctx, coll, cfg.Indexes.Metrics); err != nil {
				e.logger.Warn("failed to create metrics indexes", zap.Error(err))
			}
		}
	}

	return nil
}

// shutdown disconnects the MongoDB client.
func (e *mongodbExporter) shutdown(ctx context.Context) error {
	if e.client != nil {
		return e.client.Disconnect(ctx)
	}
	return nil
}

// ensureTimeSeriesCollection creates a MongoDB time-series collection if it does not
// already exist. Error code 48 (NamespaceExists) is silently ignored.
func ensureTimeSeriesCollection(ctx context.Context, db *mongo.Database, collName string, ttl time.Duration) error {
	tsOpts := options.TimeSeries().
		SetTimeField("timestamp").
		SetMetaField("meta").
		SetGranularity("seconds")

	createOpts := options.CreateCollection().SetTimeSeriesOptions(tsOpts)
	if ttl > 0 {
		createOpts.SetExpireAfterSeconds(int64(ttl.Seconds()))
	}

	err := db.CreateCollection(ctx, collName, createOpts)
	if err != nil {
		var cmdErr mongo.CommandError
		if errors.As(err, &cmdErr) && cmdErr.Code == 48 {
			// Collection already exists — that is fine.
			return nil
		}
		return err
	}
	return nil
}

// buildClientOptions translates Config into mongo.ClientOptions.
func buildClientOptions(ctx context.Context, cfg *Config) (*options.ClientOptions, error) {
	opts := options.Client().ApplyURI(cfg.Endpoint)

	// Connection pool settings.
	pool := cfg.ConnectionPool
	if pool.MaxPoolSize > 0 {
		opts.SetMaxPoolSize(pool.MaxPoolSize)
	}
	opts.SetMinPoolSize(pool.MinPoolSize)
	if pool.MaxConnecting > 0 {
		opts.SetMaxConnecting(pool.MaxConnecting)
	}
	if pool.MaxIdleTime > 0 {
		opts.SetMaxConnIdleTime(pool.MaxIdleTime)
	}
	if pool.ConnectTimeout > 0 {
		opts.SetConnectTimeout(pool.ConnectTimeout)
	}
	if pool.ServerSelectionTimeout > 0 {
		opts.SetServerSelectionTimeout(pool.ServerSelectionTimeout)
	}
	if pool.HeartbeatInterval > 0 {
		opts.SetHeartbeatInterval(pool.HeartbeatInterval)
	}
	if len(pool.Compressors) > 0 {
		opts.SetCompressors(pool.Compressors)
	}

	// TLS configuration.
	needTLS := cfg.TLS.CertFile != "" || cfg.TLS.KeyFile != "" || cfg.TLS.CAFile != "" ||
		cfg.TLS.ServerName != "" || cfg.TLS.Insecure || cfg.TLS.InsecureSkipVerify
	// mongodb+srv:// implies TLS but the driver handles it automatically.
	if needTLS {
		tlsCfg, err := cfg.TLS.LoadTLSConfig(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to load TLS config: %w", err)
		}
		opts.SetTLSConfig(tlsCfg)
	}

	// Authentication.
	if cfg.Auth != nil {
		cred, err := buildCredential(cfg)
		if err != nil {
			return nil, err
		}
		opts.SetAuth(cred)
	}

	return opts, nil
}

// buildCredential translates AuthConfig into a mongo.Credential.
func buildCredential(cfg *Config) (options.Credential, error) {
	auth := cfg.Auth
	authSource := auth.AuthSource

	switch auth.Mechanism {
	case "SCRAM-SHA-1", "SCRAM-SHA-256":
		if authSource == "" {
			authSource = "admin"
		}
		return options.Credential{
			AuthMechanism: auth.Mechanism,
			AuthSource:    authSource,
			Username:      auth.SCRAM.Username,
			Password:      string(auth.SCRAM.Password),
		}, nil

	case "MONGODB-X509":
		return options.Credential{
			AuthMechanism: "MONGODB-X509",
			AuthSource:    "$external",
		}, nil

	case "GSSAPI":
		props := map[string]string{}
		if auth.GSSAPI.ServiceName != "" {
			props["SERVICE_NAME"] = auth.GSSAPI.ServiceName
		}
		if auth.GSSAPI.ServiceHost != "" {
			props["SERVICE_HOST"] = auth.GSSAPI.ServiceHost
		}
		if auth.GSSAPI.ServiceRealm != "" {
			props["SERVICE_REALM"] = auth.GSSAPI.ServiceRealm
		}
		if auth.GSSAPI.CanonicalizeHostName != "" {
			props["CANONICALIZE_HOST_NAME"] = auth.GSSAPI.CanonicalizeHostName
		}
		cred := options.Credential{
			AuthMechanism:           "GSSAPI",
			AuthSource:              "$external",
			Username:                auth.GSSAPI.Username,
			AuthMechanismProperties: props,
		}
		if string(auth.GSSAPI.Password) != "" {
			cred.Password = string(auth.GSSAPI.Password)
			cred.PasswordSet = true
		}
		return cred, nil

	case "PLAIN":
		return options.Credential{
			AuthMechanism: "PLAIN",
			AuthSource:    "$external",
			Username:      auth.PLAIN.Username,
			Password:      string(auth.PLAIN.Password),
			PasswordSet:   true,
		}, nil

	case "MONGODB-AWS":
		cred := options.Credential{
			AuthMechanism: "MONGODB-AWS",
			AuthSource:    "$external",
		}
		if auth.AWS != nil && auth.AWS.AccessKeyID != "" {
			cred.Username = auth.AWS.AccessKeyID
			cred.Password = string(auth.AWS.SecretAccessKey)
			cred.PasswordSet = true
			if string(auth.AWS.SessionToken) != "" {
				cred.AuthMechanismProperties = map[string]string{
					"AWS_SESSION_TOKEN": string(auth.AWS.SessionToken),
				}
			}
		}
		return cred, nil

	case "MONGODB-OIDC":
		props := map[string]string{}
		switch strings.ToLower(auth.OIDC.Provider) {
		case "azure":
			props["PROVIDER_NAME"] = "azure"
			if auth.OIDC.ClientID != "" {
				props["CLIENT_ID"] = auth.OIDC.ClientID
			}
			if auth.OIDC.TokenResource != "" {
				props["TOKEN_RESOURCE"] = auth.OIDC.TokenResource
			}
		case "gcp":
			props["PROVIDER_NAME"] = "gcp"
		case "custom":
			props["PROVIDER_NAME"] = "custom"
			if auth.OIDC.TokenFilePath != "" {
				props["TOKEN_FILE_PATH"] = auth.OIDC.TokenFilePath
			}
		}
		return options.Credential{
			AuthMechanism:           "MONGODB-OIDC",
			AuthSource:              "$external",
			AuthMechanismProperties: props,
		}, nil
	}

	return options.Credential{}, fmt.Errorf("unsupported auth mechanism: %s", auth.Mechanism)
}

// handleInsertError processes an InsertMany error, ignoring duplicate-key errors
// and logging oversized documents. Returns nil if all errors are ignorable.
func handleInsertError(err error) error {
	if err == nil {
		return nil
	}
	if mongo.IsDuplicateKeyError(err) {
		return nil
	}

	var bwe mongo.BulkWriteException
	if errors.As(err, &bwe) {
		for _, we := range bwe.WriteErrors {
			switch we.Code {
			case 11000: // duplicate key
				// Idempotent — ignore.
			case 10334: // document too large
				// Non-retryable — skip.
			default:
				return err
			}
		}
		return nil
	}

	return err
}
