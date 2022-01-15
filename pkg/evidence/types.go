package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

type DataTier int32

const (
	DataTierUnspecified   DataTier = 0
	DataTierRawMedia      DataTier = 1
	DataTierThumbnail     DataTier = 2
	DataTierTelemetry     DataTier = 3
	DataTierMetadata      DataTier = 4
	DataTierSignedEvent   DataTier = 5
)

func (t DataTier) String() string {
	switch t {
	case DataTierRawMedia:
		return "raw_media"
	case DataTierThumbnail:
		return "thumbnail"
	case DataTierTelemetry:
		return "telemetry"
	case DataTierMetadata:
		return "metadata"
	case DataTierSignedEvent:
		return "signed_event"
	default:
		return "unspecified"
	}
}

func (t DataTier) Evictable() bool {
	return t == DataTierRawMedia || t == DataTierThumbnail || t == DataTierTelemetry
}

func TieredEvictionOrder() []DataTier {
	return []DataTier{DataTierRawMedia, DataTierThumbnail, DataTierTelemetry}
}

type SensorType int32

const (
	SensorTypeUnspecified  SensorType = 0
	SensorTypeEOIR         SensorType = 1
	SensorTypeRadar        SensorType = 2
	SensorTypeAcoustic     SensorType = 3
	SensorTypeSeismic      SensorType = 4
	SensorTypeEnvironmental SensorType = 5
	SensorTypeCCTVLegacy    SensorType = 6
	SensorTypeSatellite     SensorType = 7
	SensorTypeDroneUAV      SensorType = 8
	SensorTypeMobileCamera  SensorType = 9
	SensorTypeFixedCCTV     SensorType = 10
)

func (t SensorType) String() string {
	switch t {
	case SensorTypeEOIR:
		return "EO_IR"
	case SensorTypeRadar:
		return "RADAR"
	case SensorTypeAcoustic:
		return "ACOUSTIC"
	case SensorTypeSeismic:
		return "SEISMIC"
	case SensorTypeEnvironmental:
		return "ENVIRONMENTAL"
	case SensorTypeCCTVLegacy:
		return "CCTV_LEGACY"
	case SensorTypeSatellite:
		return "SATELLITE"
	case SensorTypeDroneUAV:
		return "DRONE_UAV"
	case SensorTypeMobileCamera:
		return "MOBILE_CAMERA"
	case SensorTypeFixedCCTV:
		return "FIXED_CCTV"
	default:
		return "UNSPECIFIED"
	}
}

type Detection struct {
	DetectionID string               `json:"detection_id"`
	DeviceID    string               `json:"device_id"`
	Provenance  api.Provenance       `json:"provenance"`
	SensorType  SensorType           `json:"sensor_type"`
	Location    api.GeoPoint         `json:"location"`
	BearingDeg  float64              `json:"bearing_deg,omitempty"`
	RangeMeters float64              `json:"range_meters,omitempty"`
	Entities    []ClassifiedEntity   `json:"entities,omitempty"`
	FrameOID    []byte               `json:"frame_oid,omitempty"`
	Uncertainty api.Uncertainty      `json:"uncertainty"`
}

type ClassCandidate struct {
	ClassName string  `json:"class_name"`
	Score     float64 `json:"score"`
}

type ClassifiedEntity struct {
	EntityID    string            `json:"entity_id"`
	EntityClass string            `json:"entity_class"`
	Candidates  []ClassCandidate  `json:"candidates,omitempty"`
	Centroid    api.GeoPoint      `json:"centroid"`
	Features    map[string][]byte `json:"features,omitempty"`
	Uncertainty api.Uncertainty   `json:"uncertainty"`
}

type TrackUpdate struct {
	TrackID     string             `json:"track_id"`
	DetectionID string             `json:"detection_id,omitempty"`
	Provenance  api.Provenance     `json:"provenance"`
	Position    api.GeoPoint       `json:"position"`
	VelocityMPS float64            `json:"velocity_mps,omitempty"`
	HeadingDeg  float64            `json:"heading_deg,omitempty"`
	EntityIDs   []string           `json:"entity_ids,omitempty"`
	Uncertainty api.Uncertainty    `json:"uncertainty"`
}

type LineageClass string

const (
	LineageOriginal   LineageClass = "ORIGINAL"
	LineageDerivative LineageClass = "DERIVATIVE"
	LineageAnalytical LineageClass = "ANALYTICAL"
	LineageCorrelated LineageClass = "CORRELATED"
	LineageHuman      LineageClass = "HUMAN"
)

type LineageRecord struct {
	Class               LineageClass `json:"lineage_class"`
	SourceEvidenceIDs   []string     `json:"source_evidence_ids,omitempty"`
	PreprocessingVer    string       `json:"preprocessing_version,omitempty"`
	ModelVersion        string       `json:"model_version,omitempty"`
	RuntimeVersion      string       `json:"runtime_version,omitempty"`
	ConfigVersion       string       `json:"config_version,omitempty"`
	FusionVersion       string       `json:"fusion_version,omitempty"`
	AnalystDisposition  string       `json:"analyst_disposition,omitempty"`
	ProcessedAt         time.Time    `json:"processed_at"`
	ProcessorIdentity   string       `json:"processor_identity"`
}

type Envelope struct {
	EvidenceID        string            `json:"evidence_id"`
	ContentAddressedID string           `json:"content_id"`
	Sequence          uint64            `json:"sequence"`
	LocalCounter      uint64            `json:"local_counter"`
	PrevHash          []byte            `json:"prev_hash"`
	CapturedAt        time.Time         `json:"captured_at"`
	SignedAt          time.Time         `json:"signed_at"`
	DeviceID          string            `json:"device_id"`
	Provenance        api.Provenance    `json:"provenance"`
	PayloadType       string            `json:"payload_type"`
	Payload           []byte            `json:"payload"`
	PayloadHash       api.HashRef       `json:"payload_hash"`
	Signatures        []api.Signature   `json:"signatures"`
	Tier              DataTier          `json:"data_tier"`
	Lineage           LineageRecord     `json:"lineage,omitempty"`
	RawMediaRef       string            `json:"raw_media_ref,omitempty"`
	ThumbnailRef      string            `json:"thumbnail_ref,omitempty"`
	Confidence        float64           `json:"confidence,omitempty"`
	Severity          int32             `json:"severity,omitempty"`
}

func (e *Envelope) SignerKeyIDs() [][]byte {
	out := make([][]byte, 0, len(e.Signatures))
	for _, s := range e.Signatures {
		out = append(out, s.PublicKeyID)
	}
	return out
}

func ComputeContentID(e *Envelope) string {
	h := sha256.New()
	h.Write([]byte("SENTINEL-EVENT-V1"))
	h.Write([]byte(e.DeviceID))
	tbuf := make([]byte, 8)
	tbuf[0] = byte(e.CapturedAt.Unix() >> 56)
	tbuf[1] = byte(e.CapturedAt.Unix() >> 48)
	tbuf[2] = byte(e.CapturedAt.Unix() >> 40)
	tbuf[3] = byte(e.CapturedAt.Unix() >> 32)
	tbuf[4] = byte(e.CapturedAt.Unix() >> 24)
	tbuf[5] = byte(e.CapturedAt.Unix() >> 16)
	tbuf[6] = byte(e.CapturedAt.Unix() >> 8)
	tbuf[7] = byte(e.CapturedAt.Unix())
	h.Write(tbuf)
	h.Write([]byte(e.PayloadType))
	h.Write(e.PayloadHash.Digest)
	h.Write([]byte(e.Provenance.SensorID))
	return "evt_" + hex.EncodeToString(h.Sum(nil)[:16])
}

type HashChainCheckpoint struct {
	DeviceID      string        `json:"device_id"`
	LastSequence  uint64        `json:"last_sequence"`
	LastHash      []byte        `json:"last_hash"`
	EntryCount    uint64        `json:"entry_count"`
	CheckpointAt  time.Time     `json:"checkpoint_at"`
	Signature     api.Signature `json:"signature"`
}

type LedgerInclusionProof struct {
	LeafIndex     uint64   `json:"leaf_index"`
	TreeSize      uint64   `json:"tree_size"`
	AuditPath     [][]byte `json:"audit_path"`
	RootHash      []byte   `json:"root_hash"`
	SignedTreeHead []byte  `json:"signed_tree_head"`
}
