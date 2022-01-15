package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
)

type Role string

const (
	RoleSensorOperator             Role = "SENSOR_OPERATOR"
	RoleIntelligenceAnalyst        Role = "INTELLIGENCE_ANALYST"
	RoleFacialRecognitionReviewer Role = "FACIAL_RECOGNITION_REVIEWER"
	RoleCommander                  Role = "COMMANDER"
	RoleSystemAdmin                Role = "SYSTEM_ADMINISTRATOR"
	RoleAIAdmin                    Role = "AI_ADMINISTRATOR"
	RoleSecurityAuditor            Role = "SECURITY_AUDITOR"
)

type ABACContext struct {
	SubjectID      string
	Roles          []Role
	ClearanceLevel string
	AssignedZone   string
	PurposeCode    string
	SessionToken   string
	TokenExpiresAt time.Time
}

func (c *ABACContext) HasRole(r Role) bool {
	for _, role := range c.Roles {
		if role == r {
			return true
		}
	}
	return false
}

func (c *ABACContext) ValidSession() bool {
	if c.SessionToken == "" {
		return false
	}
	return time.Now().UTC().Before(c.TokenExpiresAt)
}

type CommandAuditRecord struct {
	AuditID         string
	CommandID       string
	CommandType     string
	Impact          api.CommandImpact
	SubmittedBy     string
	SubmittedAt     time.Time
	SignaturesCount int
	RequiredSigners int
	DualControl     bool
	SignerIDs       []string
	Executed        bool
	ExecutedAt      *time.Time
	ExecutionResult string
	TargetDeviceID  string
	TargetZoneID    string
	Denied          bool
	DenialReason    string
	TraceID         string
}

// CommandEnforcer verifies, signs, and executes signed commands with a
// cryptographic audit trail.
//
// The pending map is bounded to pendingMaxSize entries.  When the limit is
// reached the oldest entry (by insertion order) is evicted before a new
// command is admitted.  This prevents unbounded memory growth in long-running
// nodes while still protecting against duplicate command replay within the
// sliding window.
const pendingMaxSize = 4096

type CommandEnforcer struct {
	mu              sync.RWMutex
	signerKeys      map[string]ed25519.PublicKey
	monotonicNonces map[string]uint64
	// pending is an ordered map: commandID → *SignedCommand, capped at
	// pendingMaxSize.  Insertion order is tracked via pendingOrder for O(1)
	// LRU eviction of the oldest entry.
	pending      map[string]*api.SignedCommand
	pendingOrder []string // FIFO insertion order; eviction removes pendingOrder[0]
	auditLog        []CommandAuditRecord
	trustFn         TrustGateFn
	preAuthorized   map[api.CommandImpact]int
	maxAge          time.Duration
}

type TrustGateFn func(ctx context.Context, signerID string, impact api.CommandImpact) (bool, api.TrustState, string)

func NewEnforcer(trust TrustGateFn) *CommandEnforcer {
	return &CommandEnforcer{
		signerKeys:      make(map[string]ed25519.PublicKey),
		monotonicNonces: make(map[string]uint64),
		pending:         make(map[string]*api.SignedCommand),
		pendingOrder:    make([]string, 0, pendingMaxSize),
		preAuthorized: map[api.CommandImpact]int{
			api.ImpactInfo:      1,
			api.ImpactConfig:    1,
			api.ImpactModel:     1,
			api.ImpactWatchlist: 2,
			api.ImpactExport:    2,
			api.ImpactDisable:   2,
		},
		maxAge:  15 * time.Minute,
		trustFn: trust,
	}
}

func (e *CommandEnforcer) SetRequiredSigners(impact api.CommandImpact, n int) error {
	if n < 1 {
		return errors.New("required signers must be >= 1")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.preAuthorized[impact] = n
	return nil
}

func (e *CommandEnforcer) RegisterSigner(signerID string, pub ed25519.PublicKey) error {
	if signerID == "" {
		return errors.New("signer id required")
	}
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("invalid ed25519 pub")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.signerKeys[signerID] = append(ed25519.PublicKey(nil), pub...)
	return nil
}

func (e *CommandEnforcer) UnregisterSigner(signerID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.signerKeys, signerID)
}

func GenerateCommandID() string {
	return "cmd-" + randomHex(12)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		h := sha256.New()
		h.Write([]byte(fmt.Sprintf("fallback-%d", time.Now().UnixNano())))
		copy(b, h.Sum(nil))
	}
	return hex.EncodeToString(b)
}

func (e *CommandEnforcer) NextNonce(signerID string) uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.monotonicNonces[signerID]++
	return e.monotonicNonces[signerID]
}

func commandHash(c *api.SignedCommand) []byte {
	h := sha256.New()
	h.Write([]byte("SENTINEL-COMMAND-V1"))
	h.Write([]byte(c.CommandID))
	h.Write([]byte(c.ParentCommandID))
	h.Write([]byte(c.CommandType))
	buf := make([]byte, 4)
	binary.BigEndian.PutUint32(buf, uint32(c.Impact))
	h.Write(buf)
	h.Write([]byte(c.TargetDeviceID))
	h.Write([]byte(c.TargetZoneID))
	h.Write(c.PayloadJSON)
	h.Write(c.PayloadHash.Digest)
	h.Write([]byte(c.SubmittedBy))
	tsBuf := make([]byte, 8)
	binary.BigEndian.PutUint64(tsBuf, uint64(c.SubmittedAt.UnixNano()))
	h.Write(tsBuf)
	nb := make([]byte, 8)
	binary.BigEndian.PutUint64(nb, c.MonotonicNonce)
	h.Write(nb)
	if c.ValidUntil != nil {
		vubuf := make([]byte, 8)
		binary.BigEndian.PutUint64(vubuf, uint64(c.ValidUntil.UnixNano()))
		h.Write(vubuf)
	}
	h.Write([]byte{byte(c.RequiredSigners)})
	return h.Sum(nil)
}

func (e *CommandEnforcer) New(ctx context.Context, commandType string, impact api.CommandImpact, payload interface{}, submittedBy string, targetDevice, targetZone string, validUntil *time.Time) (*api.SignedCommand, error) {
	if commandType == "" {
		return nil, errors.New("command type required")
	}
	if submittedBy == "" {
		return nil, errors.New("submitter identity required")
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	plHash := sha256.Sum256(payloadJSON)
	e.mu.Lock()
	e.monotonicNonces[submittedBy]++
	nonce := e.monotonicNonces[submittedBy]
	reqSigners := e.preAuthorized[impact]
	if reqSigners < 1 {
		reqSigners = 1
	}
	if impact.RequiresDualControl() && reqSigners < 2 {
		reqSigners = 2
	}
	e.mu.Unlock()

	now := time.Now().UTC()
	return &api.SignedCommand{
		CommandID:       GenerateCommandID(),
		CommandType:     commandType,
		Impact:          impact,
		TargetDeviceID:  targetDevice,
		TargetZoneID:    targetZone,
		PayloadJSON:     payloadJSON,
		PayloadHash:     api.HashRef{Algorithm: "sha-256", Digest: append([]byte(nil), plHash[:]...)},
		SubmittedBy:     submittedBy,
		SubmittedAt:     now,
		ValidUntil:      validUntil,
		MonotonicNonce:  nonce,
		Signatures:      nil,
		RequiredSigners: reqSigners,
	}, nil
}

func (e *CommandEnforcer) Sign(ctx context.Context, cmd *api.SignedCommand, signerID string, signerKey ed25519.PrivateKey) error {
	if cmd == nil {
		return errors.New("nil command")
	}
	if len(signerKey) != ed25519.PrivateKeySize {
		return errors.New("invalid signer private key")
	}
	if cmd.ValidUntil != nil && time.Now().UTC().After(*cmd.ValidUntil) {
		return errors.New("command expired")
	}
	e.mu.RLock()
	trustAllowed := true
	trustReason := ""
	if e.trustFn != nil {
		ok, _, reason := e.trustFn(ctx, signerID, cmd.Impact)
		trustAllowed = ok
		trustReason = reason
	}
	e.mu.RUnlock()
	if !trustAllowed {
		return fmt.Errorf("trust gate denied signer %s: %s", signerID, trustReason)
	}
	digest := commandHash(cmd)
	sig := ed25519.Sign(signerKey, digest)
	now := time.Now().UTC()
	kid := sha256.Sum256(signerKey.Public().(ed25519.PublicKey))
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, existing := range cmd.Signatures {
		if existing.SignerIdentity == signerID {
			return fmt.Errorf("signer %s already signed this command", signerID)
		}
	}
	cmd.Signatures = append(cmd.Signatures, api.Signature{
		AlgorithmSuite: "classical/ed25519+chacha20poly1305",
		PublicKeyID:    append([]byte(nil), kid[:8]...),
		Signature:      append([]byte(nil), sig...),
		SignedAt:       now,
		SignerIdentity: signerID,
	})
	return nil
}

func (e *CommandEnforcer) Verify(ctx context.Context, cmd *api.SignedCommand) error {
	if cmd == nil {
		return errors.New("nil command")
	}
	if len(cmd.Signatures) < cmd.RequiredSigners {
		return fmt.Errorf("insufficient signatures: have %d need %d", len(cmd.Signatures), cmd.RequiredSigners)
	}
	if time.Since(cmd.SubmittedAt) > e.maxAge {
		return fmt.Errorf("command age exceeds max: %v > %v", time.Since(cmd.SubmittedAt), e.maxAge)
	}
	if cmd.ValidUntil != nil && time.Now().UTC().After(*cmd.ValidUntil) {
		return errors.New("command expired")
	}
	plRehash := sha256.Sum256(cmd.PayloadJSON)
	if len(cmd.PayloadHash.Digest) == len(plRehash) {
		match := true
		for i := range plRehash {
			if cmd.PayloadHash.Digest[i] != plRehash[i] {
				match = false
				break
			}
		}
		if !match {
			return errors.New("payload hash mismatch")
		}
	}
	digest := commandHash(cmd)
	e.mu.RLock()
	defer e.mu.RUnlock()
	seenSigners := map[string]bool{}
	validSigs := 0
	for _, s := range cmd.Signatures {
		signerID := s.SignerIdentity
		if signerID == "" {
			continue
		}
		if seenSigners[signerID] {
			continue
		}
		pub, ok := e.signerKeys[signerID]
		if !ok {
			continue
		}
		if e.trustFn != nil {
			ok, _, _ := e.trustFn(ctx, signerID, cmd.Impact)
			if !ok {
				continue
			}
		}
		if ed25519.Verify(pub, digest, s.Signature) {
			validSigs++
			seenSigners[signerID] = true
		}
	}
	if validSigs < cmd.RequiredSigners {
		return fmt.Errorf("signature verification: %d of %d required valid distinct signers", validSigs, cmd.RequiredSigners)
	}
	return nil
}

func (e *CommandEnforcer) AuthorizeAndExecute(ctx context.Context, cmd *api.SignedCommand, executor func(context.Context, *api.SignedCommand) error) (*CommandAuditRecord, error) {
	if err := e.Verify(ctx, cmd); err != nil {
		rec := e.recordAudit(cmd, true, err.Error(), "")
		return rec, err
	}
	e.mu.Lock()
	if _, already := e.pending[cmd.CommandID]; already {
		e.mu.Unlock()
		rec := e.recordAudit(cmd, true, "duplicate_command_id", "")
		return rec, errors.New("command already processed")
	}
	// Evict oldest entry if the pending map is at capacity.
	if len(e.pending) >= pendingMaxSize {
		oldest := e.pendingOrder[0]
		e.pendingOrder = e.pendingOrder[1:]
		delete(e.pending, oldest)
	}
	e.pending[cmd.CommandID] = cmd
	e.pendingOrder = append(e.pendingOrder, cmd.CommandID)
	e.mu.Unlock()

	result := "executed"
	execErr := executor(ctx, cmd)
	if execErr != nil {
		result = fmt.Sprintf("execution_error: %v", execErr)
	}
	now := time.Now().UTC()
	cmd.Executed = execErr == nil
	cmd.ExecutedAt = &now
	cmd.ExecutionResult = result
	rec := e.recordAudit(cmd, execErr != nil, result, "")
	return rec, execErr
}

func (e *CommandEnforcer) recordAudit(cmd *api.SignedCommand, denied bool, result string, denial string) *CommandAuditRecord {
	signerIDs := []string{}
	for _, s := range cmd.Signatures {
		if s.SignerIdentity != "" {
			signerIDs = append(signerIDs, s.SignerIdentity)
		}
	}
	var executedAt *time.Time
	if cmd.ExecutedAt != nil {
		t := *cmd.ExecutedAt
		executedAt = &t
	}
	rec := &CommandAuditRecord{
		AuditID:         "aud-" + randomHex(8),
		CommandID:       cmd.CommandID,
		CommandType:     cmd.CommandType,
		Impact:          cmd.Impact,
		SubmittedBy:     cmd.SubmittedBy,
		SubmittedAt:     cmd.SubmittedAt,
		SignaturesCount: len(cmd.Signatures),
		RequiredSigners: cmd.RequiredSigners,
		DualControl:     cmd.RequiredSigners >= 2,
		SignerIDs:       signerIDs,
		Executed:        cmd.Executed,
		ExecutedAt:      executedAt,
		ExecutionResult: result,
		TargetDeviceID:  cmd.TargetDeviceID,
		TargetZoneID:    cmd.TargetZoneID,
		Denied:          denied,
		DenialReason:    denial,
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.auditLog = append(e.auditLog, *rec)
	return rec
}

func (e *CommandEnforcer) AuditLog() []CommandAuditRecord {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]CommandAuditRecord, len(e.auditLog))
	copy(out, e.auditLog)
	return out
}

func (e *CommandEnforcer) PendingCount() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return len(e.pending)
}
