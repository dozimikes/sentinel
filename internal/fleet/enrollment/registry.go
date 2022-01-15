package enrollment

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

type DeviceClass string

const (
	ClassFixedCamera          DeviceClass = "fixed_garrison_camera"
	ClassForwardDisconnected  DeviceClass = "forward_deployed_disconnected"
	ClassMobileGateway        DeviceClass = "mobile_gateway"
	ClassAnalyst              DeviceClass = "analyst_workstation"
)

type HardwareRoTKind string

const (
	RoTTPM20    HardwareRoTKind = "tpm2.0"
	RoTSE       HardwareRoTKind = "secure_element"
	RoTFIPSRoT  HardwareRoTKind = "fips_rot"
	RoTSoftware HardwareRoTKind = "software_emulated"
)

type DeviceRecord struct {
	DeviceID              string
	Class                 DeviceClass
	RiskClass             string
	PublicKey             ed25519.PublicKey
	KeyID                 []byte
	EnrolledAt            time.Time
	LastSeen              time.Time
	Status                DeviceStatus
	GeoZone               string
	FirmwareVersion       string
	Tags                  []string
	AttestationExpectation *api.AttestationVerdict
	SensorModality        string
	FirmwareBaselineHash  []byte
	HardwareRoTKind       HardwareRoTKind
	HardwareRoTID         []byte
	PreferredAlgorithmSuite string
	FirmwareMonotonicCounter uint64
}

type DeviceStatus string

const (
	StatusPending        DeviceStatus = "PENDING"
	StatusActive         DeviceStatus = "ACTIVE"
	StatusQuarantined    DeviceStatus = "QUARANTINED"
	StatusDecommissioned DeviceStatus = "DECOMMISSIONED"
)

type Registry interface {
	Enroll(ctx context.Context, class DeviceClass, riskClass string, pub ed25519.PublicKey, zone string, opts ...EnrollOption) (*DeviceRecord, error)
	Get(ctx context.Context, deviceID string) (*DeviceRecord, error)
	ListByZone(ctx context.Context, zone string) ([]*DeviceRecord, error)
	UpdateStatus(ctx context.Context, deviceID string, status DeviceStatus) error
	Seen(ctx context.Context, deviceID string, at time.Time) error
	BumpFirmwareCounter(ctx context.Context, deviceID string, newVersion string, newBaseline []byte) (uint64, error)
	UpdateRoT(ctx context.Context, deviceID string, kind HardwareRoTKind, rotID []byte) error
}

type EnrollOption func(*DeviceRecord)

func WithModality(m string) EnrollOption {
	return func(d *DeviceRecord) { d.SensorModality = m }
}

func WithFirmwareBaseline(version string, hash []byte) EnrollOption {
	return func(d *DeviceRecord) {
		d.FirmwareVersion = version
		d.FirmwareBaselineHash = append([]byte(nil), hash...)
	}
}

func WithHardwareRoT(kind HardwareRoTKind, rotID []byte) EnrollOption {
	return func(d *DeviceRecord) {
		d.HardwareRoTKind = kind
		d.HardwareRoTID = append([]byte(nil), rotID...)
	}
}

func WithAlgorithmSuite(suite string) EnrollOption {
	return func(d *DeviceRecord) { d.PreferredAlgorithmSuite = suite }
}

func WithTags(tags []string) EnrollOption {
	return func(d *DeviceRecord) { d.Tags = append([]string(nil), tags...) }
}

type MemoryRegistry struct {
	mu      sync.RWMutex
	devices map[string]*DeviceRecord
	byZone  map[string]map[string]bool
}

func NewMemoryRegistry() *MemoryRegistry {
	return &MemoryRegistry{
		devices: make(map[string]*DeviceRecord),
		byZone:  make(map[string]map[string]bool),
	}
}

func GenerateDeviceID(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return fmt.Sprintf("dev-%x", h[:8])
}

func (r *MemoryRegistry) Enroll(ctx context.Context, class DeviceClass, riskClass string, pub ed25519.PublicKey, zone string, opts ...EnrollOption) (*DeviceRecord, error) {
	if len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("invalid ed25519 public key required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id := GenerateDeviceID(pub)
	if _, exists := r.devices[id]; exists {
		return nil, fmt.Errorf("device %s already enrolled", id)
	}
	sum := sha256.Sum256(pub)
	rec := &DeviceRecord{
		DeviceID:                id,
		Class:                   class,
		RiskClass:               riskClass,
		PublicKey:               append(ed25519.PublicKey(nil), pub...),
		KeyID:                   sum[:8],
		EnrolledAt:              time.Now().UTC(),
		Status:                  StatusPending,
		GeoZone:                 zone,
		FirmwareMonotonicCounter: 1,
	}
	for _, o := range opts {
		if o != nil {
			o(rec)
		}
	}
	r.devices[id] = rec
	if r.byZone[zone] == nil {
		r.byZone[zone] = make(map[string]bool)
	}
	r.byZone[zone][id] = true
	return rec, nil
}

func (r *MemoryRegistry) Get(ctx context.Context, deviceID string) (*DeviceRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.devices[deviceID]
	if !ok {
		return nil, fmt.Errorf("device %s not found", deviceID)
	}
	cp := *d
	cp.PublicKey = append(ed25519.PublicKey(nil), d.PublicKey...)
	cp.FirmwareBaselineHash = append([]byte(nil), d.FirmwareBaselineHash...)
	cp.HardwareRoTID = append([]byte(nil), d.HardwareRoTID...)
	cp.Tags = append([]string(nil), d.Tags...)
	return &cp, nil
}

func (r *MemoryRegistry) ListByZone(ctx context.Context, zone string) ([]*DeviceRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []*DeviceRecord{}
	for id := range r.byZone[zone] {
		if d, ok := r.devices[id]; ok {
			cp := *d
			cp.PublicKey = append(ed25519.PublicKey(nil), d.PublicKey...)
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *MemoryRegistry) UpdateStatus(ctx context.Context, deviceID string, status DeviceStatus) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.devices[deviceID]
	if !ok {
		return fmt.Errorf("device %s not found", deviceID)
	}
	d.Status = status
	return nil
}

func (r *MemoryRegistry) Seen(ctx context.Context, deviceID string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if d, ok := r.devices[deviceID]; ok {
		d.LastSeen = at
	}
	return nil
}

func (r *MemoryRegistry) BumpFirmwareCounter(ctx context.Context, deviceID string, newVersion string, newBaseline []byte) (uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.devices[deviceID]
	if !ok {
		return 0, fmt.Errorf("device %s not found", deviceID)
	}
	d.FirmwareMonotonicCounter++
	if newVersion != "" {
		d.FirmwareVersion = newVersion
	}
	if len(newBaseline) > 0 {
		d.FirmwareBaselineHash = append([]byte(nil), newBaseline...)
	}
	return d.FirmwareMonotonicCounter, nil
}

func (r *MemoryRegistry) UpdateRoT(ctx context.Context, deviceID string, kind HardwareRoTKind, rotID []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.devices[deviceID]
	if !ok {
		return fmt.Errorf("device %s not found", deviceID)
	}
	d.HardwareRoTKind = kind
	d.HardwareRoTID = append([]byte(nil), rotID...)
	return nil
}

type CSR struct {
	DeviceID  string
	PublicKey ed25519.PublicKey
	Nonce     string
	Signature []byte
}

// GenerateEnrollmentNonce generates a 16-byte cryptographically random
// hex-encoded nonce for use in device enrollment challenge-response flows.
// Returns an error instead of panicking on RNG failure.
func GenerateEnrollmentNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("enrollment nonce: crypto/rand failed: %w", err)
	}
	return fmt.Sprintf("%x", b), nil
}
