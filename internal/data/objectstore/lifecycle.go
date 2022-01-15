package objectstore

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"
)

type StorageTier string

const (
	TierHot      StorageTier = "hot"
	TierWarm     StorageTier = "warm"
	TierCold     StorageTier = "cold"
	TierFrozen   StorageTier = "frozen"
	TierArchive  StorageTier = "archive"
)

type RetentionClass string

const (
	RetentionStandard     RetentionClass = "standard"
	RetentionEvidence     RetentionClass = "evidence"
	RetentionCritical     RetentionClass = "critical"
	RetentionRegulatory   RetentionClass = "regulatory"
	RetentionAudit        RetentionClass = "audit"
)

type TierTransition struct {
	FromTier StorageTier `json:"from_tier"`
	ToTier   StorageTier `json:"to_tier"`
	AfterDays int        `json:"after_days"`
}

type RetentionPolicy struct {
	Class           RetentionClass   `json:"class"`
	DisplayName     string           `json:"display_name"`
	TotalRetentionDays int           `json:"total_retention_days"`
	Transitions     []TierTransition `json:"transitions"`
	LegalHoldOnTier StorageTier      `json:"legal_hold_tier"`
	WipeOnExpiry    bool             `json:"wipe_on_expiry"`
	Description     string           `json:"description"`
}

var DefaultRetentionPolicies = map[RetentionClass]RetentionPolicy{
	RetentionStandard: {
		Class:           RetentionStandard,
		DisplayName:     "Standard Operational",
		TotalRetentionDays: 90,
		Transitions: []TierTransition{
			{FromTier: TierHot,  ToTier: TierWarm, AfterDays: 7},
			{FromTier: TierWarm, ToTier: TierCold, AfterDays: 30},
			{FromTier: TierCold, ToTier: TierFrozen, AfterDays: 60},
		},
		LegalHoldOnTier: TierWarm,
		WipeOnExpiry:    true,
		Description:     "Live video streams, routine motion clips, non-evidence footage.",
	},
	RetentionEvidence: {
		Class:           RetentionEvidence,
		DisplayName:     "Chain-of-Custody Evidence",
		TotalRetentionDays: 2555,
		Transitions: []TierTransition{
			{FromTier: TierHot,  ToTier: TierWarm, AfterDays: 30},
			{FromTier: TierWarm, ToTier: TierCold, AfterDays: 180},
			{FromTier: TierCold, ToTier: TierArchive, AfterDays: 730},
		},
		LegalHoldOnTier: TierHot,
		WipeOnExpiry:    false,
		Description:     "Biometric matches, disposition-audited candidates, fusion-correlated detections.",
	},
	RetentionCritical: {
		Class:           RetentionCritical,
		DisplayName:     "Critical Incident (P1/P0)",
		TotalRetentionDays: 3650,
		Transitions: []TierTransition{
			{FromTier: TierHot,  ToTier: TierWarm, AfterDays: 90},
			{FromTier: TierWarm, ToTier: TierCold, AfterDays: 365},
			{FromTier: TierCold, ToTier: TierArchive, AfterDays: 1095},
		},
		LegalHoldOnTier: TierHot,
		WipeOnExpiry:    false,
		Description:     "Critical/critical-severity events, armed-force responses, border incidents.",
	},
	RetentionRegulatory: {
		Class:           RetentionRegulatory,
		DisplayName:     "NDPA / Regulatory Mandated",
		TotalRetentionDays: 2555,
		Transitions: []TierTransition{
			{FromTier: TierHot,  ToTier: TierWarm, AfterDays: 14},
			{FromTier: TierWarm, ToTier: TierCold, AfterDays: 90},
			{FromTier: TierCold, ToTier: TierArchive, AfterDays: 540},
		},
		LegalHoldOnTier: TierHot,
		WipeOnExpiry:    true,
		Description:     "NDPA-required retention: lawful intercepts, watchlist enrollments, audit logs.",
	},
	RetentionAudit: {
		Class:           RetentionAudit,
		DisplayName:     "Cryptographic Audit Ledger",
		TotalRetentionDays: 3650,
		Transitions: []TierTransition{
			{FromTier: TierHot,  ToTier: TierWarm, AfterDays: 365},
			{FromTier: TierWarm, ToTier: TierCold, AfterDays: 1095},
		},
		LegalHoldOnTier: TierHot,
		WipeOnExpiry:    false,
		Description:     "Disposition hash-chains, dual-control approvals, TPM attestations, Trillian logs.",
	},
}

type LifecycleMetadata struct {
	ObjectKey        string           `json:"object_key"`
	OriginalSize     int64            `json:"original_size"`
	CurrentTier      StorageTier      `json:"current_tier"`
	RetentionClass   RetentionClass   `json:"retention_class"`
	IngestedAt       time.Time        `json:"ingested_at"`
	LastTransitAt    time.Time        `json:"last_transit_at"`
	NextTransitionAt time.Time        `json:"next_transition_at"`
	ExpiresAt        time.Time        `json:"expires_at"`
	EvidenceID       string           `json:"evidence_id,omitempty"`
	ProvenanceGrade  api.ProvenanceGrade `json:"provenance_grade,omitempty"`
	LegalHold        bool             `json:"legal_hold"`
	Classification   string           `json:"classification"`
	Clearance        string           `json:"clearance"`
	SHA256           string           `json:"sha256"`
	Encryption       string           `json:"encryption"`
	ChecksumCRC32    uint32           `json:"checksum_crc32"`
	PrevEventHash    string           `json:"prev_event_hash"`
	EventHash        string           `json:"event_hash"`
}

type ObjectStoreLifecycle struct {
	store       Store
	bucket      string
	policies    map[RetentionClass]RetentionPolicy
	metadataMap map[string]LifecycleMetadata
}

func NewObjectStoreLifecycle(store Store, bucket string) *ObjectStoreLifecycle {
	if bucket == "" {
		bucket = BucketArtifacts
	}
	return &ObjectStoreLifecycle{
		store:       store,
		bucket:      bucket,
		policies:    DefaultRetentionPolicies,
		metadataMap: make(map[string]LifecycleMetadata),
	}
}

func (l *ObjectStoreLifecycle) computeLifecycle(
	class RetentionClass,
	ingestedAt time.Time,
) (StorageTier, time.Time, time.Time) {
	policy, ok := l.policies[class]
	if !ok {
		policy = l.policies[RetentionStandard]
	}
	now := time.Now().UTC()
	_ = int(now.Sub(ingestedAt).Hours() / 24) // days elapsed; reserved for future tier-age logging

	currentTier := TierHot
	nextTransitionAt := ingestedAt
	for _, t := range policy.Transitions {
		transitAt := ingestedAt.AddDate(0, 0, t.AfterDays)
		if now.After(transitAt) {
			currentTier = t.ToTier
		} else if nextTransitionAt == ingestedAt || transitAt.Before(nextTransitionAt) {
			nextTransitionAt = transitAt
		}
	}
	expiresAt := ingestedAt.AddDate(0, 0, policy.TotalRetentionDays)
	return currentTier, nextTransitionAt, expiresAt
}

func (l *ObjectStoreLifecycle) ComputeTargetTier(class RetentionClass, ingestedAt time.Time) StorageTier {
	t, _, _ := l.computeLifecycle(class, ingestedAt)
	return t
}

func (l *ObjectStoreLifecycle) BuildLifecycleMetadata(
	ctx context.Context,
	objectKey string,
	size int64,
	class RetentionClass,
	classification string,
	clearance string,
	evidenceID string,
	provGrade api.ProvenanceGrade,
	envelope *ev.Envelope,
) (*LifecycleMetadata, error) {
	now := time.Now().UTC()
	tier, nextTransit, expiresAt := l.computeLifecycle(class, now)

	sha := ""
	prevHash := "0000000000000000000000000000000000000000000000000000000000000000"
	eventHash := prevHash
	if envelope != nil {
		if len(envelope.PayloadHash.Digest) > 0 {
			sha = fmt.Sprintf("%x", envelope.PayloadHash.Digest)
		}
		if len(envelope.PrevHash) > 0 {
			prevHash = fmt.Sprintf("%x", envelope.PrevHash)
		}
		eventHash = sha
	}

	return &LifecycleMetadata{
		ObjectKey:        objectKey,
		OriginalSize:     size,
		CurrentTier:      tier,
		RetentionClass:   class,
		IngestedAt:       now,
		LastTransitAt:    now,
		NextTransitionAt: nextTransit,
		ExpiresAt:        expiresAt,
		EvidenceID:       evidenceID,
		ProvenanceGrade:  provGrade,
		LegalHold:        false,
		Classification:   classification,
		Clearance:        clearance,
		SHA256:           sha,
		Encryption:       "AES-256-GCM (Vault Transit)",
		PrevEventHash:    prevHash,
		EventHash:        eventHash,
	}, nil
}

func (l *ObjectStoreLifecycle) TierPrefix(tier StorageTier) string {
	return fmt.Sprintf("tier=%s/", string(tier))
}

func (l *ObjectStoreLifecycle) PlaceInTier(ctx context.Context, key string, data []byte, tier StorageTier, class RetentionClass) error {
	prefixedKey := l.TierPrefix(tier) + key
	_, err := l.store.Put(ctx, l.bucket, prefixedKey, data, nil)
	return err
}

func (l *ObjectStoreLifecycle) ApplyLegalHold(ctx context.Context, key string, evidenceID string) error {
	meta, ok := l.metadataMap[key]
	if !ok {
		return fmt.Errorf("lifecycle: object %s not tracked", key)
	}
	meta.LegalHold = true
	l.metadataMap[key] = meta
	return nil
}

func (l *ObjectStoreLifecycle) ReleaseLegalHold(ctx context.Context, key string) error {
	meta, ok := l.metadataMap[key]
	if !ok {
		return fmt.Errorf("lifecycle: object %s not tracked", key)
	}
	meta.LegalHold = false
	l.metadataMap[key] = meta
	return nil
}

func (l *ObjectStoreLifecycle) TransitionDue(ctx context.Context, now time.Time) ([]LifecycleMetadata, error) {
	due := make([]LifecycleMetadata, 0, len(l.metadataMap)/10)
	for _, m := range l.metadataMap {
		if m.LegalHold {
			continue
		}
		if now.After(m.NextTransitionAt) {
			due = append(due, m)
		}
	}
	return due, nil
}

func (l *ObjectStoreLifecycle) RunOneTransition(ctx context.Context, m LifecycleMetadata, targetTier StorageTier) error {
	srcKey := l.TierPrefix(m.CurrentTier) + m.ObjectKey
	dstKey := l.TierPrefix(targetTier) + m.ObjectKey

	rc, _, err := l.store.Get(ctx, l.bucket, srcKey)
	if err != nil {
		return fmt.Errorf("lifecycle: read src %s: %w", srcKey, err)
	}
	data, err := io.ReadAll(rc)
	rc.Close()
	if err != nil {
		return fmt.Errorf("lifecycle: read src body %s: %w", srcKey, err)
	}
	if _, err := l.store.Put(ctx, l.bucket, dstKey, data, nil); err != nil {
		return fmt.Errorf("lifecycle: write dst %s: %w", dstKey, err)
	}
	if err := l.store.Delete(ctx, l.bucket, srcKey); err != nil {
		return fmt.Errorf("lifecycle: delete src %s: %w", srcKey, err)
	}

	now := time.Now().UTC()
	policy, ok := l.policies[m.RetentionClass]
	if !ok {
		policy = l.policies[RetentionStandard]
	}

	_, nextTransit, _ := l.computeLifecycle(m.RetentionClass, m.IngestedAt)
	_ = policy

	meta := m
	meta.CurrentTier = targetTier
	meta.LastTransitAt = now
	meta.NextTransitionAt = nextTransit
	l.metadataMap[m.ObjectKey] = meta
	return nil
}

func (l *ObjectStoreLifecycle) ExpiryDue(ctx context.Context, now time.Time) ([]LifecycleMetadata, error) {
	due := make([]LifecycleMetadata, 0, len(l.metadataMap)/20)
	for _, m := range l.metadataMap {
		policy := l.policies[m.RetentionClass]
		if m.LegalHold && policy.WipeOnExpiry {
			continue
		}
		if now.After(m.ExpiresAt) && policy.WipeOnExpiry {
			due = append(due, m)
		}
	}
	return due, nil
}

func (l *ObjectStoreLifecycle) SecureWipe(ctx context.Context, m LifecycleMetadata) error {
	key := l.TierPrefix(m.CurrentTier) + m.ObjectKey
	wipe := make([]byte, m.OriginalSize)
	_, _ = l.store.Put(ctx, l.bucket, key, wipe, nil)
	if err := l.store.Delete(ctx, l.bucket, key); err != nil {
		return fmt.Errorf("lifecycle: secure wipe %s: %w", key, err)
	}
	delete(l.metadataMap, m.ObjectKey)
	return nil
}

func (l *ObjectStoreLifecycle) StoreMetadata(ctx context.Context, m LifecycleMetadata) error {
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("lifecycle: marshal metadata: %w", err)
	}
	key := fmt.Sprintf(".lifecycle/%s.json", m.ObjectKey)
	l.metadataMap[m.ObjectKey] = m
	_, err = l.store.Put(ctx, l.bucket, key, data, nil)
	return err
}

func (l *ObjectStoreLifecycle) LoadMetadata(ctx context.Context, objectKey string) (*LifecycleMetadata, error) {
	if m, ok := l.metadataMap[objectKey]; ok {
		return &m, nil
	}
	key := fmt.Sprintf(".lifecycle/%s.json", objectKey)
	rc, _, err := l.store.Get(ctx, l.bucket, key)
	if err != nil {
		return nil, fmt.Errorf("lifecycle: read metadata: %w", err)
	}
	data, err := io.ReadAll(rc)
	rc.Close()
	if err != nil {
		return nil, fmt.Errorf("lifecycle: read metadata body: %w", err)
	}
	var m LifecycleMetadata
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("lifecycle: unmarshal metadata: %w", err)
	}
	l.metadataMap[objectKey] = m
	return &m, nil
}

func (l *ObjectStoreLifecycle) RetentionStats(ctx context.Context) map[StorageTier]map[RetentionClass]int64 {
	stats := make(map[StorageTier]map[RetentionClass]int64)
	for _, m := range l.metadataMap {
		if _, ok := stats[m.CurrentTier]; !ok {
			stats[m.CurrentTier] = make(map[RetentionClass]int64)
		}
		stats[m.CurrentTier][m.RetentionClass] += m.OriginalSize
	}
	return stats
}

func (l *ObjectStoreLifecycle) RetentionClasses() []RetentionClass {
	out := make([]RetentionClass, 0, len(l.policies))
	for c := range l.policies {
		out = append(out, c)
	}
	return out
}

func (l *ObjectStoreLifecycle) Policy(class RetentionClass) (RetentionPolicy, bool) {
	p, ok := l.policies[class]
	return p, ok
}

func (l *ObjectStoreLifecycle) DueInNext(ctx context.Context, window time.Duration) (map[StorageTier]int, map[RetentionClass]int) {
	deadline := time.Now().UTC().Add(window)
	tierCount := make(map[StorageTier]int)
	classCount := make(map[RetentionClass]int)
	for _, m := range l.metadataMap {
		if m.LegalHold {
			continue
		}
		if m.NextTransitionAt.Before(deadline) {
			tierCount[m.CurrentTier]++
			classCount[m.RetentionClass]++
		}
	}
	return tierCount, classCount
}

func StorageTierCostPerGBMonthly(tier StorageTier) float64 {
	switch tier {
	case TierHot:     return 0.023
	case TierWarm:    return 0.0125
	case TierCold:    return 0.004
	case TierFrozen:  return 0.00099
	case TierArchive: return 0.00036
	default:          return 0.023
	}
}

func (l *ObjectStoreLifecycle) EstimateMonthlyCost() float64 {
	total := 0.0
	for _, m := range l.metadataMap {
		cost := StorageTierCostPerGBMonthly(m.CurrentTier) * float64(m.OriginalSize) / (1024 * 1024 * 1024)
		total += cost
	}
	return total
}
