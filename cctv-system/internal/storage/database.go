// Package storage handles PostgreSQL persistence and Redis caching.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "github.com/lib/pq"
	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/internal/config"
	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// DB wraps a *sql.DB with helpers suited for the CCTV application.
type DB struct {
	db  *sql.DB
	log *zap.Logger
}

// CameraRow mirrors the cameras table.
type CameraRow struct {
	ID        string
	Name      string
	Location  string
	RTSPURL   string
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// EventRow mirrors the events table.
type EventRow struct {
	ID         int64
	CameraID   string
	EventType  string
	Severity   string
	Payload    []byte // JSON
	OccurredAt time.Time
	CreatedAt  time.Time
}

// NewDB opens and validates a PostgreSQL connection pool.
func NewDB(cfg config.DatabaseConfig) (*DB, error) {
	log := utils.Named("storage.db")

	sqlDB, err := sql.Open("postgres", cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("db: open: %w", err)
	}
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("db: ping: %w", err)
	}

	log.Info("database connected", zap.String("dsn", maskDSN(cfg.DSN)))
	return &DB{db: sqlDB, log: log}, nil
}

// Close closes the connection pool.
func (d *DB) Close() error { return d.db.Close() }

// Ping checks database liveness.
func (d *DB) Ping(ctx context.Context) error { return d.db.PingContext(ctx) }

// ---------------------------------------------------------------------------
// Camera CRUD
// ---------------------------------------------------------------------------

func (d *DB) InsertCamera(ctx context.Context, cam CameraRow) error {
	const q = `
		INSERT INTO cameras (id, name, location, rtsp_url, enabled, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
		ON CONFLICT (id) DO UPDATE
		  SET name=$2, location=$3, rtsp_url=$4, enabled=$5, updated_at=NOW()`
	_, err := d.db.ExecContext(ctx, q, cam.ID, cam.Name, cam.Location, cam.RTSPURL, cam.Enabled)
	if err != nil {
		return fmt.Errorf("db: insert camera %s: %w", cam.ID, err)
	}
	return nil
}

func (d *DB) GetCamera(ctx context.Context, id string) (*CameraRow, error) {
	const q = `SELECT id, name, location, rtsp_url, enabled, created_at, updated_at
	           FROM cameras WHERE id = $1`
	row := d.db.QueryRowContext(ctx, q, id)
	cam := &CameraRow{}
	err := row.Scan(&cam.ID, &cam.Name, &cam.Location, &cam.RTSPURL,
		&cam.Enabled, &cam.CreatedAt, &cam.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("db: get camera %s: %w", id, err)
	}
	return cam, nil
}

func (d *DB) ListCameras(ctx context.Context) ([]CameraRow, error) {
	const q = `SELECT id, name, location, rtsp_url, enabled, created_at, updated_at
	           FROM cameras ORDER BY name`
	rows, err := d.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("db: list cameras: %w", err)
	}
	defer rows.Close()

	var cameras []CameraRow
	for rows.Next() {
		var cam CameraRow
		if err := rows.Scan(&cam.ID, &cam.Name, &cam.Location, &cam.RTSPURL,
			&cam.Enabled, &cam.CreatedAt, &cam.UpdatedAt); err != nil {
			return nil, fmt.Errorf("db: scan camera: %w", err)
		}
		cameras = append(cameras, cam)
	}
	return cameras, rows.Err()
}

func (d *DB) DeleteCamera(ctx context.Context, id string) error {
	_, err := d.db.ExecContext(ctx, `DELETE FROM cameras WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("db: delete camera %s: %w", id, err)
	}
	return nil
}

func (d *DB) SetCameraEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := d.db.ExecContext(ctx,
		`UPDATE cameras SET enabled=$2, updated_at=NOW() WHERE id=$1`, id, enabled)
	return err
}

// ---------------------------------------------------------------------------
// Events
// ---------------------------------------------------------------------------

func (d *DB) InsertEvent(ctx context.Context, e EventRow) (int64, error) {
	const q = `
		INSERT INTO events (camera_id, event_type, severity, payload, occurred_at, created_at)
		VALUES ($1, $2, $3, $4, $5, NOW()) RETURNING id`
	var id int64
	err := d.db.QueryRowContext(ctx, q,
		e.CameraID, e.EventType, e.Severity, e.Payload, e.OccurredAt).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("db: insert event: %w", err)
	}
	return id, nil
}

// InsertEventsBatch inserts multiple events in a single transaction.
// This replaces the N-insert-per-detection antipattern for AI results.
func (d *DB) InsertEventsBatch(ctx context.Context, events []EventRow) error {
	if len(events) == 0 {
		return nil
	}

	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin batch tx: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	const q = `
		INSERT INTO events (camera_id, event_type, severity, payload, occurred_at, created_at)
		VALUES ($1, $2, $3, $4, $5, NOW())`
	stmt, err := tx.PrepareContext(ctx, q)
	if err != nil {
		return fmt.Errorf("db: prepare batch stmt: %w", err)
	}
	defer stmt.Close()

	for _, e := range events {
		if _, err = stmt.ExecContext(ctx, e.CameraID, e.EventType, e.Severity, e.Payload, e.OccurredAt); err != nil {
			return fmt.Errorf("db: batch insert event: %w", err)
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("db: commit batch: %w", err)
	}
	return nil
}

func (d *DB) ListEvents(ctx context.Context, cameraID string, limit int) ([]EventRow, error) {
	const q = `
		SELECT id, camera_id, event_type, severity, payload, occurred_at, created_at
		FROM events WHERE camera_id = $1
		ORDER BY occurred_at DESC LIMIT $2`
	rows, err := d.db.QueryContext(ctx, q, cameraID, limit)
	if err != nil {
		return nil, fmt.Errorf("db: list events: %w", err)
	}
	defer rows.Close()

	var events []EventRow
	for rows.Next() {
		var ev EventRow
		if err := rows.Scan(&ev.ID, &ev.CameraID, &ev.EventType, &ev.Severity,
			&ev.Payload, &ev.OccurredAt, &ev.CreatedAt); err != nil {
			return nil, fmt.Errorf("db: scan event: %w", err)
		}
		events = append(events, ev)
	}
	return events, rows.Err()
}

// ---------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------

type UserRow struct {
	ID           int64
	Username     string
	PasswordHash string
	Role         string
	CreatedAt    time.Time
}

func (d *DB) GetUserByUsername(ctx context.Context, username string) (*UserRow, error) {
	const q = `SELECT id, username, password_hash, role, created_at
	           FROM users WHERE username = $1`
	row := d.db.QueryRowContext(ctx, q, username)
	u := &UserRow{}
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("db: get user %s: %w", username, err)
	}
	return u, nil
}

func (d *DB) InsertUser(ctx context.Context, u UserRow) error {
	const q = `INSERT INTO users (username, password_hash, role, created_at)
	           VALUES ($1, $2, $3, NOW())`
	_, err := d.db.ExecContext(ctx, q, u.Username, u.PasswordHash, u.Role)
	if err != nil {
		return fmt.Errorf("db: insert user %s: %w", u.Username, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// maskDSN replaces the password value in a keyword-value PostgreSQL DSN with
// "***" for safe logging.
func maskDSN(dsn string) string {
	const prefix = "password="
	idx := strings.Index(dsn, prefix)
	if idx < 0 {
		return dsn
	}
	valStart := idx + len(prefix)
	valEnd := strings.IndexByte(dsn[valStart:], ' ')
	if valEnd < 0 {
		return dsn[:valStart] + "***"
	}
	return dsn[:valStart] + "***" + dsn[valStart+valEnd:]
}
