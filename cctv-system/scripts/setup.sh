#!/usr/bin/env bash
# SENTINEL CCTV – Development environment setup
# Usage: bash scripts/setup.sh
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(dirname "$SCRIPT_DIR")"

GREEN='\033[0;32m'; YELLOW='\033[1;33m'; RED='\033[0;31m'; NC='\033[0m'
info()  { echo -e "${GREEN}[setup]${NC} $*"; }
warn()  { echo -e "${YELLOW}[warn]${NC}  $*"; }
error() { echo -e "${RED}[error]${NC} $*" >&2; exit 1; }

# ── Prerequisites check ───────────────────────────────────────────────────────
info "Checking prerequisites..."

require() {
  command -v "$1" >/dev/null 2>&1 || error "'$1' is required but not installed."
}

require go
require docker
require psql

GO_VERSION=$(go version | awk '{print $3}' | sed 's/go//')
REQUIRED_GO="1.22"
if ! printf '%s\n%s\n' "$REQUIRED_GO" "$GO_VERSION" | sort -V -C; then
  error "Go $REQUIRED_GO+ required, found $GO_VERSION"
fi
info "Go $GO_VERSION OK"

# ── .env file ────────────────────────────────────────────────────────────────
if [ ! -f "$ROOT_DIR/.env" ]; then
  info "Creating .env from .env.example..."
  cp "$ROOT_DIR/.env.example" "$ROOT_DIR/.env"
  warn ".env created — edit it before starting the server!"
else
  info ".env already exists"
fi

# Source .env for subsequent steps.
set -a
# shellcheck disable=SC1091
source "$ROOT_DIR/.env" 2>/dev/null || true
set +a

# ── Go modules ───────────────────────────────────────────────────────────────
info "Downloading Go modules..."
cd "$ROOT_DIR"
go mod download
go mod tidy
info "Go modules OK"

# ── Build ────────────────────────────────────────────────────────────────────
info "Building binary..."
make build
info "Binary: bin/cctv-server"

# ── Recordings directory ──────────────────────────────────────────────────────
RECORDINGS_DIR="${RECORDINGS_DIR:-/var/cctv/recordings}"
if [ ! -d "$RECORDINGS_DIR" ]; then
  info "Creating recordings directory: $RECORDINGS_DIR"
  mkdir -p "$RECORDINGS_DIR" || warn "Could not create $RECORDINGS_DIR — check permissions"
fi

# ── PostgreSQL ───────────────────────────────────────────────────────────────
info "Checking PostgreSQL connection..."
DB_HOST="${DB_HOST:-localhost}"
DB_PORT="${DB_PORT:-5432}"
DB_USER="${DB_USER:-cctv}"
DB_PASSWORD="${DB_PASSWORD:-changeme}"
DB_NAME="${DB_NAME:-cctv}"
export PGPASSWORD="$DB_PASSWORD"

# Create database if it doesn't exist.
if ! psql -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" -lqt 2>/dev/null | cut -d'|' -f1 | grep -qw "$DB_NAME"; then
  info "Creating database '$DB_NAME'..."
  psql -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" postgres \
    -c "CREATE DATABASE $DB_NAME;" 2>/dev/null || warn "Could not create database — may already exist"
fi

info "Running init-db.sql..."
psql -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" "$DB_NAME" \
  -f "$SCRIPT_DIR/init-db.sql" && info "Database initialised" \
  || warn "Database init failed — check connection settings in .env"

unset PGPASSWORD

# ── Optional: Docker services ─────────────────────────────────────────────────
if command -v docker-compose >/dev/null 2>&1 || docker compose version >/dev/null 2>&1; then
  read -rp "Start supporting services (Postgres, Redis) via Docker? [y/N] " ans
  if [[ "${ans,,}" == "y" ]]; then
    info "Starting Docker services..."
    COMPOSE_FILE="$ROOT_DIR/deployments/docker/docker-compose.yml"
    if [ -f "$COMPOSE_FILE" ]; then
      docker compose -f "$COMPOSE_FILE" up -d postgres redis
      info "Waiting for services to be ready..."
      sleep 5
    else
      warn "docker-compose.yml not found at $COMPOSE_FILE"
    fi
  fi
fi

# ── Done ─────────────────────────────────────────────────────────────────────
echo ""
info "Setup complete!"
echo ""
echo "  Start the server:  make run"
echo "  Run tests:         make test"
echo "  API base URL:      http://localhost:${SERVER_PORT:-8080}"
echo "  Default login:     admin / changeme  (change immediately!)"
echo ""
warn "Remember to set a strong JWT_SECRET in .env before production use."
