## SENTINEL CCTV – Makefile
## Requires: Go 1.22+, Docker, docker-compose

MODULE   := github.com/survetic/sentinel/cctv-system
BINARY   := bin/cctv-server
CMD      := ./cmd/server
VERSION  := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS  := -ldflags "-X main.Version=$(VERSION) -s -w"

# ── Build ────────────────────────────────────────────────────────────────────

.PHONY: build
build:
	@mkdir -p bin
	go build $(LDFLAGS) -o $(BINARY) $(CMD)

.PHONY: build-linux
build-linux:
	@mkdir -p bin
	GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o $(BINARY)-linux-amd64 $(CMD)

.PHONY: run
run: build
	./$(BINARY)

.PHONY: dev
dev:
	go run $(CMD)/main.go

# ── Test ─────────────────────────────────────────────────────────────────────

.PHONY: test
test:
	go test -race -count=1 ./...

.PHONY: test-cover
test-cover:
	go test -race -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report: coverage.html"

# ── Lint / Format ────────────────────────────────────────────────────────────

.PHONY: lint
lint:
	@which golangci-lint > /dev/null || (echo "install golangci-lint first: https://golangci-lint.run/usage/install/" && exit 1)
	golangci-lint run ./...

.PHONY: fmt
fmt:
	gofmt -w .
	goimports -w . 2>/dev/null || true

.PHONY: vet
vet:
	go vet ./...

# ── Dependencies ─────────────────────────────────────────────────────────────

.PHONY: deps
deps:
	go mod download
	go mod tidy

.PHONY: deps-upgrade
deps-upgrade:
	go get -u ./...
	go mod tidy

# ── Database ─────────────────────────────────────────────────────────────────

.PHONY: db-init
db-init:
	@echo "Running init-db.sql against $$DATABASE_DSN"
	psql "$$DATABASE_DSN" -f scripts/init-db.sql

.PHONY: db-reset
db-reset:
	@echo "WARNING: this drops and recreates all tables!"
	@read -p "Are you sure? [y/N] " ans && [ "$$ans" = "y" ]
	psql "$$DATABASE_DSN" -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public;"
	psql "$$DATABASE_DSN" -f scripts/init-db.sql

# ── Docker ───────────────────────────────────────────────────────────────────

.PHONY: docker-build
docker-build:
	docker build -f deployments/docker/Dockerfile -t sentinel-cctv:$(VERSION) .

.PHONY: docker-up
docker-up:
	docker-compose -f deployments/docker/docker-compose.yml up -d

.PHONY: docker-down
docker-down:
	docker-compose -f deployments/docker/docker-compose.yml down

.PHONY: docker-logs
docker-logs:
	docker-compose -f deployments/docker/docker-compose.yml logs -f cctv-server

# ── Misc ─────────────────────────────────────────────────────────────────────

.PHONY: clean
clean:
	rm -rf bin/ coverage.out coverage.html

.PHONY: help
help:
	@grep -E '^[a-zA-Z_-]+:' Makefile | sort | awk -F: '{printf "  %-20s\n", $$1}'
