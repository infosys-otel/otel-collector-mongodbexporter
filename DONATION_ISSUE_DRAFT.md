# Component donation draft: MongoDB Exporter

Use this as the body of the new component donation issue in
`open-telemetry/opentelemetry-collector-contrib`.

## Component

- Type: exporter
- Name: mongodb
- Package path: `github.com/open-telemetry/opentelemetry-collector-contrib/exporter/mongodbexporter`
- Signals: logs, metrics, traces

## Sponsor (required)

- GitHub handle: `@<approver-or-maintainer-from-different-company>`
- Confirmation link/comment: `<link>`

## Codeowners (required)

At least 3 codeowners, and at least 1 must be an approver or maintainer.

- `@<owner1>`
- `@<owner2>`
- `@<owner3>`

## Similar components / alternatives

- Existing OTEL exporters or external collectors that target MongoDB-like backends:
  - `<component-or-project-1>`
  - `<component-or-project-2>`

## Why this component should be included

- Primary use-cases:
  - Persist OTLP logs/traces/metrics directly to MongoDB.
  - Support MongoDB Community and Atlas deployments.
- Value to users:
  - Native sink for teams standardized on MongoDB data platform.
  - Supports configurable auth methods, index behavior, and TTL policies.

## Configuration surface (summary)

- Connection:
  - `endpoint`
  - `database`
- Authentication:
  - `auth.mechanism`
  - mechanism-specific blocks (`scram`, `x509`, `gssapi`, `plain`, `aws`, `oidc`)
- Collections:
  - `collections.logs`, `collections.traces`, metric collection names
- Index and retention:
  - `indexes.create_on_start`
  - `indexes.logs_ttl`, `indexes.traces_ttl`, `indexes.metrics_ttl`
- TLS:
  - `tls.*`
- Exporter helper options:
  - `timeout`, `sending_queue`, `retry_on_failure`

## Current maturity and testing

- Unit tests: `<status>`
- Integration tests (MongoDB): `<status>`
- E2E or backend/mocked tests: `<status>`
- Current estimated coverage: `<percent>`

## Maintenance commitment

- Codeowners commit to maintaining compatibility with unstable Collector interfaces.
- Codeowners commit to timely response for issues/PRs and breakage fixes.

## Links

- Repository/branch with component code: `<link>`
- Design doc (optional): `<link>`
