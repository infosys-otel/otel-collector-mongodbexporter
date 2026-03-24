include ./Makefile.Common

GO_COMPAT_VERSION=$(shell grep '^go ' go.mod | awk '{print $$2}')

BUILDER         ?= $(shell go env GOPATH)/bin/builder
DOCKER_IMAGE    ?= otelcol-mongodb
DOCKER_TAG      ?= latest
GOARCH          ?= $(shell go env GOARCH)

# Install the OpenTelemetry Collector Builder if not already present.
.PHONY: install-builder
install-builder:
	@which $(BUILDER) > /dev/null 2>&1 || \
		go install go.opentelemetry.io/collector/cmd/builder@v0.147.0
	@echo "builder: $$($(BUILDER) version)"

# Generate and compile the custom collector binary into ./dist/.
.PHONY: ocb-build
ocb-build: install-builder
	GOOS=linux GOARCH=$(GOARCH) $(BUILDER) --config builder-config.yaml

# Build the Docker image (runs ocb-build first to ensure the binary is fresh).
.PHONY: docker-build
docker-build: ocb-build
	docker build \
		--platform linux/$(GOARCH) \
		-t $(DOCKER_IMAGE):$(DOCKER_TAG) \
		.
	@echo "Image built: $(DOCKER_IMAGE):$(DOCKER_TAG)"

# Push the Docker image to the registry.
.PHONY: docker-push
docker-push:
	docker push $(DOCKER_IMAGE):$(DOCKER_TAG)
