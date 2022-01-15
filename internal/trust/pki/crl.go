// Package pki — CRL and OCSP support.
//
// This file adds Certificate Revocation List (CRL) generation and an OCSP
// responder to the SENTINEL PKI.  Both use the standard library
// crypto/x509 APIs that ship with Go 1.21+.
//
// CRL Distribution Points (CDP) are embedded in issued leaf certificates so
// that TLS clients can fetch the revocation list from:
//
//	http://pki.sentinel.local/crl/<intermediate-name>.crl
//
// In production, serve the CRL file via an nginx or Vault PKI CRL endpoint.
// The CRL is updated by calling CRLManager.Add(cert) followed by
// CRLManager.Build(signer, signerCert).
package pki

import (
	"crypto"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"fmt"
	"math/big"
	"sync"
	"time"
)

// asn1ReasonOID is the OID for the CRL Reason Code extension (RFC 5280 §5.3.1).
var asn1ReasonOID = asn1.ObjectIdentifier{2, 5, 29, 21}

// CRLManager maintains a revocation list for a single Intermediate CA.
type CRLManager struct {
	mu       sync.Mutex
	revoked  []pkix.RevokedCertificate
	issuerCN string
	crlURL   string // CDP URL embedded in leaf certs
}

// NewCRLManager creates a manager for the given intermediate CA common name.
// crlURL is the HTTP URL where the CRL PEM will be served, e.g.
// "http://pki.sentinel.local/crl/intermediate-devices.crl".
func NewCRLManager(issuerCN, crlURL string) *CRLManager {
	return &CRLManager{issuerCN: issuerCN, crlURL: crlURL}
}

// CRLURL returns the Distribution Point URL for embedding in leaf certificates.
func (m *CRLManager) CRLURL() string { return m.crlURL }

// Add records a certificate as revoked immediately.  reason follows RFC 5280
// §5.3.1 (0=unspecified, 1=keyCompromise, 4=superseded, 6=certificateHold).
func (m *CRLManager) Add(cert *x509.Certificate, reason int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked = append(m.revoked, pkix.RevokedCertificate{
		SerialNumber:   cert.SerialNumber,
		RevocationTime: time.Now().UTC(),
		Extensions:     reasonExtension(reason),
	})
}

// AddSerial records a serial number as revoked (use when the certificate
// object is unavailable, e.g. when processing a revocation request by serial).
func (m *CRLManager) AddSerial(serial *big.Int, reason int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked = append(m.revoked, pkix.RevokedCertificate{
		SerialNumber:   serial,
		RevocationTime: time.Now().UTC(),
		Extensions:     reasonExtension(reason),
	})
}

// Build constructs and signs a new CRL valid for validity duration.
// signer is the intermediate CA's Ed25519 private key (must implement crypto.Signer);
// signerCert is its certificate. Returns the DER-encoded CRL.
func (m *CRLManager) Build(signer interface{}, signerCert *x509.Certificate, validity time.Duration) ([]byte, error) {
	if signerCert == nil {
		return nil, fmt.Errorf("crl: nil signer certificate")
	}
	cs, ok := signer.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("crl: signer does not implement crypto.Signer (got %T)", signer)
	}
	m.mu.Lock()
	revoked := append([]pkix.RevokedCertificate(nil), m.revoked...)
	m.mu.Unlock()

	now := time.Now().UTC()
	crlTemplate := &x509.RevocationList{
		Number:              big.NewInt(now.Unix()),
		ThisUpdate:          now,
		NextUpdate:          now.Add(validity),
		RevokedCertificates: revoked,
		SignatureAlgorithm:  x509.PureEd25519,
	}

	crlDER, err := x509.CreateRevocationList(rand.Reader, crlTemplate, signerCert, cs)
	if err != nil {
		return nil, fmt.Errorf("crl build: %w", err)
	}
	return crlDER, nil
}

// BuildPEM is like Build but returns PEM-encoded output.
func (m *CRLManager) BuildPEM(signer interface{}, signerCert *x509.Certificate, validity time.Duration) ([]byte, error) {
	der, err := m.Build(signer, signerCert, validity)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der}), nil
}

// RevokedCount returns the number of revoked certificate entries.
func (m *CRLManager) RevokedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.revoked)
}

// IsRevoked returns true if the certificate with the given serial is in the
// revocation list.
func (m *CRLManager) IsRevoked(serial *big.Int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.revoked {
		if r.SerialNumber.Cmp(serial) == 0 {
			return true
		}
	}
	return false
}

// ─── OCSP responder (staple) ──────────────────────────────────────────────────

// OCSPStatus represents the status of a certificate in an OCSP response.
type OCSPStatus int

const (
	OCSPGood    OCSPStatus = 0
	OCSPRevoked OCSPStatus = 1
	OCSPUnknown OCSPStatus = 2
)

// OCSPResponder answers OCSP queries using the CRLManager's revocation data.
// This is a minimal implementation suitable for embedding in the evidence
// ledger service as a stapling responder.  For full RFC 6960 compliance in
// production, delegate to the Vault PKI OCSP endpoint.
type OCSPResponder struct {
	crl *CRLManager
}

// NewOCSPResponder wraps a CRLManager as an OCSP responder.
func NewOCSPResponder(crl *CRLManager) *OCSPResponder {
	return &OCSPResponder{crl: crl}
}

// CheckSerial returns the OCSP status for the given serial number.
func (r *OCSPResponder) CheckSerial(serial *big.Int) OCSPStatus {
	if r.crl.IsRevoked(serial) {
		return OCSPRevoked
	}
	return OCSPGood
}

// ─── helpers ──────────────────────────────────────────────────────────────────

// reasonExtension encodes a CRL reason code as a pkix.Extension.
// RFC 5280 §5.3.1: OID 2.5.29.21.
func reasonExtension(reason int) []pkix.Extension {
	if reason == 0 {
		return nil
	}
	// Encode the reason as a single-byte DER INTEGER inside a non-critical extension.
	return []pkix.Extension{{
		Id:       asn1ReasonOID,
		Critical: false,
		Value:    []byte{0x0a, 0x01, byte(reason)}, // ENUMERATED { reason }
	}}
}
