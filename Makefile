# Run "make help" to see what it can do

# amd64 or arm64. Without it, build uses the processor of this computer.
ARCH ?=

export GO_MODULE ?= github.com/clintonveterinaryclinic/transcription-server
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# The settings for development. Outside of the dev container, the databases and the other
# servers are on other addresses.
LOAD_ENV := set -a; . local-dev/env/common.env; . local-dev/env/server/server.env; . local-dev/env/server/db.env
ifeq ($(wildcard /.dockerenv),)
LOAD_ENV += ; MONGO_REPLICA_URIS=127.0.0.1:8050; MONGO_DIRECT=true; \
	SERVER_GRPC_IP=127.0.0.1; SERVER_GRPC_PORT=8081; SERVER_HTTP_IP=127.0.0.1; SERVER_HTTP_PORT=8084; \
	AI_URL=http://127.0.0.1:8083
endif
LOAD_ENV += ; set +a

.PHONY: build proto run test check help

build: | local-dev/proto ## Build dist/transcription-server. Only needs Docker. ARCH=arm64 is for another processor.
	$(if $(filter-out amd64 arm64,$(ARCH)),$(error ARCH has to be amd64 or arm64))
	docker build $(if $(ARCH),--platform linux/$(ARCH)) --build-arg "VERSION=$(VERSION)" --target binary --output dist .
	@echo "Built dist/transcription-server"

proto: | local-dev/proto ## Generate the Go code for the protos
	./local-dev/apply-proto-go.sh

run: | local-dev/proto ## Start the server with the settings for development
	@$(LOAD_ENV); go run .

test: | local-dev/proto ## Run the tests. The databases have to be started.
	@$(LOAD_ENV); go test ./...

check: ## Look for mistakes and wrong formatting
	go vet ./...
	@files=$$(gofmt -l main.go main_test.go src); [ -z "$$files" ] || { echo "Run gofmt -w on:"; echo "$$files"; exit 1; }

help: ## Show this list
	@awk -F ':.*## ' '/^[a-z-]+:.*## / { printf "  make %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

local-dev/proto:
	@echo "There are no protos. Run: git submodule update --init" >&2; exit 1
