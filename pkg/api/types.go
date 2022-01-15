package api

import (
	"time"
)

type ProvenanceGrade int32

const (
	ProvenanceGradeUnspecified ProvenanceGrade = 0
	ProvenanceGradeP0          ProvenanceGrade = 1
	ProvenanceGradeP1          ProvenanceGrade = 2
	ProvenanceGradeP2          ProvenanceGrade = 3
	ProvenanceGradeP3          ProvenanceGrade = 4
	ProvenanceGradeP4          ProvenanceGrade = 5
)

func (g ProvenanceGrade) String() string {
	switch g {
	case ProvenanceGradeP0:
		return "P0"
	case ProvenanceGradeP1:
		return "P1"
	case ProvenanceGradeP2:
		return "P2"
	case ProvenanceGradeP3:
		return "P3"
	case ProvenanceGradeP4:
		return "P4"
	default:
		return "UNSPECIFIED"
	}
}

func (g ProvenanceGrade) NumericWeight() float64 {
	switch g {
	case ProvenanceGradeP0:
		return 1.00
	case ProvenanceGradeP1:
		return 0.90
	case ProvenanceGradeP2:
		return 0.70
	case ProvenanceGradeP3:
		return 0.40
	case ProvenanceGradeP4:
		return 0.10
	default:
		return 0.05
	}
}

type Provenance struct {
	Grade        ProvenanceGrade    `json:"grade"`
	SensorID     string             `json:"sensor_id"`
	DeviceID     string             `json:"device_id"`
	CapturedAt   time.Time          `json:"captured_at"`
	TraceID      string             `json:"trace_id"`
	Synthetic    bool               `json:"synthetic"`
	GeographicWKT string            `json:"geographic_wkt,omitempty"`
	Metadata     map[string]string  `json:"metadata,omitempty"`
}

type AttestationVerdict int32

const (
	AttestationVerdictUnspecified AttestationVerdict = 0
	AttestationVerdictGreen       AttestationVerdict = 1
	AttestationVerdictAmber       AttestationVerdict = 2
	AttestationVerdictRed         AttestationVerdict = 3
)

func (v AttestationVerdict) String() string {
	switch v {
	case AttestationVerdictGreen:
		return "GREEN"
	case AttestationVerdictAmber:
		return "AMBER"
	case AttestationVerdictRed:
		return "RED"
	default:
		return "UNSPECIFIED"
	}
}

func (v AttestationVerdict) PolicyLabel() string {
	switch v {
	case AttestationVerdictGreen:
		return "full_trust"
	case AttestationVerdictAmber:
		return "restricted_contribution"
	case AttestationVerdictRed:
		return "quarantine"
	default:
		return "unspecified"
	}
}

type AttestationReport struct {
	DeviceID     string              `json:"device_id"`
	Verdict      AttestationVerdict  `json:"verdict"`
	AmberReasons []string            `json:"amber_reasons,omitempty"`
	RedReasons   []string            `json:"red_reasons,omitempty"`
	AttestedAt   time.Time           `json:"attested_at"`
	Nonce        string              `json:"nonce"`
	PlatformPCR0 []byte              `json:"platform_pcr0,omitempty"`
	SignedQuote  []byte              `json:"signed_quote,omitempty"`
	BootChain    []BootStageMeasurement `json:"boot_chain,omitempty"`
	FirmwareVersion string           `json:"firmware_version,omitempty"`
	FirmwareMonotonicCounter uint64  `json:"firmware_mono_counter,omitempty"`
}

type BootStageMeasurement struct {
	Stage string `json:"stage"`
	Hash  []byte `json:"hash"`
	Approved bool  `json:"approved"`
}

func (a *AttestationReport) Operational() bool {
	return a.Verdict == AttestationVerdictGreen || a.Verdict == AttestationVerdictAmber
}

func (a *AttestationReport) AdmitEvidence() bool {
	return a.Verdict == AttestationVerdictGreen
}

type TrustState int32

const (
	TrustStateUnspecified TrustState = 0
	TrustStateFresh       TrustState = 1
	TrustStateStale       TrustState = 2
	TrustStateExpired     TrustState = 3
	TrustStateRevoked     TrustState = 4
)

func (s TrustState) String() string {
	switch s {
	case TrustStateFresh:
		return "FRESH"
	case TrustStateStale:
		return "STALE"
	case TrustStateExpired:
		return "EXPIRED"
	case TrustStateRevoked:
		return "REVOKED"
	default:
		return "UNSPECIFIED"
	}
}

func (s TrustState) AllowIngest() bool {
	return s == TrustStateFresh || s == TrustStateStale
}

func (s TrustState) AllowCommand() bool {
	return s == TrustStateFresh
}

func (s TrustState) AllowEvidenceSignature() bool {
	return s == TrustStateFresh
}

type TrustEntry struct {
	SubjectID      string     `json:"subject_id"`
	State          TrustState `json:"state"`
	StateChangedAt time.Time  `json:"state_changed_at"`
	ReasonCode     string     `json:"reason_code,omitempty"`
}

type TrustSnapshot struct {
	Signature  []byte        `json:"signature"`
	SignedAt   time.Time     `json:"signed_at"`
	ValidUntil time.Time     `json:"valid_until"`
	Entries    []TrustEntry  `json:"entries"`
}

type Uncertainty struct {
	Confidence         float64 `json:"confidence"`
	UncertaintyBudget  float64 `json:"uncertainty_budget"`
	SourceReliability  float64 `json:"source_reliability"`
	DataQuality        float64 `json:"data_quality"`
	TemporalUncertainty float64 `json:"temporal_uncertainty_seconds"`
	SpatialUncertaintyM float64 `json:"spatial_uncertainty_meters"`
	ModelUncertainty   float64 `json:"model_uncertainty"`
	ContradictionScore float64 `json:"contradiction_score"`
	Aleatoric          float64 `json:"aleatoric"`
	Epistemic          float64 `json:"epistemic"`
	CalibrationError   float64 `json:"calibration_error"`
	SampleCount        int32   `json:"sample_count"`
}

type SensorCoverageState int32

const (
	CoverageUnspecified SensorCoverageState = 0
	CoverageAvailable   SensorCoverageState = 1
	CoveragePartial     SensorCoverageState = 2
	CoverageDegraded    SensorCoverageState = 3
	CoverageUnavailable SensorCoverageState = 4
)

func (c SensorCoverageState) String() string {
	switch c {
	case CoverageAvailable:
		return "available"
	case CoveragePartial:
		return "partial"
	case CoverageDegraded:
		return "degraded"
	case CoverageUnavailable:
		return "unavailable"
	default:
		return "unspecified"
	}
}

type SystemEvidenceState struct {
	ZoneID             string                            `json:"zone_id"`
	AsOf               time.Time                         `json:"as_of"`
	PerModalityCoverage map[string]SensorCoverageState   `json:"per_modality_coverage"`
	PerSensorCoverage  map[string]SensorCoverageState    `json:"per_sensor_coverage,omitempty"`
	OverallObservationConfidence float64                 `json:"overall_observation_confidence"`
	OverallConfidenceCap        float64                 `json:"overall_confidence_cap"`
	Reasons            []string                          `json:"reasons"`
}

type GeoPoint struct {
	Latitude     float64 `json:"latitude"`
	Longitude    float64 `json:"longitude"`
	AltitudeM    float64 `json:"altitude_meters,omitempty"`
	HPEMeters    float64 `json:"hpe_meters,omitempty"`
	VPEMeters    float64 `json:"vpe_meters,omitempty"`
}

type Signature struct {
	AlgorithmSuite string    `json:"algorithm_suite"`
	PublicKeyID    []byte    `json:"public_key_id"`
	Signature      []byte    `json:"signature"`
	SignedAt       time.Time `json:"signed_at"`
	SignerIdentity string    `json:"signer_identity,omitempty"`
}

type HashRef struct {
	Algorithm string `json:"algorithm"`
	Digest    []byte `json:"digest"`
}

type OutputAutonomyClass int32

const (
	ClassUnspecified OutputAutonomyClass = 0
	ClassA           OutputAutonomyClass = 1
	ClassB           OutputAutonomyClass = 2
	ClassC           OutputAutonomyClass = 3
	ClassD           OutputAutonomyClass = 4
)

func (c OutputAutonomyClass) String() string {
	switch c {
	case ClassA:
		return "A_INFORMATIONAL"
	case ClassB:
		return "B_INVESTIGATIVE"
	case ClassC:
		return "C_CONSEQUENTIAL"
	case ClassD:
		return "D_PROHIBITED"
	default:
		return "UNSPECIFIED"
	}
}

func (c OutputAutonomyClass) RequiresHumanInTheLoop() bool {
	return c == ClassB || c == ClassC
}

func (c OutputAutonomyClass) RequiresAuthorization() bool {
	return c == ClassC
}

func (c OutputAutonomyClass) AllowedWhileDisconnected() bool {
	return c == ClassA || c == ClassB
}

type AutonomyMeta struct {
	RequiredClass    OutputAutonomyClass `json:"required_class"`
	HumanInTheLoop   bool                `json:"human_in_the_loop"`
	AuthorizedBy     string              `json:"authorized_by,omitempty"`
	AuthorizedAt     *time.Time          `json:"authorized_at,omitempty"`
	DecisionID       string              `json:"decision_id,omitempty"`
}

type CommandImpact int32

const (
	ImpactInfo      CommandImpact = 0
	ImpactConfig    CommandImpact = 1
	ImpactModel     CommandImpact = 2
	ImpactWatchlist CommandImpact = 3
	ImpactExport    CommandImpact = 4
	ImpactDisable   CommandImpact = 5
)

func (i CommandImpact) RequiresDualControl() bool {
	return i == ImpactWatchlist || i == ImpactDisable || i == ImpactExport
}

type SignedCommand struct {
	CommandID       string       `json:"command_id"`
	ParentCommandID string       `json:"parent_command_id,omitempty"`
	CommandType     string       `json:"command_type"`
	Impact          CommandImpact `json:"impact"`
	TargetDeviceID  string       `json:"target_device_id,omitempty"`
	TargetZoneID    string       `json:"target_zone_id,omitempty"`
	PayloadJSON     []byte       `json:"payload_json"`
	PayloadHash     HashRef      `json:"payload_hash"`
	SubmittedBy     string       `json:"submitted_by"`
	SubmittedAt     time.Time    `json:"submitted_at"`
	ValidUntil      *time.Time   `json:"valid_until,omitempty"`
	MonotonicNonce  uint64       `json:"monotonic_nonce"`
	Signatures      []Signature  `json:"signatures"`
	RequiredSigners int          `json:"required_signers"`
	Executed        bool         `json:"executed"`
	ExecutedAt      *time.Time   `json:"executed_at,omitempty"`
	ExecutionResult string       `json:"execution_result,omitempty"`
}

type FusionConfidenceBasis struct {
	SensorAgreementCount   int               `json:"sensor_agreement_count"`
	SensorContradictionCount int             `json:"sensor_contradiction_count"`
	EnvironmentalConditions string            `json:"environmental_conditions,omitempty"`
	BaselineDeviation      string            `json:"baseline_deviation,omitempty"`
	CorrelatedObservationPairs int            `json:"correlated_pairs"`
	TemporalConsistency    float64           `json:"temporal_consistency"`
	SensorHealthAverage    float64           `json:"sensor_health_avg"`
	ProvenanceGradeAverage float64           `json:"provenance_avg"`
	AdditionalFactors      map[string]string `json:"factors,omitempty"`
}

type FusionEvent struct {
	FusionEventID        string                  `json:"fusion_event_id"`
	ZoneID               string                  `json:"zone_id"`
	ContributingSensors  []string                `json:"contributing_sensors"`
	EventClass           string                  `json:"event_class"`
	Confidence           float64                 `json:"confidence"`
	ConfidenceBasis      FusionConfidenceBasis   `json:"confidence_basis"`
	Timestamp            time.Time               `json:"timestamp"`
	ProvenanceChainRef   string                  `json:"provenance_chain_ref"`
	Uncertainty          Uncertainty             `json:"uncertainty"`
	SystemEvidenceState  *SystemEvidenceState    `json:"evidence_state,omitempty"`
	RequiredAutonomy     OutputAutonomyClass     `json:"required_autonomy"`
	AutonomyMeta         *AutonomyMeta           `json:"autonomy_meta,omitempty"`
	Location             *GeoPoint               `json:"location,omitempty"`
	BoundingRegionGeoJSON string                 `json:"bounding_region_geojson,omitempty"`
	Tracks               []string                `json:"tracks,omitempty"`
}

type WatchlistChangeKind int32

const (
	WatchlistChangeAdd    WatchlistChangeKind = 1
	WatchlistChangeRemove WatchlistChangeKind = 2
	WatchlistChangeUpdate WatchlistChangeKind = 3
)

type WatchlistAuditEntry struct {
	AuditID       string               `json:"audit_id"`
	WatchlistID   string               `json:"watchlist_id"`
	EntryID       string               `json:"entry_id,omitempty"`
	ChangeKind    WatchlistChangeKind  `json:"change_kind"`
	ChangeVersion uint64               `json:"change_version"`
	RequestedBy   string               `json:"requested_by"`
	RequestedAt   time.Time            `json:"requested_at"`
	Authorizers   []string             `json:"authorizers"`
	Signatures    []Signature          `json:"signatures"`
	Applied       bool                 `json:"applied"`
	AppliedAt     *time.Time           `json:"applied_at,omitempty"`
	PriorStateHash HashRef             `json:"prior_state_hash"`
	NewStateHash   HashRef             `json:"new_state_hash"`
	PurposeCode   string               `json:"purpose_code,omitempty"`
}

type WatchlistQueryAudit struct {
	AuditID         string    `json:"audit_id"`
	QueryID         string    `json:"query_id"`
	WatchlistID     string    `json:"watchlist_id"`
	Requester       string    `json:"requester"`
	PurposeCode     string    `json:"purpose_code"`
	QuerySubmittedAt time.Time `json:"query_submitted_at"`
	EmbeddingZone   string    `json:"embedding_zone"`
	Matched         bool      `json:"matched"`
	CandidateCount  int       `json:"candidate_count"`
	TopCandidateID  string    `json:"top_candidate_id,omitempty"`
	TopScore        float64   `json:"top_score,omitempty"`
	ImageQualityTier string   `json:"image_quality_tier,omitempty"`
}

type BiometricQualityAssessment struct {
	OverallScore     float64  `json:"overall_score"`
	Sharpness        float64  `json:"sharpness"`
	Brightness       float64  `json:"brightness"`
	Contrast         float64  `json:"contrast"`
	PoseYawDeg       float64  `json:"pose_yaw_deg"`
	PosePitchDeg     float64  `json:"pose_pitch_deg"`
	OcclusionPct     float64  `json:"occlusion_pct"`
	LightingTier     string   `json:"lighting_tier"`
	CompressionTier  string   `json:"compression_tier"`
	DistanceTierM    string   `json:"distance_tier_m"`
	QualityTier      string   `json:"quality_tier"`
	PassThreshold    bool     `json:"pass_threshold"`
	RejectionReasons []string `json:"rejection_reasons,omitempty"`
}

type FacePipelineResult struct {
	EntityID          string                    `json:"entity_id"`
	DetectionBox      []float64                 `json:"detection_box"`
	Quality           BiometricQualityAssessment `json:"quality"`
	LivenessPassed    bool                      `json:"liveness_passed"`
	LivenessScore     float64                   `json:"liveness_score,omitempty"`
	Embedding         []byte                    `json:"embedding,omitempty"`
	EmbeddingVersion  string                    `json:"embedding_version"`
	ObservationCount  int                       `json:"observation_count"`
	MultiFrameAggregated bool                   `json:"multi_frame_aggregated"`
	TemporalConsistency float64                 `json:"temporal_consistency,omitempty"`
	CrossCameraCorroborationCount int           `json:"cross_camera_corroboration_count"`
	ModelAgreement    float64                   `json:"model_agreement,omitempty"`
}

type BiometricErrorMatrix struct {
	ModelID           string    `json:"model_id"`
	EvaluatedAt       time.Time `json:"evaluated_at"`
	DemographicGroups []string  `json:"demographic_groups"`
	QualityTiers      []string  `json:"quality_tiers"`
	OneToOneFAR       map[string]map[string]float64 `json:"one_to_one_far"`
	OneToOneFRR       map[string]map[string]float64 `json:"one_to_one_frr"`
	OneToNFPIR        map[string]map[string]float64 `json:"one_to_n_fpir"`
	OneToNFNIR        map[string]map[string]float64 `json:"one_to_n_fnir"`
	SampleCounts      map[string]map[string]int     `json:"sample_counts"`
}
