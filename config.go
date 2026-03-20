// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mongodbexporter // import "github.com/infosys-otel/otel-collector-mongodbexporter"

import (
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configretry"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/exporter/exporterhelper"

	"github.com/infosys-otel/otel-collector-mongodbexporter/internal/index"
)

// Config defines the configuration for the MongoDB exporter.
type Config struct {
	// TimeoutConfig configures the timeout for individual requests.
	exporterhelper.TimeoutConfig `mapstructure:",squash"`
	// BackOffConfig configures retry behavior on failure.
	configretry.BackOffConfig `mapstructure:"retry_on_failure"`
	// QueueSettings configures the sending queue.
	QueueSettings configoptional.Optional[exporterhelper.QueueBatchConfig] `mapstructure:"sending_queue"`

	// Endpoint is the MongoDB connection URI.
	// Example: mongodb://localhost:27017 or mongodb+srv://cluster.mongodb.net
	Endpoint string `mapstructure:"endpoint"`

	// Auth holds authentication configuration. Leave nil for unauthenticated access.
	Auth *AuthConfig `mapstructure:"auth"`

	// TLS configures transport-level security.
	TLS configtls.ClientConfig `mapstructure:"tls"`

	// Database is the MongoDB database to write into. Default: "otel".
	Database string `mapstructure:"database"`

	// Collections configures per-signal collection names.
	Collections CollectionsConfig `mapstructure:"collections"`

	// Indexes controls automatic index creation at startup.
	Indexes IndexConfig `mapstructure:"indexes"`

	// TTL is the document time-to-live. Zero means no expiry.
	// Example: "720h" = 30 days.
	TTL time.Duration `mapstructure:"ttl"`

	// ConnectionPool tunes the underlying mongo.Client pool.
	ConnectionPool ConnectionPoolConfig `mapstructure:"connection_pool"`
}

// AuthConfig selects and configures a MongoDB authentication mechanism.
type AuthConfig struct {
	// Mechanism selects the authentication protocol.
	// Valid values: SCRAM-SHA-1, SCRAM-SHA-256, MONGODB-X509, GSSAPI, PLAIN, MONGODB-AWS, MONGODB-OIDC
	Mechanism string `mapstructure:"mechanism"`

	// AuthSource is the database used for credential lookup.
	// Defaults to "admin" for password-based mechanisms.
	// Must be "$external" for MONGODB-X509, GSSAPI, PLAIN, MONGODB-AWS, MONGODB-OIDC.
	AuthSource string `mapstructure:"auth_source"`

	// SCRAM holds configuration for SCRAM-SHA-1 and SCRAM-SHA-256 mechanisms.
	SCRAM *SCRAMConfig `mapstructure:"scram"`

	// X509 holds configuration for MONGODB-X509 mechanism.
	X509 *X509Config `mapstructure:"x509"`

	// GSSAPI holds configuration for the GSSAPI (Kerberos) mechanism.
	GSSAPI *GSSAPIConfig `mapstructure:"gssapi"`

	// PLAIN holds configuration for the PLAIN (LDAP) mechanism.
	PLAIN *PLAINConfig `mapstructure:"plain"`

	// AWS holds configuration for the MONGODB-AWS mechanism.
	AWS *AWSAuthConfig `mapstructure:"aws"`

	// OIDC holds configuration for the MONGODB-OIDC mechanism.
	OIDC *OIDCConfig `mapstructure:"oidc"`
}

// SCRAMConfig holds credentials for SCRAM-SHA-1 and SCRAM-SHA-256 authentication.
type SCRAMConfig struct {
	// Username is the MongoDB username.
	Username string `mapstructure:"username"`
	// Password is the MongoDB password.
	Password configopaque.String `mapstructure:"password"`
}

// X509Config holds configuration for MONGODB-X509 certificate authentication.
// The certificate and key paths are configured in the TLS block.
type X509Config struct{}

// GSSAPIConfig holds configuration for the GSSAPI (Kerberos) mechanism.
type GSSAPIConfig struct {
	// ServiceName is the Kerberos service name. Default: "mongodb".
	ServiceName string `mapstructure:"service_name"`
	// ServiceHost overrides the host used for service ticket requests.
	ServiceHost string `mapstructure:"service_host"`
	// ServiceRealm is the Kerberos realm.
	ServiceRealm string `mapstructure:"service_realm"`
	// Username is the Kerberos principal.
	Username string `mapstructure:"username"`
	// Password is the Kerberos password (if not using a keytab).
	Password configopaque.String `mapstructure:"password"`
	// CanonicalizeHostName controls hostname canonicalization.
	// Valid values: "none", "forward", "forwardAndReverse".
	CanonicalizeHostName string `mapstructure:"canonicalize_host_name"`
}

// PLAINConfig holds configuration for the PLAIN (LDAP) mechanism.
type PLAINConfig struct {
	// Username is the LDAP username.
	Username string `mapstructure:"username"`
	// Password is the LDAP password.
	Password configopaque.String `mapstructure:"password"`
}

// AWSAuthConfig holds configuration for the MONGODB-AWS mechanism.
type AWSAuthConfig struct {
	// AccessKeyID is the AWS access key ID for static credentials.
	// Leave empty to use environment variables or instance metadata.
	AccessKeyID string `mapstructure:"access_key_id"`
	// SecretAccessKey is the AWS secret access key.
	SecretAccessKey configopaque.String `mapstructure:"secret_access_key"`
	// SessionToken is the AWS session token for temporary credentials.
	SessionToken configopaque.String `mapstructure:"session_token"`
}

// OIDCConfig holds configuration for the MONGODB-OIDC mechanism.
type OIDCConfig struct {
	// Provider selects the OIDC provider. Valid values: "azure", "gcp", "custom".
	Provider string `mapstructure:"provider"`
	// ClientID is the application (client) ID used with Azure.
	ClientID string `mapstructure:"client_id"`
	// TokenResource is the resource URL for Azure token requests.
	TokenResource string `mapstructure:"token_resource"`
	// TokenFilePath is the path to the token file for custom/GCP providers.
	TokenFilePath string `mapstructure:"token_file_path"`
}

// CollectionsConfig configures collection names for each signal type.
type CollectionsConfig struct {
	// Logs is the collection name for log records. Default: "otel_logs".
	Logs string `mapstructure:"logs"`
	// Traces is the collection name for trace spans. Default: "otel_traces".
	Traces string `mapstructure:"traces"`
	// Metrics configures collection names for each metric type.
	Metrics MetricCollectionsConfig `mapstructure:"metrics"`
}

// MetricCollectionsConfig configures collection names for each metric type.
// All metric collections are created as MongoDB Time Series collections.
type MetricCollectionsConfig struct {
	// Gauge is the collection name for gauge metrics. Default: "otel_metrics_gauge".
	Gauge string `mapstructure:"gauge"`
	// Sum is the collection name for sum metrics. Default: "otel_metrics_sum".
	Sum string `mapstructure:"sum"`
	// Histogram is the collection name for histogram metrics. Default: "otel_metrics_histogram".
	Histogram string `mapstructure:"histogram"`
	// ExponentialHistogram is the collection name for exponential histogram metrics.
	// Default: "otel_metrics_exp_histogram".
	ExponentialHistogram string `mapstructure:"exponential_histogram"`
	// Summary is the collection name for summary metrics. Default: "otel_metrics_summary".
	Summary string `mapstructure:"summary"`
}

// IndexConfig controls automatic index creation at exporter startup.
type IndexConfig struct {
	// CreateOnStart determines whether indexes are created when the exporter starts.
	// Default: true.
	CreateOnStart bool `mapstructure:"create_on_start"`
	// Logs configures indexes for the logs collection.
	Logs index.LogsIndexConfig `mapstructure:"logs"`
	// Traces configures indexes for the traces collection.
	Traces index.TracesIndexConfig `mapstructure:"traces"`
	// Metrics configures indexes for metric collections.
	Metrics index.MetricsIndexConfig `mapstructure:"metrics"`
}

// ConnectionPoolConfig tunes the MongoDB connection pool.
type ConnectionPoolConfig struct {
	// MaxPoolSize is the maximum number of connections in the pool. Default: 100.
	MaxPoolSize uint64 `mapstructure:"max_pool_size"`
	// MinPoolSize is the minimum number of connections maintained in the pool. Default: 0.
	MinPoolSize uint64 `mapstructure:"min_pool_size"`
	// MaxConnecting is the maximum number of connections being established concurrently. Default: 2.
	MaxConnecting uint64 `mapstructure:"max_connecting"`
	// MaxIdleTime is the maximum time a connection can remain idle. Zero means no limit.
	MaxIdleTime time.Duration `mapstructure:"max_idle_time"`
	// ConnectTimeout is the timeout for establishing a new connection. Default: 30s.
	ConnectTimeout time.Duration `mapstructure:"connect_timeout"`
	// ServerSelectionTimeout is the timeout for server selection. Default: 30s.
	ServerSelectionTimeout time.Duration `mapstructure:"server_selection_timeout"`
	// HeartbeatInterval is how often the driver checks server status. Default: 10s.
	HeartbeatInterval time.Duration `mapstructure:"heartbeat_interval"`
	// Compressors is the list of compression algorithms to use.
	// Valid values: "snappy", "zlib", "zstd".
	Compressors []string `mapstructure:"compressors"`
}

func createDefaultConfig() *Config {
	return &Config{
		TimeoutConfig: exporterhelper.NewDefaultTimeoutConfig(),
		BackOffConfig: configretry.NewDefaultBackOffConfig(),
		QueueSettings: configoptional.Some(exporterhelper.NewDefaultQueueConfig()),
		Endpoint:      "",
		Database:      "otel",
		Collections: CollectionsConfig{
			Logs:   "otel_logs",
			Traces: "otel_traces",
			Metrics: MetricCollectionsConfig{
				Gauge:                "otel_metrics_gauge",
				Sum:                  "otel_metrics_sum",
				Histogram:            "otel_metrics_histogram",
				ExponentialHistogram: "otel_metrics_exp_histogram",
				Summary:              "otel_metrics_summary",
			},
		},
		Indexes: IndexConfig{
			CreateOnStart: true,
			Logs: index.LogsIndexConfig{
				TimeRange:                 true,
				ServiceSeverityTime:       true,
				SeverityTime:              true,
				TraceID:                   true,
				AttributeWildcard:         false,
				ResourceAttributeWildcard: false,
				TTL:                       true,
			},
			Traces: index.TracesIndexConfig{
				TraceID:              true,
				SpanID:               true,
				ServiceTime:          true,
				ServiceOperationTime: true,
				StatusTime:           true,
				Duration:             false,
				RootSpans:            true,
				AttributeWildcard:    false,
				TTL:                  true,
			},
			Metrics: index.MetricsIndexConfig{
				MetricNameTime:    true,
				ServiceMetricTime: true,
				AttributeWildcard: false,
			},
		},
		TTL: 0,
		ConnectionPool: ConnectionPoolConfig{
			MaxPoolSize:            100,
			MinPoolSize:            0,
			MaxConnecting:          2,
			MaxIdleTime:            0,
			ConnectTimeout:         30 * time.Second,
			ServerSelectionTimeout: 30 * time.Second,
			HeartbeatInterval:      10 * time.Second,
		},
	}
}

var (
	errEmptyEndpoint    = errors.New("endpoint must not be empty")
	errInvalidMechanism = errors.New("invalid auth mechanism")
)

// Validate checks that the Config is coherent.
func (cfg *Config) Validate() error {
	if cfg.Endpoint == "" {
		return errEmptyEndpoint
	}

	if cfg.TTL < 0 {
		return fmt.Errorf("ttl must be zero or positive, got %s", cfg.TTL)
	}

	if cfg.Auth != nil {
		if err := cfg.validateAuth(); err != nil {
			return err
		}
	}

	return nil
}

func (cfg *Config) validateAuth() error {
	auth := cfg.Auth
	switch auth.Mechanism {
	case "SCRAM-SHA-1", "SCRAM-SHA-256":
		if auth.SCRAM == nil {
			return fmt.Errorf("%s requires scram configuration", auth.Mechanism)
		}
		if auth.SCRAM.Username == "" {
			return fmt.Errorf("%s requires scram.username", auth.Mechanism)
		}

	case "MONGODB-X509":
		if cfg.TLS.CertFile == "" {
			return errors.New("MONGODB-X509 requires tls.cert_file")
		}
		if cfg.TLS.KeyFile == "" {
			return errors.New("MONGODB-X509 requires tls.key_file")
		}
		// Enforce $external auth source
		if auth.AuthSource != "" && auth.AuthSource != "$external" {
			return fmt.Errorf("MONGODB-X509 requires auth_source to be \"$external\", got %q", auth.AuthSource)
		}

	case "GSSAPI":
		if auth.GSSAPI == nil {
			return errors.New("GSSAPI requires gssapi configuration")
		}
		if auth.GSSAPI.Username == "" {
			return errors.New("GSSAPI requires gssapi.username")
		}
		if auth.AuthSource != "" && auth.AuthSource != "$external" {
			return fmt.Errorf("GSSAPI requires auth_source to be \"$external\", got %q", auth.AuthSource)
		}

	case "PLAIN":
		if auth.PLAIN == nil {
			return errors.New("PLAIN requires plain configuration")
		}
		if auth.PLAIN.Username == "" {
			return errors.New("PLAIN requires plain.username")
		}
		if auth.AuthSource != "" && auth.AuthSource != "$external" {
			return fmt.Errorf("PLAIN requires auth_source to be \"$external\", got %q", auth.AuthSource)
		}

	case "MONGODB-AWS":
		if auth.AuthSource != "" && auth.AuthSource != "$external" {
			return fmt.Errorf("MONGODB-AWS requires auth_source to be \"$external\", got %q", auth.AuthSource)
		}
		if auth.AWS != nil && auth.AWS.AccessKeyID != "" && string(auth.AWS.SecretAccessKey) == "" {
			return errors.New("MONGODB-AWS: secret_access_key is required when access_key_id is set")
		}

	case "MONGODB-OIDC":
		if auth.AuthSource != "" && auth.AuthSource != "$external" {
			return fmt.Errorf("MONGODB-OIDC requires auth_source to be \"$external\", got %q", auth.AuthSource)
		}
		if auth.OIDC == nil {
			return errors.New("MONGODB-OIDC requires oidc configuration")
		}
		switch auth.OIDC.Provider {
		case "azure":
			if auth.OIDC.TokenResource == "" {
				return errors.New("MONGODB-OIDC with azure provider requires oidc.token_resource")
			}
		case "gcp":
			// no additional required fields
		case "custom":
			if auth.OIDC.TokenFilePath == "" {
				return errors.New("MONGODB-OIDC with custom provider requires oidc.token_file_path")
			}
		default:
			return fmt.Errorf("MONGODB-OIDC: unsupported provider %q, must be one of: azure, gcp, custom", auth.OIDC.Provider)
		}

	case "":
		return errors.New("auth.mechanism must not be empty")

	default:
		return fmt.Errorf("%w: %q, must be one of SCRAM-SHA-1, SCRAM-SHA-256, MONGODB-X509, GSSAPI, PLAIN, MONGODB-AWS, MONGODB-OIDC", errInvalidMechanism, auth.Mechanism)
	}

	return nil
}
