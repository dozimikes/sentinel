package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"

	"github.com/survetic/sentinel/internal/data/ledger"
	"github.com/survetic/sentinel/internal/data/objectstore"
)

type GeoTIFFInfo struct {
	Valid           bool
	ByteOrder       string
	Version         uint16
	IFDOffset       uint32
	Width           int
	Height          int
	BitsPerSample   []uint16
	SamplesPerPixel uint16
	Compression     uint16
	Photometric     uint16
	HasGeoKeys      bool
	ModelType       uint16
	RasterType      uint16
	GeoCitation     string
}

const (
	tiffMagicLE = 0x4949
	tiffMagicBE = 0x4D4D
	tiffVersion = 42

	geoKeyDirectoryTag     = 34735
	geoDoubleParamsTag     = 34736
	geoAsciiParamsTag      = 34737
	modelPixelScaleTag     = 33550
	modelTiepointTag       = 33922
	modelTransformationTag = 34264

	gtModelTypeGeoKey  = 1024
	gtRasterTypeGeoKey = 1025
	gtCitationGeoKey   = 1026
)

type IngestMetadata struct {
	SensorID        string
	DeviceID        string
	TraceID         string
	CatalogID       string
	OrderID         string
	TaskID          string
	AOIID           string
	SourcePlatform  string
	Source          string
	Collection      string
	BandNames       []string
	AcquiredAt      time.Time
	CenterLat       float64
	CenterLon       float64
	FootprintWKT    string
	ResolutionM     float64
	CloudCoverPct   float64
	OffNadirDeg     float64
	SunAzimuthDeg   float64
	SunElevationDeg float64
	Extra           map[string]string
}

type IngestResult struct {
	GeoTIFF       *GeoTIFFInfo
	ObjectRef     *objectstore.ObjectRef
	Envelope      *ev.Envelope
	LedgerLeafIdx uint64
	StoredAt      time.Time
	DurationMs    int64
}

type PipelineConfig struct {
	Store    objectstore.Store
	Ledger   ledger.Writer
	Bucket   string
	DeviceID string
	SensorID string
}

type Pipeline struct {
	cfg      PipelineConfig
	mu       sync.Mutex
	lastSeq  map[string]uint64
	lastHash map[string][]byte
}

func NewPipeline(cfg PipelineConfig) (*Pipeline, error) {
	if cfg.Store == nil {
		return nil, errors.New("ingest: store required")
	}
	if cfg.Ledger == nil {
		return nil, errors.New("ingest: ledger writer required")
	}
	if cfg.Bucket == "" {
		cfg.Bucket = objectstore.BucketGeoTIFFRaw
	}
	if cfg.DeviceID == "" {
		cfg.DeviceID = "maxar-geotiff-ingest-01"
	}
	if cfg.SensorID == "" {
		cfg.SensorID = "maxar-vantor-hub"
	}
	return &Pipeline{
		cfg:      cfg,
		lastSeq:  make(map[string]uint64),
		lastHash: make(map[string][]byte),
	}, nil
}

func ValidateGeoTIFF(data []byte) (*GeoTIFFInfo, error) {
	if len(data) < 8 {
		return nil, errors.New("geotiff: data too small (<8 bytes)")
	}
	info := &GeoTIFFInfo{}
	magic := binary.LittleEndian.Uint16(data[0:2])
	switch magic {
	case tiffMagicLE:
		info.ByteOrder = "little-endian (II)"
		bo := binary.LittleEndian
		info.Version = bo.Uint16(data[2:4])
		info.IFDOffset = bo.Uint32(data[4:8])
	case tiffMagicBE:
		info.ByteOrder = "big-endian (MM)"
		bo := binary.BigEndian
		info.Version = bo.Uint16(data[2:4])
		info.IFDOffset = bo.Uint32(data[4:8])
	default:
		return nil, fmt.Errorf("geotiff: invalid magic 0x%04X; expected TIFF II (0x4949) or MM (0x4D4D)", magic)
	}
	if info.Version != tiffVersion {
		return nil, fmt.Errorf("geotiff: invalid TIFF version %d; expected %d", info.Version, tiffVersion)
	}
	info.Valid = true
	magic2 := binary.LittleEndian.Uint16(data[0:2])
	var bo binary.ByteOrder = binary.LittleEndian
	if magic2 == tiffMagicBE {
		bo = binary.BigEndian
	}
	if int64(info.IFDOffset)+2 <= int64(len(data)) {
		numEntries := bo.Uint16(data[info.IFDOffset : info.IFDOffset+2])
		entrySize := uint32(12)
		for i := uint16(0); i < numEntries; i++ {
			entryStart := info.IFDOffset + 2 + uint32(i)*entrySize
			if int64(entryStart)+int64(entrySize) > int64(len(data)) {
				break
			}
			tag := bo.Uint16(data[entryStart : entryStart+2])
			switch tag {
			case 256:
				raw := bo.Uint32(data[entryStart+8 : entryStart+12])
				info.Width = int(raw)
			case 257:
				raw := bo.Uint32(data[entryStart+8 : entryStart+12])
				info.Height = int(raw)
			case 258:
				info.BitsPerSample = append(info.BitsPerSample, uint16(bo.Uint32(data[entryStart+8:entryStart+12])))
			case 259:
				info.Compression = uint16(bo.Uint32(data[entryStart+8 : entryStart+12]))
			case 262:
				info.Photometric = uint16(bo.Uint32(data[entryStart+8 : entryStart+12]))
			case 277:
				info.SamplesPerPixel = uint16(bo.Uint32(data[entryStart+8 : entryStart+12]))
			case geoKeyDirectoryTag:
				info.HasGeoKeys = true
			case gtModelTypeGeoKey:
				info.ModelType = uint16(bo.Uint32(data[entryStart+8 : entryStart+12]))
			case gtRasterTypeGeoKey:
				info.RasterType = uint16(bo.Uint32(data[entryStart+8 : entryStart+12]))
			}
		}
	}
	return info, nil
}

func (p *Pipeline) checksum(data []byte) api.HashRef {
	h := sha256.New()
	h.Write(data)
	return api.HashRef{Algorithm: "sha256", Digest: h.Sum(nil)}
}

func (p *Pipeline) nextSequence(deviceID string, payloadHash []byte) (uint64, []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	seq := p.lastSeq[deviceID] + 1
	p.lastSeq[deviceID] = seq
	prevHash := p.lastHash[deviceID]
	chained := make([]byte, 0, 8+32+len(prevHash))
	seqBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(seqBuf, seq)
	chained = append(chained, seqBuf...)
	chained = append(chained, payloadHash...)
	chained = append(chained, prevHash...)
	newHash := sha256.Sum256(chained)
	outHash := make([]byte, 32)
	copy(outHash, newHash[:])
	p.lastHash[deviceID] = outHash
	return seq, prevHash
}

func (p *Pipeline) makeKey(meta *IngestMetadata) string {
	ymd := time.Now().UTC().Format("2006/01/02")
	base := fmt.Sprintf("%s/%s", ymd, meta.TraceID)
	if meta.TraceID == "" {
		base = fmt.Sprintf("%s/%016x", ymd, time.Now().UTC().UnixNano())
	}
	if meta.CatalogID != "" {
		base += "_" + meta.CatalogID
	}
	if meta.OrderID != "" {
		base += "_" + meta.OrderID
	}
	return base + ".tif"
}

func (p *Pipeline) objectMetadata(info *GeoTIFFInfo, meta *IngestMetadata) map[string]string {
	m := make(map[string]string)
	if meta.SensorID != "" {
		m["sensor_id"] = meta.SensorID
	}
	if meta.DeviceID != "" {
		m["device_id"] = meta.DeviceID
	}
	if meta.TraceID != "" {
		m["trace_id"] = meta.TraceID
	}
	if meta.CatalogID != "" {
		m["catalog_id"] = meta.CatalogID
	}
	if meta.OrderID != "" {
		m["order_id"] = meta.OrderID
	}
	if meta.TaskID != "" {
		m["task_id"] = meta.TaskID
	}
	if meta.AOIID != "" {
		m["aoi_id"] = meta.AOIID
	}
	if meta.SourcePlatform != "" {
		m["source_platform"] = meta.SourcePlatform
	}
	if meta.Source != "" {
		m["source"] = meta.Source
	}
	if meta.Collection != "" {
		m["collection"] = meta.Collection
	}
	if info != nil {
		if info.Width > 0 {
			m["width_px"] = fmt.Sprintf("%d", info.Width)
		}
		if info.Height > 0 {
			m["height_px"] = fmt.Sprintf("%d", info.Height)
		}
		m["geotiff_valid"] = fmt.Sprintf("%t", info.Valid)
		m["geotiff_byte_order"] = info.ByteOrder
	}
	if !math.IsNaN(meta.CenterLat) && math.Abs(meta.CenterLat) <= 90 {
		m["center_lat"] = fmt.Sprintf("%.6f", meta.CenterLat)
	}
	if !math.IsNaN(meta.CenterLon) && math.Abs(meta.CenterLon) <= 180 {
		m["center_lon"] = fmt.Sprintf("%.6f", meta.CenterLon)
	}
	if !math.IsNaN(meta.CloudCoverPct) && meta.CloudCoverPct >= 0 {
		m["cloud_cover_pct"] = fmt.Sprintf("%.2f", meta.CloudCoverPct)
	}
	if !math.IsNaN(meta.ResolutionM) && meta.ResolutionM > 0 {
		m["ground_resolution_m"] = fmt.Sprintf("%.3f", meta.ResolutionM)
	}
	for k, v := range meta.Extra {
		m[k] = v
	}
	return m
}

func (p *Pipeline) buildEnvelope(ctx context.Context, info *GeoTIFFInfo, meta *IngestMetadata,
	data []byte, objRef *objectstore.ObjectRef) *ev.Envelope {
	capturedAt := meta.AcquiredAt
	if capturedAt.IsZero() {
		capturedAt = time.Now().UTC()
	}
	payloadHash := p.checksum(data)
	seq, prevHash := p.nextSequence(p.cfg.DeviceID, payloadHash.Digest)
	deviceID := meta.DeviceID
	if deviceID == "" {
		deviceID = p.cfg.DeviceID
	}
	sensorID := meta.SensorID
	if sensorID == "" {
		sensorID = p.cfg.SensorID
	}
	grade := api.ProvenanceGradeP1
	switch strings.ToLower(meta.SourcePlatform) {
	case "sovereign", "p0", "government", "military":
		grade = api.ProvenanceGradeP0
	case "opensource", "open", "p2", "civilian":
		grade = api.ProvenanceGradeP2
	case "unknown", "":
		if meta.CatalogID == "" && meta.OrderID == "" && meta.TaskID == "" {
			grade = api.ProvenanceGradeP2
		}
	}
	prov := api.Provenance{
		Grade:         grade,
		SensorID:      sensorID,
		DeviceID:      deviceID,
		CapturedAt:    capturedAt,
		TraceID:       meta.TraceID,
		Synthetic:     false,
		GeographicWKT: meta.FootprintWKT,
		Metadata:      map[string]string{},
	}
	if meta.CatalogID != "" {
		prov.Metadata["catalog_id"] = meta.CatalogID
	}
	if meta.OrderID != "" {
		prov.Metadata["order_id"] = meta.OrderID
	}
	if meta.TaskID != "" {
		prov.Metadata["task_id"] = meta.TaskID
	}
	if meta.Collection != "" {
		prov.Metadata["collection"] = meta.Collection
	}
	payload := struct {
		Type        string       `json:"type"`
		Format      string       `json:"format"`
		ObjectRef   interface{}  `json:"object_ref"`
		GeoTIFFInfo *GeoTIFFInfo `json:"geotiff_info,omitempty"`
		Bytes       int64        `json:"bytes"`
	}{
		Type:        "GEOTIFF_INGEST",
		Format:      "image/tiff",
		ObjectRef:   objRef,
		GeoTIFFInfo: info,
		Bytes:       int64(len(data)),
	}
	payloadBytes, _ := json.Marshal(payload)
	env := &ev.Envelope{
		EvidenceID:         "",
		ContentAddressedID: "",
		Sequence:           seq,
		LocalCounter:       seq,
		PrevHash:           prevHash,
		CapturedAt:         capturedAt,
		SignedAt:           time.Now().UTC(),
		DeviceID:           deviceID,
		Provenance:         prov,
		PayloadType:        "application/vnd.sentinel.geotiff.v1+json",
		Payload:            payloadBytes,
		PayloadHash:        payloadHash,
		Signatures:         []api.Signature{},
		Tier:               ev.DataTierRawMedia,
		Lineage: ev.LineageRecord{
			Class:             ev.LineageOriginal,
			PreprocessingVer:  "maxar-ordered-geotiff-v1",
			ProcessedAt:       time.Now().UTC(),
			ProcessorIdentity: "sentinel-ingest-pipeline",
		},
		RawMediaRef: fmt.Sprintf("s3://%s/%s", objRef.Bucket, objRef.Key),
		Confidence:  1.0,
	}
	env.ContentAddressedID = ev.ComputeContentID(env)
	env.EvidenceID = fmt.Sprintf("ev_%s", stringsTrimSuffix(env.ContentAddressedID, 4))
	return env
}

func stringsTrimSuffix(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:len(s)-n]
}

func (p *Pipeline) IngestGeoTIFF(ctx context.Context, data []byte, meta *IngestMetadata) (*IngestResult, error) {
	if meta == nil {
		meta = &IngestMetadata{}
	}
	start := time.Now()
	info, err := ValidateGeoTIFF(data)
	if err != nil {
		return nil, fmt.Errorf("ingest: validation: %w", err)
	}
	objMeta := p.objectMetadata(info, meta)
	key := p.makeKey(meta)
	objRef, err := p.cfg.Store.Put(ctx, p.cfg.Bucket, key, data, objMeta)
	if err != nil {
		return nil, fmt.Errorf("ingest: store: %w", err)
	}
	env := p.buildEnvelope(ctx, info, meta, data, objRef)
	leafIdx, err := p.cfg.Ledger.QueueLeaf(ctx, p.cfg.DeviceID, env)
	if err != nil {
		return nil, fmt.Errorf("ingest: ledger queue: %w", err)
	}
	elapsed := time.Since(start)
	return &IngestResult{
		GeoTIFF:       info,
		ObjectRef:     objRef,
		Envelope:      env,
		LedgerLeafIdx: leafIdx,
		StoredAt:      objRef.StoredAt,
		DurationMs:    elapsed.Milliseconds(),
	}, nil
}

func (p *Pipeline) Checkpoint() map[string]*ev.HashChainCheckpoint {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]*ev.HashChainCheckpoint)
	for deviceID, seq := range p.lastSeq {
		lastHash := p.lastHash[deviceID]
		entryCount := seq
		out[deviceID] = &ev.HashChainCheckpoint{
			DeviceID:     deviceID,
			LastSequence: seq,
			LastHash:     append([]byte(nil), lastHash...),
			EntryCount:   entryCount,
			CheckpointAt: time.Now().UTC(),
		}
	}
	return out
}

func (p *Pipeline) RestoreCheckpoint(deviceID string, cp *ev.HashChainCheckpoint) {
	if cp == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastSeq[deviceID] = cp.LastSequence
	p.lastHash[deviceID] = append([]byte(nil), cp.LastHash...)
}

func (info *GeoTIFFInfo) Summary() map[string]interface{} {
	return map[string]interface{}{
		"valid":             info.Valid,
		"byte_order":        info.ByteOrder,
		"version":           info.Version,
		"ifd_offset":        info.IFDOffset,
		"width_px":          info.Width,
		"height_px":         info.Height,
		"bits_per_sample":   info.BitsPerSample,
		"samples_per_pixel": info.SamplesPerPixel,
		"compression":       info.Compression,
		"photometric":       info.Photometric,
		"has_geo_keys":      info.HasGeoKeys,
		"model_type":        info.ModelType,
		"raster_type":       info.RasterType,
	}
}

func (r *IngestResult) Summary() map[string]interface{} {
	return map[string]interface{}{
		"stored_at":        r.StoredAt.Format(time.RFC3339),
		"duration_ms":      r.DurationMs,
		"ledger_leaf_idx":  r.LedgerLeafIdx,
		"bucket":           r.ObjectRef.Bucket,
		"key":              r.ObjectRef.Key,
		"size_bytes":       r.ObjectRef.Size,
		"sha256":           fmt.Sprintf("%x", r.ObjectRef.Hash.Digest),
		"evidence_id":      r.Envelope.EvidenceID,
		"content_id":       r.Envelope.ContentAddressedID,
		"sequence":         r.Envelope.Sequence,
		"device_id":        r.Envelope.DeviceID,
		"provenance_grade": r.Envelope.Provenance.Grade.String(),
		"tier":             r.Envelope.Tier.String(),
		"geotiff":          r.GeoTIFF.Summary(),
	}
}

func BuildIngestFromMeta(data []byte, sensorID, deviceID, platform string,
	catalogID string, centerLat, centerLon float64, footprintWKT string) *IngestMetadata {
	return &IngestMetadata{
		SensorID:       sensorID,
		DeviceID:       deviceID,
		TraceID:        fmt.Sprintf("ingest_%x", sha256Hash([]byte(fmt.Sprintf("%s%s%d", catalogID, sensorID, time.Now().UnixNano())))[:16]),
		CatalogID:      catalogID,
		SourcePlatform: platform,
		CenterLat:      centerLat,
		CenterLon:      centerLon,
		FootprintWKT:   footprintWKT,
		Extra:          map[string]string{"ingest_kind": "direct"},
	}
}

func sha256Hash(data []byte) []byte {
	h := sha256.New()
	h.Write(data)
	return h.Sum(nil)
}

var _ = bytes.Equal // silence unused import if not used
