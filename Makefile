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

NAME := transcription-server
# The service looks for its settings here
ENV_FILE := $(DESTDIR)/etc/transcription/$(NAME).env

.PHONY: build install uninstall proto run test check help

build: | local-dev/proto ## Build dist/transcription-server. Only needs Docker. ARCH=arm64 is for another processor.
	$(if $(filter-out amd64 arm64,$(ARCH)),$(error ARCH has to be amd64 or arm64))
	docker build $(if $(ARCH),--platform linux/$(ARCH)) --build-arg "VERSION=$(VERSION)" --target binary --output dist .
	@echo "Built dist/transcription-server"

install: | dist/transcription-server ## Install or update the service, after make build. Needs sudo.
# The server doesn't start without all of its settings, and an update can have new ones
	@[ ! -e $(ENV_FILE) ] || { \
		missing=$$(grep -E '^[A-Z_]+=' deploy/$(NAME).env | grep -vE '^[A-Z_]+_IP=' | while IFS= read -r line; do \
			grep -q "^$${line%%=*}=" $(ENV_FILE) || echo "$$line"; done); \
		[ -z "$$missing" ] || { echo "Nothing was installed. First add these to $(ENV_FILE):" >&2; echo "$$missing" >&2; exit 1; }; }
	install -D -m 755 dist/$(NAME) $(DESTDIR)/usr/local/bin/$(NAME)
	install -D -m 644 deploy/$(NAME).service $(DESTDIR)/etc/systemd/system/$(NAME).service
	install -d -m 755 $(dir $(ENV_FILE))
# Only for root, it has passwords
	[ -e $(ENV_FILE) ] || install -m 600 deploy/$(NAME).env $(ENV_FILE)
# With DESTDIR, the files only go in that directory and the service isn't touched
ifndef DESTDIR
	systemctl daemon-reload
	systemctl enable $(NAME)
	systemctl try-restart $(NAME)
	@systemctl is-active --quiet $(NAME) || echo "Check $(ENV_FILE), then run: sudo systemctl start $(NAME)"
endif

uninstall: ## Remove the service, but keep the settings. Needs sudo.
ifndef DESTDIR
	-systemctl disable --now $(NAME)
endif
	rm -f $(DESTDIR)/usr/local/bin/$(NAME) $(DESTDIR)/etc/systemd/system/$(NAME).service
ifndef DESTDIR
	systemctl daemon-reload
endif
	@echo "Kept $(ENV_FILE)"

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
	@awk -F ':.*## ' '/^[a-z-]+:.*## / { printf "  make %-15s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

local-dev/proto:
	@echo "There are no protos. Run: git submodule update --init" >&2; exit 1

dist/transcription-server:
	@echo "It isn't built yet. Run: make build" >&2; exit 1
