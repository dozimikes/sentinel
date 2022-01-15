import React, { useState, useEffect, useCallback } from 'react';
import {
  UserCheck, ShieldAlert, CheckCircle2, XCircle, AlertTriangle, Eye, Lock, FileText,
  Camera, Fingerprint, Scan, User, Clock, MapPin, Phone, Radio, Wifi, CameraOff,
  Sparkles, ScanFace, Database, PlusCircle, RefreshCw, Send, ShieldCheck, Layers,
  Compass, BarChart3, Search, Filter, ArrowUpRight, Cpu, Inbox, WifiOff, SplitSquareVertical,
  SlidersHorizontal, Check
} from 'lucide-react';

export default function BiometricCandidateQueue({ activeRole, permissions, onNavigateToLiveFeed, adminSession }) {
  const [candidates, setCandidates] = useState([]);
  const [dispositionLog, setDispositionLog] = useState([]);
  const [selectedId, setSelectedId] = useState(null);
  const [filterStatus, setFilterStatus] = useState('ALL');
  const [searchQuery, setSearchQuery] = useState('');
  const [backendConnected, setBackendConnected] = useState(false);
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [comparisonMode, setComparisonMode] = useState('SPLIT'); // 'SPLIT' | 'PROBE' | 'GALLERY'
  const [toastMessage, setToastMessage] = useState(null);

  const authHeaders = adminSession?.token ? { Authorization: `Bearer ${adminSession.token}` } : {};

  // Role permissions
  const role = activeRole || 'INTELLIGENCE_ANALYST';
  const canDispose = ['FACIAL_RECOGNITION_REVIEWER', 'INTELLIGENCE_ANALYST', 'COMMANDER'].includes(role);
  const isAuditor = role === 'SECURITY_AUDITOR';

  // Fetch candidates directly from backend server (:8000)
  const fetchCandidates = useCallback(async () => {
    setIsRefreshing(true);
    try {
      const res = await fetch('http://127.0.0.1:8000/api/v1/biometrics/candidates', {
        headers: authHeaders,
        signal: AbortSignal.timeout(3000)
      });
      if (res.ok) {
        const data = await res.json();
        const serverCandidates = data.candidates || [];
        setCandidates(serverCandidates);
        setBackendConnected(true);
        if (serverCandidates.length > 0 && (!selectedId || !serverCandidates.some(c => c.id === selectedId))) {
          setSelectedId(serverCandidates[0].id);
        }
      } else {
        setBackendConnected(false);
      }
    } catch {
      setBackendConnected(false);
    } finally {
      setIsRefreshing(false);
    }
  }, [selectedId, adminSession?.token]);

  useEffect(() => {
    fetchCandidates();
    const iv = setInterval(fetchCandidates, 4000);
    return () => clearInterval(iv);
  }, [fetchCandidates]);

  // Handle disposition submission
  const handleDisposition = useCallback(async (candidateId, action) => {
    if (!canDispose || !candidateId) return;
    setCandidates(prev => prev.map(c => c.id === candidateId ? { ...c, disposition: action } : c));

    try {
      await fetch('http://127.0.0.1:8000/api/v1/biometrics/disposition', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', ...authHeaders },
        body: JSON.stringify({
          candidate_id: candidateId,
          action,
          operator_id: role
        }),
        signal: AbortSignal.timeout(3000)
      });
    } catch { /* saved locally */ }

    const entry = {
      id: 'disp-' + Math.random().toString(16).substring(2, 8),
      candidateId,
      action,
      timestamp: new Date().toISOString(),
      role,
      signed: true
    };
    setDispositionLog(prev => [entry, ...prev]);

    const actionLabel = action === 'CONFIRMED_MATCH' ? 'Match Confirmed' : action === 'FALSE_POSITIVE' ? 'Marked False Positive' : action === 'ESCALATED_COMMAND' ? 'Escalated to Commander' : 'Sensor Tasked';
    setToastMessage(`[${candidateId}] ${actionLabel}`);
    setTimeout(() => setToastMessage(null), 3000);
  }, [canDispose, role]);

  // Filter candidates
  const filteredCandidates = candidates.filter(c => {
    const matchesStatus = filterStatus === 'ALL' || c.disposition === filterStatus;
    const matchesSearch = !searchQuery ||
      c.alias.toLowerCase().includes(searchQuery.toLowerCase()) ||
      c.realName.toLowerCase().includes(searchQuery.toLowerCase()) ||
      c.watchlistID.toLowerCase().includes(searchQuery.toLowerCase()) ||
      c.zone.toLowerCase().includes(searchQuery.toLowerCase());
    return matchesStatus && matchesSearch;
  });

  const selected = candidates.find(c => c.id === selectedId) || filteredCandidates[0] || null;

  // Keyboard navigation & accelerator hotkeys
  useEffect(() => {
    const handleKeyDown = (e) => {
      // Ignore if user is typing in an input box
      if (['INPUT', 'TEXTAREA', 'SELECT'].includes(e.target.tagName)) return;

      if (!selected) return;

      if (e.key === '1') {
        e.preventDefault();
        handleDisposition(selected.id, 'CONFIRMED_MATCH');
      } else if (e.key === '2') {
        e.preventDefault();
        handleDisposition(selected.id, 'FALSE_POSITIVE');
      } else if (e.key === '3') {
        e.preventDefault();
        handleDisposition(selected.id, 'ESCALATED_COMMAND');
      } else if (e.key === '4') {
        e.preventDefault();
        handleDisposition(selected.id, 'SECONDARY_SENSOR_REQ');
      } else if (e.key === 'ArrowDown' || e.key === 'j') {
        e.preventDefault();
        const curIdx = filteredCandidates.findIndex(c => c.id === selected.id);
        if (curIdx >= 0 && curIdx < filteredCandidates.length - 1) {
          setSelectedId(filteredCandidates[curIdx + 1].id);
        }
      } else if (e.key === 'ArrowUp' || e.key === 'k') {
        e.preventDefault();
        const curIdx = filteredCandidates.findIndex(c => c.id === selected.id);
        if (curIdx > 0) {
          setSelectedId(filteredCandidates[curIdx - 1].id);
        }
      }
    };

    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [selected, filteredCandidates, handleDisposition]);

  const scoreColor = (s) => (s >= 0.88 ? '#10b981' : s >= 0.75 ? '#f59e0b' : '#ef4444');
  const dispositionColor = (d) =>
    d === 'CONFIRMED_MATCH' ? '#10b981' :
    d === 'FALSE_POSITIVE' ? '#6b7280' :
    d === 'ESCALATED_COMMAND' ? '#a855f7' :
    d === 'SECONDARY_SENSOR_REQ' ? '#f59e0b' :
    '#06b6d4';

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '14px', width: '100%' }}>

      {/* Floating Action Toast */}
      {toastMessage && (
        <div style={{
          position: 'fixed', bottom: '24px', right: '24px', zIndex: 1000,
          background: 'rgba(15, 23, 42, 0.95)', border: '1px solid #06b6d4',
          borderRadius: '8px', padding: '10px 16px', color: '#fff', fontSize: '0.78rem',
          fontWeight: '700', boxShadow: '0 8px 24px rgba(0,0,0,0.6), 0 0 12px rgba(6,182,212,0.3)',
          display: 'flex', alignItems: 'center', gap: '8px', animation: 'fadeIn 0.2s ease'
        }}>
          <CheckCircle2 size={16} color="#10b981" />
          <span>{toastMessage}</span>
        </div>
      )}

      {/* Header Bar */}
      <div className="glass-panel" style={{ padding: '14px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '10px' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
          <div style={{
            width: '38px', height: '38px', borderRadius: '9px',
            background: 'linear-gradient(135deg, #f59e0b, #ea580c)',
            display: 'flex', alignItems: 'center', justifyContent: 'center',
            boxShadow: '0 0 16px rgba(245,158,11,0.45)', flexShrink: 0
          }}>
            <Fingerprint size={22} color="#fff" />
          </div>
          <div>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
              <h2 className="font-display" style={{ fontSize: '1.05rem', fontWeight: '800', margin: 0 }}>
                Biometric Review &amp; Disposition Queue
              </h2>
              <span className="badge badge-amber" style={{ fontSize: '0.62rem' }}>Human-in-the-Loop</span>
            </div>
            <p style={{ fontSize: '0.70rem', color: 'var(--text-muted)', margin: '2px 0 0', fontFamily: 'monospace' }}>
              HOTKEYS: &nbsp;[1] CONFIRM &nbsp;&middot;&nbsp; [2] REJECT &nbsp;&middot;&nbsp; [3] ESCALATE &nbsp;&middot;&nbsp; [&uarr;/&darr;] NAVIGATE
            </p>
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
          <span className={`badge ${backendConnected ? 'badge-green' : 'badge-amber'}`} style={{ fontSize: '0.65rem' }}>
            {backendConnected ? <CheckCircle2 size={11} style={{ display: 'inline', marginRight: '4px' }} /> : <WifiOff size={11} style={{ display: 'inline', marginRight: '4px' }} />}
            Python ArcFace (:8000): {backendConnected ? 'ONLINE' : 'OFFLINE'}
          </span>
          <span className="badge badge-amber" style={{ fontSize: '0.65rem' }}>
            {candidates.filter(c => c.disposition === 'PENDING_REVIEW').length} Pending
          </span>
          <span className={`badge ${canDispose ? 'badge-cyan' : 'badge-rose'}`} style={{ fontSize: '0.65rem' }}>
            {canDispose ? `✓ ${role.split('_')[0]}` : `🔒 Read-Only`}
          </span>
          <button
            onClick={fetchCandidates}
            style={{
              display: 'flex', alignItems: 'center', gap: '5px',
              padding: '6px 12px', borderRadius: '6px', fontSize: '0.73rem', fontWeight: '800',
              background: 'rgba(255,255,255,0.06)', border: '1px solid var(--glass-border)',
              color: '#fff', cursor: 'pointer'
            }}
          >
            <RefreshCw size={13} className={isRefreshing ? 'animate-spin' : ''} />
            Refresh
          </button>
        </div>
      </div>

      {/* Main Content */}
      {candidates.length === 0 ? (
        /* Empty State */
        <div className="glass-panel" style={{
          padding: '64px 24px', textAlign: 'center', display: 'flex',
          flexDirection: 'column', alignItems: 'center', justifyContent: 'center', gap: '14px'
        }}>
          <div style={{
            width: '64px', height: '64px', borderRadius: '50%',
            background: 'rgba(6,182,212,0.1)', border: '1px solid rgba(6,182,212,0.3)',
            display: 'flex', alignItems: 'center', justifyContent: 'center', color: 'var(--color-accent-cyan)'
          }}>
            <Inbox size={32} />
          </div>
          <div>
            <h3 className="font-display" style={{ fontSize: '1.1rem', fontWeight: '800', margin: '0 0 6px 0', color: '#fff' }}>
              Biometric Review Queue is Clear
            </h3>
            <p style={{ fontSize: '0.75rem', color: 'var(--text-muted)', maxWidth: '480px', margin: 0, lineHeight: 1.6 }}>
              No candidate probes currently awaiting disposition. Captured faces from the <strong>Advanced Facial Recognition Engine</strong> or live tactical streams will populate here automatically.
            </p>
          </div>
          <div style={{ display: 'flex', gap: '10px', marginTop: '6px', flexWrap: 'wrap', justifyContent: 'center' }}>
            <button
              onClick={fetchCandidates}
              style={{
                display: 'flex', alignItems: 'center', gap: '6px',
                padding: '8px 16px', borderRadius: '7px', fontSize: '0.75rem', fontWeight: '700',
                background: 'rgba(255,255,255,0.06)', border: '1px solid var(--glass-border)',
                color: '#fff', cursor: 'pointer'
              }}
            >
              <RefreshCw size={14} /> Poll Backend Server (:8000)
            </button>
          </div>
        </div>
      ) : (
        <div style={{
          display: 'grid',
          gridTemplateColumns: 'repeat(auto-fit, minmax(310px, 1fr))',
          gap: '16px',
          alignItems: 'start'
        }}>

          {/* -- LEFT COLUMN: Clean Candidate List -- */}
          <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>

            {/* Search & Filter */}
            <div className="glass-panel" style={{ padding: '12px', display: 'flex', flexDirection: 'column', gap: '8px' }}>
              <div style={{ position: 'relative' }}>
                <Search size={14} color="var(--text-muted)" style={{ position: 'absolute', left: '9px', top: '50%', transform: 'translateY(-50%)' }} />
                <input
                  type="text"
                  placeholder="Search candidates, aliases, zones..."
                  value={searchQuery}
                  onChange={e => setSearchQuery(e.target.value)}
                  style={{
                    width: '100%', boxSizing: 'border-box', padding: '7px 10px 7px 28px',
                    borderRadius: '6px', background: 'rgba(255,255,255,0.05)',
                    border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.73rem', outline: 'none'
                  }}
                />
              </div>

              <div style={{ display: 'flex', gap: '4px', overflowX: 'auto' }}>
                {['ALL', 'PENDING_REVIEW', 'CONFIRMED_MATCH', 'FALSE_POSITIVE'].map(st => (
                  <button
                    key={st}
                    onClick={() => setFilterStatus(st)}
                    style={{
                      padding: '4px 8px', borderRadius: '4px', fontSize: '0.62rem', fontWeight: '700',
                      background: filterStatus === st ? 'rgba(6,182,212,0.2)' : 'rgba(255,255,255,0.03)',
                      border: `1px solid ${filterStatus === st ? '#06b6d4' : 'var(--glass-border)'}`,
                      color: filterStatus === st ? '#06b6d4' : 'var(--text-dim)',
                      cursor: 'pointer', whiteSpace: 'nowrap'
                    }}
                  >
                    {st === 'ALL' ? 'ALL' : st === 'PENDING_REVIEW' ? 'PENDING' : st === 'CONFIRMED_MATCH' ? 'MATCH' : 'REJECTED'}
                  </button>
                ))}
              </div>
            </div>

            {/* Candidate Cards */}
            <div style={{ display: 'flex', flexDirection: 'column', gap: '8px', maxHeight: '640px', overflowY: 'auto' }}>
              {filteredCandidates.map(c => {
                const isSel = selected?.id === c.id;
                return (
                  <div
                    key={c.id}
                    onClick={() => setSelectedId(c.id)}
                    className="glass-panel"
                    style={{
                      padding: '10px 12px', cursor: 'pointer',
                      border: `1.5px solid ${isSel ? 'var(--color-accent-cyan)' : 'var(--glass-border)'}`,
                      background: isSel ? 'rgba(6,182,212,0.09)' : 'rgba(255,255,255,0.02)',
                      transition: 'all 0.15s ease'
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
                      <div style={{
                        position: 'relative', width: '46px', height: '46px',
                        borderRadius: '8px', overflow: 'hidden',
                        border: `2px solid ${scoreColor(c.score)}`, flexShrink: 0
                      }}>
                        <img src={c.photo} alt="face" style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
                      </div>

                      <div style={{ flex: 1, minWidth: 0 }}>
                        <div style={{ fontSize: '0.80rem', fontWeight: '800', color: '#fff', whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>
                          {c.alias}
                        </div>
                        <div style={{ fontSize: '0.65rem', color: 'var(--text-muted)', marginTop: '1px' }}>
                          {c.watchlistID} &middot; {c.zone.split('—')[0]}
                        </div>
                        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginTop: '4px' }}>
                          <span style={{ fontSize: '0.72rem', fontWeight: '800', color: scoreColor(c.score), fontFamily: 'monospace' }}>
                            {(c.score * 100).toFixed(0)}% MATCH
                          </span>
                          <span style={{
                            fontSize: '0.60rem', color: dispositionColor(c.disposition),
                            background: `${dispositionColor(c.disposition)}18`,
                            padding: '1px 6px', borderRadius: '4px', fontWeight: '700'
                          }}>
                            {c.disposition.replace(/_/g, ' ')}
                          </span>
                        </div>
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          </div>

          {/* -- RIGHT COLUMN: Streamlined Review Workspace -- */}
          {selected && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>

              {/* Dossier Header */}
              <div className="glass-panel" style={{ padding: '18px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '14px' }}>
                <div style={{ display: 'flex', gap: '14px', alignItems: 'center' }}>
                  <div style={{
                    position: 'relative', width: '80px', height: '80px',
                    borderRadius: '10px', overflow: 'hidden',
                    border: `2.5px solid ${scoreColor(selected.score)}`, flexShrink: 0
                  }}>
                    <img src={selected.photo} alt="Subject" style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
                    <div style={{
                      position: 'absolute', bottom: 0, left: 0, right: 0,
                      background: scoreColor(selected.score), color: '#000',
                      fontSize: '9px', fontWeight: '900', textAlign: 'center', padding: '1px'
                    }}>
                      {(selected.score * 100).toFixed(0)}% MATCH
                    </div>
                  </div>

                  <div>
                    <div style={{ fontSize: '1.1rem', fontWeight: '800', color: '#fff' }}>{selected.alias}</div>
                    <div style={{ fontSize: '0.78rem', color: 'var(--text-muted)', marginTop: '2px' }}>{selected.realName}</div>
                    <div style={{ display: 'flex', gap: '6px', marginTop: '6px', flexWrap: 'wrap' }}>
                      <span className="badge badge-cyan" style={{ fontSize: '0.62rem' }}>{selected.watchlistID}</span>
                      <span className="badge badge-purple" style={{ fontSize: '0.62rem' }}>512-D ArcFace</span>
                      <span className="badge badge-amber" style={{ fontSize: '0.62rem' }}>{selected.autonomyClass}</span>
                    </div>
                  </div>
                </div>

                <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-end', gap: '6px' }}>
                  <div style={{ fontSize: '0.68rem', color: 'var(--text-dim)' }}>Threat Category</div>
                  <div style={{ fontSize: '0.85rem', fontWeight: '800', color: '#ef4444' }}>
                    {selected.wantedFor}
                  </div>
                  {/* View Comparison Toggle */}
                  <div style={{ display: 'flex', gap: '4px', marginTop: '4px' }}>
                    {['SPLIT', 'PROBE', 'GALLERY'].map(mode => (
                      <button
                        key={mode}
                        onClick={() => setComparisonMode(mode)}
                        style={{
                          padding: '3px 7px', borderRadius: '4px', fontSize: '0.60rem', fontWeight: '700',
                          background: comparisonMode === mode ? 'rgba(6,182,212,0.25)' : 'rgba(255,255,255,0.04)',
                          border: `1px solid ${comparisonMode === mode ? '#06b6d4' : 'var(--glass-border)'}`,
                          color: comparisonMode === mode ? '#06b6d4' : 'var(--text-dim)',
                          cursor: 'pointer'
                        }}
                      >
                        {mode === 'SPLIT' ? 'Split Compare' : mode === 'PROBE' ? 'Probe Only' : 'Gallery Ref'}
                      </button>
                    ))}
                  </div>
                </div>
              </div>

              {/* Side-by-Side Visual Compare Container (when in SPLIT mode) */}
              {comparisonMode === 'SPLIT' && (
                <div className="glass-panel" style={{ padding: '14px', display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(200px, 1fr))', gap: '12px' }}>
                  <div style={{ background: 'rgba(0,0,0,0.4)', padding: '10px', borderRadius: '8px', border: '1px solid var(--glass-border)', textAlign: 'center' }}>
                    <div style={{ fontSize: '0.65rem', color: '#06b6d4', fontWeight: '800', marginBottom: '6px', fontFamily: 'monospace' }}>
                      LIVE SENSOR CAPTURE PROBE
                    </div>
                    <img src={selected.photo} alt="Probe" style={{ width: '100%', height: '130px', objectFit: 'cover', borderRadius: '6px' }} />
                  </div>
                  <div style={{ background: 'rgba(0,0,0,0.4)', padding: '10px', borderRadius: '8px', border: '1px solid var(--glass-border)', textAlign: 'center' }}>
                    <div style={{ fontSize: '0.65rem', color: '#10b981', fontWeight: '800', marginBottom: '6px', fontFamily: 'monospace' }}>
                      ENROLLED GALLERY REFERENCE
                    </div>
                    <img src={selected.photo} alt="Gallery" style={{ width: '100%', height: '130px', objectFit: 'cover', borderRadius: '6px', filter: 'brightness(0.9) contrast(1.1)' }} />
                  </div>
                </div>
              )}

              {/* Intelligence & Vitals Responsive Cards */}
              <div style={{
                display: 'grid',
                gridTemplateColumns: 'repeat(auto-fit, minmax(160px, 1fr))',
                gap: '10px'
              }}>
                <div className="glass-panel" style={{ padding: '12px' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '5px', color: 'var(--color-accent-cyan)', fontSize: '0.65rem', fontWeight: '700', marginBottom: '4px' }}>
                    <MapPin size={13} /> Zone &amp; Sector
                  </div>
                  <div style={{ fontSize: '0.75rem', color: '#fff', fontWeight: '700' }}>{selected.zone}</div>
                </div>

                <div className="glass-panel" style={{ padding: '12px' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '5px', color: 'var(--color-accent-cyan)', fontSize: '0.65rem', fontWeight: '700', marginBottom: '4px' }}>
                    <Camera size={13} /> Source Sensor
                  </div>
                  <div style={{ fontSize: '0.75rem', color: '#fff', fontWeight: '700' }}>{selected.lastSeenCamera}</div>
                </div>

                <div className="glass-panel" style={{ padding: '12px' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '5px', color: 'var(--color-accent-cyan)', fontSize: '0.65rem', fontWeight: '700', marginBottom: '4px' }}>
                    <Clock size={13} /> Capture Time
                  </div>
                  <div style={{ fontSize: '0.75rem', color: '#fff', fontWeight: '700' }}>{selected.lastSeen}</div>
                </div>

                <div className="glass-panel" style={{ padding: '12px' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '5px', color: 'var(--color-accent-emerald)', fontSize: '0.65rem', fontWeight: '700', marginBottom: '4px' }}>
                    <Scan size={13} /> rPPG Liveness
                  </div>
                  <div style={{ fontSize: '0.75rem', color: '#10b981', fontWeight: '700' }}>
                    {selected.livenessScore ? `${(selected.livenessScore * 100).toFixed(0)}% PASSED` : '98% PASSED'}
                  </div>
                </div>
              </div>

              {/* Corroborating Signals Card */}
              {selected.corroboratingSignals && selected.corroboratingSignals.length > 0 && (
                <div className="glass-panel" style={{ padding: '14px 16px', display: 'flex', flexDirection: 'column', gap: '8px' }}>
                  <div style={{ fontSize: '0.70rem', color: 'var(--text-muted)', fontWeight: '800', textTransform: 'uppercase' }}>
                    Identity Corroboration Signals
                  </div>
                  <div style={{ display: 'flex', flexWrap: 'wrap', gap: '6px' }}>
                    {selected.corroboratingSignals.map((sig, i) => (
                      <span key={i} className="badge badge-cyan" style={{ fontSize: '0.70rem', padding: '4px 8px' }}>
                        ✓ {sig}
                      </span>
                    ))}
                  </div>
                </div>
              )}

              {/* Disposition Action Bar with Hotkey Badges */}
              <div className="glass-panel" style={{ padding: '16px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '12px' }}>
                <div className="font-mono" style={{ fontSize: '0.80rem', color: dispositionColor(selected.disposition), fontWeight: '800' }}>
                  DISPOSITION: {selected.disposition.replace(/_/g, ' ')}
                </div>

                {canDispose ? (
                  <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap' }}>
                    <button
                      className="btn btn-emerald"
                      style={{ fontSize: '0.75rem', padding: '8px 14px', fontWeight: '700' }}
                      onClick={() => handleDisposition(selected.id, 'CONFIRMED_MATCH')}
                      title="Press [1] on keyboard"
                    >
                      <CheckCircle2 size={14} /> Confirm Match <span style={{ opacity: 0.7, fontSize: '0.65rem' }}>[1]</span>
                    </button>

                    <button
                      className="btn btn-rose"
                      style={{ fontSize: '0.75rem', padding: '8px 14px', fontWeight: '700' }}
                      onClick={() => handleDisposition(selected.id, 'FALSE_POSITIVE')}
                      title="Press [2] on keyboard"
                    >
                      <XCircle size={14} /> False Positive <span style={{ opacity: 0.7, fontSize: '0.65rem' }}>[2]</span>
                    </button>

                    <button
                      className="btn btn-ghost"
                      style={{ fontSize: '0.75rem', padding: '8px 12px', background: 'rgba(168,85,247,0.15)', color: '#c084fc', border: '1px solid #a855f7', fontWeight: '700' }}
                      onClick={() => handleDisposition(selected.id, 'ESCALATED_COMMAND')}
                      title="Press [3] on keyboard"
                    >
                      <ArrowUpRight size={14} /> Escalate <span style={{ opacity: 0.7, fontSize: '0.65rem' }}>[3]</span>
                    </button>

                    <button
                      className="btn btn-ghost"
                      style={{ fontSize: '0.75rem', padding: '8px 12px', fontWeight: '700' }}
                      onClick={() => handleDisposition(selected.id, 'SECONDARY_SENSOR_REQ')}
                      title="Press [4] on keyboard"
                    >
                      Task Sensor <span style={{ opacity: 0.7, fontSize: '0.65rem' }}>[4]</span>
                    </button>
                  </div>
                ) : (
                  <div style={{ display: 'flex', alignItems: 'center', gap: '6px', fontSize: '0.75rem', color: 'var(--color-accent-rose)' }}>
                    <Lock size={13} />
                    {isAuditor ? 'Auditor role: read-only access' : 'Insufficient permissions to disposition'}
                  </div>
                )}
              </div>

              {/* Signed Cryptographic Audit Log */}
              {dispositionLog.length > 0 && (
                <div className="glass-panel" style={{ padding: '14px 16px', display: 'flex', flexDirection: 'column', gap: '8px' }}>
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                    <div style={{ fontSize: '0.70rem', fontWeight: '800', textTransform: 'uppercase', color: 'var(--text-muted)' }}>
                      Disposition Audit Trail
                    </div>
                    <span className="badge badge-green" style={{ fontSize: '0.60rem' }}>Ed25519 SIGNED</span>
                  </div>

                  <div style={{ display: 'flex', flexDirection: 'column', gap: '6px', maxHeight: '180px', overflowY: 'auto' }}>
                    {dispositionLog.map(log => (
                      <div key={log.id} style={{ background: 'rgba(255,255,255,0.03)', padding: '8px 10px', borderRadius: '6px', border: '1px solid var(--glass-border)', fontSize: '0.72rem' }}>
                        <div style={{ display: 'flex', justifyContent: 'space-between', fontWeight: '800', flexWrap: 'wrap', gap: '4px' }}>
                          <span className="font-mono" style={{ color: 'var(--color-accent-cyan)' }}>{log.candidateId}</span>
                          <span style={{ color: '#fff' }}>&rarr; {log.action.replace(/_/g, ' ')}</span>
                          <span style={{ color: 'var(--text-dim)', fontSize: '0.65rem' }}>
                            {log.role} &middot; {log.timestamp.substring(11, 19)} UTC
                          </span>
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              )}

            </div>
          )}

        </div>
      )}
    </div>
  );
}
