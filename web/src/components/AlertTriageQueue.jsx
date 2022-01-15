import React, { useState, useEffect, useCallback } from 'react';
import { AlertTriangle, Bell, CheckCircle2, XCircle, Clock, Shield, Zap, ChevronDown, ChevronUp, RefreshCw, Filter } from 'lucide-react';

const SEVERITY_ORDER = { CRITICAL: 0, HIGH: 1, MEDIUM: 2, LOW: 3, INFO: 4 };
const SEVERITY_COLORS = {
  CRITICAL: 'var(--color-accent-red, #ef4444)',
  HIGH:     'var(--color-accent-amber, #f59e0b)',
  MEDIUM:   'var(--color-accent-cyan, #06b6d4)',
  LOW:      'var(--color-accent-purple, #8b5cf6)',
  INFO:     'var(--text-muted)',
};
const SEVERITY_BADGE_CLASS = {
  CRITICAL: 'badge-red',
  HIGH:     'badge-amber',
  MEDIUM:   'badge-cyan',
  LOW:      'badge-purple',
  INFO:     '',
};

const SEED_ALERTS = [
  {
    id: 'ALT-2026-0814-001',
    severity: 'CRITICAL',
    title: 'Unidentified convoy crossing perimeter — Sector Bravo',
    source: 'MULTIMODAL_FUSION',
    zone: 'Lake Chad Basin Sector',
    confidence: 0.97,
    autonomyClass: 'C',
    status: 'OPEN',
    timestamp: '2026-08-14T13:32:00Z',
    evidenceIDs: ['fev_a1b2c3d4', 'fev_e5f6a7b8'],
    trackIDs: ['TRK-9042'],
    corroboratingSignals: ['Radar Track (P0)', 'EO-IR Thermal (P1)', 'ArcFace Candidate (94.2%)'],
    notes: 'Three-vehicle convoy, bearing 045°, 28 km/h. TPM attestation GREEN.',
  },
  {
    id: 'ALT-2026-0814-002',
    severity: 'HIGH',
    title: 'Sensor health degraded — CCTV-PTZ-BAGA-CHECKPOINT offline',
    source: 'SENSOR_HEALTH_MONITOR',
    zone: 'Baga Checkpoint — NE Borno',
    confidence: 1.0,
    autonomyClass: 'A',
    status: 'ACKNOWLEDGED',
    timestamp: '2026-08-14T13:15:00Z',
    evidenceIDs: [],
    trackIDs: [],
    corroboratingSignals: ['Heartbeat timeout (>90s)', 'Last health: 0.42'],
    notes: 'Fallback to adjacent CCTV-FIXED-BAGA-002 initiated.',
  },
  {
    id: 'ALT-2026-0814-003',
    severity: 'HIGH',
    title: 'Biometric candidate flagged — TGT-9042 proximity match',
    source: 'FACIAL_RECOGNITION',
    zone: 'Baga Checkpoint — NE Borno',
    confidence: 0.942,
    autonomyClass: 'B',
    status: 'OPEN',
    timestamp: '2026-08-14T13:33:10Z',
    evidenceIDs: ['CAND-8012'],
    trackIDs: ['TRK-9042'],
    corroboratingSignals: ['ArcFace Cosine Sim 94.2%', 'Liveness PAD PASS'],
    notes: 'Pending human review. Class B — investigative disposition required.',
  },
  {
    id: 'ALT-2026-0814-004',
    severity: 'MEDIUM',
    title: 'Z-score anomaly — radar detection rate spike, Sector 14',
    source: 'ANOMALY_DETECTION',
    zone: 'Sector 14 — Zamfara',
    confidence: 0.78,
    autonomyClass: 'B',
    status: 'OPEN',
    timestamp: '2026-08-14T12:58:30Z',
    evidenceIDs: [],
    trackIDs: [],
    corroboratingSignals: ['Z-score: 4.2σ', 'Baseline window: 720 samples'],
    notes: 'Detection rate 4.2 sigma above 24h baseline. May indicate coordinated activity.',
  },
  {
    id: 'ALT-2026-0814-005',
    severity: 'LOW',
    title: 'Model drift detected — YOLOv11 pedestrian class, Edge Node DEV-A3F2',
    source: 'MLOPS_LIFECYCLE',
    zone: 'Forward Deployment — Sector Alpha',
    confidence: 0.65,
    autonomyClass: 'A',
    status: 'OPEN',
    timestamp: '2026-08-14T11:00:00Z',
    evidenceIDs: [],
    trackIDs: [],
    corroboratingSignals: ['F1 drift: -0.08 vs baseline', 'Shadow eval: 340 disagreements/1000'],
    notes: 'Canary rollout for arcface-r100-v2.4.1 recommended.',
  },
];

const AUTONOMY_BADGE = { A: 'badge-green', B: 'badge-amber', C: 'badge-red' };

export default function AlertTriageQueue({ permissions, activeRole, onNavigateToEvidence }) {
  const [alerts, setAlerts]             = useState(SEED_ALERTS);
  const [selectedID, setSelectedID]     = useState(null);
  const [filterSeverity, setFilter]     = useState('ALL');
  const [filterStatus, setFilterStatus] = useState('OPEN');
  const [expandedID, setExpandedID]     = useState(null);
  const [refreshing, setRefreshing]     = useState(false);

  const canDispose = permissions?.can_dispose || activeRole === 'SUPERUSER' || activeRole === 'COMMANDER' || activeRole === 'INTELLIGENCE_ANALYST';

  const filtered = alerts
    .filter(a => filterSeverity === 'ALL' || a.severity === filterSeverity)
    .filter(a => filterStatus  === 'ALL' || a.status   === filterStatus)
    .sort((a, b) => {
      const sd = SEVERITY_ORDER[a.severity] - SEVERITY_ORDER[b.severity];
      if (sd !== 0) return sd;
      return new Date(b.timestamp) - new Date(a.timestamp);
    });

  const acknowledge = useCallback((id) => {
    setAlerts(prev => prev.map(a => a.id === id ? { ...a, status: 'ACKNOWLEDGED' } : a));
  }, []);

  const dismiss = useCallback((id) => {
    setAlerts(prev => prev.map(a => a.id === id ? { ...a, status: 'DISMISSED' } : a));
  }, []);

  const escalate = useCallback((id) => {
    setAlerts(prev => prev.map(a => a.id === id ? { ...a, status: 'ESCALATED', severity: a.severity === 'MEDIUM' ? 'HIGH' : a.severity } : a));
  }, []);

  const refresh = useCallback(() => {
    setRefreshing(true);
    setTimeout(() => setRefreshing(false), 800);
  }, []);

  const counts = {
    CRITICAL: alerts.filter(a => a.severity === 'CRITICAL' && a.status === 'OPEN').length,
    HIGH:     alerts.filter(a => a.severity === 'HIGH'     && a.status === 'OPEN').length,
    OPEN:     alerts.filter(a => a.status === 'OPEN').length,
  };

  const selected = alerts.find(a => a.id === selectedID);

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>

      {/* Header */}
      <div className="glass-panel" style={{ padding: '14px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '12px' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
          <Bell color="var(--color-accent-amber)" size={20} />
          <div>
            <h3 className="font-display" style={{ fontSize: '1rem', fontWeight: '700' }}>Alert Triage Queue</h3>
            <p style={{ fontSize: '0.75rem', color: 'var(--text-muted)' }}>
              Prioritised multi-source alert aggregation — human-in-the-loop disposition
            </p>
          </div>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
          {counts.CRITICAL > 0 && (
            <span style={{ background: '#ef4444', color: '#fff', borderRadius: '999px', padding: '2px 10px', fontSize: '0.75rem', fontWeight: '700' }}>
              {counts.CRITICAL} CRITICAL
            </span>
          )}
          {counts.HIGH > 0 && (
            <span style={{ background: '#f59e0b', color: '#000', borderRadius: '999px', padding: '2px 10px', fontSize: '0.75rem', fontWeight: '700' }}>
              {counts.HIGH} HIGH
            </span>
          )}
          <span className="badge badge-purple">{counts.OPEN} OPEN</span>
          <button onClick={refresh} style={{ background: 'none', border: 'none', cursor: 'pointer', color: 'var(--text-muted)' }}>
            <RefreshCw size={16} style={{ animation: refreshing ? 'spin 0.8s linear infinite' : 'none' }} />
          </button>
        </div>
      </div>

      {/* Filters */}
      <div style={{ display: 'flex', gap: '10px', alignItems: 'center', flexWrap: 'wrap' }}>
        <Filter size={14} color="var(--text-muted)" />
        <span style={{ fontSize: '0.75rem', color: 'var(--text-muted)' }}>Severity:</span>
        {['ALL', 'CRITICAL', 'HIGH', 'MEDIUM', 'LOW', 'INFO'].map(s => (
          <button key={s} onClick={() => setFilter(s)}
            className={`badge ${filterSeverity === s ? 'badge-cyan' : ''}`}
            style={{ cursor: 'pointer', background: filterSeverity === s ? undefined : 'rgba(255,255,255,0.05)', border: '1px solid var(--glass-border)', fontSize: '0.7rem' }}>
            {s}
          </button>
        ))}
        <span style={{ fontSize: '0.75rem', color: 'var(--text-muted)', marginLeft: '8px' }}>Status:</span>
        {['ALL', 'OPEN', 'ACKNOWLEDGED', 'ESCALATED', 'DISMISSED'].map(s => (
          <button key={s} onClick={() => setFilterStatus(s)}
            className={`badge ${filterStatus === s ? 'badge-purple' : ''}`}
            style={{ cursor: 'pointer', background: filterStatus === s ? undefined : 'rgba(255,255,255,0.05)', border: '1px solid var(--glass-border)', fontSize: '0.7rem' }}>
            {s}
          </button>
        ))}
      </div>

      {/* Main layout: list + detail */}
      <div style={{ display: 'grid', gridTemplateColumns: selected ? '1fr 380px' : '1fr', gap: '16px' }}>

        {/* Alert List */}
        <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
          {filtered.length === 0 && (
            <div className="glass-panel" style={{ padding: '32px', textAlign: 'center', color: 'var(--text-muted)' }}>
              <CheckCircle2 size={32} style={{ margin: '0 auto 12px' }} />
              <p>No alerts matching current filters.</p>
            </div>
          )}
          {filtered.map(alert => (
            <div
              key={alert.id}
              className="glass-panel"
              onClick={() => setSelectedID(selectedID === alert.id ? null : alert.id)}
              style={{
                padding: '14px 18px',
                cursor: 'pointer',
                borderLeft: `4px solid ${SEVERITY_COLORS[alert.severity]}`,
                opacity: alert.status === 'DISMISSED' ? 0.5 : 1,
                background: selectedID === alert.id ? 'rgba(255,255,255,0.07)' : 'var(--bg-card)',
              }}
            >
              <div style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: '12px' }}>
                <div style={{ flex: 1 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '8px', marginBottom: '6px', flexWrap: 'wrap' }}>
                    <span className={`badge ${SEVERITY_BADGE_CLASS[alert.severity] || ''}`} style={{ fontSize: '0.65rem', fontWeight: '700' }}>
                      {alert.severity}
                    </span>
                    <span className={`badge ${AUTONOMY_BADGE[alert.autonomyClass]}`} style={{ fontSize: '0.65rem' }}>
                      Class {alert.autonomyClass}
                    </span>
                    <span className="badge" style={{ fontSize: '0.65rem', background: 'rgba(255,255,255,0.06)' }}>
                      {alert.source}
                    </span>
                    <span style={{
                      fontSize: '0.65rem',
                      color: alert.status === 'OPEN' ? '#f59e0b' :
                             alert.status === 'ESCALATED' ? '#ef4444' :
                             alert.status === 'ACKNOWLEDGED' ? '#06b6d4' : 'var(--text-muted)',
                      fontWeight: '700',
                    }}>
                      ● {alert.status}
                    </span>
                  </div>
                  <div style={{ fontWeight: '700', fontSize: '0.9rem', marginBottom: '4px' }}>{alert.title}</div>
                  <div style={{ display: 'flex', gap: '12px', fontSize: '0.72rem', color: 'var(--text-muted)' }}>
                    <span>🌐 {alert.zone}</span>
                    <span>🕐 {new Date(alert.timestamp).toUTCString().replace('GMT', 'UTC')}</span>
                    <span>Conf: {(alert.confidence * 100).toFixed(1)}%</span>
                  </div>
                </div>
                {canDispose && alert.status === 'OPEN' && (
                  <div style={{ display: 'flex', gap: '6px', flexShrink: 0 }} onClick={e => e.stopPropagation()}>
                    <button
                      onClick={() => acknowledge(alert.id)}
                      title="Acknowledge"
                      style={{ background: 'rgba(6,182,212,0.15)', border: '1px solid var(--color-accent-cyan)', color: 'var(--color-accent-cyan)', borderRadius: '6px', padding: '4px 10px', fontSize: '0.7rem', cursor: 'pointer' }}>
                      ACK
                    </button>
                    <button
                      onClick={() => escalate(alert.id)}
                      title="Escalate"
                      style={{ background: 'rgba(239,68,68,0.1)', border: '1px solid #ef4444', color: '#ef4444', borderRadius: '6px', padding: '4px 10px', fontSize: '0.7rem', cursor: 'pointer' }}>
                      ESC
                    </button>
                    <button
                      onClick={() => dismiss(alert.id)}
                      title="Dismiss"
                      style={{ background: 'rgba(255,255,255,0.05)', border: '1px solid var(--glass-border)', color: 'var(--text-muted)', borderRadius: '6px', padding: '4px 10px', fontSize: '0.7rem', cursor: 'pointer' }}>
                      DIS
                    </button>
                  </div>
                )}
              </div>
            </div>
          ))}
        </div>

        {/* Detail Panel */}
        {selected && (
          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '16px', alignSelf: 'flex-start', position: 'sticky', top: '16px' }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <h4 style={{ fontWeight: '700', fontSize: '0.9rem' }}>Alert Detail</h4>
              <button onClick={() => setSelectedID(null)} style={{ background: 'none', border: 'none', cursor: 'pointer', color: 'var(--text-muted)' }}>
                <XCircle size={16} />
              </button>
            </div>

            <div>
              <div className="font-mono" style={{ fontSize: '0.7rem', color: 'var(--text-muted)', marginBottom: '4px' }}>{selected.id}</div>
              <div style={{ fontWeight: '700', fontSize: '0.95rem', marginBottom: '8px' }}>{selected.title}</div>
              <p style={{ fontSize: '0.8rem', color: 'var(--text-muted)', lineHeight: 1.5 }}>{selected.notes}</p>
            </div>

            <div>
              <div style={{ fontSize: '0.72rem', fontWeight: '700', color: 'var(--text-muted)', marginBottom: '8px', textTransform: 'uppercase' }}>Corroborating Signals</div>
              {selected.corroboratingSignals.map((s, i) => (
                <div key={i} style={{ display: 'flex', alignItems: 'center', gap: '6px', fontSize: '0.78rem', marginBottom: '4px' }}>
                  <CheckCircle2 size={12} color="var(--color-accent-cyan)" />
                  {s}
                </div>
              ))}
            </div>

            {selected.evidenceIDs.length > 0 && (
              <div>
                <div style={{ fontSize: '0.72rem', fontWeight: '700', color: 'var(--text-muted)', marginBottom: '8px', textTransform: 'uppercase' }}>Evidence IDs</div>
                {selected.evidenceIDs.map(eid => (
                  <div key={eid} className="font-mono" style={{ fontSize: '0.75rem', color: 'var(--color-accent-purple)', marginBottom: '4px' }}>{eid}</div>
                ))}
              </div>
            )}

            {selected.trackIDs.length > 0 && (
              <div>
                <div style={{ fontSize: '0.72rem', fontWeight: '700', color: 'var(--text-muted)', marginBottom: '8px', textTransform: 'uppercase' }}>Track IDs</div>
                {selected.trackIDs.map(tid => (
                  <div key={tid} className="font-mono" style={{ fontSize: '0.75rem', color: 'var(--color-accent-amber)', marginBottom: '4px' }}>{tid}</div>
                ))}
              </div>
            )}

            <div style={{ borderTop: '1px solid var(--glass-border)', paddingTop: '12px', display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
              <span className={`badge ${SEVERITY_BADGE_CLASS[selected.severity] || ''}`}>{selected.severity}</span>
              <span className={`badge ${AUTONOMY_BADGE[selected.autonomyClass]}`}>Class {selected.autonomyClass}</span>
              <span className="badge badge-purple">Conf: {(selected.confidence * 100).toFixed(1)}%</span>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
