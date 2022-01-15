package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

// ─── Constants & mode ────────────────────────────────────────────────────────

type ResolutionMode int

const (
	ModeWatchlistOnly ResolutionMode = iota
	ModeHumanInLoop
)

const IsolatedZoneAccessKey = "isolated_biometric_zone"

// float32Size is the byte size of a single float32 element.
const float32Size = 4

// ─── Public types ─────────────────────────────────────────────────────────────

type MatchCandidate struct {
	EntityID           string
	WatchlistID        string
	FullName           string
	Score              float64
	FeatureHash        []byte
	BiometricZone      string
	FramesContributing int
	QualityTier        string
}

type Resolution struct {
	EntityID   string
	ResolvedID string
	Method     string
	Confidence float64
	VerifiedBy string
	VerifiedAt time.Time
	Supervised bool
}

// WatchlistEntry carries all data for a watchlist subject, including the
// float32 ArcFace embedding serialised as little-endian IEEE-754 bytes.
type WatchlistEntry struct {
	ID            string
	FullName      string
	Aliases       []string
	// FeatureHash is sha256(Embedding) — used for hash-chain state.
	FeatureHash   []byte
	// EmbeddingBytes stores the float32 unit-norm embedding as LE bytes.
	EmbeddingBytes []byte
	AuthorizedBy  string
	ValidFrom     time.Time
	ValidUntil    time.Time
	RiskLevel     string
	BiometricZone string
	Demographic   string
}

type frameObservation struct {
	ObservedAt     time.Time
	CameraID       string
	QualityScore   float64
	QualityTier    string
	// EmbeddingBytes stores the float32 embedding as LE bytes.
	EmbeddingBytes []byte
	LivenessPassed bool
}

type BiometricAccessGateFn func(ctx context.Context, callerService, purposeCode string) (bool, string)

type WatchlistAuthorizerGateFn func(ctx context.Context, watchlistID string, authorizerID string, kind api.WatchlistChangeKind) (bool, string)

// WatchlistVersionState carries a pending or applied watchlist change,
// including the full WatchlistEntry data needed to apply Add/Update.
type WatchlistVersionState struct {
	Version        uint64
	StateHash      api.HashRef
	PriorStateHash api.HashRef
	AppliedBy      []string
	Signatures     []api.Signature
	AppliedAt      time.Time
	ChangeKind     api.WatchlistChangeKind
	EntryID        string
	// EntryData holds the full WatchlistEntry for Add/Update operations.
	EntryData      *WatchlistEntry
	RequestedBy    string
	RequestedAt    time.Time
	AuditID        string
	PurposeCode    string
	Applied        bool
}

// ─── Resolver ─────────────────────────────────────────────────────────────────

type Resolver struct {
	mu                sync.RWMutex
	mode              ResolutionMode
	biometricZone     string
	watchlist         map[string]*WatchlistEntry
	watchlistVersions []WatchlistVersionState
	resolutions       map[string]*Resolution
	minScore          float64
	pendingWatchlist  map[string]*WatchlistVersionState
	queryAuditTrail   []api.WatchlistQueryAudit
	pendingFrames     map[string][]frameObservation
	crossCameraSeen   map[string]map[string]bool
	accessGate        BiometricAccessGateFn
	authorizerGate    WatchlistAuthorizerGateFn
	lastWatchlistHash api.HashRef
	qualityThresh     *QualityThresholds
	errorMatrix       *api.BiometricErrorMatrix
}

type QualityThresholds struct {
	OverallMin   float64
	SharpnessMin float64
	OcclusionMax float64
	PitchMaxDeg  float64
	YawMaxDeg    float64
	MinFrames    int
}

func DefaultQualityThresholds() *QualityThresholds {
	return &QualityThresholds{
		OverallMin:   0.5,
		SharpnessMin: 0.35,
		OcclusionMax: 0.4,
		PitchMaxDeg:  25,
		YawMaxDeg:    35,
		MinFrames:    2,
	}
}

func NewResolver(mode ResolutionMode, zone string, minScore float64, access BiometricAccessGateFn, authz WatchlistAuthorizerGateFn) *Resolver {
	if minScore <= 0 {
		minScore = 0.85
	}
	return &Resolver{
		mode:              mode,
		biometricZone:     zone,
		watchlist:         make(map[string]*WatchlistEntry),
		watchlistVersions: []WatchlistVersionState{},
		resolutions:       make(map[string]*Resolution),
		minScore:          minScore,
		pendingWatchlist:  make(map[string]*WatchlistVersionState),
		queryAuditTrail:   []api.WatchlistQueryAudit{},
		pendingFrames:     make(map[string][]frameObservation),
		crossCameraSeen:   make(map[string]map[string]bool),
		accessGate:        access,
		authorizerGate:    authz,
		lastWatchlistHash: api.HashRef{Algorithm: "sha-256", Digest: make([]byte, 32)},
		qualityThresh:     DefaultQualityThresholds(),
	}
}

// ─── Float32 embedding serialisation helpers ──────────────────────────────────

// float32ToBytes serialises a []float32 to little-endian IEEE-754 bytes.
func float32ToBytes(v []float32) []byte {
	b := make([]byte, len(v)*float32Size)
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[i*float32Size:], math.Float32bits(f))
	}
	return b
}

// bytesToFloat32 deserialises little-endian IEEE-754 bytes to []float32.
// Returns nil if len(b) is not a multiple of 4.
func bytesToFloat32(b []byte) []float32 {
	if len(b)%float32Size != 0 {
		return nil
	}
	v := make([]float32, len(b)/float32Size)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*float32Size:]))
	}
	return v
}

// cosineFloat32 computes cosine similarity between two unit-norm float32
// vectors.  Both slices must be the same length; returns 0 on mismatch.
func cosineFloat32(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		fa, fb := float64(a[i]), float64(b[i])
		dot += fa * fb
		na += fa * fa
		nb += fb * fb
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// ─── Quality assessment ───────────────────────────────────────────────────────

func qualityTierFromScore(q float64) string {
	switch {
	case q >= 0.85:
		return "high"
	case q >= 0.6:
		return "medium"
	default:
		return "low"
	}
}

func (r *Resolver) AccessCheck(ctx context.Context, callerService, purposeCode string) error {
	if r.accessGate == nil {
		return nil
	}
	ok, reason := r.accessGate(ctx, callerService, purposeCode)
	if !ok {
		return fmt.Errorf("biometric zone access denied for %s/%s: %s", callerService, r.biometricZone, reason)
	}
	return nil
}

func (r *Resolver) SetErrorMatrix(m *api.BiometricErrorMatrix) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errorMatrix = m
}

func (r *Resolver) ThresholdFromMatrix(ctx context.Context, qualityTier, demographic string) (float64, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.errorMatrix == nil {
		return r.minScore, nil
	}
	if t, ok := r.errorMatrix.OneToNFPIR[demographic]; ok {
		if fpir, ok := t[qualityTier]; ok {
			target := math.Max(1.0-math.Min(fpir*10, 0.8), 0.7)
			return target, nil
		}
	}
	return r.minScore, nil
}

func (r *Resolver) RunQualityAssessment(input api.BiometricQualityAssessment) (*api.BiometricQualityAssessment, bool) {
	out := input
	t := r.qualityThresh
	score := 0.0
	score += clamp01(input.Sharpness) * 0.2
	score += clamp01(input.Brightness-0.3) * 0.15
	score += clamp01(input.Contrast) * 0.15
	score += clamp01(1.0-input.OcclusionPct) * 0.2
	absYaw := math.Abs(input.PoseYawDeg)
	absPitch := math.Abs(input.PosePitchDeg)
	poseOK := absYaw <= t.YawMaxDeg && absPitch <= t.PitchMaxDeg
	score += clamp01(1.0-(absYaw/(t.YawMaxDeg+1))) * 0.15
	score += clamp01(1.0-(absPitch/(t.PitchMaxDeg+1))) * 0.15
	out.OverallScore = clamp01(score)
	out.QualityTier = qualityTierFromScore(out.OverallScore)
	shOK := input.Sharpness >= t.SharpnessMin
	occOK := input.OcclusionPct <= t.OcclusionMax
	overallOK := out.OverallScore >= t.OverallMin
	out.PassThreshold = shOK && occOK && overallOK && poseOK
	if !out.PassThreshold {
		reasons := []string{}
		if !shOK {
			reasons = append(reasons, "sharpness_below_min")
		}
		if !occOK {
			reasons = append(reasons, "occlusion_too_high")
		}
		if !poseOK {
			reasons = append(reasons, "pose_out_of_range")
		}
		if !overallOK {
			reasons = append(reasons, "overall_quality_below_min")
		}
		out.RejectionReasons = reasons
	}
	return &out, out.PassThreshold
}

// ─── Frame observation management ────────────────────────────────────────────

func (r *Resolver) SubmitObservation(ctx context.Context, entityID string, quality api.BiometricQualityAssessment, embeddingBytes []byte, cameraID string, livenessPassed bool) error {
	if entityID == "" {
		return errors.New("entity id required")
	}
	qa, ok := r.RunQualityAssessment(quality)
	if !ok {
		return fmt.Errorf("observation for %s failed quality thresholds", entityID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pendingFrames[entityID] = append(r.pendingFrames[entityID], frameObservation{
		ObservedAt:     time.Now().UTC(),
		CameraID:       cameraID,
		QualityScore:   qa.OverallScore,
		QualityTier:    qa.QualityTier,
		EmbeddingBytes: append([]byte(nil), embeddingBytes...),
		LivenessPassed: livenessPassed,
	})
	if len(r.pendingFrames[entityID]) > 50 {
		r.pendingFrames[entityID] = r.pendingFrames[entityID][len(r.pendingFrames[entityID])-50:]
	}
	if cameraID != "" {
		if _, ok := r.crossCameraSeen[entityID]; !ok {
			r.crossCameraSeen[entityID] = make(map[string]bool)
		}
		r.crossCameraSeen[entityID][cameraID] = true
	}
	return nil
}

// AggregateFor computes a quality-weighted mean float32 embedding over all
// valid frames for entityID within maxAge.  The aggregation operates in the
// float32 domain — the raw bytes are deserialised to []float32 before any
// arithmetic is performed.
func (r *Resolver) AggregateFor(entityID string, maxAge time.Duration) *api.FacePipelineResult {
	r.mu.RLock()
	defer r.mu.RUnlock()

	frames := r.pendingFrames[entityID]
	cutoff := time.Now().UTC().Add(-maxAge)
	valid := make([]frameObservation, 0, len(frames))
	for _, f := range frames {
		if f.ObservedAt.After(cutoff) {
			valid = append(valid, f)
		}
	}
	if len(valid) == 0 {
		return nil
	}

	sort.SliceStable(valid, func(i, j int) bool { return valid[i].QualityScore > valid[j].QualityScore })
	best := valid[0]

	// Determine embedding dimension from the best frame
	bestVec := bytesToFloat32(best.EmbeddingBytes)
	embDim := 0
	if bestVec != nil {
		embDim = len(bestVec)
	}

	// Weighted accumulator in float32 domain
	var accumulator []float64
	if embDim > 0 {
		accumulator = make([]float64, embDim)
	}
	totalW := 0.0

	// Temporal consistency: exponential decay over observation spread
	temporal := 1.0
	if len(valid) >= 2 {
		spread := valid[0].ObservedAt.Sub(valid[len(valid)-1].ObservedAt).Seconds()
		temporal = math.Exp(-spread / 600.0)
		temporal = math.Max(0, math.Min(1, temporal))
	}

	liveOK := 0
	for _, f := range valid {
		w := 0.3 + 0.7*f.QualityScore
		totalW += w
		if f.LivenessPassed {
			liveOK++
		}
		if accumulator != nil {
			vec := bytesToFloat32(f.EmbeddingBytes)
			if vec != nil && len(vec) == embDim {
				for i, v := range vec {
					accumulator[i] += float64(v) * w
				}
			}
		}
	}

	// Normalise accumulated vector back to unit sphere
	var finalEmbBytes []byte
	if totalW > 0 && accumulator != nil {
		mean := make([]float32, embDim)
		var norm float64
		for i, sum := range accumulator {
			mean[i] = float32(sum / totalW)
			norm += float64(mean[i]) * float64(mean[i])
		}
		norm = math.Sqrt(norm)
		if norm > 0 {
			for i := range mean {
				mean[i] /= float32(norm)
			}
		}
		finalEmbBytes = float32ToBytes(mean)
	}

	livenessAll := liveOK == len(valid) && len(valid) > 0
	livenessScore := 0.0
	if len(valid) > 0 {
		livenessScore = float64(liveOK) / float64(len(valid))
	}
	cameraCount := 0
	if cams, ok := r.crossCameraSeen[entityID]; ok {
		cameraCount = len(cams)
	}

	return &api.FacePipelineResult{
		EntityID:     entityID,
		DetectionBox: nil,
		Quality: api.BiometricQualityAssessment{
			OverallScore:  best.QualityScore,
			QualityTier:   best.QualityTier,
			PassThreshold: true,
		},
		LivenessPassed:                livenessAll,
		LivenessScore:                 livenessScore,
		Embedding:                     finalEmbBytes,
		ObservationCount:              len(valid),
		MultiFrameAggregated:          len(valid) >= 2,
		TemporalConsistency:           temporal,
		CrossCameraCorroborationCount: cameraCount,
		ModelAgreement:                1.0,
	}
}

// ─── Watchlist dual-auth management ───────────────────────────────────────────

func (r *Resolver) UpsertWatchlistRequest(ctx context.Context, kind api.WatchlistChangeKind, e *WatchlistEntry, requestedBy, purposeCode string) (string, error) {
	if requestedBy == "" {
		return "", errors.New("requested by identity required")
	}
	if purposeCode == "" {
		return "", errors.New("purpose code required (audit)")
	}
	if e == nil || e.ID == "" {
		return "", errors.New("invalid watchlist entry")
	}
	if err := r.AccessCheck(ctx, IsolatedZoneAccessKey, purposeCode); err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	prior := r.lastWatchlistHash
	entryID := e.ID
	key := entryID + ":" + fmt.Sprintf("%d", kind)
	if _, exists := r.pendingWatchlist[key]; exists {
		return "", errors.New("pending watchlist change exists for this entry")
	}
	version := uint64(len(r.watchlistVersions)) + 1
	auditID := "wlaud-" + randomHex(10)
	req := &WatchlistVersionState{
		Version:        version,
		PriorStateHash: prior,
		AppliedBy:      []string{},
		Signatures:     []api.Signature{},
		ChangeKind:     kind,
		EntryID:        entryID,
		EntryData:      e, // carry full entry so applyLocked can use it
		RequestedBy:    requestedBy,
		RequestedAt:    time.Now().UTC(),
		AuditID:        auditID,
		PurposeCode:    purposeCode,
		Applied:        false,
	}
	req.StateHash = computeWatchlistStateHash(r.watchlist, req)
	r.pendingWatchlist[key] = req
	return key, nil
}

func (r *Resolver) AuthorizeWatchlistChange(ctx context.Context, pendingKey, authorizerID string, signature api.Signature) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.pendingWatchlist[pendingKey]
	if !ok {
		return errors.New("pending watchlist change not found")
	}
	if r.authorizerGate != nil {
		ok2, reason := r.authorizerGate(ctx, p.EntryID, authorizerID, p.ChangeKind)
		if !ok2 {
			return fmt.Errorf("authorizer %s rejected: %s", authorizerID, reason)
		}
	}
	for _, who := range p.AppliedBy {
		if who == authorizerID {
			return fmt.Errorf("duplicate authorization from %s", authorizerID)
		}
	}
	p.AppliedBy = append(p.AppliedBy, authorizerID)
	if signature.SignerIdentity == "" {
		signature.SignerIdentity = authorizerID
	}
	p.Signatures = append(p.Signatures, signature)
	// All watchlist mutations require 2 authorisers (dual-control)
	if len(p.AppliedBy) >= 2 {
		return r.applyLocked(p)
	}
	return nil
}

func highImpactWatchlistKinds() []api.WatchlistChangeKind {
	return []api.WatchlistChangeKind{
		api.WatchlistChangeAdd,
		api.WatchlistChangeRemove,
		api.WatchlistChangeUpdate,
	}
}

// applyLocked applies a fully-authorised pending watchlist change.
// FIXED: previously used "entryID:kind" as the watchlist map key, which
// always produced a nil dereference.  Watchlist is indexed by entryID only.
// Also fixed: Add/Update now copies all fields from p.EntryData instead of
// creating an empty shell.
func (r *Resolver) applyLocked(p *WatchlistVersionState) error {
	pendingKey := p.EntryID + ":" + fmt.Sprintf("%d", p.ChangeKind)
	switch p.ChangeKind {
	case api.WatchlistChangeAdd, api.WatchlistChangeUpdate:
		if p.EntryData == nil {
			return fmt.Errorf("applyLocked: EntryData is nil for Add/Update of %s", p.EntryID)
		}
		// Deep-copy entry data into the watchlist
		entry := &WatchlistEntry{
			ID:             p.EntryData.ID,
			FullName:       p.EntryData.FullName,
			Aliases:        append([]string(nil), p.EntryData.Aliases...),
			FeatureHash:    append([]byte(nil), p.EntryData.FeatureHash...),
			EmbeddingBytes: append([]byte(nil), p.EntryData.EmbeddingBytes...),
			AuthorizedBy:   p.EntryData.AuthorizedBy,
			ValidFrom:      p.EntryData.ValidFrom,
			ValidUntil:     p.EntryData.ValidUntil,
			RiskLevel:      p.EntryData.RiskLevel,
			BiometricZone:  p.EntryData.BiometricZone,
			Demographic:    p.EntryData.Demographic,
		}
		if entry.BiometricZone == "" {
			entry.BiometricZone = r.biometricZone
		}
		r.watchlist[entry.ID] = entry

	case api.WatchlistChangeRemove:
		delete(r.watchlist, p.EntryID)
	}

	p.Applied = true
	p.AppliedAt = time.Now().UTC()
	p.StateHash = computeWatchlistStateHash(r.watchlist, p)
	r.lastWatchlistHash = p.StateHash
	r.watchlistVersions = append(r.watchlistVersions, *p)
	delete(r.pendingWatchlist, pendingKey)
	return nil
}

func computeWatchlistStateHash(list map[string]*WatchlistEntry, p *WatchlistVersionState) api.HashRef {
	h := sha256.New()
	h.Write([]byte("WL-V1"))
	h.Write(p.PriorStateHash.Digest)
	keys := make([]string, 0, len(list))
	for k := range list {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write(list[k].FeatureHash)
		h.Write([]byte(list[k].FullName))
	}
	return api.HashRef{Algorithm: "sha-256", Digest: h.Sum(nil)}
}

// UpsertWatchlist directly writes an entry bypassing the dual-auth flow.
// Use only for initial seeding / internal tooling.
func (r *Resolver) UpsertWatchlist(e *WatchlistEntry) error {
	if e == nil || e.ID == "" {
		return errors.New("invalid watchlist entry")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.watchlist[e.ID] = e
	return nil
}

// ─── Match ────────────────────────────────────────────────────────────────────

type MatchInputs struct {
	EntityID       string
	// EmbeddingBytes holds the float32 probe embedding as LE bytes.
	EmbeddingBytes []byte
	FeatureHash    []byte
	QualityTier    string
	Demographic    string
	WatchlistID    string
	Requester      string
	PurposeCode    string
	CameraID       string
}

// Match performs cosine similarity in float32 space between the probe embedding
// and every watchlist entry's stored embedding.  SHA-256 feature hashes are
// used only for the watchlist state hash — not for similarity scoring.
func (r *Resolver) Match(ctx context.Context, m MatchInputs, att api.AttestationVerdict, trust api.TrustState) ([]MatchCandidate, error) {
	candidates := []MatchCandidate{}
	if m.Requester == "" || m.PurposeCode == "" {
		return candidates, errors.New("requester and purpose code required for watchlist query audit")
	}
	if err := r.AccessCheck(ctx, IsolatedZoneAccessKey, m.PurposeCode); err != nil {
		return candidates, err
	}

	threshold, _ := r.ThresholdFromMatrix(ctx, m.QualityTier, m.Demographic)

	if !trust.AllowIngest() {
		r.recordQueryAudit(m, false, 0, "", 0)
		return candidates, nil
	}
	if att != api.AttestationVerdictGreen {
		r.recordQueryAudit(m, false, 0, "", 0)
		return candidates, nil
	}

	// Deserialise probe embedding once — all comparisons use this slice.
	probeVec := bytesToFloat32(m.EmbeddingBytes)
	if probeVec == nil {
		return candidates, errors.New("probe embedding is empty or malformed")
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	topScore := 0.0
	topID := ""
	for _, w := range r.watchlist {
		if w.BiometricZone != "" && w.BiometricZone != r.biometricZone {
			continue
		}
		if m.WatchlistID != "" && w.ID != m.WatchlistID {
			continue
		}

		// Deserialise watchlist entry embedding and compute cosine similarity
		galleryVec := bytesToFloat32(w.EmbeddingBytes)
		if galleryVec == nil || len(galleryVec) != len(probeVec) {
			continue
		}
		score := cosineFloat32(probeVec, galleryVec)
		// Map [-1,1] → [0,1]
		similarity := (score + 1.0) / 2.0

		if similarity >= threshold {
			if similarity > topScore {
				topScore = similarity
				topID = w.ID
			}
			// Recompute feature hash from embedding bytes if missing
			fh := w.FeatureHash
			if len(fh) == 0 {
				h := sha256.Sum256(w.EmbeddingBytes)
				fh = h[:]
			}
			candidates = append(candidates, MatchCandidate{
				EntityID:      m.EntityID,
				WatchlistID:   w.ID,
				FullName:      w.FullName,
				Score:         similarity,
				FeatureHash:   append([]byte(nil), fh...),
				BiometricZone: w.BiometricZone,
				QualityTier:   m.QualityTier,
			})
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Score > candidates[j].Score })
	if len(candidates) > 50 {
		candidates = candidates[:50]
	}
	matched := len(candidates) > 0
	r.recordQueryAuditLocked(m, matched, len(candidates), topID, topScore)
	return candidates, nil
}

// ─── Audit trail ──────────────────────────────────────────────────────────────

func (r *Resolver) recordQueryAudit(m MatchInputs, matched bool, count int, topID string, topScore float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recordQueryAuditLocked(m, matched, count, topID, topScore)
}

func (r *Resolver) recordQueryAuditLocked(m MatchInputs, matched bool, count int, topID string, topScore float64) {
	r.queryAuditTrail = append(r.queryAuditTrail, api.WatchlistQueryAudit{
		AuditID:          "wq-" + randomHex(8),
		QueryID:          "q-" + randomHex(12),
		WatchlistID:      m.WatchlistID,
		Requester:        m.Requester,
		PurposeCode:      m.PurposeCode,
		QuerySubmittedAt: time.Now().UTC(),
		EmbeddingZone:    r.biometricZone,
		Matched:          matched,
		CandidateCount:   count,
		TopCandidateID:   topID,
		TopScore:         topScore,
		ImageQualityTier: m.QualityTier,
	})
}

func (r *Resolver) QueryAuditLog() []api.WatchlistQueryAudit {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]api.WatchlistQueryAudit, len(r.queryAuditTrail))
	copy(out, r.queryAuditTrail)
	return out
}

func (r *Resolver) WatchlistAuditHistory() []api.WatchlistAuditEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]api.WatchlistAuditEntry, 0, len(r.watchlistVersions))
	for _, v := range r.watchlistVersions {
		out = append(out, api.WatchlistAuditEntry{
			AuditID:        v.AuditID,
			WatchlistID:    r.biometricZone,
			EntryID:        v.EntryID,
			ChangeKind:     v.ChangeKind,
			ChangeVersion:  v.Version,
			RequestedBy:    v.RequestedBy,
			RequestedAt:    v.RequestedAt,
			Authorizers:    append([]string(nil), v.AppliedBy...),
			Signatures:     append([]api.Signature(nil), v.Signatures...),
			Applied:        v.Applied,
			AppliedAt: func() *time.Time {
				if v.Applied {
					t := v.AppliedAt
					return &t
				}
				return nil
			}(),
			PriorStateHash: v.PriorStateHash,
			NewStateHash:   v.StateHash,
			PurposeCode:    v.PurposeCode,
		})
	}
	return out
}

// ─── Human verification ───────────────────────────────────────────────────────

func (r *Resolver) Verify(ctx context.Context, entityID, resolvedID, operatorID string) (*Resolution, error) {
	if r.mode != ModeHumanInLoop && operatorID == "" {
		return nil, errors.New("human verification required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rs := &Resolution{
		EntityID:   entityID,
		ResolvedID: resolvedID,
		Method:     "human-verified",
		Confidence: 1.0,
		VerifiedBy: operatorID,
		VerifiedAt: time.Now().UTC(),
		Supervised: true,
	}
	r.resolutions[entityID] = rs
	return rs, nil
}

// ─── Helpers ──────────────────────────────────────────────────────────────────

func clamp01(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		h := sha256.New()
		h.Write([]byte(fmt.Sprintf("rnd-%d", time.Now().UnixNano())))
		copy(b, h.Sum(nil))
	}
	return hex.EncodeToString(b)
}
