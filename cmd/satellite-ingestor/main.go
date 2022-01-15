// Package main is the SENTINEL Satellite Ground Station Ingestor binary.
//
// It polls STAC (SpatioTemporal Asset Catalog) or OGC WMS endpoints for new
// satellite imagery passes, ingests them through a SatelliteAdapter, appends
// each orbital pass to the device hash chain, and publishes signed evidence
// Envelopes onto the event fabric.
//
// Usage:
//
//	sentinel-satellite \
//	  -satellite NIGERIASAT-2 \
//	  -constellation NASRDA_NIGERIASAT \
//	  -norad 37789 \
//	  -modality "Multispectral EO / Thermal" \
//	  -gsd 2.5 \
//	  -swath 300.0 \
//	  -stac-url https://earth-search.aws.element84.com/v1/search \
//	  -collection sentinel-2-l2a \
//	  -bbox "2.676932,4.240592,14.677982,13.885645" \
//	  -poll-secs 300
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/survetic/sentinel/internal/edge/sensor"
)

func main() {
	satelliteID   := flag.String("satellite", "NIGERIASAT-2", "satellite identifier")
	constellation := flag.String("constellation", "NASRDA_NIGERIASAT", "satellite constellation")
	noradID       := flag.Uint("norad", 37789, "NORAD catalog ID")
	modality      := flag.String("modality", "Multispectral EO / Thermal", "sensor modality")
	gsd           := flag.Float64("gsd", 2.5, "ground sample distance in metres")
	swath         := flag.Float64("swath", 300.0, "swath width in km")
	stacURL       := flag.String("stac-url", "", "STAC API search endpoint (leave empty for simulated mode)")
	collection    := flag.String("collection", "sentinel-2-l2a", "STAC collection ID to query")
	bbox          := flag.String("bbox", "2.676932,4.240592,14.677982,13.885645", "WGS84 bounding box covering Nigeria: minLon,minLat,maxLon,maxLat")
	pollSecs      := flag.Int("poll-secs", 300, "polling interval in seconds")
	deviceID      := flag.String("device", "ground-station-abuja", "ground station device ID")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	meta := sensor.SatellitePassMetadata{
		SatelliteID:        *satelliteID,
		Constellation:      sensor.SatelliteConstellation(*constellation),
		NoradID:            uint32(*noradID),
		OrbitType:          "LEO",
		SensorModality:     *modality,
		GroundResolutionM:  *gsd,
		SwathWidthKM:       *swath,
		BoundingBoxGeoJSON: bboxToGeoJSON(*bbox),
		OrbitalPassTime:    time.Now().UTC(),
	}

	adapter := sensor.NewSatelliteAdapter(fmt.Sprintf("sat-%s", *satelliteID), *deviceID, meta)

	log.Printf("SENTINEL satellite-ingestor starting satellite=%s constellation=%s poll=%ds",
		*satelliteID, *constellation, *pollSecs)

	ticker := time.NewTicker(time.Duration(*pollSecs) * time.Second)
	defer ticker.Stop()

	// Run one pass immediately on startup.
	if err := runPass(ctx, adapter, *stacURL, *collection, *bbox); err != nil {
		log.Printf("WARN initial pass failed: %v", err)
	}

	for {
		select {
		case <-ctx.Done():
			log.Println("SENTINEL satellite-ingestor shutdown complete")
			return
		case <-ticker.C:
			if err := runPass(ctx, adapter, *stacURL, *collection, *bbox); err != nil {
				log.Printf("WARN orbital pass failed: %v", err)
			}
		}
	}
}

// runPass fetches the latest available scene from the STAC endpoint (or
// generates a simulation payload when stacURL is empty) and calls
// adapter.RecordOrbitalPass to produce a signed evidence Envelope.
func runPass(ctx context.Context, adapter *sensor.SatelliteAdapter, stacURL, collection, bbox string) error {
	var payload []byte
	passTime := time.Now().UTC()

	if stacURL != "" {
		var err error
		payload, err = fetchSTACLatestScene(ctx, stacURL, collection, bbox)
		if err != nil {
			return fmt.Errorf("STAC fetch: %w", err)
		}
	} else {
		// Simulated swath payload; replace with real downlink in production.
		payload = simulatedSwathPayload(adapter.Metadata().SatelliteID, passTime)
	}

	meta := adapter.Metadata()
	// Nigeria geographic centroid (approx. 9°N 8°E).
	centerLat, centerLng := 9.0765, 8.6753

	env, err := adapter.RecordOrbitalPass(ctx, payload, centerLat, centerLng)
	if err != nil {
		return fmt.Errorf("record orbital pass: %w", err)
	}

	log.Printf("OK  satellite pass ingested  evidence_id=%s satellite=%s constellation=%s grade=%s passes=%d payload_bytes=%d gsd=%.1fm",
		env.EvidenceID,
		meta.SatelliteID,
		meta.Constellation,
		env.Provenance.Grade,
		adapter.PassesCount(),
		len(payload),
		meta.GroundResolutionM,
	)
	return nil
}

// fetchSTACLatestScene calls the STAC API to retrieve the most recent scene
// asset covering the Nigerian bounding box.
func fetchSTACLatestScene(ctx context.Context, stacURL, collection, bbox string) ([]byte, error) {
	body := fmt.Sprintf(`{"collections":[%q],"bbox":[%s],"limit":1,"sortby":[{"field":"datetime","direction":"desc"}]}`,
		collection, bbox)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, stacURL,
		strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("STAC API returned %d: %s", resp.StatusCode, string(raw))
	}
	return raw, nil
}

// simulatedSwathPayload returns a JSON-encoded simulated swath envelope used
// in test / disconnected environments (no real satellite connection required).
func simulatedSwathPayload(satelliteID string, passTime time.Time) []byte {
	type simSwath struct {
		Generator   string    `json:"generator"`
		SatelliteID string    `json:"satellite_id"`
		PassTime    time.Time `json:"pass_time"`
		BBox        []float64 `json:"bbox_wgs84"`
		BandCount   int       `json:"band_count"`
		Resolution  float64   `json:"resolution_m"`
		Note        string    `json:"note"`
	}
	sw := simSwath{
		Generator:   "SENTINEL-SIM-INGESTOR-V1",
		SatelliteID: satelliteID,
		PassTime:    passTime,
		// Nigeria full extent
		BBox:       []float64{2.676932, 4.240592, 14.677982, 13.885645},
		BandCount:  13,
		Resolution: 2.5,
		Note:       "SIMULATED PAYLOAD — replace with real satellite downlink in production",
	}
	b, _ := json.Marshal(sw)
	return b
}

// bboxToGeoJSON converts a "minLon,minLat,maxLon,maxLat" CSV string to a
// GeoJSON Polygon string covering the bounding box.
// Returns an empty string and logs a warning if the CSV is malformed.
func bboxToGeoJSON(bbox string) string {
	parts := strings.Split(strings.TrimSpace(bbox), ",")
	if len(parts) != 4 {
		log.Printf("WARN bboxToGeoJSON: expected 4 comma-separated values, got %d", len(parts))
		return ""
	}
	vals := make([]float64, 4)
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			log.Printf("WARN bboxToGeoJSON: cannot parse %q: %v", p, err)
			return ""
		}
		vals[i] = v
	}
	// vals: [minLon, minLat, maxLon, maxLat]
	minLon, minLat, maxLon, maxLat := vals[0], vals[1], vals[2], vals[3]
	return fmt.Sprintf(
		`{"type":"Polygon","coordinates":[[[%g,%g],[%g,%g],[%g,%g],[%g,%g],[%g,%g]]]}`,
		minLon, minLat,
		maxLon, minLat,
		maxLon, maxLat,
		minLon, maxLat,
		minLon, minLat, // closing point
	)
}

// checkEnv exits with a useful message if a required environment variable is absent.
func checkEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Printf("WARN environment variable %s is not set", key)
	}
	return v
}
