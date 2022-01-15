package main

import (
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/internal/trust/attestation"
)

func main() {
	listen := flag.String("listen", ":8888", "attestation service gRPC listen addr")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	ver := attestation.NewVerifier()
	ver.Record("dev-sim-0001", api.AttestationVerdictGreen)

	report := attestation.NewGenerator(attestation.Config{
		DeviceID:       "dev-sim-0001",
		FirmwareHash:   []byte("fw-v1.0.0"),
		KernelHash:     []byte("k-6.8.0"),
		BootloaderHash: []byte("bl-2.1"),
	}).Generate(attestation.NewNonce())
	log.Printf("self-check report device=%s verdict=%s", report.DeviceID, report.Verdict)
	if err := ver.Verify(report); err != nil {
		log.Printf("self-check verification: %v", err)
	} else {
		log.Printf("self-check verification: PASS (GREEN/AMBER accepted)")
	}

	log.Printf("SENTINEL attestation-service starting listen=%s", *listen)
	log.Printf("  verdict_model=three-state (GREEN|AMBER|RED) platform_integrity_only=true")
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("SENTINEL attestation-service shutdown complete")
			return
		case <-t.C:
			log.Printf("[attestation] heartbeat verifications=0")
		}
	}
}
