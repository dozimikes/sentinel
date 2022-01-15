import os
import time
import uuid
import hashlib
import logging
from typing import Dict, Any, List, Optional
from datetime import datetime, timezone, timedelta

try:
    from opentelemetry import trace as _otel_trace
    import tracing as _tr
    _TRACE_SERVICE = "sentinel-face-recognition"
    _HAS_OTEL = True
except ImportError:
    _HAS_OTEL = False

logger = logging.getLogger("sentinel.lawful_intercept")

# ─── Module-level military theatre context ────────────────────────────────────
import os as _os
_LI_PLANE           = "trust"   # lawful intercept lives in the trust plane
_DEFAULT_MISSION_ID = _os.getenv("SENTINEL_MISSION_ID",       "MISSION-SOVEREIGN-NG")
_DEFAULT_CALLSIGN   = _os.getenv("SENTINEL_SERVICE_CALLSIGN", "LI-GATEWAY-ALPHA")
_DEFAULT_CLEARANCE  = _os.getenv("SENTINEL_SERVICE_CLEARANCE",
                                  "TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY")
_DEFAULT_CLASSIFICATION = _os.getenv("SENTINEL_SERVICE_CLASSIFICATION", "TOP SECRET")


def _li_span_ctx():
    if not _HAS_OTEL:
        return None
    cur_ctx = _otel_trace.get_current_span().get_span_context()
    if cur_ctx.is_valid:
        return _otel_trace.set_span_in_context(_otel_trace.get_current_span())
    return None


def _li_mil_attrs(
    extra: Optional[Dict[str, Any]] = None,
    *,
    callsign: str = "",
    mission_id: str = "",
    clearance: str = "",
    classification: str = "",
) -> Dict[str, Any]:
    """
    Compose the full SENTINEL military attribute set for a lawful-intercept span.

    All five mandatory fields (clearance, callsign, mission_id, classification,
    plane) are always present.  Need-to-know is set to True for all LI spans
    since intercept content is inherently compartmentalised.
    """
    if not _HAS_OTEL:
        return {}
    attrs: Dict[str, Any] = {
        _tr.AttrPlane:          _LI_PLANE,
        _tr.AttrMissionID:      mission_id or _DEFAULT_MISSION_ID,
        _tr.AttrCallsign:       callsign   or _DEFAULT_CALLSIGN,
        _tr.AttrClearance:      clearance  or _DEFAULT_CLEARANCE,
        _tr.AttrClassification: classification or _DEFAULT_CLASSIFICATION,
        _tr.AttrNeedToKnow:     True,
    }
    if extra:
        attrs.update(extra)
    return attrs

# ─── Delivery Gate ────────────────────────────────────────────────────────────
# False = DORMANT (design-only, no HI2/HI3 data leaves the system)
# True  = requires SENTINEL_LI_ACTIVE=true in environment AND a valid loaded warrant
_LI_DELIVERY_ACTIVE: bool = os.getenv("SENTINEL_LI_ACTIVE", "false").lower() == "true"

if _LI_DELIVERY_ACTIVE:
    logger.warning(
        "LAWFUL_INTERCEPT: HI2/HI3 delivery is ACTIVE. "
        "Ensure a valid judicial warrant is loaded before any IRI or CC dispatch."
    )
else:
    logger.info(
        "LAWFUL_INTERCEPT: Module is DORMANT. "
        "Set SENTINEL_LI_ACTIVE=true to enable HI2/HI3 delivery (requires loaded warrant)."
    )


class ETSILawfulInterceptGateway:
    """
    Standardized ETSI TS 102 232-1 Lawful Intercept Handover Gateway.

    Architecture: DORMANT by default. HI1 (warrant management) is always available for
    judicial provisioning. HI2 (IRI metadata) and HI3 (CC content delivery) only dispatch
    when _LI_DELIVERY_ACTIVE is True AND a valid ACTIVE warrant exists for the LIID.

    This separation means the system can be architecturally audited, tested with synthetic
    data, and judicially provisioned — without any real intercepted data being forwarded
    to a LEMF until explicitly authorised.
    """

    def __init__(self):
        # In-memory stores for active warrants (HI1), IRI records (HI2), and CC streams (HI3)
        self.warrants: Dict[str, Dict[str, Any]] = {
            "LIID-NG-FCT-2026-0814-01": {
                "liid": "LIID-NG-FCT-2026-0814-01",
                "target_id": "TGT-9042",
                "target_name": "POI-ALPHA-7 (Bello Turji)",
                "phone": "+234-803-914-8821",
                "imsi": "621200948192841",
                "imei": "864920049281920",
                "warrant_ref": "FHC/ABJ/CR/2026/891",
                "court_jurisdiction": "Federal High Court of Nigeria — Abuja Judicial Division",
                "issuing_authority": "Office of the National Security Adviser (ONSA)",
                "authorized_by": "COMMANDER-ALPHA",
                "lawful_basis": "LEGAL_WARRANT_INTERCEPT_REG_2019",
                "intercept_type": "ALL", # ALL | IRI_ONLY | CC_ONLY
                "status": "ACTIVE",
                "issued_at": "2026-08-14T08:00:00Z",
                "expires_at": "2026-11-12T08:00:00Z"
            },
            "LIID-NG-BOR-2026-0814-02": {
                "liid": "LIID-NG-BOR-2026-0814-02",
                "target_id": "TGT-8120",
                "target_name": "Ibrahim Dan-Kano",
                "phone": "+234-814-772-0091",
                "imsi": "621200381920194",
                "imei": "358902049182901",
                "warrant_ref": "FHC/MIU/CR/2026/412",
                "court_jurisdiction": "Federal High Court of Nigeria — Maiduguri Judicial Division",
                "issuing_authority": "Joint Task Force (Operation Hadin Kai)",
                "authorized_by": "COMMANDER-ALPHA",
                "lawful_basis": "TERRORISM_PREVENTION_ACT_SEC45",
                "intercept_type": "ALL",
                "status": "ACTIVE",
                "issued_at": "2026-08-14T09:00:00Z",
                "expires_at": "2026-11-12T09:00:00Z"
            }
        }

        self.iri_records: List[Dict[str, Any]] = [
            {
                "id": "IRI-EVT-9001",
                "liid": "LIID-NG-FCT-2026-0814-01",
                "correlation_id": "CID-CALL-20260815-001",
                "event_type": "CALL_ESTABLISHED",
                "source_msisdn": "+234-803-914-8821",
                "dest_msisdn": "+234-814-772-0091",
                "imsi": "621200948192841",
                "imei": "864920049281920",
                "cell_cgi": "621-02-4012-9812 (Baga North Mast Alpha)",
                "duration_seconds": 42,
                "asn1_der_hex": "304802010104184C4949442D4E472D4643542D323032362D303831342D3031020102040E2B32333438303339313438383231040E2B32333438313437373230303931",
                "delivery_status": "DELIVERED_LEMF_HI2",
                "timestamp": "2026-08-15T04:25:00Z"
            }
        ]

        self.cc_records: List[Dict[str, Any]] = [
            {
                "id": "CC-PAYLOAD-9001",
                "liid": "LIID-NG-FCT-2026-0814-01",
                "correlation_id": "CID-CALL-20260815-001",
                "payload_direction": "MO", # Mobile Originated
                "media_type": "VOICE_AMR_WB_16KHZ",
                "duration_seconds": 42,
                "encrypted_payload_b64": "U0VOVElORUxfRU5DUllQVEVEX0FDVFVBTF9DQUxMX0FVRElPX0ZFRUQ=",
                "icv_tag": "9a7f3e12c8b041e2a5f789d0e1234567",
                "transcript_decrypted": "Move Convoy Bravo past the secondary checkpoint before sunrise.",
                "delivery_status": "STREAMED_LEMF_HI3",
                "timestamp": "2026-08-15T04:25:00Z"
            }
        ]

    # ─── HI1: Warrant Lifecycle Administration ────────────────────────────────

    def provision_warrant(
        self,
        target_id: str,
        target_name: str,
        phone: str,
        imsi: str,
        imei: str,
        warrant_ref: str,
        court_jurisdiction: str,
        authorized_by: str,
        duration_days: int = 90
    ) -> Dict[str, Any]:
        """Provisions a judicial interception warrant onto the HI1 interface."""
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _li_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "li.hi1.provision_warrant",
                _tr.PlaneTrust,
                _li_mil_attrs(
                    {
                        _tr.AttrAuditEvent:       "lawful_intercept_hi1_warrant",
                        _tr.AttrClassification:   _tr.ClassTopSecret,
                        _tr.AttrTargetID:         target_id,
                        "li.warrant_ref":         warrant_ref,
                        "li.court_jurisdiction":  court_jurisdiction,
                        "li.authorized_by":       authorized_by,
                        "li.duration_days":       duration_days,
                        "li.handover":            "HI1",
                        "li.intercept_standard":  "ETSI_TS_102_232_1",
                        "li.legal_framework":     "NDPA_2023_SEC45",
                        _tr.AttrRiskLevel:        "CRITICAL",
                        _tr.AttrSLAExpectationMs: 1000,
                        "sentinel.two_man_rule":  True,
                    },
                    callsign=authorized_by,
                ),
            )
        try:
            liid = f"LIID-NG-MOD-{datetime.now(tz=timezone.utc).strftime('%Y%m%d')}-{uuid.uuid4().hex[:4].upper()}"
            now = datetime.now(tz=timezone.utc)
            expires_at = now + timedelta(days=duration_days)

            warrant = {
                "liid": liid,
                "target_id": target_id,
                "target_name": target_name,
                "phone": phone,
                "imsi": imsi,
                "imei": imei,
                "warrant_ref": warrant_ref,
                "court_jurisdiction": court_jurisdiction,
                "issuing_authority": "National Security Surveillance Authority",
                "authorized_by": authorized_by,
                "lawful_basis": "NDPA_2023_SEC45_NATIONAL_DEFENSE",
                "intercept_type": "ALL",
                "status": "ACTIVE",
                "issued_at": now.isoformat(),
                "expires_at": expires_at.isoformat()
            }
            self.warrants[liid] = warrant
            logger.info(f"HI1_WARRANT_PROVISIONED: liid={liid} target={target_name} warrant_ref={warrant_ref}")
            if span:
                span.set_attribute("li.liid", liid)
                span.set_attribute("li.issued_at", warrant["issued_at"])
                span.set_attribute("li.expires_at", warrant["expires_at"])
                _tr.record_success(span)
            return {"success": True, "warrant": warrant}
        except Exception as exc:
            if span:
                _tr.record_error(span, exc)
            raise
        finally:
            if span:
                span.end()

    def list_warrants(self) -> List[Dict[str, Any]]:
        return list(self.warrants.values())

    # ─── HI2: Intercept Related Information (IRI Metadata) ─────────────────────

    def dispatch_iri_event(
        self,
        liid: str,
        event_type: str,
        source_msisdn: str,
        dest_msisdn: str,
        imsi: Optional[str] = None,
        imei: Optional[str] = None,
        cell_cgi: Optional[str] = None,
        duration_seconds: int = 0
    ) -> Dict[str, Any]:
        """
        HI2: Formats an ETSI TS 102 232-2 IRI metadata record and optionally forwards
        it to LEMF. In DORMANT mode the record is staged internally only; no data leaves
        the system until SENTINEL_LI_ACTIVE=true AND a valid warrant is present.
        """
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _li_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "li.hi2.dispatch_iri",
                _tr.PlaneTrust,
                _li_mil_attrs(
                    {
                        _tr.AttrAuditEvent:       "lawful_intercept_hi2_iri",
                        _tr.AttrClassification:   _tr.ClassTopSecret,
                        "li.liid":                liid,
                        "li.event_type":          event_type,
                        "li.handover":            "HI2",
                        "li.delivery_gate":       _LI_DELIVERY_ACTIVE,
                        "li.intercept_standard":  "ETSI_TS_102_232_2",
                        "li.source_msisdn_hash":  hashlib.sha256(source_msisdn.encode()).hexdigest()[:16],
                        _tr.AttrRiskLevel:        "HIGH",
                        _tr.AttrSLAExpectationMs: 500,
                    },
                ),
            )
        try:
            warrant = self.warrants.get(liid)
            if not warrant or warrant.get("status") != "ACTIVE":
                if span:
                    span.set_attribute("li.error", "warrant_inactive")
                    _tr.record_success(span)
                return {"success": False, "error": f"HI1 Warrant '{liid}' is invalid or expired."}

            event_id = f"IRI-{uuid.uuid4().hex[:8].upper()}"
            correlation_id = f"CID-{datetime.now(tz=timezone.utc).strftime('%Y%m%d%H%M')}-{uuid.uuid4().hex[:4].upper()}"
            now_iso = datetime.now(tz=timezone.utc).isoformat()

            raw_token = f"{liid}|{event_type}|{source_msisdn}|{dest_msisdn}|{now_iso}".encode("utf-8")
            asn1_der_hex = "30" + hex(len(raw_token))[2:].zfill(2) + raw_token.hex().upper()

            delivery_status = (
                "DELIVERED_LEMF_HI2" if _LI_DELIVERY_ACTIVE
                else "QUEUED_DORMANT_PENDING_LI_ACTIVATION"
            )

            iri_record = {
                "id": event_id,
                "liid": liid,
                "correlation_id": correlation_id,
                "event_type": event_type,
                "source_msisdn": source_msisdn,
                "dest_msisdn": dest_msisdn,
                "imsi": imsi or warrant.get("imsi"),
                "imei": imei or warrant.get("imei"),
                "cell_cgi": cell_cgi or "621-02-4012-9812 (Baga North Mast Alpha)",
                "duration_seconds": duration_seconds,
                "asn1_der_hex": asn1_der_hex,
                "delivery_status": delivery_status,
                "timestamp": now_iso
            }
            self.iri_records.insert(0, iri_record)
            logger.info(
                f"HI2_IRI_STAGED: liid={liid} event={event_type} src={source_msisdn} "
                f"delivery={delivery_status}"
            )
            if span:
                span.set_attribute("li.iri_event_id", event_id)
                span.set_attribute("li.correlation_id", correlation_id)
                span.set_attribute("li.delivery_status", delivery_status)
                span.set_attribute(_tr.AttrTargetID, warrant.get("target_id", ""))
                _tr.record_success(span)
            return {"success": True, "iri_record": iri_record, "delivery_gate_active": _LI_DELIVERY_ACTIVE}
        except Exception as exc:
            if span:
                _tr.record_error(span, exc)
            raise
        finally:
            if span:
                span.end()

    # ─── HI3: Content of Communication (CC Payloads) ──────────────────────────

    def deliver_cc_payload(
        self,
        liid: str,
        correlation_id: str,
        payload_direction: str,
        transcript: str,
        media_type: str = "VOICE_AMR_WB_16KHZ",
        duration_seconds: int = 15
    ) -> Dict[str, Any]:
        """
        HI3: Formats an ETSI TS 102 232-1 CC record and optionally streams it to LEMF.
        In DORMANT mode, content is staged for audit purposes but NOT forwarded externally.
        Content-of-communication delivery requires judicial warrant + SENTINEL_LI_ACTIVE=true.
        """
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _li_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "li.hi3.deliver_cc",
                _tr.PlaneTrust,
                _li_mil_attrs(
                    {
                        _tr.AttrAuditEvent:          "lawful_intercept_hi3_cc",
                        _tr.AttrClassification:      _tr.ClassTopSecret,
                        "li.liid":                   liid,
                        "li.correlation_id":         correlation_id,
                        "li.payload_direction":      payload_direction,
                        "li.media_type":             media_type,
                        "li.handover":               "HI3",
                        "li.delivery_gate":          _LI_DELIVERY_ACTIVE,
                        "li.intercept_standard":     "ETSI_TS_102_232_1",
                        "li.content_hash":           hashlib.sha256(
                                                         transcript.encode()
                                                     ).hexdigest()[:16],
                        _tr.AttrRiskLevel:           "CRITICAL",
                        _tr.AttrSLAExpectationMs:    500,
                        "sentinel.two_man_rule":     True,
                    },
                ),
            )
        try:
            warrant = self.warrants.get(liid)
            if not warrant or warrant.get("status") != "ACTIVE":
                if span:
                    span.set_attribute("li.error", "warrant_inactive")
                    _tr.record_success(span)
                return {"success": False, "error": f"HI1 Warrant '{liid}' is invalid or expired."}

            cc_id = f"CC-{uuid.uuid4().hex[:8].upper()}"
            now_iso = datetime.now(tz=timezone.utc).isoformat()
            icv = hashlib.sha256(f"{liid}:{correlation_id}:{transcript}".encode("utf-8")).hexdigest()[:32]

            delivery_status = (
                "STREAMED_LEMF_HI3" if _LI_DELIVERY_ACTIVE
                else "STAGED_DORMANT_PENDING_LI_ACTIVATION"
            )

            cc_record = {
                "id": cc_id,
                "liid": liid,
                "correlation_id": correlation_id,
                "payload_direction": payload_direction,
                "media_type": media_type,
                "duration_seconds": duration_seconds,
                "encrypted_payload_b64": "U0VOVElORUxfRU5DUllQVEVEX0FDVFVBTF9DQUxMX0FVRElPX0ZFRUQ=",
                "icv_tag": icv,
                "transcript_decrypted": transcript,
                "delivery_status": delivery_status,
                "timestamp": now_iso
            }
            self.cc_records.insert(0, cc_record)
            logger.info(
                f"HI3_CC_STAGED: liid={liid} cid={correlation_id} dir={payload_direction} "
                f"delivery={delivery_status}"
            )
            if span:
                span.set_attribute("li.cc_id", cc_id)
                span.set_attribute("li.delivery_status", delivery_status)
                span.set_attribute("li.duration_seconds", duration_seconds)
                span.set_attribute(_tr.AttrTargetID, warrant.get("target_id", ""))
                _tr.record_success(span)
            return {"success": True, "cc_record": cc_record, "delivery_gate_active": _LI_DELIVERY_ACTIVE}
        except Exception as exc:
            if span:
                _tr.record_error(span, exc)
            raise
        finally:
            if span:
                span.end()

    def get_lemf_feed(self) -> Dict[str, Any]:
        """Returns the unified monitoring snapshot for the Law Enforcement Monitoring Facility."""
        span = None
        if _HAS_OTEL:
            _, span = _tr.start_internal_span(
                _li_span_ctx() or _otel_trace.get_current_span(),
                _TRACE_SERVICE,
                "li.lemf.get_feed",
                _tr.PlaneTrust,
                _li_mil_attrs(
                    {
                        _tr.AttrAuditEvent:       "lawful_intercept_lemf_snapshot",
                        _tr.AttrClassification:   _tr.ClassTopSecret,
                        "li.delivery_gate":       _LI_DELIVERY_ACTIVE,
                        "li.handover":            "LEMF_MONITOR",
                        "li.intercept_standard":  "ETSI_TS_102_232_1",
                        _tr.AttrRiskLevel:        "MEDIUM",
                        _tr.AttrSLAExpectationMs: 1000,
                    },
                ),
            )
        try:
            active_count = len([w for w in self.warrants.values() if w["status"] == "ACTIVE"])
            result = {
                "standards": ["ETSI TS 102 232-1 (IP Handover)", "ETSI TS 102 232-2 (IRI Service Profile)"],
                "legal_framework": "Nigerian Lawful Interception Regulations (2019) / Cybercrime Act 2024",
                "delivery_gate": {
                    "active": _LI_DELIVERY_ACTIVE,
                    "status": "LIVE_DELIVERY_ENABLED" if _LI_DELIVERY_ACTIVE else "DORMANT_DESIGN_ONLY",
                    "activation_requirement": "SENTINEL_LI_ACTIVE=true env var + loaded judicial warrant",
                    "compliance_note": "HI2/HI3 delivery is intentionally disabled until a court warrant is "
                                       "formally loaded (HI1) and the delivery gate is opened by a Super-authorised "
                                       "administrator in compliance with NDPA 2023 and Interception Regs 2019."
                },
                "active_warrants_count": active_count,
                "warrants": list(self.warrants.values()),
                "iri_metadata_feed": self.iri_records[:20],
                "cc_content_feed": self.cc_records[:20]
            }
            if span:
                span.set_attribute("li.active_warrants", active_count)
                span.set_attribute("li.iri_count", len(self.iri_records))
                span.set_attribute("li.cc_count", len(self.cc_records))
                _tr.record_success(span)
            return result
        except Exception as exc:
            if span:
                _tr.record_error(span, exc)
            raise
        finally:
            if span:
                span.end()


    def intercept_pipeline(
        self,
        liid:             str,
        event_type:       str,
        source_msisdn:    str,
        dest_msisdn:      str,
        transcript:       str,
        imsi:             Optional[str] = None,
        imei:             Optional[str] = None,
        cell_cgi:         Optional[str] = None,
        duration_seconds: int = 15,
        mission_id:       str = "",
        callsign:         str = "",
        clearance:        str = "",
    ) -> Dict[str, Any]:
        """
        Parent span for the complete LI intercept pipeline: HI2 IRI dispatch
        followed by HI3 CC delivery.

        This is the canonical entry-point traced in military_trace_demo.py for
        the LI warrant → evidence append leg.  The parent span
        ``li.intercept_pipeline`` appears as the root in Jaeger with
        ``li.hi2.dispatch_iri`` and ``li.hi3.deliver_cc`` nested beneath it.

        SENTINEL military attributes (clearance, callsign, mission_id,
        classification, plane) propagate to all child spans via OTel context.
        """
        if not _HAS_OTEL:
            # Fallback: run both steps without spans
            iri = self.dispatch_iri_event(
                liid, event_type, source_msisdn, dest_msisdn,
                imsi=imsi, imei=imei, cell_cgi=cell_cgi,
            )
            cc = self.deliver_cc_payload(
                liid, f"CID-{int(time.time())}", "MO", transcript,
                duration_seconds=duration_seconds,
            )
            return {"iri": iri, "cc": cc}

        _, parent_span = _tr.start_internal_span(
            _li_span_ctx() or _otel_trace.get_current_span(),
            _TRACE_SERVICE,
            "li.intercept_pipeline",
            _tr.PlaneTrust,
            _li_mil_attrs(
                {
                    _tr.AttrAuditEvent:       "lawful_intercept_pipeline",
                    _tr.AttrClassification:   _tr.ClassTopSecret,
                    "li.liid":                liid,
                    "li.event_type":          event_type,
                    "li.delivery_gate":       _LI_DELIVERY_ACTIVE,
                    "li.intercept_standard":  "ETSI_TS_102_232_1_AND_2",
                    _tr.AttrRiskLevel:        "CRITICAL",
                    _tr.AttrSLAExpectationMs: 1500,
                    "sentinel.two_man_rule":  True,
                    "sentinel.operation":     "LI_INTERCEPT_PIPELINE",
                },
                callsign=callsign,
                mission_id=mission_id,
                clearance=clearance,
            ),
        )
        try:
            iri_result = self.dispatch_iri_event(
                liid=liid,
                event_type=event_type,
                source_msisdn=source_msisdn,
                dest_msisdn=dest_msisdn,
                imsi=imsi,
                imei=imei,
                cell_cgi=cell_cgi,
                duration_seconds=duration_seconds,
            )
            iri_ok = iri_result.get("success", False)
            parent_span.set_attribute("li.iri_dispatched", iri_ok)

            cc_result = {"success": False}
            if iri_ok:
                correlation_id = iri_result.get("iri_record", {}).get("correlation_id",
                                                                       f"CID-{int(time.time())}")
                cc_result = self.deliver_cc_payload(
                    liid=liid,
                    correlation_id=correlation_id,
                    payload_direction="MO",
                    transcript=transcript,
                    duration_seconds=duration_seconds,
                )
            parent_span.set_attribute("li.cc_delivered", cc_result.get("success", False))
            _tr.record_success(parent_span)
            return {"iri": iri_result, "cc": cc_result}
        except Exception as exc:
            _tr.record_error(parent_span, exc)
            raise
        finally:
            parent_span.end()


# Global singleton instance
li_gateway = ETSILawfulInterceptGateway()
