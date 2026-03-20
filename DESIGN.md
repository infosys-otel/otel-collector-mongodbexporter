# MongoDB Exporter — Design Document

Exporter for OpenTelemetry Collector that persists logs, metrics, and traces to MongoDB
(Community Edition and Atlas). This document covers configuration schema, authentication
mechanisms, data models, index strategy, write path, and file layout.

---

## 1. Component Identity

| Field           | Value                     |
|-----------------|---------------------------|
| Type            | `mongodb`                 |
| Package         | `mongodbexporter`         |
| Import path     | `github.com/open-telemetry/opentelemetry-collector-contrib/exporter/mongodbexporter` |
| Signals         | logs (alpha), metrics (alpha), traces (alpha) |
| Distribution    | contrib                   |
| Min MongoDB     | 5.0                       |

---

## 2. Architecture Overview

```
OTel Collector Pipeline
        │
        ▼
  mongodbExporter          ← shared: mongo.Client, connection pool, index setup
   ├── logsExporter        ← pushLogsData()   → otel_logs collection
   ├── metricsExporter     ← pushMetricsData() → otel_metrics_* collections
   └── tracesExporter      ← pushTracesData()  → otel_traces collection
```

A single `mongo.Client` is created at `Start()` and shared across all three signal
exporters. Each signal exporter holds its own collection handle(s). All writes use
`InsertMany` with `ordered=false` for throughput.

---

## 3. Configuration

### 3.1 Full Config Struct (Go)

```go
// Config defines configuration for the MongoDB exporter.
type Config struct {
    // --- Standard exporterhelper knobs ---
    exporterhelper.TimeoutConfig  `mapstructure:",squash"`
    configretry.BackOffConfig     `mapstructure:"retry_on_failure"`
    exporterhelper.QueueBatchConfig `mapstructure:"sending_queue"`

    // Endpoint is the MongoDB connection URI.
    // mongodb://host:port or mongodb+srv://cluster.mongodb.net for Atlas.
    // Credentials embedded in the URI are overridden by the Auth block if both are set.
    Endpoint string `mapstructure:"endpoint"`

    // Auth holds all authentication configuration.
    // Leave empty for unauthenticated access (development only).
    Auth *AuthConfig `mapstructure:"auth"`

    // TLS configures transport-level security.
    // For Atlas, TLS is always required and enabled automatically when
    // the mongodb+srv:// scheme is detected.
    TLS configtls.ClientConfig `mapstructure:"tls"`

    // Database is the MongoDB database to write into. Default: "otel".
    Database string `mapstructure:"database"`

    // Collections configures per-signal collection names.
    Collections CollectionsConfig `mapstructure:"collections"`

    // Indexes controls automatic index creation at startup.
    Indexes IndexConfig `mapstructure:"indexes"`

    // TTL is the document time-to-live. Zero means no expiry.
    // Applied as a TTL index on the timestamp field of each collection.
    // Example: "720h" = 30 days.
    TTL time.Duration `mapstructure:"ttl"`

    // ConnectionPool tunes the underlying mongo.Client pool.
    ConnectionPool ConnectionPoolConfig `mapstructure:"connection_pool"`
}
// Note: metrics always use MongoDB Time Series collections (MongoDB 5.0+).
// Five separate TS collections are created at Start(), one per OTel metric type.

// AuthConfig selects and configures a MongoDB authentication mechanism.
// Exactly one Mechanism must be specified; the corresponding sub-struct
// must be populated.
type AuthConfig struct {
    // Mechanism selects the authentication protocol.
    // Valid values: SCRAM-SHA-1, SCRAM-SHA-256, MONGODB-X509,
    //               GSSAPI, PLAIN, MONGODB-AWS, MONGODB-OIDC
    // Default when omitted: SCRAM-SHA-256
    Mechanism string `mapstructure:"mechanism"`

    // AuthSource is the database used for credential lookup.
    // Defaults to "admin" for password-based mechanisms.
    // For MONGODB-X509 it must be "$external".
    AuthSource string `mapstructure:"auth_source"`

    // SCRAM is used for SCRAM-SHA-1 and SCRAM-SHA-256.
    SCRAM *SCRAMConfig `mapstructure:"scram"`

    // X509 is used for MONGODB-X509 certificate authentication.
    X509 *X509Config `mapstructure:"x509"`

    // GSSAPI is used for Kerberos authentication (GSSAPI mechanism).
    GSSAPI *GSSAPIConfig `mapstructure:"gssapi"`

    // PLAIN is used for LDAP authentication (PLAIN mechanism).
    PLAIN *PLAINConfig `mapstructure:"plain"`

    // AWS is used for MONGODB-AWS (IAM role / EKS pod identity / EC2 instance profile).
    AWS *AWSAuthConfig `mapstructure:"aws"`

    // OIDC is used for MONGODB-OIDC (Azure Workload Identity, GCP, Custom providers).
    OIDC *OIDCConfig `mapstructure:"oidc"`
}

// SCRAMConfig holds username/password credentials for SCRAM-SHA-1 or SCRAM-SHA-256.
type SCRAMConfig struct {
    Username string              `mapstructure:"username"`
    Password configopaque.String `mapstructure:"password"`
}

// X509Config enables certificate-based authentication.
// The TLS block in Config must supply the client certificate and key.
// No additional fields are needed; the Subject of the client certificate
// is used as the MongoDB username.
type X509Config struct{}

// GSSAPIConfig holds Kerberos authentication settings (GSSAPI mechanism).
// Available on MongoDB Enterprise and Atlas.
type GSSAPIConfig struct {
    // ServiceName is the Kerberos service name. Default: "mongodb".
    ServiceName string `mapstructure:"service_name"`
    // ServiceHost overrides the hostname used for the Kerberos ticket.
    // Defaults to the hostname from the connection URI.
    ServiceHost string `mapstructure:"service_host"`
    // ServiceRealm is the Kerberos realm. Optional.
    ServiceRealm string `mapstructure:"service_realm"`
    // Username is the Kerberos principal (user@REALM).
    Username string `mapstructure:"username"`
    // Password is the Kerberos password. Optional when a keytab / ticket cache
    // is available in the environment.
    Password configopaque.String `mapstructure:"password"`
    // CanonicalizeHostName controls SRV / forward CNAME hostname canonicalization.
    // Valid values: "none" (default), "forward", "forwardAndReverse"
    CanonicalizeHostName string `mapstructure:"canonicalize_host_name"`
}

// PLAINConfig holds LDAP credentials (PLAIN mechanism).
// Available on MongoDB Enterprise and Atlas.
type PLAINConfig struct {
    Username string              `mapstructure:"username"`
    Password configopaque.String `mapstructure:"password"`
}

// AWSAuthConfig configures MONGODB-AWS authentication.
// Credential resolution order mirrors the AWS SDK default chain:
//   1. Explicit AccessKeyID / SecretAccessKey in config.
//   2. AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY environment variables.
//   3. EKS Pod Identity / IRSA (AWS_WEB_IDENTITY_TOKEN_FILE).
//   4. EC2 instance profile metadata endpoint.
type AWSAuthConfig struct {
    // AccessKeyID and SecretAccessKey are the static IAM credentials.
    // Leave empty to use the ambient credential chain (recommended for containers).
    AccessKeyID     string              `mapstructure:"access_key_id"`
    SecretAccessKey configopaque.String `mapstructure:"secret_access_key"`
    // SessionToken is required when using temporary credentials (STS AssumeRole).
    SessionToken configopaque.String `mapstructure:"session_token"`
}

// OIDCConfig configures MONGODB-OIDC (requires MongoDB 7.0+ or Atlas).
// Supports Azure Workload Identity, GCP Service Account,
// and any custom OIDC provider.
type OIDCConfig struct {
    // Provider selects the built-in workflow.
    // Valid values: "azure", "gcp", "custom"
    Provider string `mapstructure:"provider"`

    // ClientID is the OIDC client / application ID.
    // For Azure: the managed identity client ID.
    // For GCP: the service account email.
    // For custom: the registered client ID with the OIDC provider.
    ClientID string `mapstructure:"client_id"`

    // TokenResource is the Azure resource URI for which the token is requested.
    // Required for Provider="azure". Example: "https://management.azure.com/"
    TokenResource string `mapstructure:"token_resource"`

    // TokenFilePath is the path to a file containing the OIDC token.
    // Used for custom providers or Kubernetes-projected service account tokens.
    TokenFilePath string `mapstructure:"token_file_path"`
}

// CollectionsConfig holds the collection name for each signal and metric type.
type CollectionsConfig struct {
    Logs    string `mapstructure:"logs"`    // default: otel_logs
    Traces  string `mapstructure:"traces"`  // default: otel_traces
    Metrics MetricCollectionsConfig `mapstructure:"metrics"`
}

// MetricCollectionsConfig maps each OTel metric type to a collection name.
type MetricCollectionsConfig struct {
    Gauge                string `mapstructure:"gauge"`                 // default: otel_metrics_gauge
    Sum                  string `mapstructure:"sum"`                   // default: otel_metrics_sum
    Histogram            string `mapstructure:"histogram"`             // default: otel_metrics_histogram
    ExponentialHistogram string `mapstructure:"exponential_histogram"` // default: otel_metrics_exp_histogram
    Summary              string `mapstructure:"summary"`               // default: otel_metrics_summary
}

// IndexConfig controls automatic index creation for all three signals.
// All built-in indexes default to enabled. Operators can toggle individual indexes
// off to reduce write overhead, or add custom indexes for their attribute keyspace.
type IndexConfig struct {
    // CreateOnStart instructs the exporter to ensure all configured indexes exist
    // when Start() is called. Uses CreateMany with a no-op if the index already exists.
    // Default: true
    CreateOnStart bool `mapstructure:"create_on_start"`

    // Logs configures indexes on the logs collection.
    Logs LogsIndexConfig `mapstructure:"logs"`

    // Traces configures indexes on the traces collection.
    Traces TracesIndexConfig `mapstructure:"traces"`

    // Metrics configures secondary indexes on all five metric Time Series collections.
    Metrics MetricsIndexConfig `mapstructure:"metrics"`
}

// LogsIndexConfig selects which built-in indexes are created on otel_logs,
// and allows adding custom indexes.
type LogsIndexConfig struct {
    // TimeRange enables { timestamp: -1 }.
    // Fallback for unfiltered time-range scans. Default: true.
    TimeRange bool `mapstructure:"time_range"`

    // ServiceSeverityTime enables { "resource.attributes.service.name": 1, severity_number: 1, timestamp: -1 }.
    // Covers service-only and service+severity time-range queries via index prefix.
    // Default: true.
    ServiceSeverityTime bool `mapstructure:"service_severity_time"`

    // SeverityTime enables { severity_number: 1, timestamp: -1 }.
    // For cross-service severity queries (e.g. all ERROR logs). Default: true.
    SeverityTime bool `mapstructure:"severity_time"`

    // TraceID enables { trace_id: 1 } with sparse: true.
    // For cross-signal log→trace correlation. Default: true.
    TraceID bool `mapstructure:"trace_id"`

    // AttributeWildcard enables { "attributes.$**": 1 }.
    // Allows ad-hoc equality/range queries on any log attribute key.
    // Increases index size and write latency. Default: false.
    AttributeWildcard bool `mapstructure:"attribute_wildcard"`

    // ResourceAttributeWildcard enables { "resource.attributes.$**": 1 }.
    // Allows ad-hoc queries on any resource attribute (e.g. k8s.namespace.name).
    // Default: false.
    ResourceAttributeWildcard bool `mapstructure:"resource_attribute_wildcard"`

    // TTL enables a TTL index { timestamp: 1 } with expireAfterSeconds derived from
    // Config.TTL. Ignored when Config.TTL == 0. Default: true.
    TTL bool `mapstructure:"ttl"`

    // Custom defines additional user-specified indexes beyond the built-ins.
    Custom []CustomIndexSpec `mapstructure:"custom"`
}

// TracesIndexConfig selects which built-in indexes are created on otel_traces.
type TracesIndexConfig struct {
    // TraceID enables { trace_id: 1 }.
    // Required for trace assembly (fetch all spans of a trace). Default: true.
    TraceID bool `mapstructure:"trace_id"`

    // SpanID enables { span_id: 1 }.
    // For single-span lookup and parent-span resolution. Default: true.
    SpanID bool `mapstructure:"span_id"`

    // ServiceTime enables { "resource.attributes.service.name": 1, start_time: -1 }.
    // For per-service trace list views. Default: true.
    ServiceTime bool `mapstructure:"service_time"`

    // ServiceOperationTime enables { "resource.attributes.service.name": 1, name: 1, start_time: -1 }.
    // For per-operation P99 latency queries within a service. Default: true.
    ServiceOperationTime bool `mapstructure:"service_operation_time"`

    // StatusTime enables { "status.code": 1, start_time: -1 }.
    // For filtering error/ok spans across all services. Default: true.
    StatusTime bool `mapstructure:"status_time"`

    // Duration enables { duration_ns: -1 }.
    // For "find slowest N spans" queries. High write overhead (every span updates this).
    // Default: false.
    Duration bool `mapstructure:"duration"`

    // RootSpans enables { start_time: -1 } with partialFilterExpression: { parent_span_id: "" }.
    // Targets only root spans; much smaller than a full start_time index.
    // Default: true.
    RootSpans bool `mapstructure:"root_spans"`

    // AttributeWildcard enables { "attributes.$**": 1 }.
    // Default: false.
    AttributeWildcard bool `mapstructure:"attribute_wildcard"`

    // TTL enables { start_time: 1 } expireAfterSeconds. Default: true.
    TTL bool `mapstructure:"ttl"`

    // Custom defines additional user-specified indexes.
    Custom []CustomIndexSpec `mapstructure:"custom"`
}

// MetricsIndexConfig selects secondary indexes on each Time Series metric collection.
// MongoDB's TS bucket index on (meta, timestamp) is created automatically;
// these are additional secondary indexes for finer-grained queries.
type MetricsIndexConfig struct {
    // MetricNameTime enables { "meta.metric_name": 1, timestamp: 1 }.
    // For fetching a specific metric's time series across all label combinations.
    // Default: true.
    MetricNameTime bool `mapstructure:"metric_name_time"`

    // ServiceMetricTime enables { "meta.resource.service\.name": 1, "meta.metric_name": 1, timestamp: 1 }.
    // For per-service metric queries (most common dashboard pattern). Default: true.
    ServiceMetricTime bool `mapstructure:"service_metric_time"`

    // AttributeWildcard enables { "meta.attributes.$**": 1 }.
    // Allows ad-hoc queries on any metric label. Default: false.
    AttributeWildcard bool `mapstructure:"attribute_wildcard"`

    // Custom defines additional user-specified indexes.
    Custom []CustomIndexSpec `mapstructure:"custom"`
}

// CustomIndexSpec defines a user-supplied MongoDB index to create alongside built-ins.
type CustomIndexSpec struct {
    // Name is the index name as stored in MongoDB. Required; must be unique per collection.
    Name string `mapstructure:"name"`

    // Keys defines the ordered key pattern for the index.
    Keys []IndexKey `mapstructure:"keys"`

    // Unique creates a unique index. Default: false.
    Unique bool `mapstructure:"unique"`

    // Sparse omits null / missing field values from the index. Default: false.
    Sparse bool `mapstructure:"sparse"`

    // PartialFilter is a JSON-encoded MongoDB filter document that restricts
    // which documents are indexed. Example: "{\"status.code\":{\"$eq\":2}}"
    PartialFilter string `mapstructure:"partial_filter"`

    // ExpireAfterSeconds creates a TTL index on the first key field.
    // 0 means no TTL. Mutually exclusive with Unique.
    ExpireAfterSeconds int32 `mapstructure:"expire_after_seconds"`
}

// IndexKey is a single field in a compound index key pattern.
type IndexKey struct {
    // Field is the dot-notation path. Example: "resource.attributes.service.name"
    Field string `mapstructure:"field"`

    // Order is 1 (ascending) or -1 (descending). Default: 1.
    Order int `mapstructure:"order"`
}

// ConnectionPoolConfig exposes tunable parameters of the mongo.Client pool.
type ConnectionPoolConfig struct {
    // MaxPoolSize is the max number of connections per host. Default: 100.
    MaxPoolSize uint64 `mapstructure:"max_pool_size"`
    // MinPoolSize is the min number of idle connections per host. Default: 0.
    MinPoolSize uint64 `mapstructure:"min_pool_size"`
    // MaxConnecting is the max number of simultaneous connection establishment attempts. Default: 2.
    MaxConnecting uint64 `mapstructure:"max_connecting"`
    // MaxIdleTime is how long a connection may remain idle before being closed. Default: 0 (disabled).
    MaxIdleTime time.Duration `mapstructure:"max_idle_time"`
    // ConnectTimeout is the timeout for establishing a new connection. Default: 30s.
    ConnectTimeout time.Duration `mapstructure:"connect_timeout"`
    // ServerSelectionTimeout is the max time to wait for a suitable server. Default: 30s.
    ServerSelectionTimeout time.Duration `mapstructure:"server_selection_timeout"`
    // HeartbeatInterval controls how often the driver checks server health. Default: 10s.
    HeartbeatInterval time.Duration `mapstructure:"heartbeat_interval"`
    // Compressors specifies wire-protocol compression.
    // Valid values: "snappy", "zlib", "zstd". Empty = no compression.
    Compressors []string `mapstructure:"compressors"`
}
```

---

### 3.2 Example Configurations

#### Community Edition — SCRAM-SHA-256 (most common)

```yaml
exporters:
  mongodb:
    endpoint: mongodb://localhost:27017
    auth:
      mechanism: SCRAM-SHA-256
      scram:
        username: otel
        password: ${env:MONGO_PASSWORD}
    database: otel
    ttl: 720h            # 30 days
    retry_on_failure:
      enabled: true
    sending_queue:
      enabled: true
      num_consumers: 10
      queue_size: 5000
    indexes:
      create_on_start: true
      # All built-in indexes are on by default; nothing to specify unless overriding.
```

#### Disabling expensive indexes and adding a custom one

```yaml
exporters:
  mongodb:
    endpoint: mongodb://localhost:27017
    auth:
      mechanism: SCRAM-SHA-256
      scram:
        username: otel
        password: ${env:MONGO_PASSWORD}
    database: otel
    ttl: 720h
    indexes:
      create_on_start: true
      logs:
        # Turn off wildcard indexes (default off, shown here for clarity)
        attribute_wildcard: false
        resource_attribute_wildcard: false
        # Add a custom index for k8s namespace queries
        custom:
          - name: otel_logs_k8s_ns_time
            keys:
              - field: "resource.attributes.k8s.namespace.name"
                order: 1
              - field: "timestamp"
                order: -1
      traces:
        # Disable the global duration index (high write overhead, rarely needed)
        duration: false
        # Add a custom partial index for error spans only — smaller than status_time
        custom:
          - name: otel_traces_errors_time
            keys:
              - field: "start_time"
                order: -1
            partial_filter: "{\"status.code\":{\"$eq\":2}}"
      metrics:
        attribute_wildcard: false
        # Index on a specific label that is always present in this deployment
        custom:
          - name: otel_metrics_region_name_time
            keys:
              - field: "meta.attributes.cloud.region"
                order: 1
              - field: "meta.metric_name"
                order: 1
              - field: "timestamp"
                order: 1
```

#### Community Edition — X.509 Certificate Auth

```yaml
exporters:
  mongodb:
    endpoint: mongodb://mongo.internal:27017
    auth:
      mechanism: MONGODB-X509
      auth_source: "$external"
    tls:
      cert_file: /etc/ssl/client.crt
      key_file:  /etc/ssl/client.key
      ca_file:   /etc/ssl/ca.crt
    database: otel
```

#### Community Edition — Kerberos (GSSAPI, Enterprise)

```yaml
exporters:
  mongodb:
    endpoint: mongodb://mongo.corp.example.com:27017
    auth:
      mechanism: GSSAPI
      auth_source: "$external"
      gssapi:
        service_name: mongodb
        username: otel@CORP.EXAMPLE.COM
        canonicalize_host_name: forward
    database: otel
```

#### Community Edition / Atlas — LDAP (PLAIN, Enterprise)

```yaml
exporters:
  mongodb:
    endpoint: mongodb://ldap-proxy.example.com:27017
    auth:
      mechanism: PLAIN
      auth_source: "$external"
      plain:
        username: cn=otel,ou=svc,dc=example,dc=com
        password: ${env:LDAP_PASSWORD}
    tls:
      insecure_skip_verify: false
      ca_file: /etc/ssl/ca.crt
    database: otel
```

#### Atlas — SCRAM-SHA-256 (SRV connection string)

```yaml
exporters:
  mongodb:
    endpoint: mongodb+srv://cluster0.abcde.mongodb.net
    auth:
      mechanism: SCRAM-SHA-256
      scram:
        username: otel_writer
        password: ${env:ATLAS_PASSWORD}
    database: otel
    tls: {}              # TLS is implicit for mongodb+srv://; block is optional
```

#### Atlas — AWS IAM (MONGODB-AWS, pod identity / IRSA)

```yaml
exporters:
  mongodb:
    endpoint: mongodb+srv://cluster0.abcde.mongodb.net
    auth:
      mechanism: MONGODB-AWS
      auth_source: "$external"
      # No explicit credentials — uses EKS IRSA / pod identity from environment
    database: otel
```

#### Atlas — AWS IAM with static credentials (not recommended for production)

```yaml
exporters:
  mongodb:
    endpoint: mongodb+srv://cluster0.abcde.mongodb.net
    auth:
      mechanism: MONGODB-AWS
      auth_source: "$external"
      aws:
        access_key_id:     ${env:AWS_ACCESS_KEY_ID}
        secret_access_key: ${env:AWS_SECRET_ACCESS_KEY}
        session_token:     ${env:AWS_SESSION_TOKEN}
    database: otel
```

#### Atlas — Azure Workload Identity (MONGODB-OIDC)

```yaml
exporters:
  mongodb:
    endpoint: mongodb+srv://cluster0.abcde.mongodb.net
    auth:
      mechanism: MONGODB-OIDC
      auth_source: "$external"
      oidc:
        provider: azure
        client_id: "00000000-0000-0000-0000-000000000000"   # managed identity client ID
        token_resource: "https://management.azure.com/"
    database: otel
```

#### Atlas — GCP Workload Identity (MONGODB-OIDC)

```yaml
exporters:
  mongodb:
    endpoint: mongodb+srv://cluster0.abcde.mongodb.net
    auth:
      mechanism: MONGODB-OIDC
      auth_source: "$external"
      oidc:
        provider: gcp
        client_id: otel-sa@my-project.iam.gserviceaccount.com
    database: otel
```

---

## 4. Authentication Mechanisms Reference

| Mechanism       | Community | Atlas | Notes |
|-----------------|-----------|-------|-------|
| SCRAM-SHA-256   | ✓         | ✓     | Default since MongoDB 4.0; preferred over SHA-1 |
| SCRAM-SHA-1     | ✓         | ✓     | Legacy; use only when required by the server |
| MONGODB-X509    | ✓         | ✓     | TLS client cert; `auth_source` must be `$external` |
| GSSAPI          | Enterprise | ✓    | Kerberos; requires OS Kerberos config (krb5.conf) |
| PLAIN           | Enterprise | ✓    | LDAP proxy; `auth_source` must be `$external` |
| MONGODB-AWS     | ✓ (4.4+)  | ✓    | IAM role / STS temporary creds; no password needed |
| MONGODB-OIDC    | ✓ (7.0+)  | ✓    | Azure AD, GCP SA, custom OIDC; `auth_source=$external` |

### Mechanism selection logic in `Validate()`

```
if Auth == nil                → unauthenticated (warn in logs)
if Auth.Mechanism == ""       → default to SCRAM-SHA-256
if MONGODB-X509               → require TLS.CertFile + TLS.KeyFile
                              → set AuthSource = "$external"
if GSSAPI / PLAIN / MONGODB-AWS / MONGODB-OIDC
                              → require AuthSource = "$external"
if MONGODB-AWS and AccessKeyID set → require SecretAccessKey
if MONGODB-OIDC               → require Provider ∈ {azure, gcp, custom}
                              → azure requires TokenResource
                              → custom requires TokenFilePath
if mongodb+srv:// scheme      → TLS is implicitly enabled (driver enforces this)
```

---

## 5. Data Models

### 5.1 Logs (`otel_logs`)

Each `plog.LogRecord` maps to one BSON document.

```
{
  "_id":                 ObjectId           (auto-generated)
  "timestamp":           Date               plog.LogRecord.Timestamp()
  "observed_timestamp":  Date               plog.LogRecord.ObservedTimestamp()
  "severity_number":     Int32              plog.LogRecord.SeverityNumber()
  "severity_text":       String             plog.LogRecord.SeverityText()
  "body":                Mixed              pcommon.Value → bsonValue()
                                              String  → string
                                              Int     → int64
                                              Double  → float64
                                              Bool    → bool
                                              Map     → bson.D
                                              Slice   → bson.A
                                              Bytes   → Binary
  "attributes":          Document           pcommon.Map → bson.D (key=string, value=bsonValue())
  "dropped_attributes_count": Int32
  "flags":               Int32              plog.LogRecord.Flags()
  "trace_id":            String             hex-encoded 16-byte TraceID ("" if zero)
  "span_id":             String             hex-encoded 8-byte SpanID  ("" if zero)
  "resource": {
    "schema_url":        String
    "attributes":        Document
    "dropped_attributes_count": Int32
  }
  "scope": {
    "name":              String
    "version":           String
    "schema_url":        String
    "attributes":        Document
    "dropped_attributes_count": Int32
  }
}
```

### 5.2 Traces (`otel_traces`)

Each `ptrace.Span` maps to one BSON document.

```
{
  "_id":                 ObjectId
  "trace_id":            String             hex-encoded 16-byte
  "span_id":             String             hex-encoded 8-byte
  "parent_span_id":      String             "" if root span
  "trace_state":         String
  "flags":               Int32
  "name":                String
  "kind":                Int32              ptrace.SpanKind (0–5)
  "start_time":          Date               ptrace.Span.StartTimestamp()
  "end_time":            Date               ptrace.Span.EndTimestamp()
  "duration_ns":         Int64              end_time - start_time in nanoseconds
  "status": {
    "code":              Int32              ptrace.StatusCode
    "message":           String
  }
  "attributes":          Document
  "dropped_attributes_count": Int32
  "events": [
    {
      "timestamp":       Date
      "name":            String
      "attributes":      Document
      "dropped_attributes_count": Int32
    }
  ]
  "dropped_events_count": Int32
  "links": [
    {
      "trace_id":        String
      "span_id":         String
      "trace_state":     String
      "attributes":      Document
      "dropped_attributes_count": Int32
      "flags":           Int32
    }
  ]
  "dropped_links_count": Int32
  "resource": { "schema_url": String, "attributes": Document, "dropped_attributes_count": Int32 }
  "scope":    { "name": String, "version": String, "schema_url": String,
                "attributes": Document, "dropped_attributes_count": Int32 }
}
```

### 5.3 Metrics — Time Series Collections (always)

All five metric collections are created as MongoDB
[Time Series collections](https://www.mongodb.com/docs/manual/core/timeseries-collections/).

| TS parameter      | Value                  | Reason                                            |
|-------------------|------------------------|---------------------------------------------------|
| `timeField`       | `"timestamp"`          | Primary time dimension                            |
| `metaField`       | `"meta"`               | Carries all grouping dimensions (series identity) |
| `granularity`     | `"seconds"`            | Matches typical OTel scrape intervals             |
| `expireAfterSeconds` | from `Config.TTL`   | Replaces a manual TTL index; 0 = no expiry        |

The `meta` sub-document encodes the full series identity so MongoDB can pack data
points for the same series into the same bucket:

```
meta: {
  metric_name:   String      // e.g. "http.server.duration"
  metric_unit:   String
  resource: {                // flattened from pcommon.Resource.Attributes
    "service.name":    String
    "service.version": String
    ...any resource attribute...
  }
  scope_name:    String      // pcommon.InstrumentationScope.Name
  scope_version: String
  attributes: {              // data-point label set
    "http.method":  String
    "http.status_code": Int
    ...any data-point attribute...
  }
}
```

The remaining fields (value, count, buckets, etc.) sit at the document root alongside
`timestamp` as measurement fields — they are NOT inside `meta`.

Five separate collections, one document per data point:

#### Gauge (`otel_metrics_gauge`) and Sum (`otel_metrics_sum`)

```
{
  "_id":                 ObjectId
  "timestamp":           Date               DataPoint.Timestamp()
  "start_timestamp":     Date               DataPoint.StartTimestamp()  (Sum only)
  "metric_name":         String
  "metric_description":  String
  "metric_unit":         String
  "value":               Double | Int64     NumberDataPoint.DoubleValue / IntValue
  "flags":               Int32
  "is_monotonic":        Bool               (Sum only)
  "aggregation_temporality": Int32          (Sum only) DELTA=1, CUMULATIVE=2
  "exemplars": [
    {
      "timestamp":       Date
      "value":           Double | Int64
      "trace_id":        String
      "span_id":         String
      "filtered_attributes": Document
    }
  ]
  "attributes":          Document
  "resource": { ... }
  "scope":    { ... }
}
```

#### Histogram (`otel_metrics_histogram`)

```
{
  "_id":                 ObjectId
  "timestamp":           Date
  "start_timestamp":     Date
  "metric_name":         String
  "metric_description":  String
  "metric_unit":         String
  "aggregation_temporality": Int32
  "count":               Int64
  "sum":                 Double             (optional)
  "min":                 Double             (optional, when HasMin)
  "max":                 Double             (optional, when HasMax)
  "bucket_counts":       Array[Int64]       length = len(explicit_bounds) + 1
  "explicit_bounds":     Array[Double]
  "flags":               Int32
  "exemplars":           Array[Exemplar]
  "attributes":          Document
  "resource": { ... }
  "scope":    { ... }
}
```

#### ExponentialHistogram (`otel_metrics_exp_histogram`)

```
{
  "_id":                 ObjectId
  "timestamp":           Date
  "start_timestamp":     Date
  "metric_name":         String
  "metric_description":  String
  "metric_unit":         String
  "aggregation_temporality": Int32
  "count":               Int64
  "sum":                 Double             (optional)
  "min":                 Double             (optional)
  "max":                 Double             (optional)
  "scale":               Int32
  "zero_count":          Int64
  "zero_threshold":      Double
  "positive": {
    "offset":            Int32
    "bucket_counts":     Array[Int64]
  }
  "negative": {
    "offset":            Int32
    "bucket_counts":     Array[Int64]
  }
  "flags":               Int32
  "exemplars":           Array[Exemplar]
  "attributes":          Document
  "resource": { ... }
  "scope":    { ... }
}
```

#### Summary (`otel_metrics_summary`)

```
{
  "_id":                 ObjectId
  "timestamp":           Date
  "start_timestamp":     Date
  "metric_name":         String
  "metric_description":  String
  "metric_unit":         String
  "count":               Int64
  "sum":                 Double
  "quantile_values": [
    { "quantile": Double, "value": Double }
  ]
  "flags":               Int32
  "attributes":          Document
  "resource": { ... }
  "scope":    { ... }
}
```

---

## 6. Index Design

### 6.0 Principles

**ESR Rule** — compound indexes follow the Equality → Sort → Range field order.
This ensures the index can eliminate the maximum number of documents at each stage.

**Prefix coverage** — a compound index `{A: 1, B: 1, C: -1}` is also used for queries
on `{A}` or `{A, B}` alone. Where one index's prefix subsumes another, the redundant
shorter index is not created.

**Write overhead** — every additional index adds one write per inserted document.
Indexes that serve only rare/ad-hoc queries (wildcard, duration sort) default to `false`.

**Naming convention** — all built-in index names are prefixed `otel_` to avoid conflicts
with any user-defined indexes. Names follow the pattern `otel_<signal>_<description>`.

**Creation** — all indexes are created via `collection.Indexes().CreateMany()` at
`Start()` when `indexes.create_on_start: true`. If an index with the same name and key
pattern already exists, MongoDB returns success without rebuilding it (idempotent).

**TTL indexes** — created only when `Config.TTL > 0`. The expiry field is ascending
(`1`) as MongoDB requires for TTL indexes.

---

### 6.1 Logs (`otel_logs`)

#### Built-in indexes

**`otel_logs_time`** — config toggle: `indexes.logs.time_range`
```
Keys:    { "timestamp": -1 }
Type:    Regular
Default: ON
```
- Fallback for time-range scans with no other equality filter.
- Selectivity: low on its own; useful when no other predicate narrows the result set.
- Queries served: `find({}).sort({timestamp:-1})`, `find({timestamp:{$gte:T1,$lt:T2}})`

---

**`otel_logs_svc_sev_time`** — config toggle: `indexes.logs.service_severity_time`
```
Keys:    { "resource.attributes.service.name": 1, "severity_number": 1, "timestamp": -1 }
Type:    Regular
Default: ON
```
- ESR: `service.name` (E, high cardinality) → `severity_number` (E, low cardinality 0–24) → `timestamp` (S/R).
- Index prefix `{ service.name: 1 }` also satisfies queries that filter only on service, so a separate `{service.name, timestamp}` index is not needed.
- Index prefix `{ service.name: 1, severity_number: 1 }` covers the common "show all ERRORs for service X" dashboard panel.
- Queries served:
  - `find({"resource.attributes.service.name":"svc"}).sort({timestamp:-1})`
  - `find({"resource.attributes.service.name":"svc","severity_number":{$gte:9}}).sort({timestamp:-1})`

---

**`otel_logs_sev_time`** — config toggle: `indexes.logs.severity_time`
```
Keys:    { "severity_number": 1, "timestamp": -1 }
Type:    Regular
Default: ON
```
- ESR: `severity_number` (E) → `timestamp` (S/R).
- Needed for cross-service severity queries; NOT covered by `otel_logs_svc_sev_time`
  because that index starts with `service.name`.
- Queries served: `find({severity_number:{$gte:9}}).sort({timestamp:-1})`

---

**`otel_logs_traceid`** — config toggle: `indexes.logs.trace_id`
```
Keys:    { "trace_id": 1 }
Type:    Sparse  (documents where trace_id == "" are excluded)
Default: ON
```
- Selectivity: very high (trace IDs are pseudo-unique).
- Sparse avoids indexing the ~50 % of log records that carry no trace context, keeping
  index size roughly proportional to traced traffic.
- Queries served: `find({"trace_id":"abc123..."})`  (cross-signal correlation)

---

**`otel_logs_attr_wildcard`** — config toggle: `indexes.logs.attribute_wildcard`
```
Keys:    { "attributes.$**": 1 }
Type:    Wildcard
Default: OFF
```
- Indexes every leaf field under `attributes` automatically.
- Enables ad-hoc equality/range queries on any attribute without a dedicated index.
- Trade-off: each document insert writes one index entry per attribute key present.
  For logs with 20 attributes this adds 20 index writes per document. Enable only when
  arbitrary attribute filtering is a regular query pattern.
- Queries served: `find({"attributes.http.method":"GET"})`,
  `find({"attributes.http.status_code":{$gte:500}})`

---

**`otel_logs_res_attr_wildcard`** — config toggle: `indexes.logs.resource_attribute_wildcard`
```
Keys:    { "resource.attributes.$**": 1 }
Type:    Wildcard
Default: OFF
```
- Same trade-off as attribute wildcard, but for resource attributes.
- Useful when the deployment runs many different services/namespaces and ad-hoc queries
  on `k8s.namespace.name`, `host.name`, `cloud.region`, etc. are common.
- Queries served: `find({"resource.attributes.k8s.namespace.name":"prod"})`

---

**`otel_logs_ttl`** — config toggle: `indexes.logs.ttl`
```
Keys:              { "timestamp": 1 }
Type:              TTL
expireAfterSeconds: Config.TTL (seconds)
Default:           ON when Config.TTL > 0, otherwise not created
```

---

#### Index query-pattern matrix (logs)

| Query pattern                                              | Index used                     |
|------------------------------------------------------------|--------------------------------|
| Recent logs (no filter)                                    | `otel_logs_time`               |
| Logs for service X                                         | `otel_logs_svc_sev_time` (prefix) |
| Errors for service X                                       | `otel_logs_svc_sev_time`       |
| All ERROR+ logs across all services                        | `otel_logs_sev_time`           |
| Logs for trace ID T                                        | `otel_logs_traceid`            |
| Logs with `attributes.http.method = GET`                   | `otel_logs_attr_wildcard` (if ON), else COLLSCAN |
| Logs from `resource.attributes.k8s.namespace.name = prod`  | `otel_logs_res_attr_wildcard` (if ON), else COLLSCAN |
| Custom: logs for k8s namespace (always present)            | user-defined custom index      |

---

### 6.2 Traces (`otel_traces`)

#### Built-in indexes

**`otel_traces_traceid`** — config toggle: `indexes.traces.trace_id`
```
Keys:    { "trace_id": 1 }
Type:    Regular
Default: ON
```
- The single most critical index: assembles all spans of a trace.
- Selectivity: very high.
- Queries served: `find({"trace_id":"abc123..."})`

---

**`otel_traces_spanid`** — config toggle: `indexes.traces.span_id`
```
Keys:    { "span_id": 1 }
Type:    Regular
Default: ON
```
- For single-span lookup and parent-span resolution (Jaeger-style UI).
- Not marked `unique` because a span may be re-exported on retry; a unique constraint
  would cause write failures that are hard to recover from.
- Queries served: `find({"span_id":"def456..."})`

---

**`otel_traces_svc_time`** — config toggle: `indexes.traces.service_time`
```
Keys:    { "resource.attributes.service.name": 1, "start_time": -1 }
Type:    Regular
Default: ON
```
- ESR: service name (E) → start_time (S/R).
- Powers the "recent traces for service X" list view.
- Cannot be subsumed by `otel_traces_svc_op_time` because that index has `name`
  (operation) between service and start_time, breaking the sort without an equality
  predicate on `name`.
- Queries served: `find({"resource.attributes.service.name":"svc"}).sort({start_time:-1})`

---

**`otel_traces_svc_op_time`** — config toggle: `indexes.traces.service_operation_time`
```
Keys:    { "resource.attributes.service.name": 1, "name": 1, "start_time": -1 }
Type:    Regular
Default: ON
```
- ESR: service (E) → operation name (E) → start_time (S/R).
- Powers P99 / P95 latency analysis per operation per service (aggregation pipeline
  with `$group` on this index avoids a collection scan).
- Queries served:
  - `find({"resource.attributes.service.name":"svc","name":"GET /api"}).sort({start_time:-1})`
  - Aggregation: `$match {svc, name} | $sort {start_time} | $group {p99: $percentile duration_ns}`

---

**`otel_traces_status_time`** — config toggle: `indexes.traces.status_time`
```
Keys:    { "status.code": 1, "start_time": -1 }
Type:    Regular
Default: ON
```
- ESR: status.code (E, cardinality 3) → start_time (S/R).
- Low cardinality on status.code means this index is only highly selective when
  combined with the time range. Works well for "show me all errors in the last 1 hour."
- Queries served: `find({"status.code":2}).sort({start_time:-1})`

---

**`otel_traces_duration`** — config toggle: `indexes.traces.duration`
```
Keys:    { "duration_ns": -1 }
Type:    Regular
Default: OFF
```
- For "find the N slowest spans" queries (no equality predicate, just sort + limit).
- High write overhead because every insert must update this index.
- The same query can be answered with an in-memory sort on small datasets.
- Enable only when "top slow spans" is a first-class UI feature.
- Queries served: `find({}).sort({duration_ns:-1}).limit(100)`

---

**`otel_traces_root_time`** — config toggle: `indexes.traces.root_spans`
```
Keys:                   { "start_time": -1 }
Type:                   Partial
partialFilterExpression: { "parent_span_id": { "$eq": "" } }
Default:                ON
```
- Indexes only root spans (spans where `parent_span_id` is empty string).
- Root spans are typically ~1/N of all spans (where N = average trace depth).
  For a system with average depth 10, this index is ~10× smaller than a full
  `start_time` index, while serving the entire "trace list" view.
- Queries served: `find({"parent_span_id":""}).sort({start_time:-1})`

---

**`otel_traces_attr_wildcard`** — config toggle: `indexes.traces.attribute_wildcard`
```
Keys:    { "attributes.$**": 1 }
Type:    Wildcard
Default: OFF
```
- Same trade-off as the log attribute wildcard.
- Queries served: `find({"attributes.http.url":{$regex:"^/api/users"}})`

---

**`otel_traces_ttl`** — config toggle: `indexes.traces.ttl`
```
Keys:              { "start_time": 1 }
Type:              TTL
expireAfterSeconds: Config.TTL (seconds)
Default:           ON when Config.TTL > 0
```

---

#### Index query-pattern matrix (traces)

| Query pattern                                              | Index used                          |
|------------------------------------------------------------|-------------------------------------|
| All spans for trace ID T                                   | `otel_traces_traceid`               |
| Single span by span ID                                     | `otel_traces_spanid`                |
| Recent traces for service X                                | `otel_traces_svc_time`              |
| P99 latency for operation O in service X                   | `otel_traces_svc_op_time`           |
| All error spans                                            | `otel_traces_status_time`           |
| Trace list (root spans only)                               | `otel_traces_root_time` (partial)   |
| Top N slowest spans globally                               | `otel_traces_duration` (if ON), else in-memory sort |
| Spans with `attributes.db.system = mongodb`                | `otel_traces_attr_wildcard` (if ON) |

---

### 6.3 Metrics (`otel_metrics_*`)

#### Time Series bucket index (automatic, not configurable)

MongoDB automatically creates and maintains the internal bucket index when a Time Series
collection is created. Its effective key pattern is:

```
{ "meta": 1, "control.min.timestamp": 1, "control.max.timestamp": 1 }
```

This index supports:
- Queries that filter on any combination of `meta` sub-fields **and** a timestamp range,
  because MongoDB decompresses only the matching buckets.
- It does NOT efficiently support queries on individual `meta` sub-fields (e.g. only
  `meta.metric_name`) because the full `meta` document must match the index prefix.

The secondary indexes below are created **in addition** to the automatic bucket index.

#### Secondary indexes (all five metric TS collections)

**`otel_metrics_name_time`** — config toggle: `indexes.metrics.metric_name_time`
```
Keys:    { "meta.metric_name": 1, "timestamp": 1 }
Type:    Regular (secondary on TS collection)
Default: ON
```
- Allows fetching all data points for a specific metric name across all label
  combinations and services.
- MongoDB 5.0+ supports secondary indexes on measurement fields and `meta` sub-fields
  in TS collections.
- Queries served:
  - `find({"meta.metric_name":"http.server.duration"}).sort({timestamp:1})`
  - Aggregation: `$match {metric_name} | $group {avg by time bucket}`

---

**`otel_metrics_svc_name_time`** — config toggle: `indexes.metrics.service_metric_time`
```
Keys:    { "meta.resource.service\.name": 1, "meta.metric_name": 1, "timestamp": 1 }
Type:    Regular (secondary on TS collection)
Default: ON
```
- ESR: service name (E) → metric name (E) → timestamp (S/R).
- Most common dashboard query pattern: "show me metric M for service S over the last hour."
- The prefix `{ "meta.resource.service.name": 1 }` also covers "all metrics for service S."
- Note: the dot in `service.name` is an actual field name with a dot character. The
  Go driver handles this transparently; in raw BSON the key is the literal string
  `"service.name"` inside the `meta.resource` document.
- Queries served:
  - `find({"meta.resource.service\.name":"svc","meta.metric_name":"http.requests"})`
  - Aggregation pipeline with `$match` on service + metric + time range

---

**`otel_metrics_attr_wildcard`** — config toggle: `indexes.metrics.attribute_wildcard`
```
Keys:    { "meta.attributes.$**": 1 }
Type:    Wildcard (secondary on TS collection)
Default: OFF
```
- Covers ad-hoc queries on any data-point label (e.g. `http.method`, `cloud.region`).
- Wildcard indexes on `meta` sub-fields are supported in MongoDB 5.0+ TS secondary indexes.
- Queries served: `find({"meta.attributes.http.method":"GET","meta.metric_name":"X"})`

---

#### Index query-pattern matrix (metrics)

| Query pattern                                                         | Index used                        |
|-----------------------------------------------------------------------|-----------------------------------|
| All data points for metric M (any service/label)                      | `otel_metrics_name_time`          |
| Metric M for service S over time                                      | `otel_metrics_svc_name_time`      |
| All metrics for service S                                             | `otel_metrics_svc_name_time` (prefix) |
| Metric M with label `http.method=GET`                                 | `otel_metrics_attr_wildcard` (if ON) |
| Custom: metric M in cloud region R                                    | user-defined custom index         |
| TTL / bucket expiry                                                   | `expireAfterSeconds` on collection |

---

### 6.4 `internal/index/index.go` — Implementation Sketch

```go
package index

import (
    "context"
    "encoding/json"
    "fmt"

    "go.mongodb.org/mongo-driver/v2/bson"
    "go.mongodb.org/mongo-driver/v2/mongo"
    "go.mongodb.org/mongo-driver/v2/mongo/options"
)

// EnsureLogsIndexes creates (or no-ops on existing) all enabled log indexes.
func EnsureLogsIndexes(ctx context.Context, coll *mongo.Collection, cfg LogsIndexConfig, ttlSecs int32) error {
    var models []mongo.IndexModel

    if cfg.TimeRange {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"timestamp", -1}},
            Options: options.Index().SetName("otel_logs_time"),
        })
    }
    if cfg.ServiceSeverityTime {
        models = append(models, mongo.IndexModel{
            Keys: bson.D{
                {"resource.attributes.service.name", 1},
                {"severity_number", 1},
                {"timestamp", -1},
            },
            Options: options.Index().SetName("otel_logs_svc_sev_time"),
        })
    }
    if cfg.SeverityTime {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"severity_number", 1}, {"timestamp", -1}},
            Options: options.Index().SetName("otel_logs_sev_time"),
        })
    }
    if cfg.TraceID {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"trace_id", 1}},
            Options: options.Index().SetName("otel_logs_traceid").SetSparse(true),
        })
    }
    if cfg.AttributeWildcard {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"attributes.$**", 1}},
            Options: options.Index().SetName("otel_logs_attr_wildcard"),
        })
    }
    if cfg.ResourceAttributeWildcard {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"resource.attributes.$**", 1}},
            Options: options.Index().SetName("otel_logs_res_attr_wildcard"),
        })
    }
    if cfg.TTL && ttlSecs > 0 {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"timestamp", 1}},
            Options: options.Index().SetName("otel_logs_ttl").SetExpireAfterSeconds(ttlSecs),
        })
    }

    // Append user-defined custom indexes.
    custom, err := buildCustomModels(cfg.Custom)
    if err != nil {
        return fmt.Errorf("logs custom indexes: %w", err)
    }
    models = append(models, custom...)

    if len(models) == 0 {
        return nil
    }
    _, err = coll.Indexes().CreateMany(ctx, models)
    return err
}

// EnsureTracesIndexes creates (or no-ops on existing) all enabled trace indexes.
func EnsureTracesIndexes(ctx context.Context, coll *mongo.Collection, cfg TracesIndexConfig, ttlSecs int32) error {
    var models []mongo.IndexModel

    if cfg.TraceID {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"trace_id", 1}},
            Options: options.Index().SetName("otel_traces_traceid"),
        })
    }
    if cfg.SpanID {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"span_id", 1}},
            Options: options.Index().SetName("otel_traces_spanid"),
        })
    }
    if cfg.ServiceTime {
        models = append(models, mongo.IndexModel{
            Keys: bson.D{
                {"resource.attributes.service.name", 1},
                {"start_time", -1},
            },
            Options: options.Index().SetName("otel_traces_svc_time"),
        })
    }
    if cfg.ServiceOperationTime {
        models = append(models, mongo.IndexModel{
            Keys: bson.D{
                {"resource.attributes.service.name", 1},
                {"name", 1},
                {"start_time", -1},
            },
            Options: options.Index().SetName("otel_traces_svc_op_time"),
        })
    }
    if cfg.StatusTime {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"status.code", 1}, {"start_time", -1}},
            Options: options.Index().SetName("otel_traces_status_time"),
        })
    }
    if cfg.Duration {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"duration_ns", -1}},
            Options: options.Index().SetName("otel_traces_duration"),
        })
    }
    if cfg.RootSpans {
        filter := bson.D{{"parent_span_id", bson.D{{"$eq", ""}}}}
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"start_time", -1}},
            Options: options.Index().SetName("otel_traces_root_time").SetPartialFilterExpression(filter),
        })
    }
    if cfg.AttributeWildcard {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"attributes.$**", 1}},
            Options: options.Index().SetName("otel_traces_attr_wildcard"),
        })
    }
    if cfg.TTL && ttlSecs > 0 {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"start_time", 1}},
            Options: options.Index().SetName("otel_traces_ttl").SetExpireAfterSeconds(ttlSecs),
        })
    }

    custom, err := buildCustomModels(cfg.Custom)
    if err != nil {
        return fmt.Errorf("traces custom indexes: %w", err)
    }
    models = append(models, custom...)

    if len(models) == 0 {
        return nil
    }
    _, err = coll.Indexes().CreateMany(ctx, models)
    return err
}

// EnsureMetricsIndexes creates (or no-ops on existing) secondary indexes on a
// Time Series metric collection. Called once per metric collection (5 total).
// TTL is handled via expireAfterSeconds at collection creation, not via an index.
func EnsureMetricsIndexes(ctx context.Context, coll *mongo.Collection, cfg MetricsIndexConfig) error {
    var models []mongo.IndexModel

    if cfg.MetricNameTime {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"meta.metric_name", 1}, {"timestamp", 1}},
            Options: options.Index().SetName("otel_metrics_name_time"),
        })
    }
    if cfg.ServiceMetricTime {
        models = append(models, mongo.IndexModel{
            Keys: bson.D{
                {"meta.resource.service.name", 1},
                {"meta.metric_name", 1},
                {"timestamp", 1},
            },
            Options: options.Index().SetName("otel_metrics_svc_name_time"),
        })
    }
    if cfg.AttributeWildcard {
        models = append(models, mongo.IndexModel{
            Keys:    bson.D{{"meta.attributes.$**", 1}},
            Options: options.Index().SetName("otel_metrics_attr_wildcard"),
        })
    }

    custom, err := buildCustomModels(cfg.Custom)
    if err != nil {
        return fmt.Errorf("metrics custom indexes: %w", err)
    }
    models = append(models, custom...)

    if len(models) == 0 {
        return nil
    }
    _, err = coll.Indexes().CreateMany(ctx, models)
    return err
}

// buildCustomModels converts user-supplied CustomIndexSpec entries into mongo.IndexModel.
func buildCustomModels(specs []CustomIndexSpec) ([]mongo.IndexModel, error) {
    models := make([]mongo.IndexModel, 0, len(specs))
    for _, s := range specs {
        if s.Name == "" {
            return nil, fmt.Errorf("custom index missing required name field")
        }
        keys := make(bson.D, len(s.Keys))
        for i, k := range s.Keys {
            order := 1
            if k.Order == -1 {
                order = -1
            }
            keys[i] = bson.E{Key: k.Field, Value: order}
        }
        opts := options.Index().SetName(s.Name)
        if s.Unique {
            opts.SetUnique(true)
        }
        if s.Sparse {
            opts.SetSparse(true)
        }
        if s.PartialFilter != "" {
            var filter bson.D
            if err := json.Unmarshal([]byte(s.PartialFilter), &filter); err != nil {
                return nil, fmt.Errorf("custom index %q: invalid partial_filter JSON: %w", s.Name, err)
            }
            opts.SetPartialFilterExpression(filter)
        }
        if s.ExpireAfterSeconds > 0 {
            opts.SetExpireAfterSeconds(s.ExpireAfterSeconds)
        }
        models = append(models, mongo.IndexModel{Keys: keys, Options: opts})
    }
    return models, nil
}
```

---

### 6.5 Write Overhead Summary

| Index                           | Signal  | Writes/doc | Default | Notes                           |
|---------------------------------|---------|------------|---------|---------------------------------|
| `otel_logs_time`                | Logs    | 1          | ON      |                                 |
| `otel_logs_svc_sev_time`        | Logs    | 1          | ON      |                                 |
| `otel_logs_sev_time`            | Logs    | 1          | ON      |                                 |
| `otel_logs_traceid`             | Logs    | 0–1        | ON      | Sparse; 0 for traceless logs    |
| `otel_logs_attr_wildcard`       | Logs    | N (per attr key) | OFF | N = number of attributes per log |
| `otel_logs_res_attr_wildcard`   | Logs    | M (per res attr) | OFF |                                |
| `otel_logs_ttl`                 | Logs    | 1          | ON/TTL  |                                 |
| `otel_traces_traceid`           | Traces  | 1          | ON      |                                 |
| `otel_traces_spanid`            | Traces  | 1          | ON      |                                 |
| `otel_traces_svc_time`          | Traces  | 1          | ON      |                                 |
| `otel_traces_svc_op_time`       | Traces  | 1          | ON      |                                 |
| `otel_traces_status_time`       | Traces  | 1          | ON      |                                 |
| `otel_traces_duration`          | Traces  | 1          | OFF     | All spans; high throughput cost |
| `otel_traces_root_time`         | Traces  | 0–1        | ON      | Partial; only root spans        |
| `otel_traces_attr_wildcard`     | Traces  | N          | OFF     |                                 |
| `otel_traces_ttl`               | Traces  | 1          | ON/TTL  |                                 |
| `otel_metrics_name_time`        | Metrics | 1/TS bucket| ON      | TS bucket amortises cost        |
| `otel_metrics_svc_name_time`    | Metrics | 1/TS bucket| ON      |                                 |
| `otel_metrics_attr_wildcard`    | Metrics | N/bucket   | OFF     |                                 |

---

## 7. Write Path

```
pushLogsData(ctx, plog.Logs)
    │
    ├─ Marshal: plog.Logs → []bson.D  (internal/model/logs.go)
    │     └─ one bson.D per LogRecord (resource + scope inlined)
    │
    ├─ collection.InsertMany(ctx, docs, options.InsertMany().SetOrdered(false))
    │     └─ ordered=false: server continues on partial errors; maximises throughput
    │
    └─ on BulkWriteException → extract WriteErrors, wrap as permanent/retryable
          permanent:  duplicate key (11000), document too large (10334)
          retryable:  network errors, server unavailable, write concern timeout
```

The same pattern applies to `pushMetricsData` (fans out to up to five collections,
one `InsertMany` per metric type per batch) and `pushTracesData`.

### Batch sizing

The exporter relies on `exporterhelper.QueueBatchConfig` for upstream batching.
A reasonable default:

```
sending_queue:
  enabled:       true
  num_consumers: 10
  queue_size:    5000
  sizer:         items
  batch_size:    1000      # MongoDB InsertMany limit is 100,000 docs; 1000 is safe
  flush_timeout: 5s
```

---

## 8. Error Handling

| Error type              | Response                                        |
|-------------------------|-------------------------------------------------|
| Connection refused      | Retryable; exporterhelper backoff applies       |
| Server selection timeout| Retryable                                       |
| Write concern failure   | Retryable                                       |
| Duplicate key (E11000)  | Permanent (dropped); logged at warn level       |
| Document exceeds 16 MB  | Permanent (dropped); logged at error level      |
| Auth failure            | Permanent; logged at error level                |
| Partial batch failure   | Successful docs counted; failed docs retried unless permanent |

---

## 9. File Layout

```
exporter/mongodbexporter/
├── README.md
├── metadata.yaml
├── go.mod
├── go.sum
├── Makefile
│
├── factory.go                    # NewFactory(), createDefaultConfig(),
│                                 # createLogsExporter(), createMetricsExporter(),
│                                 # createTracesExporter()
│
├── config.go                     # Config, AuthConfig, *Config sub-structs,
│                                 # createDefaultConfig(), Validate()
├── config_test.go
│
├── exporter.go                   # mongodbExporter (shared client)
│                                 #   Start(): dial, auth, ensureIndexes
│                                 #   Shutdown(): client.Disconnect()
│
├── exporter_logs.go              # logsExporter.pushLogsData()
├── exporter_logs_test.go
│
├── exporter_metrics.go           # metricsExporter.pushMetricsData()
│                                 # (dispatches to per-type collection handles)
├── exporter_metrics_test.go
│
├── exporter_traces.go            # tracesExporter.pushTracesData()
├── exporter_traces_test.go
│
├── internal/
│   ├── model/
│   │   ├── logs.go               # LogsToDocuments()  plog.Logs → []bson.D
│   │   ├── metrics.go            # MetricsToDocuments() pmetric.Metrics → map[MetricType][]bson.D
│   │   ├── traces.go             # TracesToDocuments()  ptrace.Traces → []bson.D
│   │   ├── value.go              # pcommon.Value → bsonValue() (shared converter)
│   │   └── resource.go           # resourceToBSON(), scopeToBSON()
│   │
│   └── index/
│       └── index.go              # EnsureLogsIndexes(), EnsureTracesIndexes(),
│                                 # EnsureMetricsIndexes() using mongo.IndexModel
│
└── testdata/
    └── config.yaml               # All authentication variants for TestLoadConfig
```

---

## 10. `metadata.yaml`

```yaml
type: mongodb
display_name: MongoDB

status:
  class: exporter
  stability:
    alpha: [logs, metrics, traces]
  distributions: [contrib]
  codeowners:
    active: []

tests:
  config:
    endpoint: mongodb://localhost:27017
    auth:
      mechanism: SCRAM-SHA-256
      scram:
        username: otel
        password: password
    database: otel
```

---

## 11. Go Module and Dependencies

```
module github.com/open-telemetry/opentelemetry-collector-contrib/exporter/mongodbexporter

go 1.23

require (
    go.mongodb.org/mongo-driver/v2    v2.x.y   // official MongoDB Go driver v2
    go.opentelemetry.io/collector/component        vX
    go.opentelemetry.io/collector/confmap          vX
    go.opentelemetry.io/collector/config/configopaque vX
    go.opentelemetry.io/collector/config/configoptional vX
    go.opentelemetry.io/collector/config/configretry vX
    go.opentelemetry.io/collector/config/configtls vX
    go.opentelemetry.io/collector/exporter/exporterhelper vX
    go.opentelemetry.io/collector/pdata            vX
    go.uber.org/zap                               vX
)
```

> Use **mongo-driver v2** (released 2024). It has a cleaner API, better BSON handling,
> and native support for MONGODB-OIDC and MONGODB-AWS credential callbacks.

---

## 12. Key Design Decisions and Trade-offs

| Decision | Choice | Rationale |
|----------|--------|-----------|
| One collection per metric type vs unified | Separate (5 TS collections) | Schema per metric type aligns bucket layouts; avoids polymorphic documents |
| Time Series collections for metrics | Always (MongoDB 5.0 baseline) | Automatic bucketing, column compression, and `expireAfterSeconds` with no manual TTL index |
| Logs and traces as regular collections | Regular (not TS) | Logs and traces are event-oriented not time-series; TS buckets would be mostly single-document buckets with no benefit |
| Resource/scope inlining into every data-point doc | Yes | No `$lookup` in MongoDB; inlining is the standard NoSQL pattern for read performance |
| ObjectId vs application-generated `_id` | ObjectId (auto) | Avoids duplicate-key collisions on retry; monotonically increasing ObjectIds cluster nicely on the WiredTiger B-tree |
| `ordered: false` in InsertMany | Yes | Server continues past individual doc failures; maximises throughput; partial failures handled by error classification |
| TLS for Atlas | Auto-detect from `mongodb+srv://` | Atlas mandates TLS; surfacing it as a required config field would confuse users who copied the SRV string from Atlas UI |
| GSSAPI credential in config vs keytab | Both | Explicit creds for containers/Kubernetes; keytab / OS ticket cache for VMs and bare metal |
| OIDC token refresh | Delegate to driver callback | mongo-driver v2 `OIDCTokenRequestFn` is called by the driver whenever the token expires; provider-specific callbacks registered at Start() |
| Index configurability | Per-signal toggles + custom index list | Teams have wildly different attribute keyspaces; built-in indexes cover the OTel standard fields; custom indexes let teams target their own high-cardinality attributes without forking the exporter |
| Wildcard indexes default to OFF | OFF | Write overhead is proportional to attribute count per document (can be 10–50× normal); only justified when ad-hoc attribute queries are a primary use case |
| Partial index for root spans | Partial filter on `parent_span_id: ""` | Trace list views only need root spans; partial index is ~N× smaller (N = avg trace depth), dramatically reducing index memory and write cost |
