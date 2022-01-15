package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	api "github.com/survetic/sentinel/pkg/api"
	ev "github.com/survetic/sentinel/pkg/evidence"
	"github.com/survetic/sentinel/internal/comms/transport"
	"github.com/survetic/sentinel/internal/data/objectstore"
	edgefsm "github.com/survetic/sentinel/internal/edge"
	"github.com/survetic/sentinel/internal/edge/hashchain"
	"github.com/survetic/sentinel/internal/edge/sensor"
	"github.com/survetic/sentinel/internal/edge/signedqueue"
	"github.com/survetic/sentinel/internal/observability"
	"github.com/survetic/sentinel/internal/trust/attestation"
	"github.com/survetic/sentinel/internal/trust/crypto"
	"github.com/survetic/sentinel/internal/trust/truststate"
	"github.com/survetic/sentinel/pkg/trace"
)

func main() {
	deviceID := flag.String("device-id", os.Getenv("SENTINEL_EDGE_ID"), "edge device ID")
	zone := flag.String("zone", os.Getenv("SENTINEL_ZONE"), "geographic zone")
	dataDir := flag.String("data-dir", os.Getenv("SENTINEL_DATA_DIR"), "persistent data dir")
	flag.Parse()
	if *deviceID == "" {
		*deviceID = "dev-sim-0001"
	}
	if *dataDir == "" {
		*dataDir = "./data"
	}
	os.MkdirAll(*dataDir, 0700)

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	ctx = trace.WithTraceID(ctx, trace.NewTraceID())

	prov, err := crypto.NewClassicalProvider(crypto.SuiteClassicalEd25519)
	if err != nil {
		log.Fatalf("crypto provider: %v", err)
	}

	trust := truststate.NewEvaluator(3 * time.Hour)
	attGen := attestation.NewGenerator(attestation.Config{
		DeviceID:       *deviceID,
		FirmwareHash:   []byte("fw-v1.0.0"),
		KernelHash:     []byte("k-6.8.0"),
		BootloaderHash: []byte("bl-2.1"),
	})
	chain := hashchain.New(*deviceID, prov)
	queue := signedqueue.New(*deviceID, 256*1024*1024, 72*time.Hour)
	obsv := observability.NewMemoryCollector()

	fsm := edgefsm.New(edgefsm.Config{
		InitialState:  edgefsm.StateConnected,
		HeartbeatTol:  30 * time.Second,
		DegradedAfter: 3,
		OnAction: func(a edgefsm.Action) {
			log.Printf("[edge-fsm] action=%v", a)
		},
	},
		trust.Evaluate,
		func() api.AttestationVerdict { return attGen.Generate("").Verdict },
	)
	log.Printf("SENTINEL edge-node starting device=%s zone=%s provider_kid=%x", *deviceID, *zone, prov.KeyID())
	fmt.Printf("  hash_chain=%s last_seq=%d\n", chain.DeviceID(), chain.LastSequence())
	fmt.Printf("  trust_state=%s attest=%s\n", "WAITING_FOR_SNAPSHOT", attGen.Generate(attestation.NewNonce()).Verdict)

	sensorAdapter := sensor.NewBase("sensor-radar-01", *deviceID, ev.SensorTypeRadar)
	objStore := objectstore.NewMemoryStore()
	transAbstractor := transport.NewMemoryAbstractor(nil)

	_ = obsv
	_ = objStore
	_ = transAbstractor

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case t := <-ticker.C:
				fsm.Fire(ctx, edgefsm.TriggerHeartbeatOK)
				frame := sensor.Frame{
					SensorID:    sensorAdapter.ID(),
					DeviceID:    *deviceID,
					CapturedAt:  t,
					SensorType:  sensorAdapter.SensorType(),
					PayloadType: "radar_target_data",
					Payload:     []byte(fmt.Sprintf("target_frame_seq_%d", chain.LastSequence()+1)),
				}
				sensorAdapter.RecordFrame(frame)

				provData := sensor.ProvenanceFromFrame(frame, api.ProvenanceGradeP1, trace.FromContext(ctx))
				env, err := chain.Append(ctx, frame.PayloadType, frame.Payload, provData)
				if err == nil {
					prio, err := queue.Enqueue(ctx, env)
					if err == nil {
						log.Printf("[edge-node] recorded frame seq=%d queue_prio=%v queue_depth=%d", env.Sequence, prio, queue.Depth())
					}
				}

				if queue.Depth() > 0 && fsm.State() == edgefsm.StateConnected {
					res := queue.Flush(ctx, signedqueue.FlushPolicy{
						Mode:            signedqueue.FlushModePriorityFirst,
						MaxBatchEntries: 10,
					})
					if len(res.Entries) > 0 {
						log.Printf("[edge-node] flushed %d evidence entries to transport (%d total bytes)", len(res.Entries), res.TotalBytes)
					}
				}
			}
		}
	}()

	<-ctx.Done()
	log.Println("SENTINEL edge-node shutdown complete")
}
