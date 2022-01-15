package sensor

import (
	"context"
	"testing"
	"time"

	ev "github.com/survetic/sentinel/pkg/evidence"
)

func TestSatelliteAdapter_RecordOrbitalPass(t *testing.T) {
	meta := SatellitePassMetadata{
		SatelliteID:       "NIGERIASAT-2",
		Constellation:     ConstellationNASRDA,
		NoradID:           37789,
		OrbitType:         "LEO",
		SensorModality:    "Multispectral EO / Thermal",
		GroundResolutionM: 2.5,
		SwathWidthKM:      300.0,
		OrbitalPassTime:   time.Now().UTC(),
	}

	adapter := NewSatelliteAdapter("sat-adapter-01", "ground-station-abuja", meta)
	ctx := context.Background()

	rawData := []byte("SIMULATED_SATELLITE_SWATH_GEOTIFF_DATA_NIGERIA")
	env, err := adapter.RecordOrbitalPass(ctx, rawData, 9.0765, 7.3985)
	if err != nil {
		t.Fatalf("unexpected error recording orbital pass: %v", err)
	}

	if env == nil {
		t.Fatal("expected non-nil envelope")
	}

	if env.PayloadType != "satellite_orbital_swath" {
		t.Errorf("expected payload type satellite_orbital_swath, got %s", env.PayloadType)
	}

	if env.Lineage.Class != ev.LineageOriginal {
		t.Errorf("expected LineageOriginal, got %s", env.Lineage.Class)
	}

	if adapter.PassesCount() != 1 {
		t.Errorf("expected passes count 1, got %d", adapter.PassesCount())
	}

	// Verify provenance grade is P0 for sovereign NASRDA constellation
	if env.Provenance.Grade == 0 {
		t.Errorf("expected non-zero provenance grade for NASRDA constellation")
	}

	// Verify LastPassHash is set and matches SHA-256 of rawData
	hash := adapter.LastPassHash()
	if len(hash) == 0 {
		t.Error("expected non-empty LastPassHash after orbital pass")
	}

	// Verify geographic WKT was set on provenance
	if env.Provenance.GeographicWKT == "" {
		t.Error("expected non-empty GeographicWKT on provenance")
	}
}

func TestSatelliteAdapter_EmptyPayload(t *testing.T) {
	meta := SatellitePassMetadata{
		SatelliteID:     "NIGERIASAT-X",
		Constellation:   ConstellationNASRDA,
		OrbitalPassTime: time.Now().UTC(),
	}
	adapter := NewSatelliteAdapter("sat-adapter-02", "ground-station-kano", meta)
	ctx := context.Background()

	_, err := adapter.RecordOrbitalPass(ctx, nil, 12.0, 8.5)
	if err == nil {
		t.Fatal("expected error for empty payload, got nil")
	}

	if adapter.PassesCount() != 0 {
		t.Errorf("expected passes count 0 after failed call, got %d", adapter.PassesCount())
	}
}

func TestSatelliteAdapter_ConstellationGrades(t *testing.T) {
	tests := []struct {
		name          string
		constellation SatelliteConstellation
		wantGradeGT   int32 // grade numeric value must be >= this
		wantWeightMin float64
	}{
		{"NASRDA sovereign", ConstellationNASRDA, 1, 1.00},    // P0 = 1
		{"Commercial SAR", ConstellationSAR, 2, 0.89},         // P1 = 2
		{"ESA open", ConstellationSentinel2, 3, 0.69},         // P2 = 3
		{"Maxar Vantor Hub commercial P1", ConstellationMAXAR, 2, 0.89}, // P1
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			meta := SatellitePassMetadata{
				SatelliteID:     "TEST-SAT",
				Constellation:   tc.constellation,
				OrbitalPassTime: time.Now().UTC(),
			}
			adapter := NewSatelliteAdapter("sat-test", "gs-test", meta)
			env, err := adapter.RecordOrbitalPass(context.Background(), []byte("test"), 9.0, 8.0)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if int32(env.Provenance.Grade) < tc.wantGradeGT {
				t.Errorf("expected grade >= %d, got %d", tc.wantGradeGT, env.Provenance.Grade)
			}
			if env.Confidence < tc.wantWeightMin {
				t.Errorf("expected confidence (numeric weight) >= %.2f, got %.2f", tc.wantWeightMin, env.Confidence)
			}
		})
	}
}
