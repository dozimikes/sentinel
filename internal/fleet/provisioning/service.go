package provisioning

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/survetic/sentinel/internal/fleet/enrollment"
	"github.com/survetic/sentinel/internal/trust/pki"
)

type ProvisioningResult struct {
	DeviceID              string
	DeviceCert            []byte
	DeviceKey             []byte
	TrustRootCert         []byte
	Intermediate          []byte
	ConfigURL             string
	GitOpsRef             string
	ValidFrom             time.Time
	ValidUntil            time.Time
	HardwareRoTID         []byte
	HardwareRoTKind       enrollment.HardwareRoTKind
	DeviceClass           string
	DeploymentZone        string
	SensorModality        string
	FirmwareBaselineHash  []byte
	AlgorithmSuite        string
	FirmwareMonotonicCounter uint64
	AttrsFingerprint      []byte
}

type Service struct {
	mu       sync.Mutex
	ca       *pki.CA
	ica      *pki.IntermediateCA
	registry enrollment.Registry
	rootPEM  []byte
	icaPEM   []byte
}

func NewService(ca *pki.CA, ica *pki.IntermediateCA, reg enrollment.Registry) *Service {
	s := &Service{ca: ca, ica: ica, registry: reg}
	return s
}

func (s *Service) SetRootPEM(root, icaPEM []byte) {
	s.rootPEM = append([]byte(nil), root...)
	s.icaPEM = append([]byte(nil), icaPEM...)
}

func (s *Service) Provision(ctx context.Context, deviceRecord *enrollment.DeviceRecord) (*ProvisioningResult, error) {
	if deviceRecord == nil {
		return nil, errors.New("nil device record")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	risk, ok := pki.DefaultRiskClasses[deviceRecord.RiskClass]
	if !ok {
		risk = pki.DefaultRiskClasses["fixed_garrison_camera"]
	}

	attrs := &pki.DeviceAttrs{
		DeviceClass:          string(deviceRecord.Class),
		DeploymentZone:       deviceRecord.GeoZone,
		SensorModality:       deviceRecord.SensorModality,
		FirmwareBaselineHash: append([]byte(nil), deviceRecord.FirmwareBaselineHash...),
		HardwareRoTID:        append([]byte(nil), deviceRecord.HardwareRoTID...),
	}
	if deviceRecord.PreferredAlgorithmSuite != "" {
		attrs.AlgorithmSuite = pki.CryptoSuiteFromString(deviceRecord.PreferredAlgorithmSuite)
	}
	fp := attrsFingerprint(attrs)

	if s.ca == nil || s.ica == nil {
		now := time.Now().UTC()
		return &ProvisioningResult{
			DeviceID:                 deviceRecord.DeviceID,
			ConfigURL:                fmt.Sprintf("https://sentinel-fleet.local/provision/%s", deviceRecord.DeviceID),
			GitOpsRef:                fmt.Sprintf("refs/heads/fleet/%s/%s", deviceRecord.GeoZone, deviceRecord.DeviceID),
			ValidFrom:                now,
			ValidUntil:               now.Add(risk.Validity),
			HardwareRoTID:            append([]byte(nil), deviceRecord.HardwareRoTID...),
			HardwareRoTKind:          deviceRecord.HardwareRoTKind,
			DeviceClass:              string(deviceRecord.Class),
			DeploymentZone:           deviceRecord.GeoZone,
			SensorModality:           deviceRecord.SensorModality,
			FirmwareBaselineHash:     append([]byte(nil), deviceRecord.FirmwareBaselineHash...),
			AlgorithmSuite:           deviceRecord.PreferredAlgorithmSuite,
			FirmwareMonotonicCounter: deviceRecord.FirmwareMonotonicCounter,
			AttrsFingerprint:         fp,
		}, nil
	}

	leaf, _, err := s.ca.IssueLeaf(s.ica, deviceRecord.DeviceID, pki.PurposeDevice, risk.Validity, attrs)
	if err != nil {
		return nil, fmt.Errorf("issue leaf: %w", err)
	}
	if s.registry != nil {
		if err := s.registry.UpdateStatus(ctx, deviceRecord.DeviceID, enrollment.StatusActive); err != nil {
			return nil, err
		}
	}
	return &ProvisioningResult{
		DeviceID:                 deviceRecord.DeviceID,
		DeviceCert:               pki.EncodePEMCert(leaf.Cert),
		DeviceKey:                []byte("<HSM-PROTECTED>"),
		TrustRootCert:            append([]byte(nil), s.rootPEM...),
		Intermediate:             append([]byte(nil), s.icaPEM...),
		ConfigURL:                fmt.Sprintf("https://sentinel-fleet.local/provision/%s", deviceRecord.DeviceID),
		GitOpsRef:                fmt.Sprintf("refs/heads/fleet/%s/%s", deviceRecord.GeoZone, deviceRecord.DeviceID),
		ValidFrom:                leaf.NotBefore,
		ValidUntil:               leaf.NotAfter,
		HardwareRoTID:            append([]byte(nil), deviceRecord.HardwareRoTID...),
		HardwareRoTKind:          deviceRecord.HardwareRoTKind,
		DeviceClass:              string(deviceRecord.Class),
		DeploymentZone:           deviceRecord.GeoZone,
		SensorModality:           deviceRecord.SensorModality,
		FirmwareBaselineHash:     append([]byte(nil), deviceRecord.FirmwareBaselineHash...),
		AlgorithmSuite:           string(attrs.AlgorithmSuite),
		FirmwareMonotonicCounter: deviceRecord.FirmwareMonotonicCounter,
		AttrsFingerprint:         fp,
	}, nil
}

func attrsFingerprint(a *pki.DeviceAttrs) []byte {
	if a == nil {
		return nil
	}
	h := sha256.New()
	h.Write([]byte(a.DeviceClass))
	h.Write([]byte{0})
	h.Write([]byte(a.DeploymentZone))
	h.Write([]byte{0})
	h.Write([]byte(a.SensorModality))
	h.Write([]byte{0})
	h.Write(a.FirmwareBaselineHash)
	h.Write([]byte{0})
	h.Write(a.HardwareRoTID)
	h.Write([]byte{0})
	h.Write([]byte(a.AlgorithmSuite))
	sum := h.Sum(nil)
	return sum[:16]
}
