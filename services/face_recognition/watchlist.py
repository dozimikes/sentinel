import time
import logging
import threading
import numpy as np
from typing import Dict, List, Optional, Any
from opentelemetry import trace as _otel_trace

import tracing as _tr

logger = logging.getLogger("sentinel.watchlist")
_TRACE_SERVICE = "sentinel-face-recognition"

# ─── Module-level military theatre context ────────────────────────────────────
import os as _os
_WL_PLANE           = "data"    # vector search and CRUD live in the data plane
_DEFAULT_MISSION_ID = _os.getenv("SENTINEL_MISSION_ID",       "MISSION-SOVEREIGN-NG")
_DEFAULT_CALLSIGN   = _os.getenv("SENTINEL_SERVICE_CALLSIGN", "WATCHLIST-ALPHA")
_DEFAULT_CLEARANCE  = _os.getenv("SENTINEL_SERVICE_CLEARANCE",
                                  "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY")
_DEFAULT_CLASSIFICATION = _os.getenv("SENTINEL_SERVICE_CLASSIFICATION", "TOP SECRET")


def _wl_mil_attrs(
    extra: Optional[Dict[str, Any]] = None,
    *,
    callsign: str = "",
    mission_id: str = "",
    clearance: str = "",
    classification: str = "",
    plane: str = "",
) -> Dict[str, Any]:
    """
    Compose the full SENTINEL military attribute set for a watchlist span.

    Five mandatory fields are always emitted — clearance, callsign, mission_id,
    classification, plane — so that every watchlist trace is filterable in
    Jaeger by all five dimensions.  Per-call values override module defaults.
    """
    attrs: Dict[str, Any] = {
        _tr.AttrPlane:          plane or _WL_PLANE,
        _tr.AttrMissionID:      mission_id or _DEFAULT_MISSION_ID,
        _tr.AttrCallsign:       callsign   or _DEFAULT_CALLSIGN,
        _tr.AttrClearance:      clearance  or _DEFAULT_CLEARANCE,
        _tr.AttrClassification: classification or _DEFAULT_CLASSIFICATION,
    }
    if extra:
        attrs.update(extra)
    return attrs


class WatchlistStore:
    def __init__(self) -> None:
        self._lock               = threading.Lock()
        self.targets:            Dict[str, Dict[str, Any]] = {}
        self.embeddings_matrix:  Optional[np.ndarray]      = None  # (N, 512) float32
        self.target_ids:         List[str]                 = []
        self._seed_default_targets()

    # ─── Seeding ──────────────────────────────────────────────────────────────

    def _seed_default_targets(self) -> None:
        """Seed deterministic unit-norm embeddings for the sovereign theater watchlist."""
        default_entries = [
            {
                "id":          "TGT-9042",
                "name":        "Bello Turji (Alias: Commander Alpha)",
                "threat_level":"CRITICAL (P0)",
                "category":    "High Value Individual",
                "aliases":     ["Kachalla", "Turji"],
                "sector":      "Zamfara / Shinkafi Operational Grid",
                "status":      "ACTIVE_WARRANT",
                "notes":       "Suspected movement along northwest corridor; primary Class-B watchlist priority.",
                "enrolled_at": "2026-08-10T08:30:00Z",
            },
            {
                "id":          "TGT-8120",
                "name":        "Ibrahim Dan-Kano",
                "threat_level":"HIGH (P1)",
                "category":    "Arms Courier / Logistical Cell",
                "aliases":     ["Dogo", "Al-Kano"],
                "sector":      "Lake Chad Basin / Baga Checkpoint",
                "status":      "SURVEILLANCE_FLAG",
                "notes":       "Identified in multi-sensor GSM SIGINT & drone optic intercept.",
                "enrolled_at": "2026-08-12T14:20:00Z",
            },
            {
                "id":          "TGT-7741",
                "name":        "Halima Usman (Alias: Zara)",
                "threat_level":"ELEVATED (P2)",
                "category":    "Financial Facilitator",
                "aliases":     ["Ummi", "Zara Finance"],
                "sector":      "Abuja Urban Transit Perimeter",
                "status":      "WATCH_NOTICE",
                "notes":       "Subject of interest for cross-border Hawala transaction mapping.",
                "enrolled_at": "2026-08-13T11:15:00Z",
            },
        ]
        for i, entry in enumerate(default_entries):
            rng = np.random.RandomState(42 + i * 137)
            emb = rng.randn(512).astype(np.float32)
            emb /= np.linalg.norm(emb)
            self.add_target(
                target_id=entry["id"],
                name=entry["name"],
                threat_level=entry["threat_level"],
                category=entry["category"],
                sector=entry["sector"],
                notes=entry["notes"],
                embedding=emb,
                aliases=entry["aliases"],
                photo_b64=None,
                enrolled_at=entry["enrolled_at"],
            )

    # ─── Index management ─────────────────────────────────────────────────────

    def _rebuild_index_locked(self) -> None:
        """Rebuild the embedding matrix. Caller MUST hold self._lock."""
        self.target_ids = list(self.targets.keys())
        if not self.target_ids:
            self.embeddings_matrix = None
            return
        vectors = [self.targets[tid]["embedding"] for tid in self.target_ids]
        self.embeddings_matrix = np.vstack(vectors).astype(np.float32)  # (N, 512) float32

    # ─── CRUD ─────────────────────────────────────────────────────────────────

    def add_target(
        self,
        target_id:    str,
        name:         str,
        threat_level: str,
        category:     str,
        sector:       str,
        notes:        str,
        embedding:    np.ndarray,
        aliases:      Optional[List[str]] = None,
        photo_b64:    Optional[str]       = None,
        enrolled_at:  Optional[str]       = None,
    ) -> Dict[str, Any]:
        """
        Add or update a watchlist target.  Embedding is normalised to unit-L2
        and stored as float32.  Returns the record dict without the embedding.
        """
        ctx = _otel_trace.get_current_span().get_span_context()
        if ctx.is_valid:
            span_ctx = _otel_trace.set_span_in_context(_otel_trace.get_current_span())
        else:
            span_ctx = None
        _, span = _tr.start_internal_span(
            span_ctx or _otel_trace.get_current_span(),
            _TRACE_SERVICE,
            "watchlist.add_target",
            _tr.PlaneData,
            _wl_mil_attrs(
                {
                    _tr.AttrAuditEvent:       "watchlist_target_add",
                    _tr.AttrTargetID:         str(target_id),
                    "watchlist.target_name":  name,
                    "watchlist.threat_level": threat_level,
                    "watchlist.category":     category,
                    "watchlist.sector":       sector,
                    _tr.AttrZone:             sector,
                    _tr.AttrRiskLevel:        threat_level.split(" ")[0] if " " in threat_level else threat_level,
                    _tr.AttrSLAExpectationMs: 500,
                    "sentinel.two_man_rule":  True,
                },
            ),
        )
        try:
            emb = np.array(embedding, dtype=np.float32).flatten()
            norm = np.linalg.norm(emb)
            if norm > 0:
                emb = emb / norm

            record: Dict[str, Any] = {
                "id":           target_id,
                "name":         name,
                "threat_level": threat_level,
                "category":     category,
                "sector":       sector,
                "notes":        notes,
                "aliases":      aliases or [],
                "photo_b64":    photo_b64,
                "enrolled_at":  enrolled_at or time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                "embedding":    emb,
            }

            with self._lock:
                self.targets[target_id] = record
                self._rebuild_index_locked()

            span.set_attribute("watchlist.total_size", len(self.targets))
            span.set_attribute("watchlist.embedding_dims", len(emb))
            _tr.record_success(span)
            return {k: v for k, v in record.items() if k != "embedding"}
        except Exception as exc:
            _tr.record_error(span, exc)
            raise
        finally:
            span.end()

    def delete_target(self, target_id: str) -> bool:
        with self._lock:
            if target_id not in self.targets:
                return False
            del self.targets[target_id]
            self._rebuild_index_locked()
        return True

    def list_all(self) -> List[Dict[str, Any]]:
        with self._lock:
            return [{k: v for k, v in t.items() if k != "embedding"}
                    for t in self.targets.values()]

    # ─── Search ───────────────────────────────────────────────────────────────

    def search(
        self,
        query_emb:     np.ndarray,
        top_k:         int   = 3,
        quality_score: float = 0.85,
        mode:          str   = "TRIAGE_BALANCED",
        pose_deviation: float = 0.0,
        threshold:     Optional[float] = None,
    ) -> List[Dict[str, Any]]:
        """
        Cosine-similarity search against the 512-dim ArcFace embedding vault.

        Returns a **List** of match dicts sorted by descending similarity,
        capped to top_k.  Only candidates at or above the calibrated threshold
        are included — no sub-threshold triage window.
        """
        from models import compute_adaptive_threshold, MODEL_METADATA

        cur_ctx = _otel_trace.get_current_span().get_span_context()
        span_ctx = _otel_trace.set_span_in_context(_otel_trace.get_current_span()) if cur_ctx.is_valid else None
        _, span = _tr.start_internal_span(
            span_ctx or _otel_trace.get_current_span(),
            _TRACE_SERVICE,
            "watchlist.vector_similarity_search",
            _tr.PlaneData,
            _wl_mil_attrs(
                {
                    _tr.AttrAuditEvent:              "biometric_vector_search",
                    "search.top_k":                  top_k,
                    "search.mode":                   mode,
                    "search.quality_score":          quality_score or 0.0,
                    "search.pose_deviation_deg":     pose_deviation,
                    "search.threshold_override":     threshold is not None,
                    "watchlist.size":                len(self.target_ids),
                    _tr.AttrRiskLevel:               "HIGH",
                    _tr.AttrSLAExpectationMs:        200,
                    # Recognition lives in data plane; classification matches service level
                    "biometric.embedding_dims":      512,
                    "biometric.algorithm":           "ArcFace_R100_WebFace600K",
                },
            ),
        )
        try:
            if threshold is not None:
                calibrated_threshold = float(threshold)
                calibration_meta = {"calibrated_threshold": calibrated_threshold, "override": True}
            else:
                calibrated_threshold, calibration_meta = compute_adaptive_threshold(
                    quality_score=quality_score,
                    mode=mode,
                    pose_deviation_deg=pose_deviation,
                )
            span.set_attribute("search.calibrated_threshold", round(calibrated_threshold, 4))

            with self._lock:
                if self.embeddings_matrix is None or len(self.target_ids) == 0:
                    span.set_attribute("search.result_count", 0)
                    span.set_attribute("search.index_empty", True)
                    _tr.record_success(span)
                    return []

                q = np.array(query_emb, dtype=np.float32).flatten()
                norm = np.linalg.norm(q)
                if norm > 0:
                    q = q / norm

                raw_scores: np.ndarray = self.embeddings_matrix.dot(q)
                similarities = ((raw_scores + 1.0) / 2.0).clip(0.0, 1.0)

                results: List[Dict[str, Any]] = []
                for idx, similarity in enumerate(similarities.tolist()):
                    if similarity < calibrated_threshold:
                        continue
                    tid    = self.target_ids[idx]
                    target = self.targets[tid]
                    results.append({
                        "target_id":            tid,
                        "name":                 target["name"],
                        "threat_level":         target["threat_level"],
                        "category":             target["category"],
                        "sector":               target["sector"],
                        "notes":                target["notes"],
                        "aliases":              target["aliases"],
                        "enrolled_at":          target["enrolled_at"],
                        "similarity":           round(similarity, 4),
                        "confidence_pct":       round(similarity * 100.0, 2),
                        "is_match":             True,
                        "calibrated_threshold": round(calibrated_threshold, 4),
                        "calibration":          calibration_meta,
                        "model_version":        MODEL_METADATA["model_version"],
                        "model_weights_digest": MODEL_METADATA["weights_digest"],
                        "quality_tier":         "TIER_1_OPTIMAL" if (quality_score or 0) > 0.8 else "TIER_2_DEGRADED",
                    })

            results.sort(key=lambda x: x["similarity"], reverse=True)
            final = results[:top_k]
            span.set_attribute("search.result_count", len(final))
            if final:
                span.set_attribute("search.best_similarity", float(final[0].get("similarity", 0.0)))
                span.set_attribute(_tr.AttrTargetID, str(final[0].get("target_id", "")))
                best_threat = str(final[0].get("threat_level", ""))
                span.set_attribute(_tr.AttrRiskLevel, best_threat.split(" ")[0] if " " in best_threat else best_threat)
            _tr.record_success(span)
            return final
        except Exception as exc:
            _tr.record_error(span, exc)
            raise
        finally:
            span.end()


    def enroll_target_pipeline(
        self,
        target_id:    str,
        name:         str,
        threat_level: str,
        category:     str,
        sector:       str,
        notes:        str,
        embedding:    np.ndarray,
        aliases:      Optional[List[str]] = None,
        photo_b64:    Optional[str]       = None,
        enrolled_at:  Optional[str]       = None,
        mission_id:   str = "",
        callsign:     str = "",
        clearance:    str = "",
    ) -> Dict[str, Any]:
        """
        Parent span for the complete watchlist enroll pipeline.

        Wraps `add_target` so Jaeger shows a single root span
        ``watchlist.enroll_pipeline`` with ``watchlist.add_target`` and
        ``watchlist.rebuild_index`` (if instrumented) nested beneath it.

        SENTINEL military attributes on this span are used as the canonical
        demo entry-point for the military_trace_demo.py workload.
        """
        cur_ctx = _otel_trace.get_current_span().get_span_context()
        span_ctx = _otel_trace.set_span_in_context(_otel_trace.get_current_span()) if cur_ctx.is_valid else None
        _, parent_span = _tr.start_internal_span(
            span_ctx or _otel_trace.get_current_span(),
            _TRACE_SERVICE,
            "watchlist.enroll_pipeline",
            _tr.PlaneData,
            _wl_mil_attrs(
                {
                    _tr.AttrAuditEvent:       "watchlist_enroll_pipeline",
                    _tr.AttrTargetID:         str(target_id),
                    "watchlist.target_name":  name,
                    "watchlist.threat_level": threat_level,
                    "watchlist.category":     category,
                    "watchlist.sector":       sector,
                    _tr.AttrZone:             sector,
                    _tr.AttrRiskLevel:        "CRITICAL",
                    _tr.AttrSLAExpectationMs: 1000,
                    "sentinel.two_man_rule":  True,
                    "sentinel.operation":     "WATCHLIST_ENROLL",
                },
                callsign=callsign,
                mission_id=mission_id,
                clearance=clearance,
            ),
        )
        try:
            result = self.add_target(
                target_id=target_id,
                name=name,
                threat_level=threat_level,
                category=category,
                sector=sector,
                notes=notes,
                embedding=embedding,
                aliases=aliases,
                photo_b64=photo_b64,
                enrolled_at=enrolled_at,
            )
            parent_span.set_attribute("watchlist.enroll_success", True)
            parent_span.set_attribute("watchlist.total_size", len(self.targets))
            _tr.record_success(parent_span)
            return result
        except Exception as exc:
            _tr.record_error(parent_span, exc)
            raise
        finally:
            parent_span.end()

    def recognize_pipeline(
        self,
        query_emb:      np.ndarray,
        top_k:          int   = 3,
        quality_score:  float = 0.85,
        mode:           str   = "TRIAGE_BALANCED",
        pose_deviation: float = 0.0,
        threshold:      Optional[float] = None,
        mission_id:     str = "",
        callsign:       str = "",
        clearance:      str = "",
        zone:           str = "",
    ) -> List[Dict[str, Any]]:
        """
        Parent span for the full recognition pipeline.

        Wraps `search` so that Jaeger shows a single root span
        ``watchlist.recognize_pipeline`` with the vector similarity child
        span nested beneath it.  Used as demo entry-point for the
        watchlist-recognize leg of military_trace_demo.py.
        """
        cur_ctx = _otel_trace.get_current_span().get_span_context()
        span_ctx = _otel_trace.set_span_in_context(_otel_trace.get_current_span()) if cur_ctx.is_valid else None
        _, parent_span = _tr.start_internal_span(
            span_ctx or _otel_trace.get_current_span(),
            _TRACE_SERVICE,
            "watchlist.recognize_pipeline",
            _tr.PlaneIntel,   # recognition result is intel-plane output
            _wl_mil_attrs(
                {
                    _tr.AttrAuditEvent:          "biometric_recognize_pipeline",
                    "search.top_k":              top_k,
                    "search.mode":               mode,
                    "search.quality_score":      quality_score or 0.0,
                    "search.pose_deviation_deg": pose_deviation,
                    _tr.AttrZone:                zone,
                    _tr.AttrRiskLevel:           "HIGH",
                    _tr.AttrSLAExpectationMs:    500,
                    "sentinel.operation":        "WATCHLIST_RECOGNIZE",
                },
                callsign=callsign,
                mission_id=mission_id,
                clearance=clearance,
                plane=_tr.PlaneIntel,
            ),
        )
        try:
            results = self.search(
                query_emb=query_emb,
                top_k=top_k,
                quality_score=quality_score,
                mode=mode,
                pose_deviation=pose_deviation,
                threshold=threshold,
            )
            parent_span.set_attribute("search.result_count", len(results))
            if results:
                parent_span.set_attribute("search.best_similarity", float(results[0].get("similarity", 0.0)))
                parent_span.set_attribute(_tr.AttrTargetID, str(results[0].get("target_id", "")))
                best_threat = str(results[0].get("threat_level", ""))
                parent_span.set_attribute(
                    _tr.AttrRiskLevel,
                    best_threat.split(" ")[0] if " " in best_threat else best_threat,
                )
            _tr.record_success(parent_span)
            return results
        except Exception as exc:
            _tr.record_error(parent_span, exc)
            raise
        finally:
            parent_span.end()


# Global watchlist singleton
watchlist_store = WatchlistStore()
