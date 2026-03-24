// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mongodbexporter

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configtls"
	"go.opentelemetry.io/collector/confmap/confmaptest"

	"github.com/infosys-otel/otel-collector-mongodbexporter/internal/metadata"
)

func TestLoadConfig(t *testing.T) {
	t.Parallel()

	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)

	factory := NewFactory()

	tests := []struct {
		id    component.ID
		check func(t *testing.T, cfg *Config)
	}{
		{
			id: component.NewIDWithName(metadata.Type, "scram256"),
			check: func(t *testing.T, cfg *Config) {
				assert.Equal(t, "mongodb://localhost:27017", cfg.Endpoint)
				require.NotNil(t, cfg.Auth)
				assert.Equal(t, "SCRAM-SHA-256", cfg.Auth.Mechanism)
				require.NotNil(t, cfg.Auth.SCRAM)
				assert.Equal(t, "otel", cfg.Auth.SCRAM.Username)
				assert.Equal(t, "otel", cfg.Database)
			},
		},
		{
			id: component.NewIDWithName(metadata.Type, "x509"),
			check: func(t *testing.T, cfg *Config) {
				assert.Equal(t, "mongodb://localhost:27017", cfg.Endpoint)
				require.NotNil(t, cfg.Auth)
				assert.Equal(t, "MONGODB-X509", cfg.Auth.Mechanism)
				assert.Equal(t, "$external", cfg.Auth.AuthSource)
				assert.Equal(t, "/path/to/cert.pem", cfg.TLS.CertFile)
				assert.Equal(t, "/path/to/key.pem", cfg.TLS.KeyFile)
			},
		},
		{
			id: component.NewIDWithName(metadata.Type, "gssapi"),
			check: func(t *testing.T, cfg *Config) {
				assert.Equal(t, "mongodb://mongo.example.com:27017", cfg.Endpoint)
				require.NotNil(t, cfg.Auth)
				assert.Equal(t, "GSSAPI", cfg.Auth.Mechanism)
				require.NotNil(t, cfg.Auth.GSSAPI)
				assert.Equal(t, "mongodb", cfg.Auth.GSSAPI.ServiceName)
				assert.Equal(t, "otel@EXAMPLE.COM", cfg.Auth.GSSAPI.Username)
			},
		},
		{
			id: component.NewIDWithName(metadata.Type, "aws"),
			check: func(t *testing.T, cfg *Config) {
				assert.Equal(t, "mongodb+srv://cluster0.example.mongodb.net", cfg.Endpoint)
				require.NotNil(t, cfg.Auth)
				assert.Equal(t, "MONGODB-AWS", cfg.Auth.Mechanism)
			},
		},
		{
			id: component.NewIDWithName(metadata.Type, "oidc_azure"),
			check: func(t *testing.T, cfg *Config) {
				require.NotNil(t, cfg.Auth)
				assert.Equal(t, "MONGODB-OIDC", cfg.Auth.Mechanism)
				require.NotNil(t, cfg.Auth.OIDC)
				assert.Equal(t, "azure", cfg.Auth.OIDC.Provider)
				assert.Equal(t, "00000000-0000-0000-0000-000000000000", cfg.Auth.OIDC.ClientID)
				assert.Equal(t, "https://management.azure.com/", cfg.Auth.OIDC.TokenResource)
			},
		},
		{
			id: component.NewIDWithName(metadata.Type, "custom_indexes"),
			check: func(t *testing.T, cfg *Config) {
				assert.Equal(t, 720*time.Hour, cfg.TTL)
				assert.True(t, cfg.Indexes.CreateOnStart)
				assert.True(t, cfg.Indexes.Logs.AttributeWildcard)
				assert.True(t, cfg.Indexes.Traces.Duration)
				assert.True(t, cfg.Indexes.Metrics.AttributeWildcard)
				require.Len(t, cfg.Indexes.Logs.Custom, 1)
				assert.Equal(t, "otel_logs_k8s_ns", cfg.Indexes.Logs.Custom[0].Name)
				require.Len(t, cfg.Indexes.Logs.Custom[0].Keys, 2)
				assert.Equal(t, "resource.attributes.k8s.namespace.name", cfg.Indexes.Logs.Custom[0].Keys[0].Field)
				assert.Equal(t, 1, cfg.Indexes.Logs.Custom[0].Keys[0].Order)
				assert.Equal(t, "timestamp", cfg.Indexes.Logs.Custom[0].Keys[1].Field)
				assert.Equal(t, -1, cfg.Indexes.Logs.Custom[0].Keys[1].Order)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.id.String(), func(t *testing.T) {
			sub, err := cm.Sub(tt.id.String())
			require.NoError(t, err)

			cfg := factory.CreateDefaultConfig().(*Config)
			require.NoError(t, sub.Unmarshal(cfg))

			tt.check(t, cfg)
		})
	}
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		cfg       *Config
		errSubstr string
	}{
		{
			name:      "empty endpoint",
			cfg:       &Config{},
			errSubstr: "endpoint must not be empty",
		},
		{
			name: "empty mechanism",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: ""},
			},
			errSubstr: "mechanism must not be empty",
		},
		{
			name: "invalid mechanism",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "INVALID"},
			},
			errSubstr: "invalid auth mechanism",
		},
		{
			name: "scram missing scram config",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "SCRAM-SHA-256"},
			},
			errSubstr: "requires scram configuration",
		},
		{
			name: "scram missing username",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "SCRAM-SHA-256", SCRAM: &SCRAMConfig{}},
			},
			errSubstr: "requires scram.username",
		},
		{
			name: "x509 missing cert file",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-X509"},
			},
			errSubstr: "requires tls.cert_file",
		},
		{
			name: "x509 missing key file",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-X509"},
				TLS:      configtls.ClientConfig{Config: configtls.Config{CertFile: "/path/to/cert.pem"}},
			},
			errSubstr: "requires tls.key_file",
		},
		{
			name: "x509 wrong auth source",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-X509", AuthSource: "admin"},
				TLS:      configtls.ClientConfig{Config: configtls.Config{CertFile: "/cert.pem", KeyFile: "/key.pem"}},
			},
			errSubstr: "requires auth_source to be \"$external\"",
		},
		{
			name: "gssapi missing config",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "GSSAPI"},
			},
			errSubstr: "requires gssapi configuration",
		},
		{
			name: "gssapi missing username",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "GSSAPI", GSSAPI: &GSSAPIConfig{}},
			},
			errSubstr: "requires gssapi.username",
		},
		{
			name: "plain missing config",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "PLAIN"},
			},
			errSubstr: "requires plain configuration",
		},
		{
			name: "plain missing username",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "PLAIN", PLAIN: &PLAINConfig{}},
			},
			errSubstr: "requires plain.username",
		},
		{
			name: "aws wrong auth source",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-AWS", AuthSource: "admin"},
			},
			errSubstr: "requires auth_source to be \"$external\"",
		},
		{
			name: "aws missing secret key",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth: &AuthConfig{
					Mechanism: "MONGODB-AWS",
					AWS:       &AWSAuthConfig{AccessKeyID: "AKID"},
				},
			},
			errSubstr: "secret_access_key is required",
		},
		{
			name: "gssapi wrong auth source",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth: &AuthConfig{
					Mechanism:  "GSSAPI",
					AuthSource: "admin",
					GSSAPI:     &GSSAPIConfig{Username: "user@REALM.COM"},
				},
			},
			errSubstr: "requires auth_source to be \"$external\"",
		},
		{
			name: "plain wrong auth source",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth: &AuthConfig{
					Mechanism:  "PLAIN",
					AuthSource: "admin",
					PLAIN:      &PLAINConfig{Username: "ldapuser"},
				},
			},
			errSubstr: "requires auth_source to be \"$external\"",
		},
		{
			name: "oidc wrong auth source",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth: &AuthConfig{
					Mechanism:  "MONGODB-OIDC",
					AuthSource: "admin",
					OIDC:       &OIDCConfig{Provider: "gcp"},
				},
			},
			errSubstr: "requires auth_source to be \"$external\"",
		},
		{
			name: "oidc missing oidc config",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-OIDC"},
			},
			errSubstr: "requires oidc configuration",
		},
		{
			name: "oidc invalid provider",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-OIDC", OIDC: &OIDCConfig{Provider: "invalid"}},
			},
			errSubstr: "unsupported provider",
		},
		{
			name: "oidc azure missing token_resource",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-OIDC", OIDC: &OIDCConfig{Provider: "azure"}},
			},
			errSubstr: "requires oidc.token_resource",
		},
		{
			name: "oidc custom missing token_file_path",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-OIDC", OIDC: &OIDCConfig{Provider: "custom"}},
			},
			errSubstr: "requires oidc.token_file_path",
		},
		{
			name: "negative ttl",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				TTL:      -1 * time.Hour,
			},
			errSubstr: "ttl must be zero or positive",
		},
		{
			name: "valid scram sha256",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth: &AuthConfig{
					Mechanism: "SCRAM-SHA-256",
					SCRAM:     &SCRAMConfig{Username: "user"},
				},
			},
			errSubstr: "",
		},
		{
			name: "valid scram sha1",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth: &AuthConfig{
					Mechanism: "SCRAM-SHA-1",
					SCRAM:     &SCRAMConfig{Username: "user"},
				},
			},
			errSubstr: "",
		},
		{
			name: "valid no auth",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
			},
			errSubstr: "",
		},
		{
			name: "valid x509",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-X509"},
				TLS:      configtls.ClientConfig{Config: configtls.Config{CertFile: "/cert.pem", KeyFile: "/key.pem"}},
			},
			errSubstr: "",
		},
		{
			name: "valid mongodb-aws no static creds",
			cfg: &Config{
				Endpoint: "mongodb+srv://cluster.example.net",
				Auth:     &AuthConfig{Mechanism: "MONGODB-AWS"},
			},
			errSubstr: "",
		},
		{
			name: "valid oidc gcp",
			cfg: &Config{
				Endpoint: "mongodb://localhost:27017",
				Auth:     &AuthConfig{Mechanism: "MONGODB-OIDC", OIDC: &OIDCConfig{Provider: "gcp"}},
			},
			errSubstr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if tt.errSubstr == "" {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.errSubstr)
			}
		})
	}
}
