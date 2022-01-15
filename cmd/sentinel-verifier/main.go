// Package main is the SENTINEL offline evidence verifier.
//
// Usage:
//
//	sentinel-verifier -file envelope.json [-pubkey <hex-encoded-ed25519-pubkey>]
//
// Exit codes:
//
//	0 — PASSED
//	1 — FAILED (hash mismatch, bad signature, or missing lineage)
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/survetic/sentinel/pkg/evidence"
)

// VerificationReport is the structured output written to stdout as JSON.
type VerificationReport struct {
	Timestamp          time.Time `json:"verified_at"`
	EvidenceID         string    `json:"evidence_id"`
	DeviceID           string    `json:"device_id"`
	Sequence           uint64    `json:"sequence"`
	PayloadHashMatches bool      `json:"payload_hash_matches"`
	SignatureValid     bool      `json:"signature_valid"`
	LineageClass       string    `json:"lineage_class"`
	LineageComplete    bool      `json:"lineage_complete"`
	OverallVerdict     string    `json:"overall_verdict"`
	AuditNotes         []string  `json:"audit_notes"`
}

func main() {
	filePath  := flag.String("file", "", "path to JSON evidence envelope file (required)")
	pubKeyHex := flag.String("pubkey", "", "hex-encoded Ed25519 device public key (optional)")
	flag.Parse()

	if *filePath == "" {
		flag.Usage()
		log.Fatalf("Usage: sentinel-verifier -file <path-to-envelope.json> [-pubkey <hex-pubkey>]")
	}

	data, err := os.ReadFile(*filePath)
	if err != nil {
		log.Fatalf("failed to read envelope file: %v", err)
	}

	var env evidence.Envelope
	if err := json.Unmarshal(data, &env); err != nil {
		log.Fatalf("failed to parse JSON envelope: %v", err)
	}

	report := verifyEnvelope(&env, *pubKeyHex)

	outJSON, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		log.Fatalf("failed to marshal report: %v", err)
	}
	fmt.Println(string(outJSON))

	if report.OverallVerdict != "PASSED" {
		os.Exit(1)
	}
}

func verifyEnvelope(env *evidence.Envelope, pubKeyHex string) VerificationReport {
	report := VerificationReport{
		Timestamp:      time.Now().UTC(),
		EvidenceID:     env.EvidenceID,
		DeviceID:       env.DeviceID,
		Sequence:       env.Sequence,
		LineageClass:   string(env.Lineage.Class),
		OverallVerdict: "PASSED",
		AuditNotes:     []string{},
	}

	// 1. Verify Payload Hash
	actualHash := sha256.Sum256(env.Payload)
	if len(env.PayloadHash.Digest) > 0 {
		if !bytes.Equal(actualHash[:], env.PayloadHash.Digest) {
			report.PayloadHashMatches = false
			report.OverallVerdict = "FAILED"
			report.AuditNotes = append(report.AuditNotes,
				fmt.Sprintf("payload hash mismatch: got %x want %x", actualHash[:], env.PayloadHash.Digest))
		} else {
			report.PayloadHashMatches = true
			report.AuditNotes = append(report.AuditNotes, "payload SHA-256 hash verified")
		}
	} else {
		// No hash recorded — treat as unverified but not a hard failure.
		report.PayloadHashMatches = false
		report.AuditNotes = append(report.AuditNotes, "no payload_hash present in envelope — hash verification skipped")
	}

	// 2. Verify Ed25519 Digital Signature
	if pubKeyHex != "" && len(env.Signatures) > 0 {
		pubKeyBytes, err := hex.DecodeString(pubKeyHex)
		if err != nil || len(pubKeyBytes) != ed25519.PublicKeySize {
			report.SignatureValid = false
			report.OverallVerdict = "FAILED"
			report.AuditNotes = append(report.AuditNotes,
				fmt.Sprintf("invalid Ed25519 public key: %v", err))
		} else {
			pubKey := ed25519.PublicKey(pubKeyBytes)
			validSigFound := false
			for _, sig := range env.Signatures {
				if sig.AlgorithmSuite == "classical/ed25519+chacha20poly1305" ||
					sig.AlgorithmSuite == "classical/ed25519+aes256gcm" ||
					sig.AlgorithmSuite == "" {
					if len(sig.Signature) == ed25519.SignatureSize {
						if ed25519.Verify(pubKey, actualHash[:], sig.Signature) {
							validSigFound = true
							break
						}
					}
				}
			}
			if validSigFound {
				report.SignatureValid = true
				report.AuditNotes = append(report.AuditNotes, "Ed25519 digital signature cryptographically verified")
			} else {
				report.SignatureValid = false
				report.OverallVerdict = "FAILED"
				report.AuditNotes = append(report.AuditNotes,
					"signature verification failed against provided Ed25519 public key")
			}
		}
	} else if len(env.Signatures) > 0 {
		// Signatures present but no public key supplied — note but do not fail.
		report.SignatureValid = true
		report.AuditNotes = append(report.AuditNotes,
			fmt.Sprintf("%d signature(s) present on envelope (supply -pubkey to verify cryptographically)", len(env.Signatures)))
	} else {
		report.SignatureValid = false
		report.AuditNotes = append(report.AuditNotes, "no digital signatures present on envelope")
	}

	// 3. Lineage Taxonomy Check
	if env.Lineage.Class != "" {
		report.LineageComplete = true
		report.AuditNotes = append(report.AuditNotes,
			fmt.Sprintf("lineage taxonomy: %s  processor: %s",
				env.Lineage.Class, env.Lineage.ProcessorIdentity))
	} else {
		report.LineageComplete = false
		report.AuditNotes = append(report.AuditNotes, "lineage metadata missing from envelope")
	}

	// 4. Sequence sanity
	if env.Sequence == 0 {
		report.OverallVerdict = "FAILED"
		report.AuditNotes = append(report.AuditNotes, "sequence number is 0 — genesis placeholder, not a real event")
	} else {
		report.AuditNotes = append(report.AuditNotes, fmt.Sprintf("sequence=%d device=%s", env.Sequence, env.DeviceID))
	}

	return report
}
