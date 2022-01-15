# ──────────────────────────────────────────────────────────────────────────────
# SENTINEL — HashiCorp Vault Production Server Configuration
#
# Replace the docker-compose `server -dev` command with:
#   command: server -config=/vault/config/vault-server.hcl
# and mount this file at /vault/config/vault-server.hcl.
#
# This template uses integrated Raft storage (no external Consul dependency).
# For a multi-node HA cluster, add retry_join blocks for each peer node.
# ──────────────────────────────────────────────────────────────────────────────

# ── Storage backend ────────────────────────────────────────────────────────────
# Integrated Raft (built-in, no external dependency).
storage "raft" {
  path    = "/vault/data"
  node_id = "sentinel-vault-node-1"

  # For HA — add one block per additional Vault node:
  # retry_join {
  #   leader_api_addr = "https://vault-node-2:8200"
  # }
}

# ── Listener ──────────────────────────────────────────────────────────────────
listener "tcp" {
  address       = "0.0.0.0:8200"
  # In production: set tls_cert_file and tls_key_file.
  # For mTLS with services: also set tls_client_ca_file.
  tls_disable   = "false"
  tls_cert_file = "/vault/tls/vault.crt"
  tls_key_file  = "/vault/tls/vault.key"

  # Telemetry
  telemetry {
    unauthenticated_metrics_access = false
  }
}

# ── Cluster ───────────────────────────────────────────────────────────────────
cluster_addr  = "https://sentinel-vault:8201"
api_addr      = "https://sentinel-vault:8200"
cluster_name  = "sentinel-sovereign"

# ── Seal ──────────────────────────────────────────────────────────────────────
# Auto-unseal via a cloud KMS prevents the manual unseal key ceremony on restart.
# Uncomment the appropriate block for your environment.

# AWS KMS auto-unseal:
# seal "awskms" {
#   region     = "eu-west-1"
#   kms_key_id = "alias/sentinel-vault-unseal"
# }

# GCP Cloud KMS auto-unseal:
# seal "gcpckms" {
#   project     = "sentinel-sovereign"
#   region      = "europe-west4"
#   key_ring    = "sentinel-vault"
#   crypto_key  = "vault-unseal"
# }

# ── Telemetry ─────────────────────────────────────────────────────────────────
telemetry {
  prometheus_retention_time = "30s"
  disable_hostname          = false
}

# ── UI ────────────────────────────────────────────────────────────────────────
ui = false  # Disable Vault UI in production; access via CLI/API only.

# ── Logging ───────────────────────────────────────────────────────────────────
log_level  = "warn"
log_format = "json"
