#!/usr/bin/env bash
# ── SENTINEL Kafka/Redpanda Topic Provisioning ────────────────────────────────
# Creates all canonical SENTINEL topics with correct partition counts and
# retention policies.  Run once after the broker is healthy.
#
# Usage:
#   ./scripts/provision_kafka_topics.sh [BROKERS] [PARTITIONS] [REPLICATION]
#
# Examples:
#   ./scripts/provision_kafka_topics.sh                          # defaults
#   ./scripts/provision_kafka_topics.sh redpanda:9092 4 1        # custom
#   KAFKA_BROKERS=redpanda:9092 ./scripts/provision_kafka_topics.sh
#
# Requirements:
#   rpk  (Redpanda CLI) — https://docs.redpanda.com/current/reference/rpk/
#   OR
#   kafka-topics.sh (Apache Kafka CLI) — set USE_KAFKA_CLI=1
# ─────────────────────────────────────────────────────────────────────────────
set -euo pipefail

BROKERS="${1:-${KAFKA_BROKERS:-localhost:9092}}"
PARTITIONS="${2:-4}"
REPLICATION="${3:-1}"
USE_KAFKA_CLI="${USE_KAFKA_CLI:-0}"

# ── Canonical SENTINEL topics ─────────────────────────────────────────────────
declare -A TOPICS
# topic-name → retention-ms (-1 = infinite)
TOPICS=(
  ["sentinel.detections.v1"]="86400000"        # 1 day
  ["sentinel.tracks.v1"]="604800000"           # 7 days
  ["sentinel.evidence.v1"]="-1"                # indefinite (Trillian anchored)
  ["sentinel.device.status.v1"]="3600000"      # 1 hour
  ["sentinel.alerts.v1"]="2592000000"          # 30 days
  ["sentinel.fleet.commands.v1"]="604800000"   # 7 days
  ["sentinel.synthetic.v1"]="3600000"          # 1 hour
)

create_topic_rpk() {
  local topic="$1"
  local retention="$2"
  rpk topic create "$topic" \
    --brokers "$BROKERS" \
    --partitions "$PARTITIONS" \
    --replicas "$REPLICATION" \
    --topic-config "retention.ms=$retention" \
    --topic-config "min.insync.replicas=1" \
    2>&1 | grep -v "TOPIC_ALREADY_EXISTS" || true
  echo "  [OK] $topic (retention=${retention}ms)"
}

create_topic_kafka() {
  local topic="$1"
  local retention="$2"
  kafka-topics.sh \
    --bootstrap-server "$BROKERS" \
    --create \
    --if-not-exists \
    --topic "$topic" \
    --partitions "$PARTITIONS" \
    --replication-factor "$REPLICATION" \
    --config "retention.ms=$retention" \
    2>&1 | grep -v "already exists" || true
  echo "  [OK] $topic"
}

echo "SENTINEL Topic Provisioning"
echo "  Brokers:     $BROKERS"
echo "  Partitions:  $PARTITIONS"
echo "  Replication: $REPLICATION"
echo ""

for topic in "${!TOPICS[@]}"; do
  retention="${TOPICS[$topic]}"
  if [ "$USE_KAFKA_CLI" = "1" ]; then
    create_topic_kafka "$topic" "$retention"
  else
    create_topic_rpk "$topic" "$retention"
  fi
done

echo ""
echo "Topic provisioning complete."

# ── Verify ────────────────────────────────────────────────────────────────────
echo ""
echo "Current topic list:"
if [ "$USE_KAFKA_CLI" = "1" ]; then
  kafka-topics.sh --bootstrap-server "$BROKERS" --list | grep "^sentinel\." || echo "  (none found)"
else
  rpk topic list --brokers "$BROKERS" | grep "^sentinel\." || echo "  (none found)"
fi
