package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"flag"
	"log"
	"os/signal"
	"syscall"
	"time"

	"github.com/survetic/sentinel/internal/fleet/enrollment"
	"github.com/survetic/sentinel/internal/fleet/gitops"
	"github.com/survetic/sentinel/internal/fleet/provisioning"
)

func main() {
	listen := flag.String("listen", ":8444", "fleet controller listen addr")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	reg := enrollment.NewMemoryRegistry()
	prov := provisioning.NewService(nil, nil, reg)
	ops := gitops.NewMemoryDriver()

	if pub, _, err := ed25519.GenerateKey(rand.Reader); err == nil {
		rec, err := reg.Enroll(ctx, enrollment.ClassForwardDisconnected, "forward_deployed_disconnected", pub, "zone-alpha")
		if err != nil {
			log.Fatalf("enroll demo: %v", err)
		}
		res, err := prov.Provision(ctx, rec)
		if err != nil {
			log.Fatalf("provision demo: %v", err)
		}
		sha, _ := ops.Apply(ctx, gitops.DesiredState{
			DeviceID:        res.DeviceID,
			Zone:            "zone-alpha",
			FirmwareVersion: "v1.0.0",
			Labels:          map[string]string{"class": "forward_deployed"},
			AppliedBy:       "fleet-controller/init",
		})
		_ = sha
	}

	log.Printf("SENTINEL fleet-controller starting listen=%s", *listen)
	log.Printf("  registry=%T gitops=%T provisioner=%T", reg, ops, prov)

	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			log.Println("SENTINEL fleet-controller shutdown complete")
			return
		case <-t.C:
			log.Printf("[fleet] heartbeat enrollment_queue=0")
		}
	}
}
