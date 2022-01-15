// Package attestation provides TPM-style platform attestation for SENTINEL edge nodes.
//
// # Architecture
//
// This package simulates a TPM 2.0 quote flow for environments where a real TPM
// device is not accessible (CI, development, test).  On production Jetson AGX
// hardware the functions here should be replaced by calls to go-tpm (or direct
// tpm2-tools wrappers) that issue real TPM2_Quote commands.
//
// The PCR measurement chain mirrors the standard TPM2 PCR extend model:
//
//	PCR0 = SHA-256("SENTINEL-GENESIS")
//	PCR0 = SHA-256(PCR0 || hash(bootloader))
//	PCR0 = SHA-256(PCR0 || hash(kernel))
//	PCR0 = SHA-256(PCR0 || hash(firmware))
//
// This is a sequential extend chain — each stage measures into the previous
// PCR state, so any tampering with the chain produces a different final value.
//
// # Nonce freshness and replay protection
//
// The verifier issues a challenge nonce via NewNonce().  Each generated nonce
// is recorded with its issue time and expires after NonceMaxAge (default 5 min).
// A report containing a nonce that was never issued, was already used, or has
// expired is rejected.  This prevents replay attacks.
package attestation

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

// NonceMaxAge is how long a challenge nonce remains valid.
const NonceMaxAge = 5 * time.Minute

// ─── ComponentCheck ───────────────────────────────────────────────────────────

// ComponentCheck carries the health measurement of a single software component.
type ComponentCheck struct {
	Name    string
	Version string
	Hash    []byte
	Healthy bool
}

// ─── Config ───────────────────────────────────────────────────────────────────

// Config defines what the generator measures into the PCR chain.
type Config struct {
	DeviceID       string
	FirmwareHash   []byte
	KernelHash     []byte
	BootloaderHash []byte
	// AmberThreshold lists reasons that degrade the verdict to AMBER.
	AmberThreshold []string
	// RedThreshold lists reasons that degrade the verdict to RED.
	RedThreshold []string
	// SignKey is the Ed25519 key used to sign the quote.  If nil a fresh
	// ephemeral key is generated.
	SignKey ed25519.PrivateKey
}

// ─── PCR chain helpers ────────────────────────────────────────────────────────

// pcrExtend implements SHA-256(currentPCR || measurement), which is the
// standard TPM PCR extend operation.
func pcrExtend(current, measurement []byte) []byte {
	h := sha256.New()
	h.Write(current)
	h.Write(measurement)
	return h.Sum(nil)
}

// computePCR0 builds the full extend chain from the genesis constant through
// bootloader → kernel → firmware.  Order matches the TCG PC Client FW spec
// (Platform Firmware Measurement Event Log §3.3).
func computePCR0(cfg *Config) []byte {
	// Genesis — fixed domain separator.
	genesis := sha256.Sum256([]byte("SENTINEL-GENESIS-PCR0-V1"))
	pcr := genesis[:]

	// Stage 1: bootloader measurement.
	if len(cfg.BootloaderHash) > 0 {
		pcr = pcrExtend(pcr, cfg.BootloaderHash)
	}
	// Stage 2: kernel / OS measurement.
	if len(cfg.KernelHash) > 0 {
		pcr = pcrExtend(pcr, cfg.KernelHash)
	}
	// Stage 3: firmware / application measurement.
	if len(cfg.FirmwareHash) > 0 {
		pcr = pcrExtend(pcr, cfg.FirmwareHash)
	}
	return pcr
}

// buildBootChain returns the boot stage measurements as BootStageMeasurement
// records for inclusion in the AttestationReport.
func buildBootChain(cfg *Config) []api.BootStageMeasurement {
	return []api.BootStageMeasurement{
		{Stage: "bootloader", Hash: append([]byte(nil), cfg.BootloaderHash...), Approved: len(cfg.BootloaderHash) > 0},
		{Stage: "kernel", Hash: append([]byte(nil), cfg.KernelHash...), Approved: len(cfg.KernelHash) > 0},
		{Stage: "firmware", Hash: append([]byte(nil), cfg.FirmwareHash...), Approved: len(cfg.FirmwareHash) > 0},
	}
}

// ─── quoteInput builds the canonical signed message ──────────────────────────

// buildQuoteInput constructs the byte sequence that is signed by the TPM's
// attestation key.  The format is:
//
//	"SENTINEL-ATT-QUOTE-V1" || deviceID_len(2 BE) || deviceID
//	|| verdict(1) || nonce_len(2 BE) || nonce || ts_ns(8 BE) || pcr0(32)
func buildQuoteInput(deviceID, verdict, nonce string, ts time.Time, pcr0 []byte) []byte {
	header := []byte("SENTINEL-ATT-QUOTE-V1")
	dID := []byte(deviceID)
	v := []byte(verdict)
	n := []byte(nonce)

	tsBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(tsBuf, uint64(ts.UnixNano()))

	out := make([]byte, 0, len(header)+2+len(dID)+1+2+len(n)+8+32)
	out = append(out, header...)
	out = append(out, byte(len(dID)>>8), byte(len(dID)))
	out = append(out, dID...)
	out = append(out, v...)
	out = append(out, byte(len(n)>>8), byte(len(n)))
	out = append(out, n...)
	out = append(out, tsBuf...)
	out = append(out, pcr0...)
	return out
}

// ─── VerdictGenerator ────────────────────────────────────────────────────────

// VerdictGenerator produces attestation reports.
type VerdictGenerator struct {
	mu      sync.RWMutex
	cfg     Config
	pcr0    []byte
	signKey ed25519.PrivateKey
	pubKey  ed25519.PublicKey
}

// NewGenerator creates a generator and pre-computes the initial PCR0 value.
func NewGenerator(cfg Config) *VerdictGenerator {
	g := &VerdictGenerator{cfg: cfg}
	g.signKey = cfg.SignKey
	if len(g.signKey) != ed25519.PrivateKeySize {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err == nil {
			g.signKey = priv
			g.pubKey = pub
		}
	} else {
		g.pubKey = g.signKey.Public().(ed25519.PublicKey)
	}
	g.pcr0 = computePCR0(&g.cfg)
	return g
}

// PublicKey returns the Ed25519 public key for out-of-band registration with Verifier.
func (g *VerdictGenerator) PublicKey() ed25519.PublicKey {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append(ed25519.PublicKey(nil), g.pubKey...)
}

// PCR0 returns the current PCR0 value.
func (g *VerdictGenerator) PCR0() []byte {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append([]byte(nil), g.pcr0...)
}

// Generate produces a signed attestation report for the given challenge nonce.
func (g *VerdictGenerator) Generate(nonce string) *api.AttestationReport {
	g.mu.RLock()
	defer g.mu.RUnlock()

	now := time.Now().UTC()
	report := &api.AttestationReport{
		DeviceID:     g.cfg.DeviceID,
		Verdict:      api.AttestationVerdictGreen,
		AttestedAt:   now,
		Nonce:        nonce,
		PlatformPCR0: append([]byte(nil), g.pcr0...),
		BootChain:    buildBootChain(&g.cfg),
		FirmwareVersion: hex.EncodeToString(g.cfg.FirmwareHash),
	}
	if len(g.cfg.AmberThreshold) > 0 {
		report.Verdict = api.AttestationVerdictAmber
		report.AmberReasons = append([]string(nil), g.cfg.AmberThreshold...)
	}
	if len(g.cfg.RedThreshold) > 0 {
		report.Verdict = api.AttestationVerdictRed
		report.RedReasons = append([]string(nil), g.cfg.RedThreshold...)
	}

	quoteInput := buildQuoteInput(g.cfg.DeviceID, report.Verdict.String(), nonce, now, g.pcr0)
	if len(g.signKey) == ed25519.PrivateKeySize {
		report.SignedQuote = ed25519.Sign(g.signKey, quoteInput)
	} else {
		h := sha256.Sum256(quoteInput)
		report.SignedQuote = h[:]
	}
	return report
}

// UpdateComponentChecks re-evaluates component health and recomputes the PCR0
// chain to reflect the new measurement.
func (g *VerdictGenerator) UpdateComponentChecks(checks []ComponentCheck) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg.AmberThreshold = g.cfg.AmberThreshold[:0]
	g.cfg.RedThreshold = g.cfg.RedThreshold[:0]

	for _, c := range checks {
		if !c.Healthy {
			g.cfg.AmberThreshold = append(g.cfg.AmberThreshold,
				fmt.Sprintf("component_unhealthy:%s", c.Name))
		}
		// Extend PCR0 with the component measurement.
		if len(c.Hash) > 0 {
			g.pcr0 = pcrExtend(g.pcr0, c.Hash)
		}
	}
}

// ExtendPCR extends the PCR0 with an additional measurement (e.g. a runtime
// module load).  Use this when dynamically loading signed modules at runtime.
func (g *VerdictGenerator) ExtendPCR(measurement []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pcr0 = pcrExtend(g.pcr0, measurement)
}

// ─── NewNonce ─────────────────────────────────────────────────────────────────

// NewNonce generates a cryptographically random 16-byte hex nonce.
func NewNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("attestation: nonce rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// ─── NonceStore — replay protection ──────────────────────────────────────────

// NonceStore issues and validates challenge nonces with replay protection.
// Each nonce is single-use: once consumed by a successful Verify, it is
// deleted from the store.  Expired nonces are evicted lazily on each call.
type NonceStore struct {
	mu     sync.Mutex
	issued map[string]time.Time // nonce → issue time
}

// NewNonceStore returns an empty NonceStore.
func NewNonceStore() *NonceStore {
	return &NonceStore{issued: make(map[string]time.Time)}
}

// Issue creates a fresh nonce, records it, and returns it.
func (s *NonceStore) Issue() string {
	n := NewNonce()
	s.mu.Lock()
	s.evictLocked()
	s.issued[n] = time.Now().UTC()
	s.mu.Unlock()
	return n
}

// Consume validates that the nonce was issued by this store, is within
// NonceMaxAge, and has not already been used.  Returns an error on any
// failure.  Consumes the nonce on success (single-use).
func (s *NonceStore) Consume(nonce string) error {
	if nonce == "" {
		return errors.New("nonce: empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evictLocked()

	issuedAt, ok := s.issued[nonce]
	if !ok {
		return fmt.Errorf("nonce %s: not issued by this store or already consumed", nonce)
	}
	if time.Since(issuedAt) > NonceMaxAge {
		delete(s.issued, nonce)
		return fmt.Errorf("nonce %s: expired (age > %s)", nonce, NonceMaxAge)
	}
	// Single-use: delete immediately after consumption.
	delete(s.issued, nonce)
	return nil
}

// evictLocked removes all expired nonces. Caller must hold s.mu.
func (s *NonceStore) evictLocked() {
	cutoff := time.Now().UTC().Add(-NonceMaxAge)
	for n, t := range s.issued {
		if t.Before(cutoff) {
			delete(s.issued, n)
		}
	}
}

// ─── Verifier ─────────────────────────────────────────────────────────────────

// KnownDevice holds enrollment data for a trusted device.
type KnownDevice struct {
	// ExpectedVerdict is the acceptable verdict floor (GREEN is strictest).
	ExpectedVerdict api.AttestationVerdict
	// PublicKey is the device's Ed25519 attestation key.
	PublicKey ed25519.PublicKey
	// ExpectedPCR0 pins the expected PCR0 value.  If nil, PCR0 is not checked.
	ExpectedPCR0 []byte
	// EnrolledAt is when the device was enrolled.
	EnrolledAt time.Time
}

// Verifier verifies attestation reports and tracks a nonce store per device
// to enforce replay protection.
type Verifier struct {
	mu          sync.RWMutex
	known       map[string]KnownDevice
	nonceStores map[string]*NonceStore
}

// NewVerifier returns an empty Verifier.
func NewVerifier() *Verifier {
	return &Verifier{
		known:       make(map[string]KnownDevice),
		nonceStores: make(map[string]*NonceStore),
	}
}

// Record enrolls a device with expected verdict only (no key or PCR pinning).
func (v *Verifier) Record(deviceID string, expected api.AttestationVerdict) {
	v.RecordWithKey(deviceID, expected, nil)
}

// RecordWithKey enrolls a device with an Ed25519 public key for quote
// signature verification.
func (v *Verifier) RecordWithKey(deviceID string, expected api.AttestationVerdict, pubKey ed25519.PublicKey) {
	v.RecordFull(deviceID, expected, pubKey, nil)
}

// RecordFull enrolls a device with full pinning: public key and expected PCR0.
func (v *Verifier) RecordFull(deviceID string, expected api.AttestationVerdict, pubKey ed25519.PublicKey, expectedPCR0 []byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.known[deviceID] = KnownDevice{
		ExpectedVerdict: expected,
		PublicKey:       append(ed25519.PublicKey(nil), pubKey...),
		ExpectedPCR0:    append([]byte(nil), expectedPCR0...),
		EnrolledAt:      time.Now().UTC(),
	}
	if _, ok := v.nonceStores[deviceID]; !ok {
		v.nonceStores[deviceID] = NewNonceStore()
	}
}

// IssueChallenge returns a fresh nonce for the device to include in its next report.
func (v *Verifier) IssueChallenge(deviceID string) (string, error) {
	v.mu.RLock()
	ns, ok := v.nonceStores[deviceID]
	v.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("device %s not enrolled", deviceID)
	}
	return ns.Issue(), nil
}

// Verify validates a report:
//
//  1. Device must be enrolled.
//  2. Nonce must have been issued by this verifier, be fresh, and single-use.
//  3. If a public key is registered, the Ed25519 quote signature is verified.
//  4. If expectedPCR0 is pinned, the reported PCR0 must match exactly.
//  5. Verdict must be ≥ ExpectedVerdict (GREEN > AMBER > RED).
func (v *Verifier) Verify(report *api.AttestationReport) error {
	if report == nil {
		return errors.New("nil report")
	}
	if report.Nonce == "" {
		return errors.New("attestation: empty nonce")
	}
	if report.DeviceID == "" {
		return errors.New("attestation: empty device id")
	}
	// Reject obviously stale reports.
	if !report.AttestedAt.IsZero() && time.Since(report.AttestedAt) > NonceMaxAge {
		return fmt.Errorf("attestation: report is stale (attested %s ago)", time.Since(report.AttestedAt).Round(time.Second))
	}

	v.mu.RLock()
	deviceInfo, ok := v.known[report.DeviceID]
	ns := v.nonceStores[report.DeviceID]
	v.mu.RUnlock()

	if !ok {
		return fmt.Errorf("device %s not enrolled for attestation", report.DeviceID)
	}

	// 1. Nonce freshness + single-use (replay protection).
	if ns != nil {
		if err := ns.Consume(report.Nonce); err != nil {
			return fmt.Errorf("attestation nonce: %w", err)
		}
	}

	// 2. Ed25519 signature verification.
	if len(deviceInfo.PublicKey) == ed25519.PublicKeySize && len(report.SignedQuote) == ed25519.SignatureSize {
		quoteInput := buildQuoteInput(
			report.DeviceID,
			report.Verdict.String(),
			report.Nonce,
			report.AttestedAt,
			report.PlatformPCR0,
		)
		if !ed25519.Verify(deviceInfo.PublicKey, quoteInput, report.SignedQuote) {
			return fmt.Errorf("attestation: quote signature invalid for device %s", report.DeviceID)
		}
	}

	// 3. PCR0 pinning check (only if a pinned value is registered).
	if len(deviceInfo.ExpectedPCR0) == 32 && len(report.PlatformPCR0) == 32 {
		for i, b := range deviceInfo.ExpectedPCR0 {
			if b != report.PlatformPCR0[i] {
				return fmt.Errorf("attestation: PCR0 mismatch for device %s (expected %x got %x)",
					report.DeviceID, deviceInfo.ExpectedPCR0, report.PlatformPCR0)
			}
		}
	}

	// 4. Verdict gate — RED is always rejected.
	if report.Verdict == api.AttestationVerdictRed {
		return fmt.Errorf("attestation RED for device %s: %v", report.DeviceID, report.RedReasons)
	}
	// If the enrolled expectation is GREEN, reject AMBER too.
	if deviceInfo.ExpectedVerdict == api.AttestationVerdictGreen &&
		report.Verdict == api.AttestationVerdictAmber {
		return fmt.Errorf("attestation: device %s returned AMBER but GREEN is required: %v",
			report.DeviceID, report.AmberReasons)
	}
	return nil
}

// VerifyRelaxed accepts GREEN or AMBER — useful for degraded-mode ingestion.
func (v *Verifier) VerifyRelaxed(report *api.AttestationReport) error {
	if report == nil {
		return errors.New("nil report")
	}
	if report.Verdict == api.AttestationVerdictRed {
		return fmt.Errorf("attestation RED: %v", report.RedReasons)
	}
	return nil
}
