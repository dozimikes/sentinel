package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os/signal"
	"syscall"
	"time"

	"github.com/survetic/sentinel/internal/data/eventfabric"
	"github.com/survetic/sentinel/internal/data/provenance"
	"github.com/survetic/sentinel/internal/intelligence/fusion"
	"github.com/survetic/sentinel/internal/intelligence/uncertainty"
	"github.com/survetic/sentinel/internal/observability"
	api "github.com/survetic/sentinel/pkg/api"
	"github.com/survetic/sentinel/pkg/trace"
	"go.opentelemetry.io/otel/attribute"
)

func main() {
	listen := flag.String("listen", ":8080", "fusion engine listen addr")
	metrics := flag.String("metrics", ":9090", "prometheus /metrics addr")
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	traceCleanup, traceErr := trace.InitTracer(ctx, trace.DefaultTracerConfig("sentinel-fusion-engine"))
	if traceErr != nil {
		log.Printf("[TRACE] init warn (non-fatal): %v", traceErr)
	}
	defer traceCleanup()

	fab := eventfabric.NewInMemory()
	uc := uncertainty.NewEngine()
	uc.Calibrate("vehicle", uncertainty.CalibrationData{
		EntityClass:       "vehicle",
		BinEdges:          []float64{0, 0.5, 0.7, 0.85, 0.95, 1.0},
		EmpiricalAccuracy: []float64{0.48, 0.68, 0.82, 0.93},
		SampleCount:       5000,
	})
	fe := fusion.NewEngine(fusion.TierCentral, nil)
	producer := fab.Producer()
	consumer := fab.Consumer()
	_ = consumer.Subscribe(eventfabric.TopicDetections, "fusion-group")
	_ = provenance.GradeTable

	log.Printf("SENTINEL fusion-engine starting listen=%s metrics=%s", *listen, *metrics)
	log.Printf("  event_fabric=%T uncertainty_engine=%T fusion_engine=%T", fab, uc, fe)

	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	sampleIdx := 0

	for {
		select {
		case <-ctx.Done():
			log.Println("SENTINEL fusion-engine shutdown complete")
			return
		case tickTime := <-t.C:
			sampleIdx++

			fuseCtx, fuseSpan := trace.StartInternalSpan(ctx,
				"sentinel-fusion-engine",
				"fusion.tick",
				trace.SpanDataPlane,
				attribute.Int("tick.index", sampleIdx),
				attribute.String("tick.timestamp", tickTime.UTC().Format(time.RFC3339Nano)),
				trace.AttrMissionID.String("FUSION-PIPELINE-01"),
				trace.AttrClassification.String(trace.ClassificationSECRET),
			)

			obs := []*fusion.SensorObservation{
				{
					ID:              fmt.Sprintf("obs-%d-rad", sampleIdx),
					SensorID:        "radar-node-01",
					SensorModality:  "radar",
					EventClass:      "vehicle",
					Timestamp:       tickTime,
					ModelConfidence: 0.91,
					SensorHealth:    1.0,
					DataQuality:     0.95,
					TemporalReliab:  0.98,
					ZoneID:          "zone-alpha",
					ProvenanceGrade: api.ProvenanceGradeP0,
				},
				{
					ID:              fmt.Sprintf("obs-%d-eo", sampleIdx),
					SensorID:        "eoir-node-02",
					SensorModality:  "eoir",
					EventClass:      "vehicle",
					Timestamp:       tickTime,
					ModelConfidence: 0.88,
					SensorHealth:    0.95,
					DataQuality:     0.90,
					TemporalReliab:  0.95,
					ZoneID:          "zone-alpha",
					ProvenanceGrade: api.ProvenanceGradeP1,
				},
			}

			fuseOpCtx, fuseOpSpan := trace.StartInternalSpan(fuseCtx,
				"sentinel-fusion-engine",
				"engine.Fuse",
				trace.SpanIntel,
				attribute.Int("observations.count", len(obs)),
				trace.AttrPlane.String(string(trace.SpanIntel)),
			)
			res, err := fe.Fuse(fuseOpCtx, obs, nil)
			if err != nil {
				trace.RecordError(fuseOpSpan, err)
			}
			fuseOpSpan.End()

			if err == nil && res != nil {
				log.Printf("[fusion] fused event id=%s class=%s conf=%.3f agree=%d req_autonomy=%s",
					res.FusionEvent.FusionEventID,
					res.FusionEvent.EventClass,
					res.FusionEvent.Confidence,
					res.AgreeCount,
					res.FusionEvent.RequiredAutonomy,
				)

				produceCtx, produceSpan, kafkaHeaders := observability.StartKafkaProducerSpan(
					fuseCtx,
					"sentinel-fusion-engine",
					string(eventfabric.TopicTracks),
					res.FusionEvent.FusionEventID,
					trace.SpanDataPlane,
					trace.AttrSensorID.String("fusion-engine-central"),
					trace.AttrEvidenceID.String(res.FusionEvent.FusionEventID),
					attribute.String("fusion.event_class", res.FusionEvent.EventClass),
					attribute.Float64("fusion.confidence", res.FusionEvent.Confidence),
				)
				// Convert []byte header values to strings for the Produce API.
				strHeaders := make(map[string]string, len(kafkaHeaders))
				for k, v := range kafkaHeaders {
					strHeaders[k] = string(v)
				}
				produceErr := producer.Produce(produceCtx, eventfabric.TopicTracks, res.FusionEvent.FusionEventID, []byte(res.FusionEvent.EventClass), strHeaders)
				if produceErr != nil {
					trace.RecordError(produceSpan, produceErr)
				} else {
					trace.RecordSuccess(produceSpan)
				}
				produceSpan.End()

				trace.RecordSuccess(fuseSpan,
					attribute.String("fusion.event_id", res.FusionEvent.FusionEventID),
					attribute.Int("fusion.agree_count", res.AgreeCount),
					attribute.String("fusion.required_autonomy", string(res.FusionEvent.RequiredAutonomy)),
				)
			} else if err != nil {
				trace.RecordError(fuseSpan, err)
			}
			fuseSpan.End()
		}
	}
}
