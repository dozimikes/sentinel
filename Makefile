BIN_DIR        ?= $(CURDIR)/bin
GO             ?= go
GOFLAGS        ?=
LDFLAGS        ?= -s -w
PROTOC         ?= protoc

PKG_BASE       := github.com/survetic/sentinel
PLATFORMS      ?= linux/amd64 linux/arm64 windows/amd64

CMDS := edge-node fusion-engine evidence-ledger fleet-controller policy-enforcer attestation-service analyst-api satellite-ingestor sentinel-verifier

.PHONY: all
all: generate build test lint vet

.PHONY: build
build: $(CMDS)

.PHONY: $(CMDS)
$(CMDS):
	@mkdir -p $(BIN_DIR)
	$(GO) build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/sentinel-$@ ./cmd/$@

.PHONY: build-all
build-all:
	@for platform in $(PLATFORMS); do \
		os=$${platform%/*}; \
		arch=$${platform#*/}; \
		for cmd in $(CMDS); do \
			out=$(BIN_DIR)/$$os-$$arch/sentinel-$$cmd; \
			echo "building $$out"; \
			GOOS=$$os GOARCH=$$arch $(GO) build $(GOFLAGS) -ldflags '$(LDFLAGS)' -o $$out ./cmd/$$cmd || exit 1; \
		done; \
	done

.PHONY: generate
generate: proto

.PHONY: proto
proto:
	@echo "generating protobuf stubs..."
	@mkdir -p pkg/api
	$(PROTOC) --go_out=paths=source_relative:. proto/common.proto proto/evidence.proto proto/edge_control.proto || \
		echo "skipping proto (protoc not installed?): stub generation disabled"

.PHONY: test
test:
	$(GO) test -race -count=1 -timeout=120s ./...

.PHONY: test-property
test-property:
	$(GO) test -race -tags=property -count=1 -timeout=600s ./tests/property/...

.PHONY: test-fuzz
test-fuzz:
	$(GO) test -race -fuzz=. -fuzztime=60s ./tests/fuzz/...

.PHONY: test-netem
test-netem:
	@echo "Running connectivity/disconnectivity state-machine tests with netem..."
	@sudo -n bash ci/netem/run-tests.sh 2>/dev/null || bash ci/netem/run-tests.sh

.PHONY: vet
vet:
	$(GO) vet ./...

.PHONY: lint
lint:
	@command -v golangci-lint >/dev/null 2>&1 && golangci-lint run ./... || echo "golangci-lint unavailable"

.PHONY: tidy
tidy:
	$(GO) mod tidy

.PHONY: clean
clean:
	rm -rf $(BIN_DIR)
	$(GO) clean -cache -testcache

.PHONY: docker
docker:
	docker build -f deploy/docker/Dockerfile.edge-node         -t sentinel/edge-node:local .
	docker build -f deploy/docker/Dockerfile.fusion-engine     -t sentinel/fusion-engine:local .
	docker build -f deploy/docker/Dockerfile.evidence-ledger   -t sentinel/evidence-ledger:local .
	docker build -f deploy/docker/Dockerfile.fleet-controller  -t sentinel/fleet-controller:local .
	docker build -f deploy/docker/Dockerfile.analyst-api       -t sentinel/analyst-api:local .
	docker build -f deploy/docker/Dockerfile.attestation-service -t sentinel/attestation-service:local .
	docker build -f deploy/docker/Dockerfile.policy-enforcer   -t sentinel/policy-enforcer:local .
	docker build -f deploy/docker/Dockerfile.satellite-ingestor -t sentinel/satellite-ingestor:local .
	docker build -f deploy/docker/Dockerfile.sentinel-verifier -t sentinel/sentinel-verifier:local .

.PHONY: docker-face-recognition
docker-face-recognition:
	docker build -f services/face_recognition/Dockerfile -t sentinel/face-recognition:local ./services/face_recognition

.PHONY: docker-push
docker-push: docker
	@echo "set REGISTRY before pushing"

.PHONY: ci
ci: generate build test vet lint
	@echo "CI pipeline complete"

.PHONY: ci-gitops-preview
ci-gitops-preview:
	@echo "Rendering fleet GitOps manifests preview..."
	@ls deploy/k8s 2>/dev/null || echo "no k8s manifests yet"
	@kubectl kustomize deploy/k8s 2>/dev/null || echo "(kubectl/kustomize not installed — skipping render)"

.PHONY: k8s-apply
k8s-apply:
	kubectl apply -k deploy/k8s

.PHONY: k8s-diff
k8s-diff:
	kubectl diff -k deploy/k8s

.PHONY: up-infra
up-infra:
	docker compose --profile infra up -d

.PHONY: up-observability
up-observability:
	docker compose --profile observability up -d

.PHONY: up-services
up-services:
	docker compose --profile services up -d

.PHONY: up-all
up-all:
	docker compose --profile infra --profile observability --profile services up -d

.PHONY: down
down:
	docker compose down

# ── Local Dev Stack Orchestrator (single command, cross-language) ─────────
# Launches Go services, Rust edge-ingest, Python AI services, CCTV Go server,
# and the React Vite UI.  Ctrl+C tears down all children.
#
# Options (Windows native .cmd wrapper — also works from WSL/Git Bash):
#   make dev                        # start all app services (infra already running)
#   make dev-infra                  # start infra (docker) + all app services
#   make dev-only GO=go,py,web      # start only listed groups
#   make dev-except SKIP=cctv,rust  # start all except listed groups
#   make dev-plan                   # dry run — print startup plan
#
# On Windows/cmd.exe you can also call directly:
#   start-dev                       # same as `make dev`
#   start-dev /infra                # same as `make dev-infra`

.PHONY: dev
dev:
	@powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$(CURDIR)/scripts/dev-start.ps1"

.PHONY: dev-infra
dev-infra:
	@powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$(CURDIR)/scripts/dev-start.ps1" -Infra

.PHONY: dev-only
dev-only:
	@powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$(CURDIR)/scripts/dev-start.ps1" -Only $(GO)

.PHONY: dev-except
dev-except:
	@powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$(CURDIR)/scripts/dev-start.ps1" -Except $(SKIP)

.PHONY: dev-plan
dev-plan:
	@powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$(CURDIR)/scripts/dev-start.ps1" -Infra -DryRun

# ── .env Initialization (crypto-random DEV secrets, never commit) ─────────
#   make env-init      : create .env if missing; validate if present
#   make env-reset     : DELETE .env and regenerate (use carefully!)

.PHONY: env-init
env-init:
	@powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$(CURDIR)/scripts/init-env.ps1"

.PHONY: env-reset
env-reset:
	@powershell.exe -NoProfile -ExecutionPolicy Bypass -File "$(CURDIR)/scripts/init-env.ps1" -Force
