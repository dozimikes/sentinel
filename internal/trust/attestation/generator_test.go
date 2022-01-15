package attestation_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"github.com/survetic/sentinel/internal/trust/attestation"
	api "github.com/survetic/sentinel/pkg/api"
)

func TestAttestation_GenerateAndVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519 keygen failed: %v", err)
	}

	cfg := attestation.Config{
		DeviceID:       "dev-attest-01",
		FirmwareHash:   []byte("fw-v1.0.0"),
		KernelHash:     []byte("k-v6.8.0"),
		BootloaderHash: []byte("bl-v2.1"),
		SignKey:        priv,
	}

	gen := attestation.NewGenerator(cfg)
	verifier := attestation.NewVerifier()
	verifier.RecordWithKey("dev-attest-01", api.AttestationVerdictGreen, pub)

	nonce := attestation.NewNonce()
	report := gen.Generate(nonce)

	if report.Verdict != api.AttestationVerdictGreen {
		t.Errorf("expected GREEN verdict, got %v", report.Verdict)
	}

	err = verifier.Verify(report)
	if err != nil {
		t.Fatalf("expected report verification to pass, got err: %v", err)
	}

	tamperedReport := *report
	tamperedReport.SignedQuote = append([]byte(nil), report.SignedQuote...)
	tamperedReport.SignedQuote[0] ^= 0xFF

	err = verifier.Verify(&tamperedReport)
	if err == nil {
		t.Errorf("expected verification to fail for tampered quote signature")
	}
}
