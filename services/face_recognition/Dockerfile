# ── SENTINEL Face Recognition Service ────────────────────────────────────────
# Multi-stage build:
#   Stage 1 (builder) — install wheels into a venv so they are
#                        pre-compiled and isolated.
#   Stage 2 (runtime) — copy only the venv + source; no build tools.
#
# Resulting image is ~900 MB when InsightFace is included (ONNX Runtime +
# model weights), ~300 MB for the PyTorch-only fallback path.
#
# Build args:
#   PYTHON_VERSION   — default 3.11
#   WITH_INSIGHTFACE — set to "1" to install insightface + onnxruntime
#
# Example:
#   docker build -f services/face_recognition/Dockerfile \
#     --build-arg WITH_INSIGHTFACE=1 \
#     -t sentinel/face-recognition:local \
#     ./services/face_recognition
# ─────────────────────────────────────────────────────────────────────────────
ARG PYTHON_VERSION=3.11
ARG WITH_INSIGHTFACE=0

# ── Stage 1: builder ──────────────────────────────────────────────────────────
FROM python:${PYTHON_VERSION}-slim AS builder

# Install build toolchain and PostgreSQL headers for asyncpg/psycopg2.
RUN apt-get update && apt-get install -y --no-install-recommends \
        gcc \
        g++ \
        libpq-dev \
        libffi-dev \
        libssl-dev \
        libgomp1 \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /build

# Copy only requirements first so Docker caches this layer when source changes.
COPY requirements.txt ./

# Create a virtual environment and install dependencies into it.
RUN python -m venv /opt/venv
ENV PATH="/opt/venv/bin:$PATH"

# Core dependencies (always installed)
RUN pip install --upgrade pip && \
    pip install --no-cache-dir -r requirements.txt

# Optional: InsightFace + ONNX Runtime (set WITH_INSIGHTFACE=1 at build time)
ARG WITH_INSIGHTFACE
RUN if [ "$WITH_INSIGHTFACE" = "1" ]; then \
        pip install --no-cache-dir \
            insightface==0.7.3 \
            onnxruntime==1.18.1 \
            opencv-python-headless==4.10.0.84; \
    fi

# ── Stage 2: runtime ──────────────────────────────────────────────────────────
FROM python:${PYTHON_VERSION}-slim AS runtime

# Runtime system dependencies only (no compiler).
RUN apt-get update && apt-get install -y --no-install-recommends \
        libpq5 \
        libgomp1 \
        curl \
    && rm -rf /var/lib/apt/lists/*

# Non-root user for principle of least privilege.
RUN groupadd -g 10001 sentinel && \
    useradd -u 10000 -g sentinel -s /sbin/nologin -d /app -M sentinel

# Copy pre-built venv from builder stage.
COPY --from=builder /opt/venv /opt/venv
ENV PATH="/opt/venv/bin:$PATH"

WORKDIR /app

# Copy application source files only (no __pycache__).
COPY --chown=sentinel:sentinel \
     server.py database.py models.py watchlist.py policy_engine.py schema.sql ./

# Environment defaults — override at runtime via docker-compose or K8s env.
ENV PYTHON_AI_HOST=0.0.0.0 \
    PYTHON_AI_PORT=8000 \
    SENTINEL_ENV=prod \
    ARCFACE_MATCH_THRESHOLD=0.70

USER sentinel

EXPOSE 8000/tcp

# Health check — liveness probe against the public /healthz endpoint.
HEALTHCHECK --interval=15s --timeout=10s --start-period=30s --retries=3 \
    CMD curl -f http://localhost:8000/healthz || exit 1

ENTRYPOINT ["python", "server.py"]

LABEL org.opencontainers.image.title="sentinel-face-recognition" \
      org.opencontainers.image.description="SENTINEL Biometric Service — ArcFace 512-D, pgvector, dual-control, RBAC" \
      org.opencontainers.image.vendor="survetic" \
      org.opencontainers.image.source="https://github.com/survetic/sentinel"
