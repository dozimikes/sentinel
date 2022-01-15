/**
 * SENTINEL SIGINT Call Tracing Panel
 * ====================================
 * Full real-time GSM/SS7 call intelligence dashboard for military demo.
 *
 * Features:
 *   - Live SSE feed from /api/v1/sigint/stream (no polling)
 *   - Active calls HUD with live duration counter, waveform, transcript
 *   - CDR timeline (all intercepted calls, scrollable)
 *   - IMSI/IMEI tracker — passive device detection log
 *   - SS7 probe log — MAP-SRI/ATI/PSI intercepts
 *   - Tower attribution panel — which target is on which tower
 *   - Per-target signal strength gauge (RSSI / SNR / BER)
 *   - Threat alert feed with severity badges
 *   - Audio: ring tone, connect chirp, transcript speech synthesis
 */

import React, { useState, useEffect, useRef, useCallback, useMemo } from 'react';
import {
  PhoneCall, PhoneOff, PhoneIncoming, Radio, Satellite,
  Signal, AlertTriangle, Activity, Database, Network,
  MapPin, Clock, Shield, Zap, Eye, TowerControl,
  ChevronRight, ChevronDown, Volume2, VolumeX, Wifi, WifiOff,
  RefreshCw, Download, Filter, Search, X,
  ArrowUpRight, ArrowDownLeft, BarChart2, GitBranch, Layers,
  Lock, Tag, AlertOctagon, Info
} from 'lucide-react';
import { wiretapAudio } from '../utils/wiretapAudio.js';

// ── Constants ─────────────────────────────────────────────────────────────────

const RISK_COLOR  = { CRITICAL: '#ef4444', HIGH: '#f59e0b', MEDIUM: '#06b6d4', LOW: '#22c55e' };
const STATE_COLOR = { ACTIVE_CALL: '#22c55e', RINGING: '#f59e0b', ENDED: '#94a3b8', IDLE: '#334155' };
const STATE_LABEL = { ACTIVE_CALL: 'ACTIVE', RINGING: 'RINGING', ENDED: 'ENDED', IDLE: 'IDLE' };

const RAT_BADGE = { '4G LTE': '#06b6d4', '3G UMTS': '#8b5cf6', '2G GSM': '#f59e0b' };

const API_BASE    = 'http://127.0.0.1:8000';
const JAEGER_BASE = typeof window !== 'undefined'
  ? (window.__SENTINEL_JAEGER_URL__ || 'http://127.0.0.1:16686')
  : 'http://127.0.0.1:16686';

// ── Distributed Traces constants ──────────────────────────────────────────────

/** Maps sentinel.plane attribute values → display colour */
const PLANE_COLOR = {
  trust: '#8b5cf6',
  data:  '#06b6d4',
  intel: '#f59e0b',
  edge:  '#22c55e',
  fleet: '#3b82f6',
};
const PLANE_LABEL = {
  trust: 'TRUST',
  data:  'DATA',
  intel: 'INTEL',
  edge:  'EDGE',
  fleet: 'FLEET',
};
const SPAN_STATUS_COLOR = { OK: '#22c55e', ERROR: '#ef4444', UNSET: '#94a3b8' };

/** Clearance level → badge colour */
const CLEARANCE_COLOR = {
  'TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY': '#ef4444',
  'TOP SECRET':          '#ef4444',
  'SECRET // SOVEREIGN': '#f59e0b',
  'SECRET':              '#f59e0b',
  'CONFIDENTIAL':        '#06b6d4',
  'RESTRICTED':          '#22c55e',
  'UNCLASSIFIED':        '#94a3b8',
};

/** Known SENTINEL service names shown in the trace list */
const SERVICE_TAGS = {
  'sentinel-face-recognition': { color: '#8b5cf6', label: 'FACE-RECOG' },
  'sentinel-analyst-api':      { color: '#06b6d4', label: 'ANALYST-API' },
  'sentinel-fusion-engine':    { color: '#f59e0b', label: 'FUSION' },
  'sentinel-evidence-ledger':  { color: '#22c55e', label: 'EVIDENCE' },
  'sentinel-policy-enforcer':  { color: '#3b82f6', label: 'POLICY' },
  'sentinel-fleet-controller': { color: '#ec4899', label: 'FLEET' },
};

const TRACE_PAGE_SIZE = 20;

// ── Signal Bar Component ──────────────────────────────────────────────────────

function SignalBars({ rssi }) {
  const level = rssi > -70 ? 5 : rssi > -80 ? 4 : rssi > -90 ? 3 : rssi > -100 ? 2 : 1;
  return (
    <div style={{ display: 'flex', alignItems: 'flex-end', gap: '2px', height: '14px' }}>
      {[1,2,3,4,5].map(b => (
        <div key={b} style={{
          width: '3px',
          height: `${b * 2 + 4}px`,
          borderRadius: '1px',
          background: b <= level ? '#22c55e' : 'rgba(255,255,255,0.12)',
        }} />
      ))}
    </div>
  );
}

// ── Live Waveform ─────────────────────────────────────────────────────────────

function LiveWaveform({ active, audioLevel }) {
  const bars = [4,14,8,22,18,12,20,9,16,24,7,19,11,15,23,10,18,13,21,6];
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (!active) return;
    const t = setInterval(() => setTick(n => n + 1), 120);
    return () => clearInterval(t);
  }, [active]);
  return (
    <div style={{
      height: '28px', background: 'rgba(0,0,0,0.4)', borderRadius: '4px',
      display: 'flex', alignItems: 'center', justifyContent: 'space-around',
      padding: '0 6px', gap: '1px',
    }}>
      {bars.map((h, i) => (
        <div key={i} style={{
          width: '2px',
          height: active
            ? `${audioLevel > 0 ? Math.min(24, audioLevel * (i+1) % 24 + 3) : (h * ((tick % 5) + 1)) % 24 + 3}px`
            : '3px',
          background: active ? '#4ade80' : 'rgba(255,255,255,0.1)',
          borderRadius: '1px',
          transition: 'height 0.1s ease',
        }} />
      ))}
    </div>
  );
}

// ── Duration timer ────────────────────────────────────────────────────────────

function useDuration(startMs) {
  const [elapsed, setElapsed] = useState(0);
  useEffect(() => {
    if (!startMs) return;
    const t = setInterval(() => setElapsed(Math.floor((Date.now() - startMs) / 1000)), 1000);
    return () => clearInterval(t);
  }, [startMs]);
  return elapsed;
}

function fmtDuration(s) {
  const m = Math.floor(s / 60), sec = s % 60;
  return `${String(m).padStart(2,'0')}:${String(sec).padStart(2,'0')}`;
}

// ── Main Component ────────────────────────────────────────────────────────────

export default function CallTracingPanel({ adminSession, permissions }) {
  // SSE connection state
  const [connected, setConnected]       = useState(false);
  const [eventCount, setEventCount]     = useState(0);
  const esRef                           = useRef(null);

  // Call data
  const [activeCalls, setActiveCalls]   = useState({});   // call_id -> {cdr, transcript[], startMs}
  const [cdrLog,      setCdrLog]        = useState([]);   // full CDR timeline
  const [imsiLog,     setImsiLog]       = useState([]);   // IMSI/device detections
  const [ss7Log,      setSs7Log]        = useState([]);   // SS7 probe log
  const [alerts,      setAlerts]        = useState([]);   // threat alerts
  const [towers,      setTowers]        = useState({});   // tower_id -> {targets[]}
  const [callStartTimes, setCallStartTimes] = useState({});

  // UI state
  const [activeTab,   setActiveTab]     = useState('calls');
  const [audioEnabled, setAudioEnabled] = useState(true);
  const [searchQ,     setSearchQ]       = useState('');
  const [selectedCall, setSelectedCall] = useState(null);

  // Distributed Traces UI state
  const [traceList,      setTraceList]      = useState([]);
  const [traceLoading,   setTraceLoading]   = useState(false);
  const [traceError,     setTraceError]     = useState('');
  const [tracePage,      setTracePage]      = useState(0);
  const [traceTotal,     setTraceTotal]     = useState(0);
  const [traceSearch,    setTraceSearch]    = useState('');
  const [traceService,   setTraceService]   = useState('');
  const [tracePlane,     setTracePlane]     = useState('');
  const [traceMinDurMs,  setTraceMinDurMs]  = useState('');
  const [traceRisk,      setTraceRisk]      = useState('');
  const [selectedTrace,  setSelectedTrace]  = useState(null);
  const [spanCollapsed,  setSpanCollapsed]  = useState({});
  const [selectedSpan,   setSelectedSpan]   = useState(null);

  const token = adminSession?.token;

  // ── Jaeger API client (Distributed Traces) ──────────────────────────────────

  const fetchTraces = useCallback(async (page = 0, reset = false) => {
    if (reset) { setTraceList([]); setSelectedTrace(null); setSelectedSpan(null); }
    setTraceLoading(true);
    setTraceError('');
    try {
      const params = new URLSearchParams();
      if (traceService) params.set('service', traceService);
      if (traceSearch)  params.set('operation', traceSearch);
      if (traceMinDurMs) params.set('minDuration', `${traceMinDurMs}ms`);
      params.set('limit', String(TRACE_PAGE_SIZE));
      params.set('lookback', '1h');

      const resp = await fetch(`${JAEGER_BASE}/api/traces?${params.toString()}`, {
        headers: token ? { 'Authorization': `Bearer ${token}` } : {},
      });
      if (!resp.ok) throw new Error(`Jaeger HTTP ${resp.status}`);
      const { data } = await resp.json();

      const mapped = (data || []).map(t => {
        const spans = t.spans || [];
        const traceID = t.traceID;
        const startTime = Math.min(...spans.map(s => s.startTime)) / 1000;
        const endTime   = Math.max(...spans.map(s => s.startTime + s.duration)) / 1000;
        const durationMs = endTime - startTime;

        const svcSet = new Set(spans.map(s => s.process?.serviceName).filter(Boolean));
        const tags = Object.fromEntries(
          (spans[0]?.tags || []).map(tag => [tag.key, tag.type === 'bool' ? tag.value : tag.value])
        );
        const allTags = {};
        spans.forEach(s => (s.tags || []).forEach(t => { allTags[t.key] = t.type === 'bool' ? t.value : t.value; }));

        return {
          traceID,
          startTimeMs: startTime,
          durationMs,
          spanCount: spans.length,
          services: Array.from(svcSet),
          plane: allTags['sentinel.plane'] || tags['sentinel.plane'] || '',
          risk:  allTags['sentinel.risk_level'] || tags['sentinel.risk_level'] || '',
          clearance: allTags['sentinel.clearance'] || tags['sentinel.clearance'] || '',
          mission_id: allTags['sentinel.mission_id'] || tags['sentinel.mission_id'] || '',
          callsign: allTags['sentinel.callsign'] || tags['sentinel.callsign'] || '',
          classification: allTags['sentinel.classification'] || tags['sentinel.classification'] || '',
          rootOperation: spans[0]?.operationName || spans.find(s => !s.references?.length)?.operationName || '(root)',
          rawTrace: t,
        };
      }).filter(tr => {
        if (tracePlane && tr.plane !== tracePlane) return false;
        if (traceRisk  && tr.risk  !== traceRisk)  return false;
        return true;
      });

      setTraceTotal(mapped.length);
      setTraceList(mapped.slice(page * TRACE_PAGE_SIZE, (page + 1) * TRACE_PAGE_SIZE));
    } catch (err) {
      setTraceError(err.message);
    } finally {
      setTraceLoading(false);
    }
  }, [token, traceService, traceSearch, tracePlane, traceRisk, traceMinDurMs]);

  useEffect(() => {
    if (activeTab === 'traces') fetchTraces(0, true);
  }, [activeTab, fetchTraces]);

  // Build waterfall span tree
  function buildSpanTree(rawTrace) {
    const spans = (rawTrace?.spans || []).slice().sort((a, b) => a.startTime - b.startTime);
    const byID = new Map(spans.map(s => [s.spanID, { ...s, children: [] }]));
    const roots = [];
    for (const span of byID.values()) {
      const parentRef = (span.references || []).find(r => r.refType === 'CHILD_OF');
      const parent = parentRef && byID.get(parentRef.spanID);
      if (parent) parent.children.push(span);
      else roots.push(span);
    }
    return { roots, startTimeAll: Math.min(...spans.map(s => s.startTime)),
                        endTimeAll:   Math.max(...spans.map(s => s.startTime + s.duration)) };
  }

  function spanPlane(span) {
    const t = (span.tags || []).find(t => t.key === 'sentinel.plane');
    return t?.value || '';
  }
  function spanStatus(span) {
    const tag = (span.tags || []).find(t => t.key === 'otel.status_code');
    const err = (span.tags || []).find(t => t.key === 'error' && t.value === true);
    if (err) return 'ERROR';
    return tag?.value === 'OK' ? 'OK' : tag?.value === 'ERROR' ? 'ERROR' : 'UNSET';
  }
  function spanAttrs(span) {
    const out = {};
    (span.tags || []).forEach(t => { out[t.key] = t.type === 'bool' ? t.value : t.value; });
    (span.process?.tags || []).forEach(t => { out[t.key] = t.type === 'bool' ? t.value : t.value; });
    return out;
  }

  const totalPages = Math.max(1, Math.ceil(traceTotal / TRACE_PAGE_SIZE));
  const hasNext = tracePage < totalPages - 1;
  const hasPrev = tracePage > 0;

  // ── SSE connection ──────────────────────────────────────────────────────────

  const connect = useCallback(() => {
    if (esRef.current) { esRef.current.close(); }
    if (!token) return;

    // EventSource doesn't support Authorization header directly;
    // we use a one-time token query param approach OR fetch-based SSE
    // For simplicity we use fetch-based SSE reader
    const ctrl = new AbortController();
    esRef.current = ctrl;

    fetch(`${API_BASE}/api/v1/sigint/stream`, {
      headers: { 'Authorization': `Bearer ${token}` },
      signal: ctrl.signal,
    }).then(async res => {
      if (!res.ok) { setConnected(false); return; }
      setConnected(true);
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buffer = '';

      while (true) {
        const { value, done } = await reader.read();
        if (done) { setConnected(false); break; }
        buffer += decoder.decode(value, { stream: true });
        const lines = buffer.split('\n');
        buffer = lines.pop();
        for (const line of lines) {
          if (line.startsWith('data: ')) {
            try {
              const { type, payload } = JSON.parse(line.slice(6));
              handleSigintEvent(type, payload);
              setEventCount(n => n + 1);
            } catch { /* skip malformed */ }
          }
        }
      }
    }).catch(e => {
      if (e.name !== 'AbortError') setConnected(false);
    });

    return () => ctrl.abort();
  }, [token]);

  useEffect(() => {
    const cleanup = connect();
    return () => { cleanup?.(); esRef.current?.abort?.(); };
  }, [connect]);

  // ── Event handlers ──────────────────────────────────────────────────────────

  const handleSigintEvent = useCallback((type, payload) => {
    switch (type) {

      case 'sigint_call_new': {
        const { cdr } = payload;
        if (audioEnabled) wiretapAudio.playRing?.();
        setActiveCalls(prev => ({
          ...prev,
          [cdr.call_id]: { cdr, transcript: [], startMs: Date.now(), state: 'RINGING' },
        }));
        setCdrLog(prev => [{ ...cdr, event: payload.event_text, state: 'RINGING', ts: cdr.timestamp }, ...prev.slice(0, 199)]);
        setTowers(prev => updateTowerMap(prev, cdr));
        break;
      }

      case 'sigint_call_update': {
        const { cdr, transcript, call_state } = payload;
        if (call_state === 'ACTIVE_CALL' && audioEnabled) {
          // Play connect sound once when transitioning from RINGING
          setActiveCalls(prev => {
            const existing = prev[cdr.call_id];
            if (existing?.state === 'RINGING') wiretapAudio.playConnect?.();
            return {
              ...prev,
              [cdr.call_id]: {
                ...(existing || {}),
                cdr,
                state: call_state,
                startMs: existing?.startMs || Date.now(),
                transcript: transcript
                  ? [...(existing?.transcript || []), { text: transcript, ts: new Date().toLocaleTimeString() }]
                  : (existing?.transcript || []),
              },
            };
          });
          // Speak the transcript line
          if (transcript && audioEnabled) wiretapAudio.speakIntercept?.(transcript);
        } else {
          setActiveCalls(prev => ({
            ...prev,
            [cdr.call_id]: {
              ...(prev[cdr.call_id] || {}),
              cdr,
              state: call_state,
              transcript: transcript && transcript.length
                ? [...(prev[cdr.call_id]?.transcript || []), { text: transcript, ts: new Date().toLocaleTimeString() }]
                : (prev[cdr.call_id]?.transcript || []),
            },
          }));
        }
        setTowers(prev => updateTowerMap(prev, cdr));
        break;
      }

      case 'sigint_call_ended': {
        const { cdr } = payload;
        if (audioEnabled) wiretapAudio.playDisconnect?.();
        setActiveCalls(prev => {
          const next = { ...prev };
          if (next[cdr.call_id]) next[cdr.call_id] = { ...next[cdr.call_id], state: 'ENDED' };
          return next;
        });
        setCdrLog(prev => [{ ...cdr, event: payload.event_text, state: 'ENDED', ts: cdr.timestamp }, ...prev.slice(0, 199)]);
        // Remove from active after 4s
        setTimeout(() => setActiveCalls(prev => {
          const next = { ...prev }; delete next[cdr.call_id]; return next;
        }), 4000);
        break;
      }

      case 'sigint_tower_handoff': {
        setCdrLog(prev => [{
          call_id: `HO-${Date.now()}`,
          label: payload.label,
          event: `Tower handoff: ${payload.from_tower} -> ${payload.to_tower_name}`,
          state: 'HANDOFF',
          ts: payload.timestamp,
          lat: payload.new_lat, lng: payload.new_lng,
          tower_id: payload.to_tower, tower_name: payload.to_tower_name,
          carrier: payload.carrier,
        }, ...prev.slice(0, 199)]);
        break;
      }

      case 'sigint_imsi_seen': {
        setImsiLog(prev => [payload, ...prev.slice(0, 99)]);
        break;
      }

      case 'sigint_ss7_probe': {
        setSs7Log(prev => [payload, ...prev.slice(0, 99)]);
        break;
      }

      case 'sigint_alert': {
        setAlerts(prev => [payload, ...prev.slice(0, 49)]);
        break;
      }

      default: break;
    }
  }, [audioEnabled]);

  function updateTowerMap(prev, cdr) {
    if (!cdr.tower_id) return prev;
    const existing = prev[cdr.tower_id] || { name: cdr.tower_name, targets: [] };
    const targets = existing.targets.filter(t => t.label !== cdr.label);
    return { ...prev, [cdr.tower_id]: { ...existing, targets: [...targets, { label: cdr.label, phone: cdr.a_number, rat: cdr.rat }] } };
  }

  // ── Filter ──────────────────────────────────────────────────────────────────

  const filteredCdr = cdrLog.filter(c =>
    !searchQ || c.label?.toLowerCase().includes(searchQ.toLowerCase())
      || c.a_number?.includes(searchQ) || c.tower_name?.toLowerCase().includes(searchQ.toLowerCase())
  );

  const activeCallsList = Object.values(activeCalls).filter(c => c.state !== 'ENDED');
  const totalIntercepted = cdrLog.filter(c => c.state === 'ENDED' || c.state === 'ACTIVE_CALL').length;

  // ── Render ──────────────────────────────────────────────────────────────────

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '0', height: '100%', minHeight: 0 }}>

      {/* ─ Header ─ */}
      <div className="glass-panel" style={{ padding: '12px 20px', flexShrink: 0, borderRadius: '10px 10px 0 0' }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '10px' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
            <div style={{
              width: '38px', height: '38px', borderRadius: '8px',
              background: 'linear-gradient(135deg, rgba(239,68,68,0.2), rgba(124,58,237,0.15))',
              border: '1px solid rgba(239,68,68,0.4)',
              display: 'flex', alignItems: 'center', justifyContent: 'center',
            }}>
              <PhoneCall size={18} color="#f87171" />
            </div>
            <div>
              <h3 className="font-display" style={{ fontSize: '0.95rem', fontWeight: 800, margin: 0 }}>
                SENTINEL SIGINT — GSM/SS7 Call Tracing System
              </h3>
              <p style={{ fontSize: '0.7rem', color: 'var(--text-muted)', margin: 0 }}>
                Real-time lawful intercept · CDR analytics · SS7 probe intelligence · Tower attribution
              </p>
            </div>
          </div>
          <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
            {/* Connection status */}
            <div style={{ display: 'flex', alignItems: 'center', gap: '5px' }}>
              <div style={{
                width: '8px', height: '8px', borderRadius: '50%',
                background: connected ? '#22c55e' : '#ef4444',
                boxShadow: connected ? '0 0 8px #22c55e' : '0 0 8px #ef4444',
                animation: connected ? 'pulse 2s infinite' : 'none',
              }} />
              <span style={{ fontSize: '0.7rem', color: connected ? '#22c55e' : '#ef4444', fontWeight: 700 }}>
                {connected ? 'INTERCEPT ACTIVE' : 'DISCONNECTED'}
              </span>
            </div>
            <span className="badge badge-red" style={{ fontSize: '0.65rem' }}>{activeCallsList.length} LIVE</span>
            <span className="badge badge-purple" style={{ fontSize: '0.65rem' }}>{eventCount} EVENTS</span>
            <button
              onClick={() => setAudioEnabled(a => !a)}
              title={audioEnabled ? 'Mute audio' : 'Enable audio'}
              style={{ background: 'none', border: '1px solid var(--glass-border)', borderRadius: '6px', padding: '4px 8px', cursor: 'pointer', color: audioEnabled ? '#22c55e' : 'var(--text-muted)' }}
            >
              {audioEnabled ? <Volume2 size={14} /> : <VolumeX size={14} />}
            </button>
            {!connected && (
              <button onClick={connect}
                style={{ background: 'rgba(239,68,68,0.15)', border: '1px solid #ef4444', color: '#ef4444', borderRadius: '6px', padding: '4px 10px', fontSize: '0.7rem', cursor: 'pointer', display: 'flex', alignItems: 'center', gap: '4px' }}>
                <RefreshCw size={12} /> Reconnect
              </button>
            )}
          </div>
        </div>
      </div>

      {/* ─ Stats bar ─ */}
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(5, 1fr)', gap: '1px', background: 'var(--glass-border)', flexShrink: 0 }}>
        {[
          { label: 'Active Calls',   value: activeCallsList.length,                      color: '#22c55e', icon: <PhoneCall size={14} /> },
          { label: 'CDR Intercepted',value: totalIntercepted,                             color: '#06b6d4', icon: <Database size={14} /> },
          { label: 'IMSI Captures',  value: imsiLog.length,                              color: '#8b5cf6', icon: <Signal size={14} /> },
          { label: 'SS7 Probes',     value: ss7Log.length,                               color: '#f59e0b', icon: <Network size={14} /> },
          { label: 'Threat Alerts',  value: alerts.length,                               color: '#ef4444', icon: <AlertTriangle size={14} /> },
        ].map(s => (
          <div key={s.label} className="glass-panel" style={{ padding: '10px 14px', borderRadius: 0, display: 'flex', alignItems: 'center', gap: '10px' }}>
            <div style={{ color: s.color }}>{s.icon}</div>
            <div>
              <div style={{ fontSize: '1.2rem', fontWeight: 800, color: s.color, lineHeight: 1 }}>{s.value}</div>
              <div style={{ fontSize: '0.62rem', color: 'var(--text-muted)', marginTop: '2px' }}>{s.label}</div>
            </div>
          </div>
        ))}
      </div>

      {/* ─ Main body ─ */}
      <div style={{ display: 'flex', flex: 1, minHeight: 0, gap: '1px', background: 'var(--glass-border)' }}>

        {/* ─ Left: Active calls HUD ─ */}
        <div className="glass-panel" style={{ width: '340px', flexShrink: 0, display: 'flex', flexDirection: 'column', borderRadius: 0, padding: '12px', gap: '8px', overflowY: 'auto' }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '4px' }}>
            <span style={{ fontSize: '0.72rem', fontWeight: 800, textTransform: 'uppercase', color: 'var(--text-muted)' }}>
              Active Intercepts
            </span>
            <span className="badge badge-red" style={{ fontSize: '0.6rem', animation: activeCallsList.length > 0 ? 'pulse 1.5s infinite' : 'none' }}>
              {activeCallsList.length} LIVE
            </span>
          </div>

          {activeCallsList.length === 0 && (
            <div style={{ textAlign: 'center', padding: '32px 16px', color: 'var(--text-muted)' }}>
              <PhoneOff size={28} style={{ margin: '0 auto 10px', display: 'block', opacity: 0.4 }} />
              <p style={{ fontSize: '0.75rem' }}>Monitoring... awaiting call intercept</p>
            </div>
          )}

          {activeCallsList.map(({ cdr, transcript, state, startMs }) => (
            <div key={cdr.call_id}
              onClick={() => setSelectedCall(cdr.call_id === selectedCall ? null : cdr.call_id)}
              style={{
                background: 'rgba(239,68,68,0.06)',
                border: `1.5px solid ${state === 'ACTIVE_CALL' ? 'rgba(34,197,94,0.5)' : 'rgba(245,158,11,0.5)'}`,
                borderRadius: '8px', padding: '10px', cursor: 'pointer',
                boxShadow: state === 'ACTIVE_CALL' ? '0 0 12px rgba(34,197,94,0.15)' : 'none',
              }}>
              {/* Call header */}
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '8px' }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                  <div style={{ width: '8px', height: '8px', borderRadius: '50%', background: STATE_COLOR[state], animation: state === 'ACTIVE_CALL' ? 'pulse 1s infinite' : 'none' }} />
                  <span style={{ fontWeight: 800, fontSize: '0.82rem', color: RISK_COLOR[cdr.risk] }}>{cdr.label}</span>
                </div>
                <div style={{ display: 'flex', gap: '4px', alignItems: 'center' }}>
                  <span style={{ fontSize: '0.6rem', fontWeight: 700, padding: '1px 5px', borderRadius: '3px',
                    background: `${RAT_BADGE[cdr.rat] || '#8b5cf6'}20`, color: RAT_BADGE[cdr.rat] || '#8b5cf6', border: `1px solid ${RAT_BADGE[cdr.rat] || '#8b5cf6'}50` }}>
                    {cdr.rat}
                  </span>
                  <span style={{ fontFamily: 'monospace', fontSize: '0.78rem', fontWeight: 800,
                    color: state === 'ACTIVE_CALL' ? '#22c55e' : '#f59e0b' }}>
                    {state === 'ACTIVE_CALL' ? fmtDuration(Math.floor((Date.now() - startMs) / 1000)) : STATE_LABEL[state]}
                  </span>
                </div>
              </div>

              {/* Phone numbers */}
              <div style={{ display: 'grid', gridTemplateColumns: '1fr auto 1fr', gap: '4px', alignItems: 'center', marginBottom: '8px', fontSize: '0.68rem' }}>
                <div style={{ background: 'rgba(255,255,255,0.04)', borderRadius: '4px', padding: '4px 6px' }}>
                  <div style={{ color: 'var(--text-muted)', fontSize: '0.58rem', marginBottom: '1px' }}>A-PARTY</div>
                  <div style={{ fontFamily: 'monospace', fontWeight: 700, color: '#f1f5f9' }}>{cdr.a_number}</div>
                </div>
                <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: '2px' }}>
                  <ArrowUpRight size={10} color="#22c55e" />
                  <div style={{ width: '1px', height: '8px', background: 'rgba(34,197,94,0.4)' }} />
                  <ArrowDownLeft size={10} color="#22c55e" />
                </div>
                <div style={{ background: 'rgba(255,255,255,0.04)', borderRadius: '4px', padding: '4px 6px' }}>
                  <div style={{ color: 'var(--text-muted)', fontSize: '0.58rem', marginBottom: '1px' }}>B-PARTY</div>
                  <div style={{ fontFamily: 'monospace', fontWeight: 700, color: '#f1f5f9' }}>{cdr.b_number}</div>
                </div>
              </div>

              {/* Waveform */}
              {state === 'ACTIVE_CALL' && <LiveWaveform active={true} audioLevel={0} />}

              {/* IMSI/IMEI row */}
              <div style={{ display: 'flex', gap: '4px', marginTop: '6px', flexWrap: 'wrap' }}>
                {[
                  { label: 'IMSI', val: cdr.a_imsi?.substring(0,10) + '...' },
                  { label: 'IMEI', val: cdr.a_imei?.substring(0,10) + '...' },
                  { label: 'NET', val: cdr.carrier },
                ].map(f => (
                  <div key={f.label} style={{ fontSize: '0.6rem', fontFamily: 'monospace',
                    background: 'rgba(255,255,255,0.04)', borderRadius: '3px', padding: '2px 6px',
                    color: 'var(--text-muted)' }}>
                    <span style={{ color: '#06b6d4', fontWeight: 700 }}>{f.label}:</span> {f.val}
                  </div>
                ))}
              </div>

              {/* Signal */}
              {cdr.signal && (
                <div style={{ display: 'flex', alignItems: 'center', gap: '6px', marginTop: '6px' }}>
                  <SignalBars rssi={cdr.signal.rssi_dbm} />
                  <span style={{ fontSize: '0.62rem', fontFamily: 'monospace', color: 'var(--text-muted)' }}>
                    {cdr.signal.rssi_dbm} dBm · {cdr.signal.quality}
                  </span>
                  <span style={{ fontSize: '0.6rem', color: '#06b6d4', marginLeft: 'auto' }}>
                    SNR {cdr.signal.snr_db} dB
                  </span>
                </div>
              )}

              {/* Tower */}
              <div style={{ display: 'flex', alignItems: 'center', gap: '4px', marginTop: '6px', fontSize: '0.62rem', color: 'var(--text-muted)' }}>
                <MapPin size={10} color="#f59e0b" />
                <span style={{ color: '#f59e0b', fontWeight: 600 }}>{cdr.tower_name}</span>
              </div>

              {/* Transcript (expanded) */}
              {selectedCall === cdr.call_id && transcript?.length > 0 && (
                <div style={{ marginTop: '8px', borderTop: '1px solid var(--glass-border)', paddingTop: '8px', display: 'flex', flexDirection: 'column', gap: '4px' }}>
                  <div style={{ fontSize: '0.62rem', color: 'var(--text-muted)', fontWeight: 700, textTransform: 'uppercase' }}>Live Transcript</div>
                  {transcript.slice(-5).map((line, i) => (
                    <div key={i} style={{ fontSize: '0.72rem', color: '#f1f5f9', fontStyle: 'italic',
                      background: 'rgba(0,0,0,0.3)', borderRadius: '4px', padding: '4px 8px',
                      borderLeft: '2px solid #22c55e' }}>
                      <span style={{ color: 'var(--text-muted)', marginRight: '6px', fontSize: '0.6rem' }}>{line.ts}</span>
                      {line.text}
                    </div>
                  ))}
                </div>
              )}
            </div>
          ))}

          {/* Alerts section */}
          {alerts.length > 0 && (
            <div style={{ marginTop: '8px', borderTop: '1px solid rgba(239,68,68,0.3)', paddingTop: '8px' }}>
              <div style={{ fontSize: '0.7rem', fontWeight: 800, color: '#ef4444', marginBottom: '6px', display: 'flex', alignItems: 'center', gap: '4px' }}>
                <AlertTriangle size={12} /> THREAT ALERTS
              </div>
              {alerts.slice(0,5).map((a, i) => (
                <div key={i} style={{ fontSize: '0.68rem', background: 'rgba(239,68,68,0.08)', border: '1px solid rgba(239,68,68,0.2)', borderRadius: '5px', padding: '6px 8px', marginBottom: '4px', color: '#fca5a5' }}>
                  <span style={{ color: '#ef4444', fontWeight: 700 }}>● </span>{a.event_text}
                </div>
              ))}
            </div>
          )}
        </div>

        {/* ─ Right: Tabbed panels ─ */}
        <div className="glass-panel" style={{ flex: 1, display: 'flex', flexDirection: 'column', borderRadius: 0, padding: '0', minWidth: 0 }}>

          {/* Tab bar */}
          <div style={{ display: 'flex', gap: '0', borderBottom: '1px solid var(--glass-border)', flexShrink: 0 }}>
            {[
              { id: 'calls',   label: 'CDR Timeline',      icon: <Database size={13} /> },
              { id: 'imsi',    label: 'IMSI/Device Log',  icon: <Signal size={13} /> },
              { id: 'ss7',     label: 'SS7 Probes',       icon: <Network size={13} /> },
              { id: 'towers',  label: 'Tower Attribution',icon: <MapPin size={13} /> },
              { id: 'traces',  label: 'Distributed Traces', icon: <GitBranch size={13} /> },
            ].map(tab => (
              <button key={tab.id} onClick={() => setActiveTab(tab.id)}
                style={{
                  display: 'flex', alignItems: 'center', gap: '5px',
                  padding: '10px 16px', fontSize: '0.75rem', fontWeight: activeTab === tab.id ? 800 : 500,
                  background: activeTab === tab.id ? 'rgba(6,182,212,0.1)' : 'none',
                  border: 'none', borderBottom: activeTab === tab.id ? '2px solid #06b6d4' : '2px solid transparent',
                  color: activeTab === tab.id ? '#06b6d4' : 'var(--text-muted)',
                  cursor: 'pointer', transition: 'all 0.15s',
                }}>
                {tab.icon} {tab.label}
              </button>
            ))}
            {/* Search */}
            <div style={{ flex: 1, display: 'flex', justifyContent: 'flex-end', alignItems: 'center', padding: '0 12px', gap: '6px' }}>
              <Search size={13} color="var(--text-muted)" />
              <input value={searchQ} onChange={e => setSearchQ(e.target.value)}
                placeholder="Filter by label, phone, tower..."
                style={{ background: 'rgba(255,255,255,0.05)', border: '1px solid var(--glass-border)', borderRadius: '5px', padding: '4px 10px', fontSize: '0.72rem', color: 'var(--text-main)', width: '220px' }} />
            </div>
          </div>

          {/* Tab content */}
          <div style={{ flex: 1, overflowY: 'auto', padding: '10px' }}>

            {/* CDR Timeline */}
            {activeTab === 'calls' && (
              <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '0.72rem' }}>
                <thead>
                  <tr style={{ color: 'var(--text-muted)', fontWeight: 700, textTransform: 'uppercase', fontSize: '0.6rem', borderBottom: '1px solid var(--glass-border)' }}>
                    {['Time','Target','A-Number','B-Number','Tower','Duration','RAT','Signal','State'].map(h => (
                      <th key={h} style={{ padding: '6px 8px', textAlign: 'left', whiteSpace: 'nowrap' }}>{h}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {filteredCdr.map((c, i) => (
                    <tr key={i}
                      style={{ borderBottom: '1px solid rgba(255,255,255,0.03)', cursor: 'pointer',
                        background: i % 2 === 0 ? 'rgba(255,255,255,0.01)' : 'transparent' }}
                      onMouseEnter={e => e.currentTarget.style.background = 'rgba(6,182,212,0.06)'}
                      onMouseLeave={e => e.currentTarget.style.background = i % 2 === 0 ? 'rgba(255,255,255,0.01)' : 'transparent'}>
                      <td style={{ padding: '6px 8px', color: 'var(--text-muted)', fontFamily: 'monospace', fontSize: '0.65rem', whiteSpace: 'nowrap' }}>
                        {new Date(c.ts).toLocaleTimeString()}
                      </td>
                      <td style={{ padding: '6px 8px', fontWeight: 700, color: RISK_COLOR[c.risk] || '#f1f5f9' }}>{c.label}</td>
                      <td style={{ padding: '6px 8px', fontFamily: 'monospace', color: '#f1f5f9' }}>{c.a_number}</td>
                      <td style={{ padding: '6px 8px', fontFamily: 'monospace', color: '#cbd5e1' }}>{c.b_number || '—'}</td>
                      <td style={{ padding: '6px 8px', color: '#f59e0b', fontSize: '0.65rem' }}>{c.tower_name}</td>
                      <td style={{ padding: '6px 8px', fontFamily: 'monospace', color: '#06b6d4' }}>
                        {c.duration_s != null ? fmtDuration(c.duration_s) : '—'}
                      </td>
                      <td style={{ padding: '6px 8px' }}>
                        <span style={{ fontSize: '0.6rem', padding: '1px 5px', borderRadius: '3px',
                          background: `${RAT_BADGE[c.rat] || '#8b5cf6'}20`, color: RAT_BADGE[c.rat] || '#8b5cf6' }}>
                          {c.rat || '—'}
                        </span>
                      </td>
                      <td style={{ padding: '6px 8px' }}>
                        {c.signal ? <SignalBars rssi={c.signal.rssi_dbm} /> : '—'}
                      </td>
                      <td style={{ padding: '6px 8px' }}>
                        <span style={{ fontSize: '0.62rem', fontWeight: 700, color: c.state === 'ACTIVE_CALL' ? '#22c55e' : c.state === 'ENDED' ? '#94a3b8' : c.state === 'HANDOFF' ? '#f59e0b' : '#06b6d4' }}>
                          {c.state}
                        </span>
                      </td>
                    </tr>
                  ))}
                  {filteredCdr.length === 0 && (
                    <tr><td colSpan={9} style={{ textAlign: 'center', padding: '40px', color: 'var(--text-muted)' }}>
                      Monitoring — call intercepts will appear here
                    </td></tr>
                  )}
                </tbody>
              </table>
            )}

            {/* IMSI/Device Log */}
            {activeTab === 'imsi' && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                {imsiLog.length === 0 && <div style={{ textAlign: 'center', padding: '40px', color: 'var(--text-muted)' }}>Awaiting passive IMSI captures...</div>}
                {imsiLog.map((e, i) => (
                  <div key={i} className="glass-panel" style={{ padding: '10px 14px', display: 'flex', alignItems: 'center', gap: '14px', borderRadius: '6px' }}>
                    <Signal size={14} color="#8b5cf6" style={{ flexShrink: 0 }} />
                    <div style={{ flex: 1, minWidth: 0 }}>
                      <div style={{ display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap' }}>
                        <span style={{ fontWeight: 800, fontSize: '0.8rem', color: RISK_COLOR[e.risk] || '#f1f5f9' }}>{e.label}</span>
                        <span className="font-mono" style={{ fontSize: '0.65rem', color: '#8b5cf6' }}>IMSI: {e.imsi}</span>
                        <span className="font-mono" style={{ fontSize: '0.65rem', color: '#06b6d4' }}>IMEI: {e.imei}</span>
                      </div>
                      <div style={{ fontSize: '0.65rem', color: 'var(--text-muted)', marginTop: '2px' }}>
                        <span style={{ color: '#f59e0b' }}>{e.tower_name}</span> · {e.carrier} · {e.event_text}
                      </div>
                    </div>
                    {e.signal && <SignalBars rssi={e.signal.rssi_dbm} />}
                    <span style={{ fontSize: '0.62rem', color: 'var(--text-muted)', fontFamily: 'monospace', flexShrink: 0 }}>
                      {new Date(e.timestamp).toLocaleTimeString()}
                    </span>
                  </div>
                ))}
              </div>
            )}

            {/* SS7 Probe Log */}
            {activeTab === 'ss7' && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                {ss7Log.length === 0 && <div style={{ textAlign: 'center', padding: '40px', color: 'var(--text-muted)' }}>Awaiting SS7 probe responses...</div>}
                {ss7Log.map((e, i) => (
                  <div key={i} className="glass-panel" style={{ padding: '10px 14px', borderRadius: '6px', borderLeft: '3px solid #f59e0b' }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '4px' }}>
                      <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
                        <span style={{ fontSize: '0.65rem', fontWeight: 800, padding: '1px 6px', borderRadius: '3px', background: 'rgba(245,158,11,0.15)', color: '#f59e0b', border: '1px solid rgba(245,158,11,0.3)' }}>
                          {e.probe_type}
                        </span>
                        <span style={{ fontWeight: 800, color: '#f1f5f9', fontSize: '0.8rem' }}>{e.label}</span>
                      </div>
                      <span style={{ fontSize: '0.62rem', color: 'var(--text-muted)', fontFamily: 'monospace' }}>
                        {new Date(e.timestamp).toLocaleTimeString()}
                      </span>
                    </div>
                    <div style={{ fontSize: '0.7rem', color: '#cbd5e1', marginBottom: '4px' }}>{e.event_text}</div>
                    <div style={{ display: 'flex', gap: '8px', fontSize: '0.62rem', fontFamily: 'monospace', color: 'var(--text-muted)', flexWrap: 'wrap' }}>
                      <span>MSISDN: <span style={{ color: '#06b6d4' }}>{e.msisdn}</span></span>
                      <span>IMSI: <span style={{ color: '#8b5cf6' }}>{e.imsi?.substring(0,10)}...</span></span>
                      <span>Tower: <span style={{ color: '#f59e0b' }}>{e.tower_id}</span></span>
                      <span>Pos: <span style={{ color: '#22c55e' }}>{e.lat?.toFixed(4)}, {e.lng?.toFixed(4)}</span></span>
                    </div>
                  </div>
                ))}
              </div>
            )}

            {/* Tower Attribution */}
            {activeTab === 'towers' && (
              <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(260px, 1fr))', gap: '10px' }}>
                {Object.entries(towers).length === 0 && (
                  <div style={{ gridColumn: '1/-1', textAlign: 'center', padding: '40px', color: 'var(--text-muted)' }}>
                    Tower attribution data will appear as calls are intercepted...
                  </div>
                )}
                {Object.entries(towers).map(([towerId, info]) => (
                  <div key={towerId} className="glass-panel" style={{ padding: '14px', borderRadius: '8px', borderTop: '2px solid #f59e0b' }}>
                    <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginBottom: '10px' }}>
                      <MapPin size={14} color="#f59e0b" />
                      <div>
                        <div style={{ fontWeight: 800, fontSize: '0.82rem', color: '#f59e0b' }}>{info.name || towerId}</div>
                        <div style={{ fontSize: '0.62rem', color: 'var(--text-muted)' }}>{towerId}</div>
                      </div>
                    </div>
                    <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
                      {info.targets.map((t, i) => (
                        <div key={i} style={{ display: 'flex', alignItems: 'center', gap: '6px', padding: '4px 8px', background: 'rgba(255,255,255,0.03)', borderRadius: '4px' }}>
                          <div style={{ width: '6px', height: '6px', borderRadius: '50%', background: '#22c55e', animation: 'pulse 1.5s infinite' }} />
                          <span style={{ fontWeight: 700, fontSize: '0.75rem', color: '#f1f5f9' }}>{t.label}</span>
                          <span style={{ fontFamily: 'monospace', fontSize: '0.62rem', color: 'var(--text-muted)' }}>{t.phone}</span>
                          <span style={{ marginLeft: 'auto', fontSize: '0.6rem', color: RAT_BADGE[t.rat] || '#8b5cf6' }}>{t.rat}</span>
                        </div>
                      ))}
                      {info.targets.length === 0 && (
                        <div style={{ fontSize: '0.68rem', color: 'var(--text-muted)', textAlign: 'center', padding: '8px' }}>No active targets</div>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            )}

            {/* Distributed Traces */}
            {activeTab === 'traces' && (
              <div style={{ display: 'flex', flexDirection: 'column', gap: '10px', height: '100%' }}>

                {/* Filter bar */}
                <div className="glass-panel" style={{ padding: '10px', borderRadius: '6px', display: 'flex', gap: '8px', alignItems: 'center', flexWrap: 'wrap' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '4px' }}>
                    <Filter size={12} color="var(--text-muted)" />
                    <select value={traceService} onChange={e => setTraceService(e.target.value)}
                      style={{ background: 'rgba(255,255,255,0.05)', border: '1px solid var(--glass-border)', borderRadius: '4px', padding: '4px 8px', fontSize: '0.7rem', color: 'var(--text-main)' }}>
                      <option value="">All Services</option>
                      {Object.entries(SERVICE_TAGS).map(([k,v]) => (
                        <option key={k} value={k}>{v.label}</option>
                      ))}
                    </select>
                  </div>
                  <select value={tracePlane} onChange={e => setTracePlane(e.target.value)}
                    style={{ background: 'rgba(255,255,255,0.05)', border: '1px solid var(--glass-border)', borderRadius: '4px', padding: '4px 8px', fontSize: '0.7rem', color: 'var(--text-main)' }}>
                    <option value="">All Planes</option>
                    {Object.entries(PLANE_LABEL).map(([k,v]) => (
                      <option key={k} value={k}>{v}</option>
                    ))}
                  </select>
                  <select value={traceRisk} onChange={e => setTraceRisk(e.target.value)}
                    style={{ background: 'rgba(255,255,255,0.05)', border: '1px solid var(--glass-border)', borderRadius: '4px', padding: '4px 8px', fontSize: '0.7rem', color: 'var(--text-main)' }}>
                    <option value="">All Risks</option>
                    {['CRITICAL','HIGH','MEDIUM','LOW'].map(r => (
                      <option key={r} value={r}>{r}</option>
                    ))}
                  </select>
                  <input type="number" placeholder="Min Duration (ms)" value={traceMinDurMs}
                    onChange={e => setTraceMinDurMs(e.target.value)}
                    style={{ background: 'rgba(255,255,255,0.05)', border: '1px solid var(--glass-border)', borderRadius: '4px', padding: '4px 8px', fontSize: '0.7rem', color: 'var(--text-main)', width: '120px' }} />
                  <div style={{ display: 'flex', alignItems: 'center', gap: '4px', flex: 1 }}>
                    <Search size={12} color="var(--text-muted)" />
                    <input placeholder="Search by operation..." value={traceSearch}
                      onChange={e => setTraceSearch(e.target.value)}
                      style={{ background: 'rgba(255,255,255,0.05)', border: '1px solid var(--glass-border)', borderRadius: '4px', padding: '4px 8px', fontSize: '0.7rem', color: 'var(--text-main)', flex: 1, maxWidth: '260px' }} />
                  </div>
                  <button onClick={() => fetchTraces(0, true)}
                    style={{ background: 'rgba(6,182,212,0.15)', border: '1px solid #06b6d4', color: '#06b6d4', borderRadius: '4px', padding: '4px 10px', fontSize: '0.7rem', cursor: 'pointer', display: 'flex', alignItems: 'center', gap: '4px' }}>
                    <RefreshCw size={11} /> Query
                  </button>
                  {traceError && <span style={{ color: '#ef4444', fontSize: '0.65rem', fontFamily: 'monospace' }}>Err: {traceError}</span>}
                  {traceLoading && <span style={{ color: 'var(--text-muted)', fontSize: '0.65rem' }}>Loading…</span>}
                </div>

                {/* Main content split: trace list (left) + waterfall + drawer (right) */}
                <div style={{ display: 'grid', gridTemplateColumns: selectedTrace ? '1fr 1.6fr' : '1fr', gap: '10px', flex: 1, minHeight: 0 }}>

                  {/* Trace list table */}
                  <div className="glass-panel" style={{ padding: '0', borderRadius: '6px', display: 'flex', flexDirection: 'column', minHeight: 0 }}>
                    <div style={{ padding: '8px 10px', borderBottom: '1px solid var(--glass-border)', fontSize: '0.68rem', fontWeight: 800, color: 'var(--text-muted)', textTransform: 'uppercase', display: 'flex', justifyContent: 'space-between' }}>
                      <span>Traces Found: {traceTotal}</span>
                      <span className="font-mono">Page {tracePage + 1}/{totalPages}</span>
                    </div>
                    <div style={{ flex: 1, overflowY: 'auto' }}>
                      {traceList.length === 0 && !traceLoading && (
                        <div style={{ padding: '30px', textAlign: 'center', color: 'var(--text-muted)', fontSize: '0.75rem' }}>
                          No traces. Run <code style={{background:'rgba(255,255,255,0.06)',padding:'1px 5px',borderRadius:'3px'}}>military_trace_demo.py</code> or Query Jaeger.
                        </div>
                      )}
                      <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '0.68rem' }}>
                        <thead style={{ position: 'sticky', top: 0, zIndex: 1, background: 'rgba(15,23,42,0.95)' }}>
                          <tr style={{ color: 'var(--text-muted)', fontWeight: 700, textTransform: 'uppercase', fontSize: '0.58rem', borderBottom: '1px solid var(--glass-border)' }}>
                            {['Op','Planes','Spans','Dur','Risk','Service','Mission'].map(h => (
                              <th key={h} style={{ padding: '5px 7px', textAlign: 'left', whiteSpace: 'nowrap' }}>{h}</th>
                            ))}
                          </tr>
                        </thead>
                        <tbody>
                          {traceList.map(tr => (
                            <tr key={tr.traceID}
                              onClick={() => { setSelectedTrace(tr); setSelectedSpan(null); }}
                              style={{
                                cursor: 'pointer',
                                background: (selectedTrace?.traceID === tr.traceID)
                                  ? 'rgba(6,182,212,0.08)'
                                  : 'transparent',
                                borderLeft: (selectedTrace?.traceID === tr.traceID) ? '2px solid #06b6d4' : '2px solid transparent',
                                borderBottom: '1px solid rgba(255,255,255,0.03)',
                              }}>
                              <td style={{ padding: '5px 7px', fontFamily: 'monospace', color: '#f1f5f9', fontWeight: 700, whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis', maxWidth: '140px' }} title={tr.rootOperation}>
                                {tr.rootOperation}
                              </td>
                              <td style={{ padding: '5px 7px' }}>
                                <div style={{ display: 'flex', gap: '2px' }}>
                                  {tr.plane ? (
                                    <span style={{
                                      padding: '1px 5px', borderRadius: '2px', fontSize: '0.55rem', fontWeight: 800,
                                      background: (PLANE_COLOR[tr.plane]||'#888') + '22',
                                      color: PLANE_COLOR[tr.plane] || '#888'
                                    }}>{PLANE_LABEL[tr.plane]||'?'}</span>
                                  ) : tr.services.slice(0,2).map(s => {
                                    const tag = SERVICE_TAGS[s];
                                    return <span key={s} style={{
                                      padding: '1px 4px', borderRadius: '2px', fontSize: '0.55rem',
                                      background: (tag?.color||'#888') + '22',
                                      color: tag?.color || '#888'
                                    }}>{tag?.label || s.slice(0,6)}</span>;
                                  })}
                                </div>
                              </td>
                              <td style={{ padding: '5px 7px', fontFamily: 'monospace', color: 'var(--text-muted)' }}>{tr.spanCount}</td>
                              <td style={{ padding: '5px 7px', fontFamily: 'monospace', color: '#06b6d4', fontWeight: 700 }}>{tr.durationMs.toFixed(0)}ms</td>
                              <td style={{ padding: '5px 7px' }}>
                                {tr.risk && <span style={{
                                  padding: '1px 5px', borderRadius: '2px', fontSize: '0.55rem', fontWeight: 800,
                                  background: (RISK_COLOR[tr.risk]||'#888') + '22',
                                  color: RISK_COLOR[tr.risk] || '#888'
                                }}>{tr.risk}</span>}
                              </td>
                              <td style={{ padding: '5px 7px', fontFamily: 'monospace', fontSize: '0.6rem', color: 'var(--text-muted)' }}>
                                {tr.services.slice(0,1).map(s => SERVICE_TAGS[s]?.label || s.slice(0,8)).join(',')}
                              </td>
                              <td style={{ padding: '5px 7px', fontFamily: 'monospace', fontSize: '0.58rem', color: 'var(--text-muted)', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis', maxWidth: '90px' }} title={tr.mission_id}>
                                {tr.mission_id || '—'}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                    {/* Pagination */}
                    <div style={{ padding: '6px 10px', borderTop: '1px solid var(--glass-border)', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <button disabled={!hasPrev} onClick={() => { setTracePage(p => p-1); fetchTraces(tracePage - 1, false); }}
                        style={{ background: 'none', border: '1px solid var(--glass-border)', borderRadius: '4px', padding: '3px 8px', fontSize: '0.65rem', cursor: hasPrev ? 'pointer' : 'not-allowed', color: hasPrev ? 'var(--text-main)' : 'var(--text-muted)' }}>
                        ← Prev
                      </button>
                      <span style={{ fontSize: '0.6rem', color: 'var(--text-muted)', fontFamily: 'monospace' }}>
                        showing {traceList.length} of {traceTotal}
                      </span>
                      <button disabled={!hasNext} onClick={() => { setTracePage(p => p+1); fetchTraces(tracePage + 1, false); }}
                        style={{ background: 'none', border: '1px solid var(--glass-border)', borderRadius: '4px', padding: '3px 8px', fontSize: '0.65rem', cursor: hasNext ? 'pointer' : 'not-allowed', color: hasNext ? 'var(--text-main)' : 'var(--text-muted)' }}>
                        Next →
                      </button>
                    </div>
                  </div>

                  {/* Waterfall + Drawer */}
                  {selectedTrace && (() => {
                    const tree = buildSpanTree(selectedTrace.rawTrace);
                    const total = tree.endTimeAll - tree.startTimeAll;

                    function renderSpanRow(span, depth) {
                      const collapsed = !!spanCollapsed[span.spanID];
                      const plane = spanPlane(span);
                      const st  = spanStatus(span);
                      const relStart = (span.startTime - tree.startTimeAll);
                      const relDur   = span.duration;
                      const leftPct  = total > 0 ? (relStart / total) * 100 : 0;
                      const widthPct = total > 0 ? (relDur   / total) * 100 : 0.5;
                      const color    = PLANE_COLOR[plane] || '#888';
                      const stColor  = SPAN_STATUS_COLOR[st];

                      return (
                        <React.Fragment key={span.spanID}>
                          <div
                            onClick={() => setSelectedSpan(span)}
                            style={{
                              display: 'grid',
                              gridTemplateColumns: '220px 1fr 110px',
                              gap: '6px',
                              alignItems: 'center',
                              padding: '3px 6px',
                              cursor: 'pointer',
                              background: (selectedSpan?.spanID === span.spanID)
                                ? 'rgba(6,182,212,0.08)'
                                : (depth % 2 === 0 ? 'rgba(255,255,255,0.01)' : 'transparent'),
                              borderBottom: '1px solid rgba(255,255,255,0.03)',
                              fontSize: '0.68rem',
                            }}
                          >
                            <div style={{ display: 'flex', alignItems: 'center', gap: '4px', paddingLeft: `${depth * 14}px`, minWidth: 0 }}>
                              {span.children?.length > 0 && (
                                <span
                                  onClick={e => { e.stopPropagation();
                                    setSpanCollapsed(prev => ({...prev, [span.spanID]: !prev[span.spanID]}));
                                  }}
                                  style={{ color: 'var(--text-muted)', fontSize: '0.6rem', width: '12px', cursor: 'pointer', flexShrink: 0 }}
                                >{collapsed ? <ChevronRight size={10} /> : <ChevronDown size={10} />}</span>
                              )}
                              {span.children?.length === 0 && <span style={{width:'12px'}} />}
                              <Layers size={10} color={color} />
                              <span style={{
                                color: '#f1f5f9',
                                fontWeight: 600,
                                whiteSpace: 'nowrap',
                                overflow: 'hidden',
                                textOverflow: 'ellipsis',
                                fontFamily: 'monospace',
                              }} title={span.operationName}>
                                {span.operationName}
                              </span>
                            </div>
                            {/* Gantt bar */}
                            <div style={{
                              position: 'relative', height: '14px',
                              background: 'rgba(255,255,255,0.03)', borderRadius: '2px',
                              overflow: 'hidden',
                            }}>
                              <div style={{
                                position: 'absolute',
                                left: `${leftPct}%`,
                                width: `${Math.max(widthPct,0.3)}%`,
                                top: '2px', bottom: '2px',
                                background: color,
                                borderRadius: '2px',
                                opacity: st === 'ERROR' ? 0.55 : 0.85,
                                border: `1px solid ${stColor}`,
                                boxShadow: st === 'ERROR' ? `0 0 4px #ef4444` : 'none',
                              }} />
                            </div>
                            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: '4px', alignItems: 'center' }}>
                              <span style={{ fontFamily: 'monospace', fontSize: '0.62rem', color: 'var(--text-muted)' }}>
                                {(relDur/1000).toFixed(0)}ms
                              </span>
                              <span style={{
                                fontSize: '0.55rem', fontWeight: 800, padding: '1px 4px', borderRadius: '2px',
                                background: `${stColor}22`, color: stColor,
                              }}>{st}</span>
                            </div>
                          </div>
                          {!collapsed && span.children?.map(c => renderSpanRow(c, depth + 1))}
                        </React.Fragment>
                      );
                    }

                    return (
                      <div style={{ display: 'flex', flexDirection: 'column', gap: '10px', minHeight: 0 }}>

                        {/* Summary header */}
                        <div className="glass-panel" style={{ padding: '10px', borderRadius: '6px' }}>
                          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', flexWrap: 'wrap', gap: '8px' }}>
                            <div>
                              <div style={{ fontSize: '0.65rem', color: 'var(--text-muted)', fontFamily: 'monospace', marginBottom: '4px' }}>
                                Trace ID: {selectedTrace.traceID}
                              </div>
                              <div style={{ fontWeight: 800, color: '#f1f5f9', fontSize: '0.82rem' }}>
                                {selectedTrace.rootOperation}
                              </div>
                              <div style={{ display: 'flex', gap: '6px', marginTop: '5px', flexWrap: 'wrap' }}>
                                {selectedTrace.plane && <span style={{
                                  fontSize: '0.6rem', padding: '2px 7px', borderRadius: '3px',
                                  fontWeight: 800,
                                  background: (PLANE_COLOR[selectedTrace.plane]||'#888') + '22',
                                  color: PLANE_COLOR[selectedTrace.plane] || '#888',
                                }}>PLANE: {PLANE_LABEL[selectedTrace.plane]}</span>}
                                {selectedTrace.risk && <span style={{
                                  fontSize: '0.6rem', padding: '2px 7px', borderRadius: '3px',
                                  fontWeight: 800,
                                  background: (RISK_COLOR[selectedTrace.risk]||'#888') + '22',
                                  color: RISK_COLOR[selectedTrace.risk] || '#888',
                                }}>RISK: {selectedTrace.risk}</span>}
                                {selectedTrace.clearance && <span style={{
                                  fontSize: '0.6rem', padding: '2px 7px', borderRadius: '3px',
                                  fontWeight: 800,
                                  background: (CLEARANCE_COLOR[selectedTrace.clearance]||'#888') + '22',
                                  color: CLEARANCE_COLOR[selectedTrace.clearance] || '#888',
                                }}><Lock size={9} style={{display:'inline', verticalAlign:'-1px', marginRight:'3px'}}/>{selectedTrace.clearance}</span>}
                                <span style={{ fontSize: '0.6rem', padding: '2px 7px', borderRadius: '3px', background: 'rgba(6,182,212,0.12)', color: '#06b6d4', fontFamily: 'monospace' }}>
                                  {(selectedTrace.durationMs).toFixed(0)}ms · {selectedTrace.spanCount} spans
                                </span>
                              </div>
                            </div>
                            <div style={{ fontSize: '0.62rem', color: 'var(--text-muted)', textAlign: 'right' }}>
                              {selectedTrace.mission_id && <div><Tag size={9} /> mission: <span className="font-mono">{selectedTrace.mission_id}</span></div>}
                              {selectedTrace.callsign && <div>callsign: <span style={{color:'#8b5cf6'}}>{selectedTrace.callsign}</span></div>}
                              {selectedTrace.classification && <div>classification: <span style={{color: CLEARANCE_COLOR[selectedTrace.classification] || '#f59e0b'}}>{selectedTrace.classification}</span></div>}
                            </div>
                          </div>
                        </div>

                        {/* Waterfall */}
                        <div className="glass-panel" style={{ padding: '0', borderRadius: '6px', display: 'flex', flexDirection: 'column', minHeight: 0, flex: 1, overflow: 'hidden' }}>
                          <div style={{
                            display: 'grid', gridTemplateColumns: '220px 1fr 110px', gap: '6px',
                            padding: '6px', borderBottom: '1px solid var(--glass-border)',
                            fontSize: '0.58rem', color: 'var(--text-muted)', fontWeight: 700,
                            textTransform: 'uppercase', alignItems: 'center',
                          }}>
                            <span>Span</span>
                            <div style={{ position: 'relative', height: '12px' }}>
                              {[0,25,50,75,100].map(p => (
                                <div key={p} style={{
                                  position: 'absolute', left: `${p}%`, top: 0, bottom: 0,
                                  borderLeft: '1px dashed rgba(255,255,255,0.08)',
                                  fontSize: '0.5rem', color: 'var(--text-muted)', paddingLeft: '2px',
                                }}>{p}%</div>
                              ))}
                            </div>
                            <span style={{ textAlign: 'right' }}>Dur · St</span>
                          </div>
                          <div style={{ flex: 1, overflowY: 'auto' }}>
                            {tree.roots.map(r => renderSpanRow(r, 0))}
                          </div>
                        </div>

                        {/* Attribute Drawer */}
                        {selectedSpan && (() => {
                          const attrs = spanAttrs(selectedSpan);
                          const sentinelAttrs = Object.fromEntries(
                            Object.entries(attrs).filter(([k]) => k.startsWith('sentinel.'))
                          );
                          const otelAttrs = Object.fromEntries(
                            Object.entries(attrs).filter(([k]) => !k.startsWith('sentinel.'))
                          );
                          const sp = spanPlane(selectedSpan);
                          const st = spanStatus(selectedSpan);

                          return (
                            <div className="glass-panel" style={{ padding: '10px', borderRadius: '6px', borderLeft: `3px solid ${SPAN_STATUS_COLOR[st]||'#06b6d4'}` }}>
                              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '8px' }}>
                                <div style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                                  <Info size={12} color="var(--text-muted)" />
                                  <span style={{ fontWeight: 800, fontSize: '0.75rem', color: '#f1f5f9', fontFamily: 'monospace' }}>
                                    {selectedSpan.operationName}
                                  </span>
                                </div>
                                <button onClick={() => setSelectedSpan(null)}
                                  style={{ background: 'none', border: 'none', cursor: 'pointer', color: 'var(--text-muted)', padding: '2px' }}>
                                  <X size={12} />
                                </button>
                              </div>
                              <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap', marginBottom: '8px' }}>
                                <span style={{
                                  fontSize: '0.58rem', padding: '2px 6px', borderRadius: '3px',
                                  background: (PLANE_COLOR[sp]||'#888') + '22', color: PLANE_COLOR[sp]||'#888',
                                  fontWeight: 800,
                                }}>PLANE {PLANE_LABEL[sp]||'—'}</span>
                                <span style={{
                                  fontSize: '0.58rem', padding: '2px 6px', borderRadius: '3px',
                                  background: `${SPAN_STATUS_COLOR[st]}22`, color: SPAN_STATUS_COLOR[st],
                                  fontWeight: 800,
                                }}>{st}</span>
                                <span style={{
                                  fontSize: '0.58rem', padding: '2px 6px', borderRadius: '3px',
                                  background: 'rgba(139,92,246,0.15)', color: '#a78bfa', fontFamily: 'monospace',
                                }}>spanID {selectedSpan.spanID}</span>
                                <span style={{
                                  fontSize: '0.58rem', padding: '2px 6px', borderRadius: '3px',
                                  background: 'rgba(6,182,212,0.12)', color: '#06b6d4', fontFamily: 'monospace',
                                }}>duration {(selectedSpan.duration/1000).toFixed(1)}ms</span>
                              </div>

                              {Object.keys(sentinelAttrs).length > 0 && (
                                <div style={{ marginBottom: '8px' }}>
                                  <div style={{ fontSize: '0.6rem', color: '#8b5cf6', fontWeight: 800, textTransform: 'uppercase', marginBottom: '4px', borderBottom: '1px solid rgba(139,92,246,0.2)', paddingBottom: '3px' }}>
                                    ⚔ SENTINEL Military Attributes
                                  </div>
                                  <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(220px, 1fr))', gap: '4px' }}>
                                    {Object.entries(sentinelAttrs).map(([k,v]) => {
                                      const colorize = k === 'sentinel.clearance' ? CLEARANCE_COLOR[v] :
                                                       k === 'sentinel.risk_level' ? RISK_COLOR[v] :
                                                       k === 'sentinel.classification' ? CLEARANCE_COLOR[v] : null;
                                      return (
                                        <div key={k} style={{
                                          padding: '4px 7px', borderRadius: '3px',
                                          background: 'rgba(255,255,255,0.02)',
                                          border: '1px solid rgba(255,255,255,0.04)',
                                          fontSize: '0.64rem',
                                        }}>
                                          <div style={{ color: 'var(--text-muted)', fontSize: '0.55rem', fontFamily: 'monospace' }}>{k}</div>
                                          <div style={{
                                            fontWeight: 700,
                                            color: colorize || '#f1f5f9',
                                            fontFamily: typeof v === 'boolean' ? 'monospace' : 'inherit',
                                          }}>
                                            {typeof v === 'boolean' ? (v ? 'YES' : 'NO') : String(v)}
                                          </div>
                                        </div>
                                      );
                                    })}
                                  </div>
                                </div>
                              )}

                              {Object.keys(otelAttrs).length > 0 && (
                                <div>
                                  <div style={{ fontSize: '0.6rem', color: 'var(--text-muted)', fontWeight: 700, textTransform: 'uppercase', marginBottom: '4px', borderBottom: '1px solid var(--glass-border)', paddingBottom: '3px' }}>
                                    OpenTelemetry / Process Attributes
                                  </div>
                                  <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(220px, 1fr))', gap: '4px', maxHeight: '130px', overflowY: 'auto' }}>
                                    {Object.entries(otelAttrs).slice(0, 40).map(([k,v]) => (
                                      <div key={k} style={{
                                        padding: '3px 6px', borderRadius: '3px',
                                        background: 'rgba(255,255,255,0.015)',
                                        fontSize: '0.6rem',
                                      }}>
                                        <div style={{ color: 'var(--text-muted)', fontFamily: 'monospace', fontSize: '0.52rem' }}>{k}</div>
                                        <div style={{ color: '#cbd5e1', fontFamily: typeof v === 'boolean' ? 'monospace' : 'inherit' }}>
                                          {typeof v === 'boolean' ? (v ? 'true' : 'false') : String(v).slice(0,120)}
                                        </div>
                                      </div>
                                    ))}
                                    {Object.keys(otelAttrs).length > 40 && (
                                      <div style={{ color: 'var(--text-muted)', fontSize: '0.58rem', padding: '4px' }}>
                                        +{Object.keys(otelAttrs).length - 40} more…
                                      </div>
                                    )}
                                  </div>
                                </div>
                              )}
                            </div>
                          );
                        })()}

                      </div>
                    );
                  })()}
                </div>

              </div>
            )}

          </div>
        </div>
      </div>
    </div>
  );
}
