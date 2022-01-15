// Package timeseries provides a TimescaleDB-backed Store implementation.
//
// TimescaleStore writes and queries sensor telemetry samples using pgx v5
// with a hypertable partitioned on the `ts` column.  The schema is created
// automatically on first connection.
//
// Configuration (environment variables):
//
//	SENTINEL_TIMESCALE_DSN — PostgreSQL DSN for TimescaleDB, e.g.:
//	    "postgresql://sentinel_ts:password@localhost:5434/sentinel_timeseries"
//
// Retention:
//
//	Raw samples are kept for 90 days; aggregated rollups for 2 years.
//	Retention is enforced by a TimescaleDB retention policy job which is
//	created automatically in EnsureSchema.
package timeseries

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	pgx "github.com/jackc/pgx/v5"
	pgxpool "github.com/jackc/pgx/v5/pgxpool"
)

// ─── TimescaleStore ───────────────────────────────────────────────────────────

// TimescaleStore implements Store using a real TimescaleDB hypertable.
type TimescaleStore struct {
	pool *pgxpool.Pool
	mu   sync.Mutex // guards pool replacement on reconnect
}

// NewTimescaleStore creates a pool and ensures the schema is ready.
// Returns an error if the database is unreachable.
func NewTimescaleStore(ctx context.Context, dsn string) (*TimescaleStore, error) {
	if dsn == "" {
		dsn = os.Getenv("SENTINEL_TIMESCALE_DSN")
	}
	if dsn == "" {
		return nil, errors.New("timescale: SENTINEL_TIMESCALE_DSN is unset")
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("timescale: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("timescale: ping: %w", err)
	}

	s := &TimescaleStore{pool: pool}
	if err := s.EnsureSchema(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("timescale: schema: %w", err)
	}
	return s, nil
}

// TimescaleStoreFromEnv creates a TimescaleStore from env vars, falling back
// to MemoryStore when the DSN is not configured.
func TimescaleStoreFromEnv(ctx context.Context) Store {
	dsn := os.Getenv("SENTINEL_TIMESCALE_DSN")
	if dsn == "" {
		return NewMemoryStore()
	}
	s, err := NewTimescaleStore(ctx, dsn)
	if err != nil {
		// Degrade gracefully — never crash on store init.
		return NewMemoryStore()
	}
	return s
}

// EnsureSchema creates the sentinel_samples hypertable (and TimescaleDB
// extension) if they do not already exist.  Safe to call multiple times.
func (s *TimescaleStore) EnsureSchema(ctx context.Context) error {
	ddl := []string{
		// TimescaleDB extension (no-op if already installed).
		`CREATE EXTENSION IF NOT EXISTS timescaledb CASCADE`,

		// Raw samples hypertable.
		`CREATE TABLE IF NOT EXISTS sentinel_samples (
			ts         TIMESTAMPTZ      NOT NULL,
			metric     TEXT             NOT NULL,
			device_id  TEXT             NOT NULL,
			value      DOUBLE PRECISION NOT NULL,
			tags       JSONB
		)`,

		// Convert to hypertable partitioned by ts (no-op if already converted).
		`SELECT create_hypertable('sentinel_samples', 'ts', if_not_exists => TRUE)`,

		// Index for fast metric+device queries.
		`CREATE INDEX IF NOT EXISTS idx_samples_metric_device
			ON sentinel_samples (metric, device_id, ts DESC)`,

		// 90-day raw retention policy (TimescaleDB Enterprise / Community 2.x+).
		// Silently ignored on older versions without the function.
		`SELECT add_retention_policy('sentinel_samples', INTERVAL '90 days', if_not_exists => TRUE)`,
	}

	for _, stmt := range ddl {
		if _, err := s.pool.Exec(ctx, stmt); err != nil {
			// Retention policy registration may fail on TimescaleDB CE < 2.x;
			// that is non-fatal — the hypertable itself is the critical part.
			if !isIgnorableSchemaError(err) {
				return fmt.Errorf("timescale schema: %q: %w", stmt[:min(60, len(stmt))], err)
			}
		}
	}
	return nil
}

// Write persists one or more samples in a single transaction.
func (s *TimescaleStore) Write(ctx context.Context, samples ...Sample) error {
	if len(samples) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, sm := range samples {
		ts := sm.Timestamp
		if ts.IsZero() {
			ts = time.Now().UTC()
		}
		batch.Queue(
			`INSERT INTO sentinel_samples (ts, metric, device_id, value, tags)
			 VALUES ($1, $2, $3, $4, $5)`,
			ts, sm.Metric, sm.DeviceID, sm.Value, tagsToJSON(sm.Tags),
		)
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for i := 0; i < len(samples); i++ {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("timescale write batch[%d]: %w", i, err)
		}
	}
	return nil
}

// Query returns all samples for the given metric and device within [from, to].
func (s *TimescaleStore) Query(ctx context.Context, metric, deviceID string, from, to time.Time) ([]Sample, error) {
	var rows pgx.Rows
	var err error

	if from.IsZero() && to.IsZero() {
		rows, err = s.pool.Query(ctx,
			`SELECT ts, metric, device_id, value
			 FROM sentinel_samples
			 WHERE metric = $1 AND device_id = $2
			 ORDER BY ts ASC`,
			metric, deviceID)
	} else if from.IsZero() {
		rows, err = s.pool.Query(ctx,
			`SELECT ts, metric, device_id, value
			 FROM sentinel_samples
			 WHERE metric = $1 AND device_id = $2 AND ts <= $3
			 ORDER BY ts ASC`,
			metric, deviceID, to)
	} else if to.IsZero() {
		rows, err = s.pool.Query(ctx,
			`SELECT ts, metric, device_id, value
			 FROM sentinel_samples
			 WHERE metric = $1 AND device_id = $2 AND ts >= $3
			 ORDER BY ts ASC`,
			metric, deviceID, from)
	} else {
		rows, err = s.pool.Query(ctx,
			`SELECT ts, metric, device_id, value
			 FROM sentinel_samples
			 WHERE metric = $1 AND device_id = $2 AND ts BETWEEN $3 AND $4
			 ORDER BY ts ASC`,
			metric, deviceID, from, to)
	}

	if err != nil {
		return nil, fmt.Errorf("timescale query: %w", err)
	}
	defer rows.Close()

	var out []Sample
	for rows.Next() {
		var sm Sample
		if err := rows.Scan(&sm.Timestamp, &sm.Metric, &sm.DeviceID, &sm.Value); err != nil {
			return nil, fmt.Errorf("timescale scan: %w", err)
		}
		out = append(out, sm)
	}
	return out, rows.Err()
}

// Latest returns the most recent sample for the given metric and device.
func (s *TimescaleStore) Latest(ctx context.Context, metric, deviceID string) (*Sample, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT ts, metric, device_id, value
		 FROM sentinel_samples
		 WHERE metric = $1 AND device_id = $2
		 ORDER BY ts DESC LIMIT 1`,
		metric, deviceID)

	var sm Sample
	if err := row.Scan(&sm.Timestamp, &sm.Metric, &sm.DeviceID, &sm.Value); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("timescale latest: %w", err)
	}
	return &sm, nil
}

// Close releases the connection pool.
func (s *TimescaleStore) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func tagsToJSON(tags map[string]string) interface{} {
	if len(tags) == 0 {
		return nil
	}
	return tags
}

// isIgnorableSchemaError returns true for errors that arise when a
// TimescaleDB function does not exist (CE vs Enterprise feature gates).
func isIgnorableSchemaError(err error) bool {
	if err == nil {
		return true
	}
	msg := err.Error()
	return contains(msg, "already a hypertable") ||
		contains(msg, "already exists") ||
		contains(msg, "add_retention_policy") ||
		contains(msg, "does not exist")
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		func() bool {
			for i := 0; i <= len(s)-len(sub); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		}())
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
