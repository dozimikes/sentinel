# SENTINEL - Sovereign Edge Intelligence and Zero-Trust Biometric Platform

[![Go 1.22](https://img.shields.io/badge/Go-1.22-00ADD8?style=flat-square&logo=go)](https://go.dev)
[![Python 3.11](https://img.shields.io/badge/Python-3.11-3776AB?style=flat-square&logo=python)](https://python.org)
[![Rust](https://img.shields.io/badge/Rust-2021-CE422B?style=flat-square&logo=rust)](https://www.rust-lang.org)
[![React 18](https://img.shields.io/badge/Frontend-React%2018%20%2B%20Vite-61DAFB?style=flat-square&logo=react)](https://vitejs.dev)
[![OPA Rego](https://img.shields.io/badge/Policy-OPA%20Rego-blueviolet?style=flat-square)](https://openpolicyagent.org)
[![ML-DSA-87 + ML-KEM-768](https://img.shields.io/badge/PQC-ML--DSA--87%20%2B%20ML--KEM--768-orange?style=flat-square)](https://csrc.nist.gov/pubs/fips/204/final)

SENTINEL is a sovereign edge-intelligence platform for multi-sensor surveillance,
biometric verification, evidence integrity, and fleet orchestration in isolated
or hybrid network environments.

---

## Table of Contents

1. [Architecture Overview](#1-architecture-overview)
2. [Implementation Status](#2-implementation-status)
3. [Technology Stack](#3-technology-stack)
4. [Security Architecture](#4-security-architecture)
5. [Cryptographic Trust Layer](#5-cryptographic-trust-layer)
6. [Zero-Trust Policy Engine](#6-zero-trust-policy-engine)
7. [Biometric Pipeline](#7-biometric-pipeline)
8. [Intelligence Services](#8-intelligence-services)
9. [Edge Sensor Fabric](#9-edge-sensor-fabric)
10. [Data Fabric](#10-data-fabric)
11. [Resilience and Observability](#11-resilience-and-observability)
12. [Dual-Control Two-Man Rule](#12-dual-control-two-man-rule)
13. [Fail-Secure Offline Semantics](#13-fail-secure-offline-semantics)
14. [Directory Structure](#14-directory-structure)
15. [Database Schema](#15-database-schema)
16. [Environment Configuration](#16-environment-configuration)
17. [Deployment and Quick Start](#17-deployment-and-quick-start)
18. [REST API Reference](#18-rest-api-reference)
19. [Access Control and Role Matrix](#19-access-control-and-role-matrix)
20. [Troubleshooting](#20-troubleshooting)

---

## 1. Architecture Overview

```
+----------------------------------------------------------------------+
|            ANALYST WORKBENCH  (React 18 + Vite + Tauri)             |
|  Geo Map  Entity Graph  Cases  Sensor Health  Alert Triage           |
|  Evidence Chain  Biometric Queue  Face Engine  Local Matcher         |
|  Fleet Control  Bandwidth Monitor  Offline Verifier  Settings        |
+-------------------------------+--------------------------------------+
                                |  HTTPS / Bearer JWT / mTLS
+-------------------------------v--------------------------------------+
|       API GATEWAY  (Go  cmd/analyst-api + circuit breaker)           |
|  Rate limiting  JWT validation  OPA sidecar  Audit log               |
+------------+-------------------------------------------+------------+
             |                                           |
+------------v--------------+       +-------------------v------------+
|  BIOMETRIC SERVICE        |       |  INTELLIGENCE SERVICES  (Go)   |
|  Python / FastAPI         |       |  Fusion  Temporal  Identity    |
|  ArcFace 512-D  PAD       |       |  Anomaly  LinUCB Bandit        |
|  bcrypt  OPA policy       |       |  Knowledge Graph  GIS          |
+------------+--------------+       +-------------------+------------+
             |                                           |
+------------v-------------------------------------------v-----------+
|                         DATA FABRIC                                 |
|  PostgreSQL+pgvector  TimescaleDB  Neo4j  MinIO                     |
|  Kafka event bus  Trillian RFC 6962 evidence ledger                 |
+---------------------------------------------------------------------+
             |
+------------v-------------------------------------------------------+
|               CRYPTOGRAPHIC TRUST LAYER                            |
|  Ed25519 + ML-DSA-87 (FIPS 204)  ML-KEM-768 (FIPS 203)            |
|  PKI CA hierarchy  HashiCorp Vault KMS  TPM attestation            |
|  HKDF-SHA-512 hybrid session keys  mTLS                            |
+--------------------------------------------------------------------+
             |
+------------v-------------------------------------------------------+
|               EDGE SENSOR FABRIC                                   |
|  NVIDIA Jetson AGX  RTSP/ONVIF  Radar  UAV  Satellite              |
|  Connected / Degraded / Disconnected FSM                           |
|  Rust Edge Ingest  Go Legacy Gateway (Modbus/Profibus)             |
|  Power Manager (UPS / graceful shutdown)  OTA canary rollout       |
+--------------------------------------------------------------------+
```

---

## 2. Implementation Status

### Analyst Workbench (React 18 + Vite + Tauri)

| Component | File |
|---|---|
| Intelligence Timeline (Geospatial Map) | `web/src/components/GeospatialMap.jsx` |
| Entity Graph Viewer | `web/src/components/KnowledgeGraphView.jsx` |
| Case Management and Workflow | `web/src/components/Settings.jsx` + `internal/command/cases/manager.go` |
| Sensor Health Dashboard | `web/src/components/BandwidthMonitor.jsx` |
| Evidence Explorer (Provenance Chain) | `web/src/components/EvidenceChainInspector.jsx` |
| Alert Triage Queue | `web/src/components/AlertTriageQueue.jsx` |
| Biometric Candidate Queue | `web/src/components/BiometricCandidateQueue.jsx` |
| Facial Recognition Engine | `web/src/components/FacialRecognitionEngine.jsx` |
| Fleet Control Plane | `web/src/components/FleetControlPlane.jsx` |
| Bandwidth Monitor / Comms Scheduler | `web/src/components/BandwidthMonitor.jsx` |
| Offline Verifier | `web/src/App.jsx` OfflineVerifier component |
| Local Face Matcher (WebAssembly) | `web/src/components/LocalFaceMatcher.jsx` + `web/src/utils/wasmFaceMatcher.js` |
| Settings and RBAC Admin | `web/src/components/Settings.jsx` |
| Auth and Elevation | `web/src/components/LoginScreen.jsx` + `AdminLoginModal.jsx` |
| Desktop Shell (Tauri) | `web/src-tauri/src/main.rs` |
| Desktop Shell (Electron) | `web/electron/main.cjs` + `preload.cjs` |

### API Gateway

| Component | File |
|---|---|
| Rate limiting per user/IP | `services/face_recognition/server.py` (sliding-window rate limiter) |
| JWT / mTLS validation | `server.py` + `internal/trust/crypto/provider.go` |
| Request routing | `cmd/analyst-api/main.go` |
| Response transformation | FastAPI response models |
| Audit trail (access log) | Structured logging throughout |
| Circuit breaker | `cmd/analyst-api/circuitbreaker.go` + `internal/comms/circuitbreaker/breaker.go` |
| mTLS to Python AI service | `cmd/analyst-api/mtls.go` (SENTINEL_MTLS_ENABLED env) |
| Request validation | Pydantic models in `server.py` |

### Zero-Trust Policy Enforcement (OPA Sidecar)

| Component | File |
|---|---|
| Role-based (RBAC) | `internal/policy/opa/policies/authz.rego` |
| Attribute-based (ABAC) | `authz.rego` + `services/face_recognition/policy_engine.py` |
| Zone / Sector clearance | `authz.rego` (5-level clearance hierarchy) |
| Time-based Window | `internal/policy/opa/policies/time_window.rego` |
| Device Posture / Trust Score | `internal/trust/truststate/evaluator.go` |
| Case Context | `internal/command/cases/manager.go` |
| OPA engine (real Rego from policy dir, full input schema) | `internal/policy/opa/engine.go` |

### Biometric Processing (Python / FastAPI)

| Component | File |
|---|---|
| Face Detection (RetinaFace) | `services/face_recognition/models.py` (InsightFace path) |
| Face Alignment / Quality Assessment | `models.py` + `internal/intelligence/identity/resolver.go` |
| ArcFace 512-D Embedding | `models.py` (InsightFace + PyTorch fallback, no fabricated attrs) |
| 1:N Watchlist Search | `services/face_recognition/watchlist.py` (NumPy cosine + pgvector) |
| Liveness / Anti-Spoof PAD | `models.py` (InsightFace path; None on PyTorch-only path) |
| Request-scoped embedding | Embeddings never written to DB |

### Intelligence Services (Go)

| Component | File |
|---|---|
| Multimodal Fusion (weighted provenance) | `internal/intelligence/fusion/engine.go` |
| Temporal Reasoning (Kalman / StateSpace) | `internal/intelligence/temporal/engine.go` |
| Anomaly Detection (Z-Score, configurable) | `internal/intelligence/anomaly/zscore.go` |
| Identity Resolution (Entity Graph) | `internal/intelligence/identity/resolver.go` |
| Recommendation Engine (LinUCB Bandit) | `internal/intelligence/recommendation/engine.go` |
| Exposure Scoring (location/time/asset) | `internal/intelligence/recommendation/engine.go` |
| GIS Service (zones, FOV, spoof detection) | `internal/command/gis/service.go` |
| Knowledge Graph | `internal/intelligence/knowledgegraph/graph.go` |
| Autonomy enforcer (Class A/B/C/D) | `internal/intelligence/autonomy/enforcer.go` |
| Uncertainty propagation | `internal/intelligence/uncertainty/engine.go` |
| Degraded coverage tracker | `internal/intelligence/degraded/builder.go` |

### Evidence Chain Service

| Component | File |
|---|---|
| Ed25519 + ML-DSA-87 signing | `internal/edge/hashchain/chain.go` |
| SHA-256 hash-chain | `chain.go` |
| RFC 6962 Merkle log | `internal/data/ledger/trillian.go` |
| RFC 6962 inclusion proof | `trillian.go` inclusionPathLocked() |
| RFC 6962 consistency proof | `trillian.go` ConsistencyProof() |
| ContentAddressedID per envelope | `chain.go` via `evidence.ComputeContentID()` |
| Signed checkpoint | `chain.go` Checkpoint() |
| Store-and-forward queue | `internal/edge/signedqueue/queue.go` |

### Data Fabric

| Component | File |
|---|---|
| Time-series DB (in-memory fallback) | `internal/data/timeseries/store.go` |
| Time-series DB (real TimescaleDB, pgx v5) | `internal/data/timeseries/timescale_store.go` |
| Knowledge Graph (in-memory MemoryGraph) | `internal/intelligence/knowledgegraph/graph.go` |
| Knowledge Graph (real Neo4j Bolt driver) | `internal/intelligence/knowledgegraph/neo4j_graph.go` |
| QueryPath BFS on MemoryGraph | `internal/intelligence/knowledgegraph/graph.go` |
| Event Bus (in-memory fallback) | `internal/data/eventfabric/fabric.go` |
| Event Bus (real Kafka/Redpanda client) | `internal/data/eventfabric/kafka_fabric.go` |
| Object Store (MinIO) | `internal/data/objectstore/store.go` |
| Evidence Ledger (Trillian) | `internal/data/ledger/trillian.go` |
| PostgreSQL + pgvector | `services/face_recognition/database.py` + `schema.sql` |
| Provenance grading (P0-P4) | `internal/data/provenance/grading.go` |

### Cryptographic Trust Layer

| Component | File |
|---|---|
| Root CA / Intermediate CA / Leaf Certs | `internal/trust/pki/ca.go` |
| Ed25519 signing | `internal/trust/crypto/provider.go` |
| ML-DSA-87 signing (FIPS 204, real) | `trust/crypto/provider.go` via `cloudflare/circl v1.6.4` |
| ML-KEM-768 key exchange (FIPS 203, real) | `trust/crypto/provider.go` via `filippo.io/mlkem768` |
| Real X25519 DH (dedicated key, not Ed25519 reuse) | `trust/crypto/provider.go` via `golang.org/x/crypto/curve25519` |
| HKDF-SHA-512 combined session key | `trust/crypto/provider.go` |
| Key store | `internal/trust/crypto/keystore.go` |
| Vault KMS client (Transit/KV/PKI) | `internal/trust/vault/client.go` |
| Vault AppRole + Kubernetes SA auth | `internal/trust/vault/approle.go` |
| Vault token auto-renewal loop | `internal/trust/vault/approle.go` |
| Remote Attestation (TPM PCR extend chain) | `internal/trust/attestation/generator.go` |
| Nonce freshness + single-use replay protection | `internal/trust/attestation/generator.go` NonceStore |
| PCR0 sequential extend (bootloader, kernel, firmware) | `internal/trust/attestation/generator.go` |
| Certificate auto-renewal policy | `trust/pki/ca.go` DefaultRiskClasses |
| CRL generation (RFC 5280, reason codes) | `internal/trust/pki/crl.go` |
| OCSP responder (serial lookup) | `internal/trust/pki/crl.go` |

### Resilience and Observability

| Component | File |
|---|---|
| Metrics collector | `internal/observability/metrics.go` |
| Prometheus exporter (/metrics) | `internal/observability/exporter.go` |
| Loki structured log shipper | `internal/observability/exporter.go` |
| Alertmanager webhook sender | `internal/observability/exporter.go` |
| Distributed trace IDs | `pkg/trace/trace.go` |
| Synthetic monitoring / SLA probes | `metrics.go` + `exporter.go` |
| Prometheus config | `deploy/config/prometheus.yml` |
| Alerting rules | `deploy/config/alerts.yml` |
| Loki config | `deploy/config/loki.yaml` |
| Grafana dashboards | `deploy/config/grafana/` |

### Edge Sensor Fabric

| Component | File |
|---|---|
| Sensor Abstraction Layer | `internal/edge/sensor/adapter.go` |
| RTSP / IP Camera ingest | `internal/edge/sensor/camera_ingestor.go` |
| Satellite ingest | `internal/edge/sensor/satellite.go` |
| ONNX Runtime / TFLite inference | `internal/edge/inference/runtime.go` |
| Connected / Degraded / Disconnected FSM | `internal/edge/state_machine.go` |
| Signed store-and-forward queue | `internal/edge/signedqueue/queue.go` |
| Power Manager (UPS / shutdown / sleep) | `internal/edge/power/manager.go` |
| Device enrollment (TPM-attested) | `internal/fleet/enrollment/registry.go` |
| Device provisioning | `internal/fleet/provisioning/service.go` |
| OTA update agent (canary rollout) | `internal/fleet/gitops/driver.go` |
| Rust Edge Ingest Service | `services/edge_ingest/` (Tokio, SQLite queue, Ed25519 chain) |
| Legacy Gateway (Modbus/Profibus) | `services/legacy_gateway/gateway.go` + `sensor_channels.json` |

### MLOps

| Component | File |
|---|---|
| Model artifact registry (signed, versioned) | `internal/mlops/modelregistry/registry.go` |
| Shadow / canary / promote / rollback | `internal/mlops/lifecycle/controller.go` |

### Kubernetes and Deployment

| Component | File |
|---|---|
| Namespace and ConfigMap | `deploy/k8s/00-namespace.yaml`, `01-configmap.yaml` |
| Secrets template | `deploy/k8s/02-secrets.yaml` |
| Policy Enforcer deployment | `deploy/k8s/10-policy-enforcer.yaml` |
| Evidence Ledger deployment | `deploy/k8s/20-evidence-ledger.yaml` |
| Fusion Engine deployment | `deploy/k8s/30-fusion-engine.yaml` |
| Analyst API deployment | `deploy/k8s/40-analyst-api.yaml` |
| Edge Node DaemonSet | `deploy/k8s/50-edge-node.yaml` |
| Fleet Controller deployment | `deploy/k8s/60-fleet-controller.yaml` |
| Kustomization | `deploy/k8s/99-kustomization.yaml` |
| Dockerfiles (9 services) | `deploy/docker/Dockerfile.*` |

### Testing

| Component | File |
|---|---|
| Property-based tests - hash chain invariants (10 properties) | `tests/property/hashchain_property_test.go` |
| Fuzz tests - envelope JSON parsing (4 targets) | `tests/fuzz/envelope_fuzz_test.go` |
| Unit tests - hash chain | `internal/edge/hashchain/chain_test.go` |
| Unit tests - edge FSM | `internal/edge/state_machine_test.go` |
| Unit tests - Trillian ledger | `internal/data/ledger/trillian_test.go` |
| Unit tests - event fabric | `internal/data/eventfabric/fabric_test.go` |
| netem disconnection tests | `ci/netem/run-tests.sh` |

---

## 3. Technology Stack

| Layer | Technology | Version | Purpose |
|---|---|---|---|
| Edge Gateway | Go | 1.22+ | Ingress proxy, OPA sidecar, circuit breaker |
| Biometric Core | Python / FastAPI | 3.11+ | ArcFace inference, RBAC, dual-control API |
| Edge Ingest | Rust / Tokio | 2021 edition | High-throughput async sensor ingest, SQLite queue |
| Legacy Gateway | Go | 1.22+ | Modbus TCP/RTU to SENTINEL JSON translator |
| Vector Database | PostgreSQL + pgvector | 16 + 0.7+ | 512-dim cosine similarity |
| Time-series | TimescaleDB | 2.x | Sensor telemetry, baselines |
| Knowledge Graph | Neo4j (real Bolt driver via GraphFromEnv) | v5 | Entity/relationship graph |
| Event Bus | Kafka/Redpanda (real client via FabricFromEnv) | 3.x | Durable ordered event streams |
| Object Store | MinIO | 2024+ | Encrypted media, signed model artifacts |
| Evidence Ledger | RFC 6962 (Trillian interface) | - | Append-only Merkle log |
| ML-DSA-87 | cloudflare/circl | v1.6.4 | FIPS 204 post-quantum signing (real) |
| ML-KEM-768 | filippo.io/mlkem768 | latest | FIPS 203 key encapsulation (real) |
| Key Management | HashiCorp Vault | 1.16+ | Transit EaaS, KV secrets, dynamic PKI |
| Policy Engine | OPA Rego | 0.64+ | RBAC, ABAC, time-window, trust-score |
| Frontend | React 18 + Vite | 18.3 / 5.4 | Analyst console |
| Desktop Shell | Tauri (Rust) | 2.x | Native desktop packaging |
| Desktop Shell | Electron | 28 | Alternative desktop packaging |
| Containers | Docker / Compose | 24.0+ | Local deployment |
| Kubernetes | k8s manifests + Kustomize | - | Production orchestration |

---

## 4. Security Architecture

### Authentication

- **Passwords**: bcrypt cost factor 12. No cleartext ever stored or logged.
- **JWT**: HMAC-SHA256 signed, 8-hour TTL, per-token jti revocation store with background TTL eviction.
- **Rate limiting**: 5 failures / 5-minute window triggers 10-minute lockout. Constant-time dummy bcrypt work prevents user-enumeration timing attacks.
- **Logout**: POST /api/v1/operators/logout immediately revokes the jti.
- **Re-authentication**: dual-control approvals require the approver to re-supply their password.

### Authorization

Every request passes through two independent enforcement points:

1. **Python PolicyEngine** - evaluated inline on every FastAPI route
2. **OPA Rego** - evaluated by the Go gateway sidecar before routing

Both implement the same role/action matrix. Divergence is a critical bug.

### Key Security Properties

- SUPERUSER_SECRET_KEY absence causes startup failure, not a warning
- No hardcoded credential defaults anywhere in the codebase
- Dual-control mutations return HTTP 503 if DB unavailable, never fail open
- All PQC uses real FIPS 204/203, no SHA-256 stubs

---

## 5. Cryptographic Trust Layer

### Algorithm Suites

| Suite | Signing | KEM | AEAD | Use Case |
|---|---|---|---|---|
| `classical/ed25519+chacha20poly1305` | Ed25519 | X25519 DH | ChaCha20-Poly1305 | Default |
| `classical/ed25519+aes256gcm` | Ed25519 | X25519 DH | AES-256-GCM | FIPS AEAD |
| `pq/mldsa87` | ML-DSA-87 (4627-byte sig) | - | - | Pure PQC signing |
| `hybrid/archival-ed25519-mldsa87` | Ed25519 + ML-DSA-87 | - | - | Long-lived evidence |
| `hybrid/transport-x25519-mlkem768` | Ed25519 | ML-KEM-768 + HKDF-SHA-512 | - | Session establishment |

### PKI Hierarchy

```
Offline Root CA  (Ed25519, M-of-N key ceremony)
    +-- Intermediate CA - Devices  (1-year)
    |   +-- Edge Node leaf  (90d or 365d per risk class)
    |   +-- Analyst Workstation leaf  (24h)
    +-- Intermediate CA - Services  (1-year)
        +-- Python AI Service leaf
        +-- Go Gateway leaf
```

### Vault Key Management

- **Transit**: encrypt/decrypt/sign/verify - key material never leaves Vault
- **KV v2**: JWT secrets, DB credentials with proactive rotation loop
- **PKI**: dynamic leaf certificate issuance
- **Offline cache**: 5-minute TTL when Vault is transiently unreachable
- **AppRole auth**: RoleID + SecretID exchange with auto-renewal loop
- **Kubernetes SA auth**: pod service account JWT presented to Vault auth endpoint

---

## 6. Zero-Trust Policy Engine

### Policy Files

| File | Covers |
|---|---|
| `internal/policy/opa/policies/authz.rego` | RBAC roles, ABAC clearance, dual-control gates, trust state |
| `internal/policy/opa/policies/time_window.rego` | Duty-hour windows, maintenance blackout, weekend mutation blocks, token age |

### Time-Window Policy

- Duty windows: INTELLIGENCE_ANALYST (05-22 UTC), FACIAL_RECOGNITION_REVIEWER (06-20 UTC), SECURITY_AUDITOR (07-19 UTC)
- Exempt 24/7: SUPERUSER, COMMANDER, AI_ADMINISTRATOR
- Maintenance blackout: `input.maintenance_window.active == true` blocks all access
- Weekend mutations: operator:enroll, operator:alter_role, operator:alter_status, rbac:mutate_matrix blocked on weekends for non-operational roles

### Device Trust Score

`internal/trust/truststate/evaluator.go` scores 0-100 from attestation and trust state:

| Score | State | Access |
|---|---|---|
| 80-100 | GREEN + FRESH | Full capability |
| 60-79 | AMBER or STALE | No command issuance, no evidence signing |
| 0-59 | RED or EXPIRED | Read-only, MFA required |

---

## 7. Biometric Pipeline

```
Raw JPEG/PNG bytes (never leaves browser in WebAssembly path)
    |
    v  RetinaFace (InsightFace) or geometric crop (PyTorch)
Face Detection and Alignment
    |
    v  ArcFace ResNet-100
512-D L2-normalised float32 embedding
    |
    v  ISO 30107-3 PAD (InsightFace path; None on PyTorch-only)
Liveness attestation
    |
    v  Quality: sharpness, occlusion, pose, brightness
Quality gate (PASS / FAIL)
    |
    v  Kalman multi-frame aggregation in float32 domain (resolver.go)
Weighted mean embedding (renormalised to unit sphere)
    |
    v  NumPy cosine similarity (watchlist.py) OR
       WebAssembly local vault (wasmFaceMatcher.js, no server call)
1:N watchlist search
    |
    v  Adaptive threshold (quality-aware, mode-calibrated)
Matches (similarity >= threshold)
    |
    v  Class B - Human-in-the-Loop triage queue
Operator disposition (CONFIRMED / DISMISSED / ESCALATED / QUARANTINED)
    |
    v  SHA-256 Merkle-chained disposition audit ledger
```

No fabricated biometric attributes. PyTorch path returns None for age, gender, liveness,
and landmarks. The server never substitutes synthetic values. The UI shows "Unavailable"
for any field not returned by the backend.

### Adaptive Threshold

| Mode | Threshold | Target FMR |
|---|---|---|
| ALERT_HIGH_RECALL | 0.62 | 1 : 10,000 |
| TRIAGE_BALANCED | 0.70 | 1 : 100,000 |
| STRICT_IDENTIFICATION | 0.78 | 1 : 1,000,000 |

### WebAssembly Local Face Matcher

`web/src/utils/wasmFaceMatcher.js` + `web/src/components/LocalFaceMatcher.jsx`:

- Runs entirely in the browser - probe image never transmitted to the server
- Web Worker with IndexedDB-backed vault (sentinel_wasm_vault)
- 8-wide unrolled dot-product loop for JS engine auto-vectorisation
- Vault synced from GET /api/v1/watchlist, persists across page reloads
- Configurable threshold (0.50-0.95) and top-K

---
