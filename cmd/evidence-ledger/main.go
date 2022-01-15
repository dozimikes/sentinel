package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/survetic/sentinel/internal/data/ledger"
	"github.com/survetic/sentinel/internal/observability"
	ev "github.com/survetic/sentinel/pkg/evidence"
	"github.com/survetic/sentinel/pkg/trace"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc"
)

func main() {
	listen := flag.String("listen", ":8090", "ledger gRPC listen addr")
	dataDir := flag.String("data", "/var/lib/sentinel/ledger", "ledger data dir")
	flag.Parse()
	os.MkdirAll(*dataDir, 0700)

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	traceCleanup, traceErr := trace.InitTracer(ctx, trace.DefaultTracerConfig("sentinel-evidence-ledger"))
	if traceErr != nil {
		log.Printf("[TRACE] init warn (non-fatal): %v", traceErr)
	}
	defer traceCleanup()

	tri := ledger.NewMemoryTrillian()

	serverOpts := []grpc.ServerOption{
		grpc.UnaryInterceptor(observability.TracingGRPCServerInterceptor(
			"sentinel-evidence-ledger", trace.SpanTrust,
		)),
		grpc.StreamInterceptor(func(srv interface{}, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			wrapCtx := ss.Context()
			if ss.Context() != nil {
				wrapCtx, _ = trace.StartServerSpan(wrapCtx,
					"sentinel-evidence-ledger", info.FullMethod, trace.SpanTrust,
					trace.AttrClassification.String(trace.ClassificationTOPSECRET),
					trace.AttrMissionID.String("LEDGER-CHAIN-01"),
					trace.AttrAuditEvent.String("evidence_append"),
				)
			}
			return handler(srv, ss)
		}),
	}

	grpcSrv := grpc.NewServer(serverOpts...)
	_ = grpcSrv

	go func() {
		lis, err := net.Listen("tcp", *listen)
		if err != nil {
			log.Fatalf("ledger gRPC listen: %v", err)
		}
		log.Printf("SENTINEL evidence-ledger gRPC on %s", *listen)
		if err := grpcSrv.Serve(lis); err != nil {
			log.Fatalf("ledger grpc serve: %v", err)
		}
	}()

	log.Printf("SENTINEL evidence-ledger starting listen=%s data=%s", *listen, *dataDir)
	log.Printf("  backend=Trillian (in-memory) log_type=APPEND_ONLY_MERKLE")
	if err := sanitySeed(ctx, tri); err != nil {
		log.Fatalf("sanity seed failed: %v", err)
	}

	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			size, root, _ := tri.LatestSTH(ctx, "SENTINEL-EVIDENCE")
			log.Printf("ledger shutdown sth_size=%d root=%x", size, root)
			grpcSrv.GracefulStop()
			return
		case <-t.C:
			_, sthSpan := trace.StartInternalSpan(ctx,
				"sentinel-evidence-ledger",
				"ledger.STHCheck",
				trace.SpanTrust,
				trace.AttrEvidenceID.String("SENTINEL-EVIDENCE"),
				trace.AttrAuditEvent.String("sth_poll"),
				attribute.String("ledger.log_id", "SENTINEL-EVIDENCE"),
			)
			size, root, _ := tri.LatestSTH(ctx, "SENTINEL-EVIDENCE")
			sthSpan.SetAttributes(
				attribute.Int("ledger.sth_size", int(size)),
				attribute.String("ledger.root_hash", fmt.Sprintf("%x", root)),
			)
			trace.RecordSuccess(sthSpan)
			sthSpan.End()
			log.Printf("[ledger] sth_size=%d root=%x", size, root)
		}
	}
}

func sanitySeed(ctx context.Context, t *ledger.MemoryTrillian) error {
	for i := 0; i < 3; i++ {
		seedCtx, seedSpan := trace.StartInternalSpan(ctx,
			"sentinel-evidence-ledger",
			"ledger.Seed",
			trace.SpanTrust,
			trace.AttrEvidenceID.String("seed"),
			trace.AttrClassification.String(trace.ClassificationRESTRICTED),
			attribute.Int("seed.index", i),
		)
		idx, err := t.QueueLeaf(seedCtx, "seed", &ev.Envelope{
			Sequence:   uint64(i + 1),
			EvidenceID: "seed",
			DeviceID:   "seed",
		})
		if err != nil {
			trace.RecordError(seedSpan, err)
			seedSpan.End()
			return err
		}
		proof, err := t.Sequenced(seedCtx, idx)
		if err != nil {
			trace.RecordError(seedSpan, err)
			seedSpan.End()
			return err
		}
		seedSpan.SetAttributes(
			attribute.Int("ledger.leaf_index", int(proof.LeafIndex)),
			attribute.Int("ledger.proof_path_len", len(proof.AuditPath)),
		)
		trace.RecordSuccess(seedSpan)
		seedSpan.End()
		log.Printf("seeded leaf=%d proof_path_len=%d", proof.LeafIndex, len(proof.AuditPath))
	}
	return nil
}
