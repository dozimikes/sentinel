package pki

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/survetic/sentinel/internal/trust/crypto"
)

var (
	oidSentinelDeviceClass       = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 59999, 1, 1}
	oidSentinelDeploymentZone    = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 59999, 1, 2}
	oidSentinelSensorModality    = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 59999, 1, 3}
	oidSentinelFirmwareBaseline  = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 59999, 1, 4}
	oidSentinelHardwareRoTID     = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 59999, 1, 5}
	oidSentinelAlgorithmSuite    = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 59999, 1, 6}
)

type DeviceAttrs struct {
	DeviceClass        string
	DeploymentZone     string
	SensorModality     string
	FirmwareBaselineHash []byte
	HardwareRoTID      []byte
	AlgorithmSuite     crypto.AlgorithmSuite
}

func (a *DeviceAttrs) Extensions() []pkix.Extension {
	exts := []pkix.Extension{}
	if a.DeviceClass != "" {
		exts = append(exts, mustExt(oidSentinelDeviceClass, []byte(a.DeviceClass)))
	}
	if a.DeploymentZone != "" {
		exts = append(exts, mustExt(oidSentinelDeploymentZone, []byte(a.DeploymentZone)))
	}
	if a.SensorModality != "" {
		exts = append(exts, mustExt(oidSentinelSensorModality, []byte(a.SensorModality)))
	}
	if len(a.FirmwareBaselineHash) > 0 {
		exts = append(exts, mustExt(oidSentinelFirmwareBaseline, a.FirmwareBaselineHash))
	}
	if len(a.HardwareRoTID) > 0 {
		exts = append(exts, mustExt(oidSentinelHardwareRoTID, a.HardwareRoTID))
	}
	if a.AlgorithmSuite != "" {
		exts = append(exts, mustExt(oidSentinelAlgorithmSuite, []byte(a.AlgorithmSuite)))
	}
	return exts
}

func mustExt(oid asn1.ObjectIdentifier, value []byte) pkix.Extension {
	der, err := asn1.Marshal(asn1.RawValue{Tag: asn1.TagUTF8String, Class: asn1.ClassUniversal, Bytes: value})
	if err != nil {
		der = append([]byte{0x0C, byte(len(value))}, value...)
	}
	_ = der
	return pkix.Extension{Id: oid, Critical: false, Value: value}
}

func DeviceAttrsFromCert(cert *x509.Certificate) *DeviceAttrs {
	if cert == nil {
		return nil
	}
	a := &DeviceAttrs{}
	for _, ext := range cert.Extensions {
		switch {
		case ext.Id.Equal(oidSentinelDeviceClass):
			a.DeviceClass = string(ext.Value)
		case ext.Id.Equal(oidSentinelDeploymentZone):
			a.DeploymentZone = string(ext.Value)
		case ext.Id.Equal(oidSentinelSensorModality):
			a.SensorModality = string(ext.Value)
		case ext.Id.Equal(oidSentinelFirmwareBaseline):
			a.FirmwareBaselineHash = append([]byte(nil), ext.Value...)
		case ext.Id.Equal(oidSentinelHardwareRoTID):
			a.HardwareRoTID = append([]byte(nil), ext.Value...)
		case ext.Id.Equal(oidSentinelAlgorithmSuite):
			a.AlgorithmSuite = crypto.AlgorithmSuite(ext.Value)
		}
	}
	return a
}

func CryptoSuiteFromString(s string) crypto.AlgorithmSuite {
	switch crypto.AlgorithmSuite(s) {
	case crypto.SuiteClassicalEd25519, crypto.SuitePQMLDSA87, crypto.SuiteHybridTransport, crypto.SuiteHybridArchival:
		return crypto.AlgorithmSuite(s)
	default:
		return crypto.SuiteClassicalEd25519
	}
}

type CA struct {
	mu            sync.RWMutex
	rootCert      *x509.Certificate
	rootPriv      ed25519.PrivateKey
	intermediates map[string]*IntermediateCA
}

type IntermediateCA struct {
	Name   string
	Cert   *x509.Certificate
	Priv   ed25519.PrivateKey
	Parent string
}

type LeafPurpose int

const (
	PurposeDevice LeafPurpose = iota
	PurposePersonnel
	PurposeService
)

type LeafCert struct {
	SubjectID string
	Purpose   LeafPurpose
	Cert      *x509.Certificate
	Priv      ed25519.PrivateKey
	NotBefore time.Time
	NotAfter  time.Time
	Attrs     *DeviceAttrs
}

func NewRootCA(commonName string, validity time.Duration) (*CA, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("root keygen: %w", err)
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkixName(commonName),
		NotBefore:             now,
		NotAfter:              now.Add(validity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return nil, fmt.Errorf("root cert create: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse root cert: %w", err)
	}
	return &CA{
		rootCert:      cert,
		rootPriv:      priv,
		intermediates: make(map[string]*IntermediateCA),
	}, nil
}

func (c *CA) CreateIntermediate(name string, validity time.Duration) (*IntermediateCA, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(int64(len(c.intermediates) + 2)),
		Subject:               pkixName(name),
		NotBefore:             now,
		NotAfter:              now.Add(validity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        false,
		MaxPathLen:            0,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.rootCert, pub, c.rootPriv)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	ica := &IntermediateCA{Name: name, Cert: cert, Priv: priv, Parent: c.rootCert.Subject.CommonName}
	c.intermediates[name] = ica
	return ica, nil
}

func (c *CA) IssueLeaf(ica *IntermediateCA, subjectID string, purpose LeafPurpose, validity time.Duration, optAttrs ...*DeviceAttrs) (*LeafCert, crypto.Provider, error) {
	if ica == nil {
		return nil, nil, errors.New("nil intermediate")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	keyUsage := x509.KeyUsageDigitalSignature
	extKeyUsages := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	switch purpose {
	case PurposeDevice:
		extKeyUsages = append(extKeyUsages, x509.ExtKeyUsageServerAuth)
	case PurposeService:
		extKeyUsages = append(extKeyUsages, x509.ExtKeyUsageServerAuth)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkixName(subjectID),
		NotBefore:    now,
		NotAfter:     now.Add(validity),
		KeyUsage:     keyUsage,
		ExtKeyUsage:  extKeyUsages,
		SubjectKeyId: sha256Sum(pub),
	}
	var attrs *DeviceAttrs
	if len(optAttrs) > 0 && optAttrs[0] != nil {
		attrs = optAttrs[0]
		tmpl.ExtraExtensions = attrs.Extensions()
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ica.Cert, pub, ica.Priv)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	suite := crypto.SuiteClassicalEd25519
	if attrs != nil && attrs.AlgorithmSuite != "" {
		suite = attrs.AlgorithmSuite
	}
	prov, err := crypto.NewClassicalProviderFromKey(suite, priv)
	if err != nil {
		return nil, nil, err
	}
	leaf := &LeafCert{
		SubjectID: subjectID,
		Purpose:   purpose,
		Cert:      cert,
		Priv:      priv,
		NotBefore: now,
		NotAfter:  now.Add(validity),
		Attrs:     attrs,
	}
	return leaf, prov, nil
}

func sha256Sum(b []byte) []byte {
	s := sha256.Sum256(b)
	return s[:]
}

func pkixName(cn string) pkix.Name {
	return pkix.Name{CommonName: cn, Organization: []string{"SENTINEL"}}
}

func EncodePEMCert(cert *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
}

type DeviceRiskClass struct {
	Name                     string
	Validity                 time.Duration
	RenewalHeadroom          time.Duration
	GracePeriod              time.Duration
	MaxKeyCompromiseWindow   time.Duration
}

var DefaultRiskClasses = map[string]DeviceRiskClass{
	"fixed_garrison_camera":          {Validity: 90 * 24 * time.Hour, RenewalHeadroom: 7 * 24 * time.Hour, GracePeriod: 3 * 24 * time.Hour},
	"forward_deployed_disconnected":  {Validity: 365 * 24 * time.Hour, RenewalHeadroom: 30 * 24 * time.Hour, GracePeriod: 60 * 24 * time.Hour},
	"mobile_gateway":                 {Validity: 30 * 24 * time.Hour, RenewalHeadroom: 5 * 24 * time.Hour, GracePeriod: 48 * time.Hour},
	"analyst_workstation":            {Validity: 24 * time.Hour, RenewalHeadroom: 2 * time.Hour, GracePeriod: 2 * time.Hour},
}
