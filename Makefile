# DockWeave — Makefile
# Requires: Go >= 1.27.3, Docker Engine

GO        ?= $(shell command -v go 2>/dev/null || echo $(HOME)/.local/go/bin/go)
GOFLAGS   ?=
BIN_DIR   := bin
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: all build web install test test-wrapper test-local test-race test-integration test-rag-eval test-rag-smoke vet lint openapi-check clean docker-image install-tools agent-images local-image

all: build

build:
	$(GO) build $(GOFLAGS) -ldflags "-X main.version=$(VERSION)" -o $(BIN_DIR)/dockweave ./cmd/dockweave
	$(GO) build $(GOFLAGS) -ldflags "-X main.version=$(VERSION)" -o $(BIN_DIR)/dockweave-tui ./cmd/dockweave-tui
	$(GO) build $(GOFLAGS) -ldflags "-X main.version=$(VERSION)" -o $(BIN_DIR)/dockweaved ./cmd/dockweaved
	$(GO) build $(GOFLAGS) -ldflags "-X main.version=$(VERSION)" -o $(BIN_DIR)/dockweave-broker ./cmd/dockweave-broker
	$(GO) build $(GOFLAGS) -ldflags "-X main.version=$(VERSION)" -o $(BIN_DIR)/dockweave-local-init ./cmd/dockweave-local-init

web:
	cd ui/web && npm ci && npm run build
	rm -rf internal/webui/dist
	mkdir -p internal/webui/dist
	cp -r ui/web/dist/dockweave-web/browser/. internal/webui/dist/
	@echo "web assets copied to internal/webui/dist (rebuild dockweave to embed them)"

install: build
	install -Dm755 $(BIN_DIR)/dockweave $(HOME)/.local/bin/dockweave
	install -Dm755 $(BIN_DIR)/dockweave-tui $(HOME)/.local/bin/dockweave-tui
	install -Dm755 $(BIN_DIR)/dockweaved $(HOME)/.local/bin/dockweaved
	install -Dm755 $(BIN_DIR)/dockweave-broker $(HOME)/.local/bin/dockweave-broker
	install -Dm755 $(BIN_DIR)/dockweave-local-init $(HOME)/.local/bin/dockweave-local-init
	@echo "installed to $(HOME)/.local/bin (make sure it is on your PATH)"

# Build the local agent images once. Agents referencing dockweave/... must not
# rely on a registry pull; these images are built locally.
local-image:
	docker build -t dockweave/local:local -f deployments/local/Dockerfile .

agent-images:
	@if ! docker build -t dockweave/agent-runtime:local deployments/agent-runtime; then \
		if docker image inspect dockweave/allinone:local >/dev/null 2>&1; then \
			echo "!! standalone build failed; falling back to dockweave/allinone:local"; \
			docker build -t dockweave/agent-runtime:local \
				-f deployments/agent-runtime/Dockerfile.allinone deployments/agent-runtime; \
		else \
			echo "!! agent-runtime build failed and dockweave/allinone:local is missing"; \
			echo "   fix the npm/OpenCode install or build the all-in-one image first"; \
			exit 1; \
		fi; \
	fi
	@if [ -x deployments/herdr-agent/herdr ]; then \
		docker build -t dockweave/herdr-agent deployments/herdr-agent; \
	elif command -v herdr >/dev/null 2>&1; then \
		cp "$$(command -v herdr)" deployments/herdr-agent/herdr; \
		docker build -t dockweave/herdr-agent deployments/herdr-agent; \
	else \
		echo "!! herdr not found (PATH or deployments/herdr-agent/herdr)"; \
		echo "   skipped dockweave/herdr-agent; use 'alle ohne herdr' or install herdr"; \
	fi

test: test-wrapper
	$(GO) test ./...

# Rootless/local backend tests (skip cleanly on hosts without userns/Landlock).
test-local:
	$(GO) test ./internal/localruntime ./internal/agents -run 'Local|Landlock|Network|Reconcile|Cgroup|MountTarget'

# Paperclip wrapper helpers (pipeline precheck/routing, blocked-check) with
# faked dockweave/paperclipai/curl binaries; needs only python3 and sh.
test-wrapper:
	python3 -B -m unittest discover -s deployments/paperclip/tests

test-race:
	$(GO) test -race ./...

test-integration:
	bash scripts/test-integration.sh

test-rag-eval:
	$(GO) test ./internal/rag -run 'TestEval' -v
	$(GO) run ./cmd/dockweave-rag-eval -fixture internal/rag/testdata/eval/questions.json

# Disposable privileged Docker image/container smoke test (RAG-075); builds a
# separate tag and never touches the running dw-local-team container.
test-rag-smoke:
	bash scripts/test-rag-smoke.sh --build --with-qdrant

vet:
	$(GO) vet ./...

lint: vet
	@SC="$$(command -v staticcheck 2>/dev/null || true)"; \
	if [ -z "$$SC" ] && [ -x "$$($(GO) env GOPATH)/bin/staticcheck" ]; then SC="$$($(GO) env GOPATH)/bin/staticcheck"; fi; \
	if [ -n "$$SC" ]; then "$$SC" ./...; else echo "staticcheck not installed; run make install-tools" >&2; exit 1; fi

# Real handler responses must match docs/api/openapi.yaml (needs jsonschema, pyyaml).
openapi-check:
	python3 -B scripts/validate_openapi.py

clean:
	rm -rf $(BIN_DIR)

docker-image:
	docker build -t dockweave/dockweaved:$(VERSION) -f deployments/Dockerfile .

STATICCHECK_VERSION ?= v0.8.2

install-tools:
	$(GO) install honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION)
