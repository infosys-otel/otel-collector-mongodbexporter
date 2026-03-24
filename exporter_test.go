// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mongodbexporter

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

// ── handleInsertError ─────────────────────────────────────────────────────────

func TestHandleInsertError_Nil(t *testing.T) {
	assert.NoError(t, handleInsertError(nil))
}

func TestHandleInsertError_NonBulkError(t *testing.T) {
	err := errors.New("some random error")
	assert.Equal(t, err, handleInsertError(err))
}

func TestHandleInsertError_DuplicateKeyViaBulkWriteException(t *testing.T) {
	bwe := mongo.BulkWriteException{
		WriteErrors: []mongo.BulkWriteError{
			{WriteError: mongo.WriteError{Code: 11000, Message: "duplicate key"}},
		},
	}
	assert.NoError(t, handleInsertError(bwe))
}

func TestHandleInsertError_DocumentTooLarge(t *testing.T) {
	bwe := mongo.BulkWriteException{
		WriteErrors: []mongo.BulkWriteError{
			{WriteError: mongo.WriteError{Code: 10334, Message: "document too large"}},
		},
	}
	assert.NoError(t, handleInsertError(bwe))
}

func TestHandleInsertError_UnknownBulkWriteError(t *testing.T) {
	bwe := mongo.BulkWriteException{
		WriteErrors: []mongo.BulkWriteError{
			{WriteError: mongo.WriteError{Code: 12345, Message: "unexpected error"}},
		},
	}
	err := handleInsertError(bwe)
	require.Error(t, err)
}

func TestHandleInsertError_MixedErrors_UnknownReturned(t *testing.T) {
	// 10334 is "document too large" (ignored), 99999 is unknown → error returned.
	bwe := mongo.BulkWriteException{
		WriteErrors: []mongo.BulkWriteError{
			{WriteError: mongo.WriteError{Code: 10334}},
			{WriteError: mongo.WriteError{Code: 99999}},
		},
	}
	require.Error(t, handleInsertError(bwe))
}

// ── buildCredential ───────────────────────────────────────────────────────────

func TestBuildCredential_SCRAM_SHA1_DefaultAuthSource(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "SCRAM-SHA-1",
			SCRAM:     &SCRAMConfig{Username: "bob", Password: "secret"},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "SCRAM-SHA-1", cred.AuthMechanism)
	assert.Equal(t, "admin", cred.AuthSource)
	assert.Equal(t, "bob", cred.Username)
}

func TestBuildCredential_SCRAM_SHA256_CustomAuthSource(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism:  "SCRAM-SHA-256",
			AuthSource: "mydb",
			SCRAM:      &SCRAMConfig{Username: "alice", Password: "pass"},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "SCRAM-SHA-256", cred.AuthMechanism)
	assert.Equal(t, "mydb", cred.AuthSource)
	assert.Equal(t, "alice", cred.Username)
}

func TestBuildCredential_X509(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{Mechanism: "MONGODB-X509"},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "MONGODB-X509", cred.AuthMechanism)
	assert.Equal(t, "$external", cred.AuthSource)
}

func TestBuildCredential_GSSAPI_Minimal(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "GSSAPI",
			GSSAPI:    &GSSAPIConfig{Username: "user@REALM.COM"},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "GSSAPI", cred.AuthMechanism)
	assert.Equal(t, "$external", cred.AuthSource)
	assert.Equal(t, "user@REALM.COM", cred.Username)
	assert.False(t, cred.PasswordSet)
}

func TestBuildCredential_GSSAPI_AllProperties(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "GSSAPI",
			GSSAPI: &GSSAPIConfig{
				Username:             "user@REALM.COM",
				Password:             "krbpass",
				ServiceName:          "kafka",
				ServiceHost:          "host.example.com",
				ServiceRealm:         "EXAMPLE.COM",
				CanonicalizeHostName: "forward",
			},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "kafka", cred.AuthMechanismProperties["SERVICE_NAME"])
	assert.Equal(t, "host.example.com", cred.AuthMechanismProperties["SERVICE_HOST"])
	assert.Equal(t, "EXAMPLE.COM", cred.AuthMechanismProperties["SERVICE_REALM"])
	assert.Equal(t, "forward", cred.AuthMechanismProperties["CANONICALIZE_HOST_NAME"])
	assert.True(t, cred.PasswordSet)
}

func TestBuildCredential_PLAIN(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "PLAIN",
			PLAIN:     &PLAINConfig{Username: "ldapuser", Password: "ldappass"},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "PLAIN", cred.AuthMechanism)
	assert.Equal(t, "$external", cred.AuthSource)
	assert.Equal(t, "ldapuser", cred.Username)
	assert.True(t, cred.PasswordSet)
}

func TestBuildCredential_AWS_NoCreds(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{Mechanism: "MONGODB-AWS"},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "MONGODB-AWS", cred.AuthMechanism)
	assert.Empty(t, cred.Username)
}

func TestBuildCredential_AWS_WithCredsAndSession(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "MONGODB-AWS",
			AWS: &AWSAuthConfig{
				AccessKeyID:     "AKID",
				SecretAccessKey: "secret",
				SessionToken:    configopaque.String("token"),
			},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "AKID", cred.Username)
	assert.Equal(t, "token", cred.AuthMechanismProperties["AWS_SESSION_TOKEN"])
}

func TestBuildCredential_AWS_WithCredsNoSession(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "MONGODB-AWS",
			AWS: &AWSAuthConfig{
				AccessKeyID:     "AKID",
				SecretAccessKey: "secret",
			},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "AKID", cred.Username)
	assert.Nil(t, cred.AuthMechanismProperties)
}

func TestBuildCredential_OIDC_Azure(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "MONGODB-OIDC",
			OIDC: &OIDCConfig{
				Provider:      "azure",
				ClientID:      "client-id",
				TokenResource: "https://management.azure.com/",
			},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "MONGODB-OIDC", cred.AuthMechanism)
	assert.Equal(t, "azure", cred.AuthMechanismProperties["PROVIDER_NAME"])
	assert.Equal(t, "client-id", cred.AuthMechanismProperties["CLIENT_ID"])
	assert.Equal(t, "https://management.azure.com/", cred.AuthMechanismProperties["TOKEN_RESOURCE"])
}

func TestBuildCredential_OIDC_Azure_NoClientID(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "MONGODB-OIDC",
			OIDC: &OIDCConfig{
				Provider:      "azure",
				TokenResource: "https://management.azure.com/",
			},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "azure", cred.AuthMechanismProperties["PROVIDER_NAME"])
	assert.NotContains(t, cred.AuthMechanismProperties, "CLIENT_ID")
}

func TestBuildCredential_OIDC_GCP(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "MONGODB-OIDC",
			OIDC:      &OIDCConfig{Provider: "gcp"},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "gcp", cred.AuthMechanismProperties["PROVIDER_NAME"])
}

func TestBuildCredential_OIDC_Custom(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "MONGODB-OIDC",
			OIDC: &OIDCConfig{
				Provider:      "custom",
				TokenFilePath: "/var/run/token",
			},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "custom", cred.AuthMechanismProperties["PROVIDER_NAME"])
	assert.Equal(t, "/var/run/token", cred.AuthMechanismProperties["TOKEN_FILE_PATH"])
}

func TestBuildCredential_OIDC_Custom_NoFilePath(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "MONGODB-OIDC",
			OIDC:      &OIDCConfig{Provider: "custom"},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	assert.Equal(t, "custom", cred.AuthMechanismProperties["PROVIDER_NAME"])
	assert.NotContains(t, cred.AuthMechanismProperties, "TOKEN_FILE_PATH")
}

func TestBuildCredential_OIDC_UnknownProvider(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{
			Mechanism: "MONGODB-OIDC",
			OIDC:      &OIDCConfig{Provider: "unknown"},
		},
	}
	cred, err := buildCredential(cfg)
	require.NoError(t, err)
	// Unknown provider falls through with no mechanism properties set.
	assert.Empty(t, cred.AuthMechanismProperties)
}

func TestBuildCredential_UnsupportedMechanism(t *testing.T) {
	cfg := &Config{
		Auth: &AuthConfig{Mechanism: "BOGUS"},
	}
	_, err := buildCredential(cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported auth mechanism")
}

// ── push*Data with empty pdata (no MongoDB needed) ───────────────────────────

func TestPushLogsData_Empty(t *testing.T) {
	e := &logsExporter{exp: &mongodbExporter{}}
	require.NoError(t, e.pushLogsData(t.Context(), plog.NewLogs()))
}

func TestPushTracesData_Empty(t *testing.T) {
	e := &tracesExporter{exp: &mongodbExporter{}}
	require.NoError(t, e.pushTracesData(t.Context(), ptrace.NewTraces()))
}

func TestPushMetricsData_Empty(t *testing.T) {
	e := &metricsExporter{exp: &mongodbExporter{
		metricColls: map[MetricCollectionKey]*mongo.Collection{},
	}}
	require.NoError(t, e.pushMetricsData(t.Context(), pmetric.NewMetrics()))
}

// ── buildClientOptions ────────────────────────────────────────────────────────

func TestBuildClientOptions_Basic(t *testing.T) {
	cfg := &Config{
		Endpoint: "mongodb://localhost:27017",
	}
	opts, err := buildClientOptions(t.Context(), cfg)
	require.NoError(t, err)
	require.NotNil(t, opts)
}

func TestBuildClientOptions_WithPoolSettings(t *testing.T) {
	cfg := &Config{
		Endpoint: "mongodb://localhost:27017",
		ConnectionPool: ConnectionPoolConfig{
			MaxPoolSize:            50,
			MinPoolSize:            5,
			MaxConnecting:          3,
			MaxIdleTime:            5 * time.Minute,
			ConnectTimeout:         10 * time.Second,
			ServerSelectionTimeout: 15 * time.Second,
			HeartbeatInterval:      20 * time.Second,
			Compressors:            []string{"snappy"},
		},
	}
	opts, err := buildClientOptions(t.Context(), cfg)
	require.NoError(t, err)
	require.NotNil(t, opts)
}

func TestBuildClientOptions_WithSCRAMAuth(t *testing.T) {
	cfg := &Config{
		Endpoint: "mongodb://localhost:27017",
		Auth: &AuthConfig{
			Mechanism: "SCRAM-SHA-256",
			SCRAM:     &SCRAMConfig{Username: "user", Password: "pass"},
		},
	}
	opts, err := buildClientOptions(t.Context(), cfg)
	require.NoError(t, err)
	require.NotNil(t, opts)
}

func TestBuildClientOptions_InvalidAuth(t *testing.T) {
	cfg := &Config{
		Endpoint: "mongodb://localhost:27017",
		Auth:     &AuthConfig{Mechanism: "BOGUS"},
	}
	_, err := buildClientOptions(t.Context(), cfg)
	require.Error(t, err)
}
