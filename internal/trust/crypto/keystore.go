package crypto

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"time"
)

type HSMKind string

const (
	HSMTPM20     HSMKind = "tpm2.0"
	HSMSE        HSMKind = "secure_element"
	HSMCloudHSM  HSMKind = "cloud_hsm"
	HSMSoftware  HSMKind = "software_emulated"
)

type KeyHandle struct {
	KeyID        []byte
	Kind         HSMKind
	PublicOnly   bool
	NeverExport  bool
	Algorithm    AlgorithmSuite
	RoTBound     bool
	DeviceID     string
	CreatedAt    time.Time
	LastUsedAt   time.Time
	UseCounter   uint64
}

type Keystore interface {
	GenerateKey(kind HSMKind, suite AlgorithmSuite, deviceID string, rotBound bool) (*KeyHandle, ed25519.PublicKey, error)
	ImportKey(kind HSMKind, suite AlgorithmSuite, deviceID string, rotBound bool, priv ed25519.PrivateKey) (*KeyHandle, ed25519.PublicKey, error)
	Public(keyID []byte) (ed25519.PublicKey, error)
	Sign(keyID []byte, digest []byte) ([]byte, error)
	Exists(keyID []byte) bool
	ListByDevice(deviceID string) []*KeyHandle
	Destroy(keyID []byte) error
	RoTAttest(keyID []byte) (rotID []byte, ok bool)
}

type memoryKeystore struct {
	mu       sync.RWMutex
	keys     map[string]*memoryKeyEntry
	byDevice map[string]map[string]bool
	rotID    []byte
	rotKind  HSMKind
}

type memoryKeyEntry struct {
	handle *KeyHandle
	priv   ed25519.PrivateKey
	pub    ed25519.PublicKey
}

func NewMemoryKeystore(rotKind HSMKind) Keystore {
	rot := make([]byte, 16)
	if _, err := rand.Read(rot); err != nil {
		panic("keystore rot seed failed: " + err.Error())
	}
	if rotKind == "" {
		rotKind = HSMSoftware
	}
	return &memoryKeystore{
		keys:     make(map[string]*memoryKeyEntry),
		byDevice: make(map[string]map[string]bool),
		rotID:    rot,
		rotKind:  rotKind,
	}
}

func (ks *memoryKeystore) GenerateKey(kind HSMKind, suite AlgorithmSuite, deviceID string, rotBound bool) (*KeyHandle, ed25519.PublicKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	return ks.insertLocked(kind, suite, deviceID, rotBound, priv, pub)
}

func (ks *memoryKeystore) ImportKey(kind HSMKind, suite AlgorithmSuite, deviceID string, rotBound bool, priv ed25519.PrivateKey) (*KeyHandle, ed25519.PublicKey, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, nil, errors.New("invalid ed25519 private key")
	}
	pub := priv.Public().(ed25519.PublicKey)
	return ks.insertLocked(kind, suite, deviceID, rotBound, priv, pub)
}

func (ks *memoryKeystore) insertLocked(kind HSMKind, suite AlgorithmSuite, deviceID string, rotBound bool, priv ed25519.PrivateKey, pub ed25519.PublicKey) (*KeyHandle, ed25519.PublicKey, error) {
	sum := sha256.Sum256(pub)
	kid := sum[:8]
	ks.mu.Lock()
	defer ks.mu.Unlock()
	if kind == "" {
		kind = ks.rotKind
	}
	h := &KeyHandle{
		KeyID:       append([]byte(nil), kid...),
		Kind:        kind,
		PublicOnly:  false,
		NeverExport: true,
		Algorithm:   suite,
		RoTBound:    rotBound,
		DeviceID:    deviceID,
		CreatedAt:   time.Now().UTC(),
		LastUsedAt:  time.Now().UTC(),
		UseCounter:  0,
	}
	ks.keys[string(kid)] = &memoryKeyEntry{
		handle: h,
		priv:   append(ed25519.PrivateKey(nil), priv...),
		pub:    append(ed25519.PublicKey(nil), pub...),
	}
	if ks.byDevice[deviceID] == nil {
		ks.byDevice[deviceID] = make(map[string]bool)
	}
	ks.byDevice[deviceID][string(kid)] = true
	return h, append(ed25519.PublicKey(nil), pub...), nil
}

func (ks *memoryKeystore) Public(keyID []byte) (ed25519.PublicKey, error) {
	ks.mu.RLock()
	defer ks.mu.RUnlock()
	e, ok := ks.keys[string(keyID)]
	if !ok {
		return nil, fmt.Errorf("key %x not found", keyID)
	}
	return append(ed25519.PublicKey(nil), e.pub...), nil
}

func (ks *memoryKeystore) Sign(keyID []byte, digest []byte) ([]byte, error) {
	if len(digest) == 0 {
		return nil, errors.New("empty digest")
	}
	ks.mu.Lock()
	defer ks.mu.Unlock()
	e, ok := ks.keys[string(keyID)]
	if !ok {
		return nil, fmt.Errorf("key %x not found", keyID)
	}
	sig := ed25519.Sign(e.priv, digest)
	e.handle.LastUsedAt = time.Now().UTC()
	e.handle.UseCounter++
	return append([]byte(nil), sig...), nil
}

func (ks *memoryKeystore) Exists(keyID []byte) bool {
	ks.mu.RLock()
	defer ks.mu.RUnlock()
	_, ok := ks.keys[string(keyID)]
	return ok
}

func (ks *memoryKeystore) ListByDevice(deviceID string) []*KeyHandle {
	ks.mu.RLock()
	defer ks.mu.RUnlock()
	out := []*KeyHandle{}
	for kidStr := range ks.byDevice[deviceID] {
		if e, ok := ks.keys[kidStr]; ok {
			cp := *e.handle
			out = append(out, &cp)
		}
	}
	return out
}

func (ks *memoryKeystore) Destroy(keyID []byte) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	e, ok := ks.keys[string(keyID)]
	if !ok {
		return fmt.Errorf("key %x not found", keyID)
	}
	for i := range e.priv {
		e.priv[i] = 0
	}
	delete(ks.keys, string(keyID))
	if e.handle.DeviceID != "" {
		if m, ok := ks.byDevice[e.handle.DeviceID]; ok {
			delete(m, string(keyID))
		}
	}
	return nil
}

func (ks *memoryKeystore) RoTAttest(keyID []byte) (rotID []byte, ok bool) {
	ks.mu.RLock()
	defer ks.mu.RUnlock()
	e, ok := ks.keys[string(keyID)]
	if !ok {
		return nil, false
	}
	if !e.handle.RoTBound {
		return nil, false
	}
	return append([]byte(nil), ks.rotID...), true
}
