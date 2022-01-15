package db

import (
	"database/sql"
	"fmt"
	"log"
	"time"

	_ "github.com/lib/pq"
)

type DatabaseStore struct {
	db *sql.DB
}

type BreachEvent struct {
	ID              int64     `json:"id"`
	AssetID         string    `json:"asset_id"`
	DetectedEntity  string    `json:"detected_entity"`
	ConfidenceScore float64   `json:"confidence_score"`
	CapturedAt      time.Time `json:"captured_at"`
	Latitude        float64   `json:"latitude"`
	Longitude       float64   `json:"longitude"`
}

func NewDatabaseStore(connectionString string) (*DatabaseStore, error) {
	if connectionString == "" {
		return nil, fmt.Errorf("empty database connection string")
	}

	db, err := sql.Open("postgres", connectionString)
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)

	// Validate connectivity
	if err := db.Ping(); err != nil {
		log.Printf("[DB WARNING] Could not ping PostgreSQL: %v (continuing in resilient mode)", err)
	} else {
		log.Println("✅ Connected to PostGIS Tactical Spatial Database")
	}

	return &DatabaseStore{db: db}, nil
}

// LogBreachEvent inserts a detected perimeter violation into PostGIS
func (s *DatabaseStore) LogBreachEvent(assetID string, entity string, confidence float64, lat float64, lon float64) error {
	if s == nil || s.db == nil {
		return nil
	}

	query := `
		INSERT INTO tactical_breach_logs (asset_id, detected_entity, confidence_score, captured_at, coordinates)
		VALUES ($1, $2, $3, $4, ST_SetSRID(ST_MakePoint($5, $6), 4326));
	`
	_, err := s.db.Exec(query, assetID, entity, confidence, time.Now(), lon, lat)
	return err
}

// QueryBreachesNearPoint finds all security breaches within radiusMeters of a coordinate
func (s *DatabaseStore) QueryBreachesNearPoint(lat, lon, radiusMeters float64) ([]BreachEvent, error) {
	if s == nil || s.db == nil {
		return []BreachEvent{}, nil
	}

	query := `
		SELECT id, asset_id, detected_entity, confidence_score, captured_at,
		       ST_Y(coordinates::geometry) AS latitude,
		       ST_X(coordinates::geometry) AS longitude
		FROM tactical_breach_logs
		WHERE ST_DWithin(
			coordinates,
			ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography,
			$3
		)
		ORDER BY captured_at DESC
		LIMIT 100;
	`
	rows, err := s.db.Query(query, lon, lat, radiusMeters)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []BreachEvent
	for rows.Next() {
		var b BreachEvent
		if err := rows.Scan(&b.ID, &b.AssetID, &b.DetectedEntity, &b.ConfidenceScore, &b.CapturedAt, &b.Latitude, &b.Longitude); err != nil {
			continue
		}
		results = append(results, b)
	}

	return results, nil
}
