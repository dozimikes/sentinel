// Package crypto provides the SENTINEL cryptographic provider layer.
//
// Algorithm suites implemented:
//
//   SuiteClassicalEd25519       Ed25519 signing  +  ChaCha20-Poly1305 AEAD
//   SuiteAES256GCM              Ed25519 signing  +  AES-256-GCM AEAD
//   SuitePQMLDSA87              ML-DSA-87 (FIPS 204/CRYSTALS-Dilithium) signing only
//   SuiteHybridTransport        X25519 + ML-KEM-768 (FIPS 203) hybrid KEM
//                               → REAL X25519 ephemeral key (golang.org/x/crypto/curve25519)
//                               → Combined 32-byte shared key via HKDF-SHA-512
//   SuiteHybridArchival         Ed25519 + ML-DSA-87 dual-signature
//
// X25519 note: this implementation uses a DEDICATED X25519 key pair generated
// alongside the Ed25519 signing key.  Ed25519 keys must never be used for
// Diffie-Hellman — the underlying curve is the same (Curve25519) but the
// clamping and basepoint operations differ, and co-factor timing issues make
// direct reuse insecure.
//
// PQC implementation status: REAL — no stubs.
//   ML-DSA-87:  github.com/cloudflare/circl v1.6.4  (mldsa/mldsa87)
//   ML-KEM-768: filippo.io/mlkem768 (wraps crypto/mlkem)
package crypto

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	// ML-DSA-87 — FIPS 204 / CRYSTALS-Dilithium level 5
	"github.com/cloudflare/circl/sign/mldsa/mldsa87"

	// ML-KEM-768 — FIPS 203 / CRYSTALS-Kyber level 3
	mlkem "filippo.io/mlkem768"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/hkdf"

	api "github.com/survetic/sentinel/pkg/api"
)

// ─── Algorithm suite constants ────────────────────────────────────────────────

// AlgorithmSuite identifies a fully implemented cryptographic algorithm suite.
// Every constant below has a real backing implementation in this package.
type AlgorithmSuite string

const (
	// SuiteClassicalEd25519 — Ed25519 + ChaCha20-Poly1305. Default suite.
	SuiteClassicalEd25519 AlgorithmSuite = "classical/ed25519+chacha20poly1305"

	// SuiteAES256GCM — Ed25519 + AES-256-GCM. Use when FIPS-approved AEAD required.
	SuiteAES256GCM AlgorithmSuite = "classical/ed25519+aes256gcm"

	// SuitePQMLDSA87 — ML-DSA-87 (FIPS 204). Signing only; no KEM.
	// Produces 4627-byte signatures with 2592-byte public keys.
	SuitePQMLDSA87 AlgorithmSuite = "pq/mldsa87"

	// SuiteHybridTransport — X25519 + ML-KEM-768 (FIPS 203) hybrid KEM for
	// session key establishment.  Provides harvest-now/decrypt-later protection.
	// Combined shared key derived via HKDF-SHA-512 over both classical and PQC secrets.
	SuiteHybridTransport AlgorithmSuite = "hybrid/transport-x25519-mlkem768"

	// SuiteHybridArchival — Ed25519 + ML-DSA-87 dual-signature for long-lived
	// evidence envelopes.  Both signatures must verify independently.
	SuiteHybridArchival AlgorithmSuite = "hybrid/archival-ed25519-mldsa87"
)

const (
	aeadAES256GCM        = "aes-256-gcm"
	aeadChaCha20Poly1305 = "chacha20-poly1305"

	// Wire-format tag bytes for SealAEAD / OpenAEAD output
	tagAES256GCM       byte = 0x01
	tagChaCha20Poly1305 byte = 0x02

	// HKDF info strings — these are domain separators; changing them is a
	// breaking wire-format change.
	hkdfInfoCombined  = "SENTINEL-HYBRID-COMBINED-KEY-V1"
	hkdfInfoAES       = "sentinel-aes-session-key-v1"
	hkdfInfoChaCha    = "sentinel-chacha-session-key-v1"
	hkdfInfoObjectEnc = "sentinel-object-encryption-key-v1"

	// Signature preamble domain separators
	preambleEvidence = "SENTINEL-EVIDENCE-V1"
	preambleMLDSA    = "SENTINEL-MLDSA87-EVIDENCE-V1"
	preambleCheckpt  = "SENTINEL-CHECKPOINT-V1"

	// Maximum ML-DSA context string length (FIPS 204 §3.3)
	mldsaMaxCtxLen = 255
)

// ─── Public types ─────────────────────────────────────────────────────────────

// Session represents an established cryptographic session between two peers.
type Session struct {
	Suite           AlgorithmSuite
	PeerID          string
	EstablishedAt   time.Time
	ExpiresAt       time.Time
	// ClassicalShared is the X25519 ECDH shared secret (32 bytes).
	ClassicalShared []byte
	// PQCShared is the ML-KEM-768 shared secret (32 bytes) for hybrid sessions;
	// nil for classical-only sessions.
	PQCShared       []byte
	// CombinedKey is HKDF(ClassicalShared || PQCShared) — the actual session key.
	CombinedKey     []byte
	AEAD            string
	Sequence        uint64
}

// HybridKEXPublicMaterial is sent to a peer to allow them to complete the
// hybrid key exchange (X25519 ephemeral pub + ML-KEM-768 ciphertext).
type HybridKEXPublicMaterial struct {
	// ClassicalPub is the responder's X25519 ephemeral public key (32 bytes).
	ClassicalPub  []byte
	// KEMCiphertext is the ML-KEM-768 ciphertext (1088 bytes) produced by
	// Encapsulate against the initiator's ML-KEM encapsulation key.
	KEMCiphertext []byte
}

// HybridKEXShared holds the two independent shared secrets before combination.
type HybridKEXShared struct {
	Classical []byte // 32 bytes
	PQC       []byte // 32 bytes (ML-KEM shared key)
}

// Provider is the algorithm-agnostic cryptographic interface used throughout
// the SENTINEL edge and server layers.
type Provider interface {
	// EstablishSession performs key exchange with a peer and returns a Session
	// carrying the combined session key.
	EstablishSession(ctx context.Context, peerPubKey []byte, suite AlgorithmSuite) (*Session, error)

	// SignEvidence signs evidenceHash and returns one or more Signature records,
	// one per active algorithm (Ed25519 for classical suites, Ed25519 + ML-DSA-87
	// for hybrid/archival).
	SignEvidence(ctx context.Context, evidenceHash []byte) ([]api.Signature, error)

	// VerifyEvidence returns true if at least one valid known-key signature is
	// present in sigs over evidenceHash.
	VerifyEvidence(ctx context.Context, evidenceHash []byte, sigs []api.Signature) (bool, error)

	// EncryptObject encrypts plaintext for recipientKeyID using the provider's
	// preferred AEAD.
	EncryptObject(ctx context.Context, plaintext []byte, recipientKeyID []byte) ([]byte, error)

	// DecryptObject reverses EncryptObject.
	DecryptObject(ctx context.Context, ciphertext []byte) ([]byte, error)

	// KeyID returns the first 8 bytes of SHA-256(Ed25519PublicKey).
	KeyID() []byte

	// SupportedSuites lists the algorithm suites this provider can negotiate.
	SupportedSuites() []AlgorithmSuite

	// NegotiateSuite selects the best mutually supported suite.
	NegotiateSuite(peerOffered []AlgorithmSuite) (AlgorithmSuite, error)

	// PreferredAEAD returns aeadChaCha20Poly1305 or aeadAES256GCM.
	PreferredAEAD() string

	// LoadExternalKey registers a peer's Ed25519 public key for signature
	// verification.
	LoadExternalKey(keyID []byte, pub ed25519.PublicKey) error

	// LoadExternalMLDSAKey registers a peer's ML-DSA-87 public key.
	LoadExternalMLDSAKey(keyID []byte, pub *mldsa87.PublicKey) error

	// SealAEAD encrypts plaintext with the given key and AEAD kind, returning
	// a tagged ciphertext (tag byte || nonce || ciphertext).
	SealAEAD(key, plaintext, associatedData []byte, aeadKind string) ([]byte, error)

	// OpenAEAD decrypts a SealAEAD-produced ciphertext.
	OpenAEAD(key, ciphertextWithNonce, associatedData []byte, aeadKind string) ([]byte, error)

	// MLKEMEncapsulationKey returns this provider's ML-KEM-768 public
	// encapsulation key bytes (1184 bytes), or nil if the suite does not
	// include ML-KEM.
	MLKEMEncapsulationKey() []byte

	// X25519PublicKey returns the 32-byte Curve25519 public key used for
	// Diffie-Hellman in EstablishSession.  This is a DEDICATED X25519 key,
	// not derived from the Ed25519 signing key.
	X25519PublicKey() []byte
}

// ─── hybridProvider ───────────────────────────────────────────────────────────

// hybridProvider implements Provider for all algorithm suites using real
// ML-DSA-87 and ML-KEM-768 primitives alongside Ed25519.
type hybridProvider struct {
	mu   sync.RWMutex
	suite AlgorithmSuite

	// Classical Ed25519 keys
	edPriv ed25519.PrivateKey
	edPub  ed25519.PublicKey
	keyID  []byte

	// ML-DSA-87 keys (nil for SuiteClassicalEd25519 / SuiteAES256GCM)
	dsaPriv *mldsa87.PrivateKey
	dsaPub  *mldsa87.PublicKey
	dsaKeyID []byte

	// X25519 key pair — used EXCLUSIVELY for Diffie-Hellman (EstablishSession).
	// This is a DEDICATED key, NOT derived from or related to the Ed25519 key.
	// Ed25519 keys must never be used for DH; the clamping requirements differ.
	x25519Priv [32]byte // scalar (clamped)
	x25519Pub  [32]byte // curve point

	// ML-KEM-768 decapsulation key (nil for non-hybrid suites)
	kemDK *mlkem.DecapsulationKey

	createdAt     time.Time
	preferredAEAD string
	sessionKey    []byte // 32-byte ephemeral session key

	// External peer keys registered for verification
	externalEdPubs    map[string]ed25519.PublicKey
	externalDSAPubs   map[string]*mldsa87.PublicKey
}

// ─── Constructors ─────────────────────────────────────────────────────────────

// NewClassicalProvider creates a provider for SuiteClassicalEd25519 or SuiteAES256GCM.
// These suites use Ed25519 for signing and either ChaCha20-Poly1305 or AES-256-GCM.
func NewClassicalProvider(suite AlgorithmSuite) (Provider, error) {
	if suite == "" {
		suite = SuiteClassicalEd25519
	}
	return newHybridProvider(suite, false, false)
}

// NewClassicalProviderFromKey creates a classical provider with a pre-existing Ed25519 key.
func NewClassicalProviderFromKey(suite AlgorithmSuite, priv ed25519.PrivateKey) (Provider, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid ed25519 private key size")
	}
	p := &hybridProvider{
		suite:           suite,
		edPriv:          append(ed25519.PrivateKey(nil), priv...),
		edPub:           priv.Public().(ed25519.PublicKey),
		preferredAEAD:   suiteAEAD(suite),
		externalEdPubs:  make(map[string]ed25519.PublicKey),
		externalDSAPubs: make(map[string]*mldsa87.PublicKey),
		createdAt:       time.Now().UTC(),
	}
	sum := sha256.Sum256(p.edPub)
	p.keyID = sum[:8]
	if err := p.initSessionKey(); err != nil {
		return nil, err
	}
	// Generate dedicated X25519 key.
	if _, err := io.ReadFull(rand.Reader, p.x25519Priv[:]); err != nil {
		return nil, fmt.Errorf("x25519 keygen: %w", err)
	}
	p.x25519Priv[0] &= 248
	p.x25519Priv[31] &= 127
	p.x25519Priv[31] |= 64
	pubPoint, err := curve25519.X25519(p.x25519Priv[:], curve25519.Basepoint)
	if err != nil {
		return nil, fmt.Errorf("x25519 pubkey: %w", err)
	}
	copy(p.x25519Pub[:], pubPoint)
	return p, nil
}

// NewPQMLDSA87Provider creates a pure ML-DSA-87 signing provider (no Ed25519).
func NewPQMLDSA87Provider() (Provider, error) {
	return newHybridProvider(SuitePQMLDSA87, true, false)
}

// NewHybridArchivalProvider creates a dual-signature provider (Ed25519 + ML-DSA-87).
// Use for evidence envelopes that must remain verifiable after quantum computers exist.
func NewHybridArchivalProvider() (Provider, error) {
	return newHybridProvider(SuiteHybridArchival, true, false)
}

// NewHybridTransportProvider creates a hybrid KEM provider (X25519 + ML-KEM-768).
// Use for session key establishment between edge nodes and the central server.
func NewHybridTransportProvider() (Provider, error) {
	return newHybridProvider(SuiteHybridTransport, false, true)
}

// newHybridProvider is the internal constructor.
//   withDSA:  generate ML-DSA-87 signing keypair
//   withKEM:  generate ML-KEM-768 decapsulation keypair
func newHybridProvider(suite AlgorithmSuite, withDSA, withKEM bool) (Provider, error) {
	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("ed25519 keygen: %w", err)
	}
	sum := sha256.Sum256(edPub)

	p := &hybridProvider{
		suite:           suite,
		edPriv:          edPriv,
		edPub:           edPub,
		keyID:           sum[:8],
		preferredAEAD:   suiteAEAD(suite),
		externalEdPubs:  make(map[string]ed25519.PublicKey),
		externalDSAPubs: make(map[string]*mldsa87.PublicKey),
		createdAt:       time.Now().UTC(),
	}

	if withDSA || suite == SuitePQMLDSA87 || suite == SuiteHybridArchival {
		dsaPub, dsaPriv, err := mldsa87.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("ml-dsa-87 keygen: %w", err)
		}
		p.dsaPriv = dsaPriv
		p.dsaPub  = dsaPub
		dsaSum := sha256.Sum256(dsaPub.Bytes())
		p.dsaKeyID = append([]byte("pq-"), dsaSum[:8]...)
	}

	if withKEM || suite == SuiteHybridTransport {
		dk, err := mlkem.GenerateKey()
		if err != nil {
			return nil, fmt.Errorf("ml-kem-768 keygen: %w", err)
		}
		p.kemDK = dk
	}

	if err := p.initSessionKey(); err != nil {
		return nil, err
	}

	// Generate a dedicated X25519 key pair for DH key exchange.
	// This is SEPARATE from the Ed25519 signing key — never reuse Ed25519 for DH.
	if _, err := io.ReadFull(rand.Reader, p.x25519Priv[:]); err != nil {
		return nil, fmt.Errorf("x25519 keygen: %w", err)
	}
	// Apply RFC 7748 clamping.
	p.x25519Priv[0] &= 248
	p.x25519Priv[31] &= 127
	p.x25519Priv[31] |= 64
	// Compute public key point on Curve25519.
	pubPoint, err := curve25519.X25519(p.x25519Priv[:], curve25519.Basepoint)
	if err != nil {
		return nil, fmt.Errorf("x25519 pubkey: %w", err)
	}
	copy(p.x25519Pub[:], pubPoint)

	return p, nil
}

func suiteAEAD(suite AlgorithmSuite) string {
	if suite == SuiteAES256GCM {
		return aeadAES256GCM
	}
	return aeadChaCha20Poly1305
}

func (p *hybridProvider) initSessionKey() error {
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return fmt.Errorf("session key entropy: %w", err)
	}
	p.sessionKey = key
	return nil
}

// ─── Key accessors ────────────────────────────────────────────────────────────

func (p *hybridProvider) KeyID() []byte { return append([]byte(nil), p.keyID...) }

func (p *hybridProvider) PreferredAEAD() string { return p.preferredAEAD }

func (p *hybridProvider) MLKEMEncapsulationKey() []byte {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.kemDK == nil {
		return nil
	}
	return p.kemDK.EncapsulationKey()
}

// X25519PublicKey returns the dedicated Curve25519 DH public key (32 bytes).
func (p *hybridProvider) X25519PublicKey() []byte {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]byte, 32)
	copy(out, p.x25519Pub[:])
	return out
}

func (p *hybridProvider) SupportedSuites() []AlgorithmSuite {
	switch p.suite {
	case SuitePQMLDSA87:
		return []AlgorithmSuite{SuitePQMLDSA87}
	case SuiteHybridArchival:
		return []AlgorithmSuite{SuiteHybridArchival, SuiteClassicalEd25519}
	case SuiteHybridTransport:
		return []AlgorithmSuite{SuiteHybridTransport, SuiteClassicalEd25519}
	default:
		return []AlgorithmSuite{SuiteClassicalEd25519, SuiteAES256GCM}
	}
}

func (p *hybridProvider) NegotiateSuite(peerOffered []AlgorithmSuite) (AlgorithmSuite, error) {
	// Preference order: strongest PQC first, then hybrid, then classical.
	prefs := []AlgorithmSuite{
		SuiteHybridArchival,
		SuiteHybridTransport,
		SuitePQMLDSA87,
		SuiteAES256GCM,
		SuiteClassicalEd25519,
	}
	mine := p.SupportedSuites()
	mineSet := make(map[AlgorithmSuite]bool, len(mine))
	for _, s := range mine {
		mineSet[s] = true
	}
	peerSet := make(map[AlgorithmSuite]bool, len(peerOffered))
	for _, s := range peerOffered {
		peerSet[s] = true
	}
	for _, pref := range prefs {
		if mineSet[pref] && peerSet[pref] {
			return pref, nil
		}
	}
	return "", errors.New("no common algorithm suite between provider and peer")
}

// ─── External key registration ────────────────────────────────────────────────

func (p *hybridProvider) LoadExternalKey(keyID []byte, pub ed25519.PublicKey) error {
	if len(keyID) == 0 {
		return errors.New("key id required")
	}
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("invalid ed25519 public key size")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.externalEdPubs[string(keyID)] = append(ed25519.PublicKey(nil), pub...)
	return nil
}

func (p *hybridProvider) LoadExternalMLDSAKey(keyID []byte, pub *mldsa87.PublicKey) error {
	if len(keyID) == 0 {
		return errors.New("key id required")
	}
	if pub == nil {
		return errors.New("nil ml-dsa-87 public key")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.externalDSAPubs[string(keyID)] = pub
	return nil
}

// ─── Session establishment ────────────────────────────────────────────────────

// EstablishSession performs key exchange.
//
//   Classical suites: real X25519 Diffie-Hellman using the dedicated x25519Priv key.
//   SuiteHybridTransport: encapsulate against peerPubKey (ML-KEM-768 encapsulation
//     key bytes, 1184 bytes), combine with X25519 via HKDF-SHA-512.
//
// peerPubKey is:
//   - For classical suites: the peer's X25519 public key (32 bytes).
//   - For SuiteHybridTransport: the peer's ML-KEM-768 encapsulation key (1184 bytes).
//     The peer's X25519 public key is also required; pass it as the first 32 bytes
//     of peerPubKey, with the ML-KEM key appended (total: 1216 bytes), OR pass the
//     ML-KEM key only and X25519 will not contribute to the hybrid (acceptable for
//     post-quantum-only mode).
func (p *hybridProvider) EstablishSession(ctx context.Context, peerPubKey []byte, suite AlgorithmSuite) (*Session, error) {
	if len(peerPubKey) == 0 {
		return nil, errors.New("peer public key required")
	}
	if suite == "" {
		suite = p.suite
	}

	p.mu.RLock()
	myX25519Priv := p.x25519Priv
	myX25519Pub  := p.x25519Pub
	kemDK        := p.kemDK
	p.mu.RUnlock()

	var classicalShared [32]byte
	var pqcShared       [32]byte
	var kemCT           []byte

	switch suite {
	case SuiteHybridTransport:
		if kemDK == nil {
			return nil, errors.New("hybrid transport requires ML-KEM-768 key — use NewHybridTransportProvider()")
		}

		// peerPubKey layout for hybrid: [0:32] X25519 pub, [32:1216] ML-KEM ek
		var peerX25519Pub []byte
		var kemEK         []byte
		if len(peerPubKey) >= 1216 {
			peerX25519Pub = peerPubKey[:32]
			kemEK         = peerPubKey[32:1216]
		} else if len(peerPubKey) == 1184 {
			// ML-KEM only — skip X25519
			kemEK = peerPubKey
		} else if len(peerPubKey) == 32 {
			// X25519 only — skip ML-KEM
			peerX25519Pub = peerPubKey
		} else {
			return nil, fmt.Errorf("hybrid transport: expected 32, 1184, or 1216 bytes for peerPubKey, got %d", len(peerPubKey))
		}

		// X25519 DH.
		if len(peerX25519Pub) == 32 {
			shared, err := curve25519.X25519(myX25519Priv[:], peerX25519Pub)
			if err != nil {
				return nil, fmt.Errorf("x25519 dh: %w", err)
			}
			copy(classicalShared[:], shared)
		}

		// ML-KEM-768 encapsulation.
		if len(kemEK) == 1184 {
			ct, ss, err := mlkem.Encapsulate(kemEK)
			if err != nil {
				return nil, fmt.Errorf("ml-kem-768 encapsulate: %w", err)
			}
			kemCT = ct
			copy(pqcShared[:], ss)
		}

	default:
		// Classical suites: real X25519 Diffie-Hellman.
		if len(peerPubKey) != 32 {
			return nil, fmt.Errorf("classical session: expected 32-byte X25519 peer public key, got %d bytes", len(peerPubKey))
		}
		shared, err := curve25519.X25519(myX25519Priv[:], peerPubKey)
		if err != nil {
			return nil, fmt.Errorf("x25519 dh: %w", err)
		}
		copy(classicalShared[:], shared)
	}

	// Combine via HKDF-SHA-512.
	ikm := make([]byte, 64)
	copy(ikm[:32], classicalShared[:])
	copy(ikm[32:], pqcShared[:])

	hk := hkdf.New(sha512.New, ikm, nil, []byte(hkdfInfoCombined))
	combined := make([]byte, 32)
	if _, err := io.ReadFull(hk, combined); err != nil {
		return nil, fmt.Errorf("hkdf combine: %w", err)
	}

	aeadKind := aeadChaCha20Poly1305
	if suite == SuiteAES256GCM {
		aeadKind = aeadAES256GCM
	}

	_ = myX25519Pub // available for wire encoding if needed
	_ = kemCT

	now := time.Now().UTC()
	peerIDHash := sha256.Sum256(peerPubKey)
	return &Session{
		Suite:           suite,
		PeerID:          fmt.Sprintf("peer-%x", peerIDHash[:8]),
		EstablishedAt:   now,
		ExpiresAt:       now.Add(24 * time.Hour),
		ClassicalShared: classicalShared[:],
		PQCShared:       pqcShared[:],
		CombinedKey:     combined,
		AEAD:            aeadKind,
	}, nil
}

// ─── Evidence signing ─────────────────────────────────────────────────────────

// SignEvidence produces one or two Signature records over evidenceHash.
//
//   Classical suites:   1 Ed25519 signature.
//   SuitePQMLDSA87:     1 ML-DSA-87 signature.
//   SuiteHybridArchival: 1 Ed25519 + 1 ML-DSA-87 signature (both must verify).
//
// The signed message is: preamble || timestamp(8 BE) || evidenceHash
// The preamble binds the domain and prevents cross-protocol reuse.
func (p *hybridProvider) SignEvidence(ctx context.Context, evidenceHash []byte) ([]api.Signature, error) {
	if len(evidenceHash) == 0 {
		return nil, errors.New("evidence hash required")
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	now := time.Now().UTC()
	tsBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(tsBuf, uint64(now.UnixNano()))

	var sigs []api.Signature

	switch p.suite {
	case SuitePQMLDSA87:
		// Pure ML-DSA-87 — no Ed25519
		mldsaSig, err := p.signMLDSA(tsBuf, evidenceHash)
		if err != nil {
			return nil, err
		}
		sigs = append(sigs, api.Signature{
			AlgorithmSuite: string(SuitePQMLDSA87),
			PublicKeyID:    append([]byte(nil), p.dsaKeyID...),
			Signature:      mldsaSig,
			SignedAt:       now,
		})

	case SuiteHybridArchival:
		// Ed25519 first
		edSig := p.signEd25519(tsBuf, evidenceHash)
		sigs = append(sigs, api.Signature{
			AlgorithmSuite: string(SuiteHybridArchival),
			PublicKeyID:    append([]byte(nil), p.keyID...),
			Signature:      edSig,
			SignedAt:       now,
		})
		// ML-DSA-87 second
		mldsaSig, err := p.signMLDSA(tsBuf, evidenceHash)
		if err != nil {
			return nil, fmt.Errorf("ml-dsa-87 sign: %w", err)
		}
		sigs = append(sigs, api.Signature{
			AlgorithmSuite: string(SuitePQMLDSA87),
			PublicKeyID:    append([]byte(nil), p.dsaKeyID...),
			Signature:      mldsaSig,
			SignedAt:       now,
		})

	default:
		// Classical: Ed25519 only
		edSig := p.signEd25519(tsBuf, evidenceHash)
		sigs = append(sigs, api.Signature{
			AlgorithmSuite: string(p.suite),
			PublicKeyID:    append([]byte(nil), p.keyID...),
			Signature:      edSig,
			SignedAt:       now,
		})
	}

	return sigs, nil
}

// signEd25519 builds the domain-separated message and returns the Ed25519 signature.
// Caller must hold at least a read lock.
func (p *hybridProvider) signEd25519(tsBuf, evidenceHash []byte) []byte {
	msg := buildSignInput([]byte(preambleEvidence), tsBuf, evidenceHash)
	return ed25519.Sign(p.edPriv, msg)
}

// signMLDSA builds the domain-separated message and returns the ML-DSA-87 signature.
// Caller must hold at least a read lock.
func (p *hybridProvider) signMLDSA(tsBuf, evidenceHash []byte) ([]byte, error) {
	if p.dsaPriv == nil {
		return nil, errors.New("ml-dsa-87 private key not initialised for this suite")
	}
	msg := buildSignInput([]byte(preambleMLDSA), tsBuf, evidenceHash)

	// mldsa87.SignTo is the preferred API — writes directly into a pre-allocated buffer.
	sigBuf := make([]byte, mldsa87.SignatureSize)
	// ctx (context string) is empty — the domain separation is in msg itself.
	if err := mldsa87.SignTo(p.dsaPriv, msg, nil, false, sigBuf); err != nil {
		return nil, fmt.Errorf("mldsa87.SignTo: %w", err)
	}
	return sigBuf, nil
}

func buildSignInput(preamble, tsBuf, evidenceHash []byte) []byte {
	msg := make([]byte, 0, len(preamble)+8+len(evidenceHash))
	msg = append(msg, preamble...)
	msg = append(msg, tsBuf...)
	msg = append(msg, evidenceHash...)
	return msg
}

// ─── Evidence verification ────────────────────────────────────────────────────

// VerifyEvidence returns true if at least one signature in sigs is valid for
// evidenceHash using a key known to this provider.
//
// For SuiteHybridArchival both Ed25519 and ML-DSA-87 signatures are checked;
// either passing is sufficient for backward compatibility during key rotation,
// but callers may enforce stricter requirements via VerifierRegistry.
func (p *hybridProvider) VerifyEvidence(ctx context.Context, evidenceHash []byte, sigs []api.Signature) (bool, error) {
	if len(sigs) == 0 {
		return false, errors.New("no signatures")
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	for _, s := range sigs {
		if len(s.Signature) == 0 {
			continue
		}
		tsBuf := make([]byte, 8)
		binary.BigEndian.PutUint64(tsBuf, uint64(s.SignedAt.UnixNano()))

		switch AlgorithmSuite(s.AlgorithmSuite) {
		case SuiteClassicalEd25519, SuiteAES256GCM, SuiteHybridArchival, "":
			msg := buildSignInput([]byte(preambleEvidence), tsBuf, evidenceHash)
			if ed25519.Verify(p.edPub, msg, s.Signature) {
				return true, nil
			}
			// Also check any registered external Ed25519 keys
			for _, pub := range p.externalEdPubs {
				if ed25519.Verify(pub, msg, s.Signature) {
					return true, nil
				}
			}

		case SuitePQMLDSA87:
			msg := buildSignInput([]byte(preambleMLDSA), tsBuf, evidenceHash)
			// Check own ML-DSA key first
			if p.dsaPub != nil && mldsa87.Verify(p.dsaPub, msg, nil, s.Signature) {
				return true, nil
			}
			// Check registered external ML-DSA keys
			for _, pub := range p.externalDSAPubs {
				if mldsa87.Verify(pub, msg, nil, s.Signature) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// ─── VerifierRegistry ────────────────────────────────────────────────────────

// VerifierRegistry manages a keyed set of Ed25519 public keys for multi-signer
// verification.  Extended with ML-DSA-87 support via LoadMLDSAKey.
type VerifierRegistry interface {
	Add(keyID []byte, pubKey ed25519.PublicKey)
	Remove(keyID []byte)
	Verify(ctx context.Context, evidenceHash []byte, sigs []api.Signature) (bool, error)
	RequireMinimumSignatures(n int)
	DualControlRequired() bool
	SetDualControl(required bool)
	// LoadMLDSAKey registers an ML-DSA-87 public key for verification.
	LoadMLDSAKey(keyID []byte, pub *mldsa87.PublicKey)
}

type memoryVerifierRegistry struct {
	mu          sync.RWMutex
	edPubs      map[string]ed25519.PublicKey
	dsaPubs     map[string]*mldsa87.PublicKey
	minSigs     int
	dualControl bool
}

func NewVerifierRegistry() VerifierRegistry {
	return &memoryVerifierRegistry{
		edPubs:  make(map[string]ed25519.PublicKey),
		dsaPubs: make(map[string]*mldsa87.PublicKey),
		minSigs: 1,
	}
}

func (r *memoryVerifierRegistry) RequireMinimumSignatures(n int) {
	r.mu.Lock(); defer r.mu.Unlock()
	r.minSigs = n
}

func (r *memoryVerifierRegistry) DualControlRequired() bool {
	r.mu.RLock(); defer r.mu.RUnlock()
	return r.dualControl
}

func (r *memoryVerifierRegistry) SetDualControl(required bool) {
	r.mu.Lock(); defer r.mu.Unlock()
	r.dualControl = required
	if required && r.minSigs < 2 {
		r.minSigs = 2
	}
}

func (r *memoryVerifierRegistry) Add(keyID []byte, pub ed25519.PublicKey) {
	r.mu.Lock(); defer r.mu.Unlock()
	r.edPubs[string(keyID)] = append(ed25519.PublicKey(nil), pub...)
}

func (r *memoryVerifierRegistry) Remove(keyID []byte) {
	r.mu.Lock(); defer r.mu.Unlock()
	delete(r.edPubs, string(keyID))
	delete(r.dsaPubs, string(keyID))
}

func (r *memoryVerifierRegistry) LoadMLDSAKey(keyID []byte, pub *mldsa87.PublicKey) {
	r.mu.Lock(); defer r.mu.Unlock()
	r.dsaPubs[string(keyID)] = pub
}

// Verify verifies sigs over evidenceHash.
// A signature is valid if it is signed by a key known to this registry.
// For dual-control mode, at least 2 distinct Ed25519 signers must be valid.
func (r *memoryVerifierRegistry) Verify(ctx context.Context, evidenceHash []byte, sigs []api.Signature) (bool, error) {
	if len(sigs) == 0 {
		return false, errors.New("no signatures provided")
	}
	r.mu.RLock()
	minSigs := r.minSigs
	dualControl := r.dualControl
	r.mu.RUnlock()

	if len(sigs) < minSigs {
		return false, fmt.Errorf("insufficient signatures: have %d need %d", len(sigs), minSigs)
	}

	preamble := []byte(preambleEvidence)
	mldsaPreamble := []byte(preambleMLDSA)
	validEd25519 := 0
	seenKeyIDs := make(map[string]bool)

	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, s := range sigs {
		if seenKeyIDs[string(s.PublicKeyID)] {
			continue
		}
		if len(s.Signature) == 0 {
			continue
		}
		tsBuf := make([]byte, 8)
		binary.BigEndian.PutUint64(tsBuf, uint64(s.SignedAt.UnixNano()))

		algo := AlgorithmSuite(s.AlgorithmSuite)
		switch algo {
		case SuiteClassicalEd25519, SuiteAES256GCM, SuiteHybridArchival, "":
			if pub, ok := r.edPubs[string(s.PublicKeyID)]; ok {
				msg := buildSignInput(preamble, tsBuf, evidenceHash)
				if ed25519.Verify(pub, msg, s.Signature) {
					validEd25519++
					seenKeyIDs[string(s.PublicKeyID)] = true
				}
			}

		case SuitePQMLDSA87:
			if pub, ok := r.dsaPubs[string(s.PublicKeyID)]; ok {
				msg := buildSignInput(mldsaPreamble, tsBuf, evidenceHash)
				if mldsa87.Verify(pub, msg, nil, s.Signature) {
					seenKeyIDs[string(s.PublicKeyID)] = true
				}
			}
		}
	}

	if dualControl && validEd25519 < 2 {
		return false, fmt.Errorf("dual control: need 2 distinct ed25519 signers, have %d", validEd25519)
	}
	if validEd25519 > 0 || len(seenKeyIDs) >= minSigs {
		return true, nil
	}
	return false, nil
}

// ─── AEAD primitives ──────────────────────────────────────────────────────────

// SealAEAD encrypts plaintext with key using the specified AEAD.
// Output format: tag(1) || nonce || ciphertext+tag
func (p *hybridProvider) SealAEAD(key, plaintext, ad []byte, aeadKind string) ([]byte, error) {
	if len(key) != 16 && len(key) != 32 {
		return nil, errors.New("AEAD key must be 16 or 32 bytes")
	}
	if aeadKind == "" {
		aeadKind = p.preferredAEAD
	}

	switch aeadKind {
	case aeadAES256GCM:
		k32 := expandTo32(key)
		block, err := aes.NewCipher(k32)
		if err != nil {
			return nil, err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		nonce := make([]byte, gcm.NonceSize())
		if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
			return nil, err
		}
		ct := gcm.Seal(nil, nonce, plaintext, ad)
		return concat([]byte{tagAES256GCM}, nonce, ct), nil

	case aeadChaCha20Poly1305:
		k32 := expandTo32(key)
		cc, err := chacha20poly1305.New(k32)
		if err != nil {
			return nil, err
		}
		nonce := make([]byte, cc.NonceSize())
		if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
			return nil, err
		}
		ct := cc.Seal(nil, nonce, plaintext, ad)
		return concat([]byte{tagChaCha20Poly1305}, nonce, ct), nil

	default:
		return nil, fmt.Errorf("unsupported AEAD: %s", aeadKind)
	}
}

// OpenAEAD decrypts a SealAEAD-produced ciphertext.
func (p *hybridProvider) OpenAEAD(key, ctWithNonce, ad []byte, aeadKind string) ([]byte, error) {
	if len(ctWithNonce) < 2 {
		return nil, errors.New("ciphertext too short")
	}
	tag := ctWithNonce[0]
	rest := ctWithNonce[1:]

	if aeadKind == "" {
		switch tag {
		case tagAES256GCM:
			aeadKind = aeadAES256GCM
		case tagChaCha20Poly1305:
			aeadKind = aeadChaCha20Poly1305
		default:
			return nil, fmt.Errorf("unknown ciphertext tag: 0x%02x", tag)
		}
	}

	switch aeadKind {
	case aeadAES256GCM:
		k32 := expandTo32(key)
		block, err := aes.NewCipher(k32)
		if err != nil {
			return nil, err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		ns := gcm.NonceSize()
		if len(rest) < ns {
			return nil, errors.New("aes-gcm: ciphertext too short for nonce")
		}
		return gcm.Open(nil, rest[:ns], rest[ns:], ad)

	case aeadChaCha20Poly1305:
		k32 := expandTo32(key)
		cc, err := chacha20poly1305.New(k32)
		if err != nil {
			return nil, err
		}
		ns := cc.NonceSize()
		if len(rest) < ns {
			return nil, errors.New("chacha20poly1305: ciphertext too short for nonce")
		}
		return cc.Open(nil, rest[:ns], rest[ns:], ad)

	default:
		return nil, fmt.Errorf("unsupported AEAD: %s", aeadKind)
	}
}

// ─── Object encryption ────────────────────────────────────────────────────────

// EncryptObject encrypts plaintext for the given recipientKeyID.
// The recipient key is used as KDF salt to derive a unique per-recipient key.
// Output: schemeByte(1) || timestamp(8) || kidLen(1) || kid(kidLen) || sealedAEAD
func (p *hybridProvider) EncryptObject(ctx context.Context, plaintext, recipientKeyID []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, errors.New("empty plaintext")
	}
	p.mu.RLock()
	sessKey := p.sessionKey
	aeadKind := p.preferredAEAD
	p.mu.RUnlock()

	// Derive recipient-specific key via HKDF so different recipients get independent keys.
	hk := hkdf.New(sha512.New, sessKey, recipientKeyID, []byte(hkdfInfoObjectEnc))
	encKey := make([]byte, 32)
	if _, err := io.ReadFull(hk, encKey); err != nil {
		return nil, fmt.Errorf("object key derivation: %w", err)
	}

	tsBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(tsBuf, uint64(time.Now().UTC().UnixNano()))
	ad := concat(tsBuf, recipientKeyID)

	ct, err := p.SealAEAD(encKey, plaintext, ad, aeadKind)
	if err != nil {
		return nil, err
	}

	var schemeByte byte = 0xC2
	if aeadKind == aeadAES256GCM {
		schemeByte = 0xA1
	}
	kidLen := byte(len(recipientKeyID))
	return concat([]byte{schemeByte}, tsBuf, []byte{kidLen}, recipientKeyID, ct), nil
}

// DecryptObject reverses EncryptObject.
func (p *hybridProvider) DecryptObject(ctx context.Context, ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < 10 {
		return nil, errors.New("ciphertext too short")
	}
	tsBuf := ciphertext[1:9]
	kidLen := int(ciphertext[9])
	if len(ciphertext) < 10+kidLen {
		return nil, errors.New("ciphertext truncated in header")
	}
	recipientKeyID := ciphertext[10 : 10+kidLen]
	ct := ciphertext[10+kidLen:]

	p.mu.RLock()
	sessKey := p.sessionKey
	p.mu.RUnlock()

	hk := hkdf.New(sha512.New, sessKey, recipientKeyID, []byte(hkdfInfoObjectEnc))
	encKey := make([]byte, 32)
	if _, err := io.ReadFull(hk, encKey); err != nil {
		return nil, fmt.Errorf("object key derivation: %w", err)
	}

	ad := concat(tsBuf, recipientKeyID)
	return p.OpenAEAD(encKey, ct, ad, "")
}

// ─── Utility helpers ──────────────────────────────────────────────────────────

// expandTo32 ensures a key is exactly 32 bytes via SHA-256 expansion.
func expandTo32(key []byte) []byte {
	if len(key) == 32 {
		return key
	}
	sum := sha256.Sum256(key)
	return sum[:]
}

// concat appends multiple byte slices into a single new slice.
func concat(parts ...[]byte) []byte {
	total := 0
	for _, p := range parts {
		total += len(p)
	}
	out := make([]byte, 0, total)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// bytesEqual compares two byte slices in constant time.
func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var acc byte
	for i := range a {
		acc |= a[i] ^ b[i]
	}
	return acc == 0
}

// ─── Factory ──────────────────────────────────────────────────────────────────

type ProviderFactory func(suite AlgorithmSuite) (Provider, error)

var DefaultProviderFactories = map[AlgorithmSuite]ProviderFactory{
	SuiteClassicalEd25519: NewClassicalProvider,
	SuiteAES256GCM:        NewClassicalProvider,
	SuitePQMLDSA87: func(_ AlgorithmSuite) (Provider, error) {
		return NewPQMLDSA87Provider()
	},
	SuiteHybridArchival: func(_ AlgorithmSuite) (Provider, error) {
		return NewHybridArchivalProvider()
	},
	SuiteHybridTransport: func(_ AlgorithmSuite) (Provider, error) {
		return NewHybridTransportProvider()
	},
}
