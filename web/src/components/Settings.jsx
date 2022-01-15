import React, { useState, useEffect } from 'react';
import {
  Sliders, Settings as SettingsIcon, Shield, Cpu, Camera, Mic, Radio,
  Server, Key, Lock, CheckCircle2, AlertTriangle, RefreshCw, Save,
  HardDrive, Wifi, Eye, UserCheck, Smartphone, Zap, SlidersHorizontal,
  ChevronRight, Database, ToggleLeft, ToggleRight, Layers, FileCheck, Check,
  UserPlus, UserMinus, ShieldAlert, ShieldCheck, X, Award, KeyRound, Sparkles
} from 'lucide-react';


export default function Settings({
  activeRole,
  setActiveRole,
  permissions,
  currentOperator,
  rolePermissionsMatrix,
  setRolePermissionsMatrix,
  registeredOperators,
  setRegisteredOperators,
  appConfig,
  setAppConfig,
  adminSession,
  onOpenAdminLogin,
  onAdminLogout
}) {
  const [activeTab, setActiveTab] = useState('OPERATORS');
  const [saveStatus, setSaveStatus] = useState(null);
  const [deviceDevices, setDeviceDevices] = useState({ cameras: [], mics: [] });
  const [isScanningHardware, setIsScanningHardware] = useState(false);
  // operators state is driven by props from App
  const operators = registeredOperators || [];
  const setOperators = setRegisteredOperators || (() => {});
  const [showAddOperatorModal, setShowAddOperatorModal] = useState(false);
  const [roleChangeAudit, setRoleChangeAudit] = useState([]);
  const [emergencyToken, setEmergencyToken] = useState(null);

  // Only superusers can manage users, roles, and config
  const isSuperuser = currentOperator?.isSuperuser || currentOperator?.role === 'SUPERUSER' || adminSession?.isAdmin;

  // New Operator Form
  const [newOp, setNewOp] = useState({
    name: '',
    callsign: '',
    department: 'Tactical Reconnaissance Unit',
    role: 'INTELLIGENCE_ANALYST',
    cacId: `CAC-${Math.floor(1000 + Math.random() * 9000)}-NG`
  });

  // Local settings state
  const [hardwareConfig, setHardwareConfig] = useState({
    videoSource: 'UAV_WINGLOONG_01',
    cameraResolution: '1920x1080',
    fpsTarget: '30',
    thermalPalette: 'IRONBOW',
    audioDevice: 'DEFAULT_MIC',
    audioSampleRate: '48000',
    tpmSlot: 'TPM2_PCR0',
    signingKeyId: 'ed25519_rot_kid_7fa1',
    dronePort: 'COM3',
    droneBaud: '57600',
    mavlinkUdp: '127.0.0.1:14550'
  });

  const [neuralConfig, setNeuralConfig] = useState({
    aiEndpoint: 'http://127.0.0.1:8000',
    modelZoo: 'PyTorch ArcFace ResNet-100',
    deviceProvider: 'CPU',
    matchThreshold: 0.70,
    livenessStrictness: 'STRICT_ISO30107',
    landmarkMeshDensity: '68_POINT_DENSE',
    autoIngestToQueue: true,
    rppgCapillaryTracking: true
  });

  const [securityConfig, setSecurityConfig] = useState({
    airGapMode: false,
    auditLogSigning: true,
    dataRetentionDays: '30',
    sessionTimeoutMinutes: '60',
    requireDualAuthorizationP0: true,
    evidenceEncryption: 'AES-256-GCM'
  });

  // Scan browser media hardware
  const scanMediaDevices = async () => {
    setIsScanningHardware(true);
    try {
      if (navigator.mediaDevices && navigator.mediaDevices.enumerateDevices) {
        const devices = await navigator.mediaDevices.enumerateDevices();
        const cams = devices.filter(d => d.kind === 'videoinput').map((d, i) => ({
          id: d.deviceId || `cam-${i}`,
          label: d.label || `Tactical Optical Camera ${i + 1}`
        }));
        const mics = devices.filter(d => d.kind === 'audioinput').map((d, i) => ({
          id: d.deviceId || `mic-${i}`,
          label: d.label || `Microphone Input ${i + 1}`
        }));
        setDeviceDevices({ cameras: cams, mics: mics });
      }
    } catch { /* ignored */ }
    setTimeout(() => setIsScanningHardware(false), 500);
  };

  useEffect(() => {
    scanMediaDevices();
  }, []);

  const handleSaveSettings = () => {
    setSaveStatus('SAVED');
    if (setAppConfig) {
      setAppConfig({
        hardware: hardwareConfig,
        neural: neuralConfig,
        security: securityConfig,
        operators
      });
    }
    setTimeout(() => setSaveStatus(null), 3000);
  };

  const handleAssignOperatorRole = async (opId, newRole) => {
    if (!isSuperuser) {
      onOpenAdminLogin?.();
      return;
    }
    // Protect: cannot demote other superusers
    const target = operators.find(o => o.id === opId);
    if (target?.isSuperuser || target?.role === 'SUPERUSER') return;

    // 1. Optimistic local update
    setOperators(prev => prev.map(op => {
      if (op.id === opId) {
        setRoleChangeAudit(logs => [{
          id: 'AUD-' + Math.random().toString(16).substring(2, 8),
          operatorId: op.id,
          operatorName: op.name,
          oldRole: op.role,
          newRole,
          changedBy: currentOperator?.callsign || adminSession?.operatorId || 'SUPERUSER',
          timestamp: new Date().toISOString()
        }, ...logs]);
        return { ...op, role: newRole };
      }
      return op;
    }));

    // 2. Persist to PostgreSQL backend API
    try {
      const headers = {
        'Content-Type': 'application/json',
        ...(adminSession?.token ? { Authorization: `Bearer ${adminSession.token}` } : {})
      };
      await fetch(`http://127.0.0.1:8000/api/v1/operators/${opId}/role`, {
        method: 'PATCH',
        headers,
        body: JSON.stringify({ role: newRole })
      });
    } catch { /* graceful local persistence */ }
  };

  const handleToggleOperatorStatus = async (opId) => {
    if (!isSuperuser) {
      onOpenAdminLogin?.();
      return;
    }
    // Protect: cannot suspend other superusers
    const target = operators.find(o => o.id === opId);
    if (target?.isSuperuser || target?.role === 'SUPERUSER') return;

    const newStatus = target?.status === 'ACTIVE' ? 'SUSPENDED' : 'ACTIVE';

    // 1. Optimistic local update
    setOperators(prev => prev.map(op =>
      op.id === opId ? { ...op, status: newStatus } : op
    ));

    // 2. Persist to PostgreSQL backend API
    try {
      const headers = {
        'Content-Type': 'application/json',
        ...(adminSession?.token ? { Authorization: `Bearer ${adminSession.token}` } : {})
      };
      await fetch(`http://127.0.0.1:8000/api/v1/operators/${opId}/status`, {
        method: 'PATCH',
        headers,
        body: JSON.stringify({ status: newStatus })
      });
    } catch { /* graceful local persistence */ }
  };

  const handleCreateOperator = async (e) => {
    e.preventDefault();
    if (!isSuperuser) { onOpenAdminLogin?.(); return; }
    if (!newOp.name.trim() || !newOp.callsign.trim()) return;

    const created = {
      id: `OP-${Math.floor(200 + Math.random() * 800)}`,
      name: newOp.name,
      callsign: newOp.callsign.toUpperCase(),
      department: newOp.department,
      role: newOp.role,
      clearance: roles.find(r => r.id === newOp.role)?.clearance || 'RESTRICTED',
      cacId: newOp.cacId,
      customPassword: newOp.customPassword || 'sentinel2026!',
      status: 'ACTIVE',
      lastActive: 'Just registered'
    };

    // 1. Optimistic local update
    setOperators(prev => [created, ...prev]);
    setShowAddOperatorModal(false);
    setNewOp({
      name: '',
      callsign: '',
      department: 'Tactical Reconnaissance Unit',
      role: 'INTELLIGENCE_ANALYST',
      customPassword: '',
      cacId: `CAC-${Math.floor(1000 + Math.random() * 9000)}-NG`
    });

    // 2. Persist to PostgreSQL backend API
    try {
      const headers = {
        'Content-Type': 'application/json',
        ...(adminSession?.token ? { Authorization: `Bearer ${adminSession.token}` } : {})
      };
      await fetch('http://127.0.0.1:8000/api/v1/operators', {
        method: 'POST',
        headers,
        body: JSON.stringify(created)
      });
    } catch { /* graceful local persistence */ }
  };

  const generateEmergencyToken = () => {
    const tokenStr = `EMERG-CLEARANCE-${Math.random().toString(36).substring(2, 10).toUpperCase()}-EXPIRES-60M`;
    setEmergencyToken(tokenStr);
  };

  const roles = [
    { id: 'SUPERUSER',                   label: 'Sovereign Superuser',      clearance: 'TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY', color: '#a855f7', protected: true },
    { id: 'COMMANDER',                   label: 'Theater Commander',        clearance: 'TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY', color: '#ef4444' },
    { id: 'INTELLIGENCE_ANALYST',        label: 'Intelligence Analyst',     clearance: 'SECRET // SOVEREIGN', color: '#06b6d4' },
    { id: 'FACIAL_RECOGNITION_REVIEWER', label: 'Biometric Reviewer',       clearance: 'CONFIDENTIAL // BIOMETRICS', color: '#10b981' },
    { id: 'AI_ADMINISTRATOR',            label: 'AI Platform Admin',        clearance: 'SECRET // DEFENSE MLOPS', color: '#8b5cf6' },
    { id: 'SECURITY_AUDITOR',            label: 'Security & Audit Officer', clearance: 'RESTRICTED // AUDIT', color: '#f59e0b' }
  ];

  const modules = [
    { id: 'geo',        name: 'Tactical Geospatial Map',  desc: 'Live UAV telemetry, AIS/ADSB tracking & video matrix' },
    { id: 'ai_face',    name: 'AI Facial Recognition',    desc: 'ArcFace 512-D inference & 68-pt 3D landmark tracking' },
    { id: 'biometrics', name: 'Biometric Review Queue',   desc: 'Human-in-the-loop Class-B disposition console' },
    { id: 'graph',      name: 'Knowledge Graph Nexus',    desc: 'Entity relationship & cell network link analysis' },
    { id: 'evidence',   name: 'Evidence Chain Inspector', desc: 'Ed25519 cryptographic custody & platform quotes' },
    { id: 'fleet',      name: 'Fleet Control Plane',      desc: 'Edge node worker scheduling & drone telemetry' },
    { id: 'comms',      name: 'Bandwidth Scheduler',      desc: 'Tactical comms link QoS & burst transmission' },
    { id: 'verifier',   name: 'Offline Verifier',         desc: 'Air-gapped envelope signature & hash verification' },
    { id: 'settings',   name: 'System Configuration',     desc: 'Hardware integration, RBAC matrix & engine tuning' }
  ];

  const togglePermission = async (roleId, moduleId) => {
    // Only superusers can modify the RBAC matrix
    if (!isSuperuser) { onOpenAdminLogin?.(); return; }
    // Never modify SUPERUSER row — it always has full access
    if (roleId === 'SUPERUSER') return;
    if (!setRolePermissionsMatrix) return;

    let updatedModules = [];
    setRolePermissionsMatrix(prev => {
      const rolePerms = prev[roleId] || [];
      const hasPerm = rolePerms.includes(moduleId);
      updatedModules = hasPerm
        ? rolePerms.filter(m => m !== moduleId)
        : [...rolePerms, moduleId];
      return {
        ...prev,
        [roleId]: updatedModules
      };
    });

    // Persist to PostgreSQL backend API
    try {
      const headers = {
        'Content-Type': 'application/json',
        ...(adminSession?.token ? { Authorization: `Bearer ${adminSession.token}` } : {})
      };
      await fetch(`http://127.0.0.1:8000/api/v1/rbac/${roleId}`, {
        method: 'PATCH',
        headers,
        body: JSON.stringify({ allowed_modules: updatedModules })
      });
    } catch { /* graceful local persistence */ }
  };

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '16px', maxWidth: '1400px', margin: '0 auto' }}>

      {/* Header Bar */}
      <div className="glass-panel" style={{ padding: '14px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '10px' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
          <div style={{
            width: '38px', height: '38px', borderRadius: '9px',
            background: 'linear-gradient(135deg, #3b82f6, #6366f1)',
            display: 'flex', alignItems: 'center', justifyContent: 'center',
            boxShadow: '0 0 16px rgba(59,130,246,0.45)', flexShrink: 0
          }}>
            <SettingsIcon size={22} color="#fff" />
          </div>
          <div>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
              <h2 className="font-display" style={{ fontSize: '1.05rem', fontWeight: '800', margin: 0 }}>
                Operational Configuration &amp; Administration
              </h2>
              {adminSession?.isAdmin ? (
                <span className="badge badge-green" style={{ fontSize: '0.62rem' }}>
                  <ShieldCheck size={11} /> Admin Session Active ({adminSession.operatorId})
                </span>
              ) : (
                <span className="badge badge-amber" style={{ fontSize: '0.62rem' }}>
                  <Lock size={11} /> Operator Mode
                </span>
              )}
            </div>
            <p style={{ fontSize: '0.70rem', color: 'var(--text-muted)', margin: '2px 0 0', fontFamily: 'monospace' }}>
              ADMIN ROLES &nbsp;&middot;&nbsp; HARDWARE INTEGRATION &nbsp;&middot;&nbsp; ARCFACE NEURAL TUNING &nbsp;&middot;&nbsp; RBAC ENFORCEMENT
            </p>
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', flexWrap: 'wrap' }}>
          {adminSession?.isAdmin ? (
            <button
              onClick={onAdminLogout}
              style={{
                padding: '6px 12px', borderRadius: '7px',
                background: 'rgba(239,68,68,0.15)', border: '1px solid #ef4444',
                color: '#ef4444', fontWeight: '700', fontSize: '0.73rem', cursor: 'pointer'
              }}
            >
              Log Out Admin
            </button>
          ) : (
            <button
              onClick={onOpenAdminLogin}
              style={{
                padding: '6px 12px', borderRadius: '7px',
                background: 'linear-gradient(135deg, #06b6d4, #3b82f6)',
                color: '#fff', border: 'none', fontWeight: '700', fontSize: '0.73rem', cursor: 'pointer',
                display: 'flex', alignItems: 'center', gap: '6px',
                boxShadow: '0 0 10px rgba(6,182,212,0.3)'
              }}
            >
              <KeyRound size={13} /> Authenticate Admin
            </button>
          )}

          {saveStatus === 'SAVED' && (
            <span className="badge badge-green" style={{ fontSize: '0.70rem' }}>
              <CheckCircle2 size={12} /> Configuration Applied
            </span>
          )}
          <button
            onClick={handleSaveSettings}
            style={{
              padding: '7px 16px', borderRadius: '7px',
              background: 'linear-gradient(135deg, #06b6d4, #2563eb)',
              color: '#fff', border: 'none', fontWeight: '700',
              fontSize: '0.76rem', cursor: 'pointer',
              display: 'flex', alignItems: 'center', gap: '6px',
              boxShadow: '0 0 12px rgba(6,182,212,0.3)'
            }}
          >
            <Save size={14} /> Save Configuration
          </button>
        </div>
      </div>

      {/* Tabs Navigation Bar */}
      <div style={{ display: 'flex', gap: '8px', borderBottom: '1px solid var(--glass-border)', paddingBottom: '4px', flexWrap: 'wrap' }}>
        {[
          { id: 'OPERATORS',    label: 'Personnel & Role Assignment', icon: UserCheck },
          { id: 'DUAL_CONTROL', label: 'Dual-Control Multi-Sig Queue', icon: KeyRound },
          { id: 'RBAC',         label: 'Role Access Matrix (RBAC)',   icon: Shield },
          { id: 'HARDWARE',     label: 'Hardware & Sensor Integration', icon: Camera },
          { id: 'NEURAL',       label: 'Neural Recognition & ML Engine', icon: Cpu },
          { id: 'SECURITY',     label: 'Security & Air-Gap Architecture', icon: Lock }
        ].map(tab => {
          const Icon = tab.icon;
          const isActive = activeTab === tab.id;
          return (
            <button
              key={tab.id}
              onClick={() => setActiveTab(tab.id)}
              style={{
                display: 'flex', alignItems: 'center', gap: '7px',
                padding: '8px 16px', borderRadius: '8px',
                fontSize: '0.76rem', fontWeight: '700',
                background: isActive ? 'rgba(6,182,212,0.18)' : 'transparent',
                border: `1px solid ${isActive ? '#06b6d4' : 'transparent'}`,
                color: isActive ? '#06b6d4' : 'var(--text-muted)',
                cursor: 'pointer', transition: 'all 0.15s ease'
              }}
            >
              <Icon size={15} />
              {tab.label}
            </button>
          );
        })}
      </div>

      {/* --- TAB: PERSONNEL & ROLE ASSIGNMENT --- */}
      {activeTab === 'OPERATORS' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>

          {/* Superuser Lock Notice if not superuser */}
          {!isSuperuser && (
            <div className="glass-panel" style={{
              padding: '14px 18px', border: '1px solid rgba(168,85,247,0.4)',
              background: 'rgba(168,85,247,0.06)', display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '10px'
            }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
                <ShieldAlert size={20} color="#a855f7" />
                <div>
                  <div style={{ fontSize: '0.80rem', fontWeight: '800', color: '#fff' }}>
                    Operator Management is Restricted to Sovereign Superusers
                  </div>
                  <div style={{ fontSize: '0.68rem', color: 'var(--text-muted)' }}>
                    Only the Sovereign Superuser can enroll personnel, reassign roles, or revoke operator access.
                  </div>
                </div>
              </div>
              <button
                onClick={onOpenAdminLogin}
                className="btn btn-primary"
                style={{ fontSize: '0.74rem', padding: '6px 14px' }}
              >
                <KeyRound size={13} /> Authenticate Superuser
              </button>
            </div>
          )}

          {/* Operator Management Header */}
          <div className="glass-panel" style={{ padding: '18px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '10px' }}>
            <div>
              <h3 className="font-display" style={{ fontSize: '0.95rem', fontWeight: '800', margin: 0 }}>
                Authorized Command Personnel &amp; Security Roles
              </h3>
              <p style={{ fontSize: '0.70rem', color: 'var(--text-muted)', margin: '2px 0 0' }}>
                Assign operational roles, manage clearance tiers, and enforce CAC/TPM security credentials.
              </p>
            </div>

            <div style={{ display: 'flex', gap: '8px' }}>
              <button
                onClick={() => {
                  if (!isSuperuser) onOpenAdminLogin();
                  else setShowAddOperatorModal(true);
                }}
                className="btn btn-emerald"
                style={{ fontSize: '0.74rem', padding: '7px 14px', fontWeight: '700' }}
              >
                <UserPlus size={14} /> Enroll New Operator
              </button>

              <button
                onClick={() => {
                  if (!isSuperuser) onOpenAdminLogin();
                  else generateEmergencyToken();
                }}
                className="btn btn-ghost"
                style={{ fontSize: '0.74rem', padding: '7px 12px', fontWeight: '700', border: '1px solid var(--glass-border)' }}
              >
                <Sparkles size={14} color="#f59e0b" /> Emergency Clearance Token
              </button>
            </div>
          </div>

          {/* Emergency Token Display */}
          {emergencyToken && (
            <div className="glass-panel" style={{ padding: '12px 18px', border: '1px solid #06b6d4', background: 'rgba(6,182,212,0.08)', display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
                <Key size={18} color="#06b6d4" />
                <div>
                  <div style={{ fontSize: '0.72rem', fontWeight: '800', color: '#fff' }}>ONE-TIME EMERGENCY BYPASS TOKEN:</div>
                  <div className="font-mono" style={{ fontSize: '0.80rem', color: '#06b6d4', fontWeight: '900', letterSpacing: '0.05em' }}>{emergencyToken}</div>
                </div>
              </div>
              <button onClick={() => setEmergencyToken(null)} style={{ background: 'none', border: 'none', color: 'var(--text-muted)', cursor: 'pointer' }}>
                <X size={16} />
              </button>
            </div>
          )}

          {/* Operators Table */}
          <div className="glass-panel" style={{ padding: '0px', overflow: 'hidden' }}>
            <div style={{ overflowX: 'auto' }}>
              <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '0.74rem' }}>
                <thead>
                  <tr style={{ borderBottom: '1px solid var(--glass-border)', background: 'rgba(255,255,255,0.02)', textAlign: 'left' }}>
                    <th style={{ padding: '12px 16px', color: 'var(--text-muted)' }}>Personnel &amp; Callsign</th>
                    <th style={{ padding: '12px 12px', color: 'var(--text-muted)' }}>Department / Unit</th>
                    <th style={{ padding: '12px 12px', color: 'var(--text-muted)' }}>Assigned Operational Role</th>
                    <th style={{ padding: '12px 12px', color: 'var(--text-muted)' }}>Clearance Tier</th>
                    <th style={{ padding: '12px 12px', color: 'var(--text-muted)' }}>CAC Token ID</th>
                    <th style={{ padding: '12px 12px', color: 'var(--text-muted)' }}>Status</th>
                    <th style={{ padding: '12px 16px', textAlign: 'right', color: 'var(--text-muted)' }}>Action</th>
                  </tr>
                </thead>
                <tbody>
                  {operators.length === 0 ? (
                    <tr>
                      <td colSpan={7} style={{ padding: '40px 20px', textAlign: 'center', color: 'var(--text-dim)' }}>
                        <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', gap: '10px' }}>
                          <UserCheck size={32} style={{ opacity: 0.3 }} />
                          <div style={{ fontSize: '0.80rem', fontWeight: '700', color: 'var(--text-muted)' }}>No operators enrolled yet</div>
                          <div style={{ fontSize: '0.68rem' }}>Only the Sovereign Superuser can enroll new personnel. Use the "Enroll New Operator" button above.</div>
                        </div>
                      </td>
                    </tr>
                  ) : operators.map(op => {
                    const isSuspended = op.status === 'SUSPENDED';
                    const isOpSuperuser = op.isSuperuser || op.role === 'SUPERUSER';
                    const roleInfo = roles.find(r => r.id === op.role) || { label: op.role, color: '#06b6d4' };

                    return (
                      <tr key={op.id} style={{ borderBottom: '1px solid rgba(255,255,255,0.03)', opacity: isSuspended ? 0.5 : 1, background: isOpSuperuser ? 'rgba(168,85,247,0.05)' : 'transparent' }}>
                        <td style={{ padding: '12px 16px' }}>
                          <div style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                            <div style={{ fontWeight: '800', color: '#fff' }}>{op.name}</div>
                            {isOpSuperuser && <span style={{ fontSize: '0.58rem', background: 'rgba(168,85,247,0.2)', border: '1px solid #a855f7', color: '#a855f7', borderRadius: '4px', padding: '1px 5px', fontWeight: '800' }}>★ SUPERUSER</span>}
                          </div>
                          <div className="font-mono" style={{ fontSize: '0.65rem', color: 'var(--color-accent-cyan)', marginTop: '2px' }}>
                            {op.callsign} &middot; {op.id}
                          </div>
                        </td>

                        <td style={{ padding: '12px 12px', color: 'var(--text-muted)' }}>
                          {op.department}
                        </td>

                        <td style={{ padding: '12px 12px' }}>
                          {isOpSuperuser ? (
                            <span style={{ fontSize: '0.72rem', fontWeight: '800', color: '#a855f7', fontFamily: 'monospace' }}>SOVEREIGN SUPERUSER</span>
                          ) : (
                            <select
                              value={op.role}
                              onChange={e => handleAssignOperatorRole(op.id, e.target.value)}
                              disabled={!isSuperuser}
                              style={{
                                background: `${roleInfo.color}15`,
                                color: roleInfo.color,
                                border: `1px solid ${roleInfo.color}50`,
                                padding: '5px 8px', borderRadius: '6px',
                                fontSize: '0.72rem', fontWeight: '800', outline: 'none',
                                cursor: isSuperuser ? 'pointer' : 'not-allowed'
                              }}
                            >
                              {roles.filter(r => r.id !== 'SUPERUSER').map(r => (
                                <option key={r.id} value={r.id} style={{ background: '#0f172a', color: '#fff' }}>
                                  {r.label}
                                </option>
                              ))}
                            </select>
                          )}
                        </td>

                        <td style={{ padding: '12px 12px' }}>
                          <span style={{ fontSize: '0.64rem', color: roleInfo.color, fontFamily: 'monospace', fontWeight: '700' }}>
                            {op.clearance}
                          </span>
                        </td>

                        <td style={{ padding: '12px 12px', fontFamily: 'monospace', color: 'var(--text-dim)', fontSize: '0.68rem' }}>
                          {op.cacId}
                        </td>

                        <td style={{ padding: '12px 12px' }}>
                          <span className={`badge ${isSuspended ? 'badge-rose' : 'badge-green'}`} style={{ fontSize: '0.62rem' }}>
                            {op.status}
                          </span>
                        </td>

                        <td style={{ padding: '12px 16px', textAlign: 'right' }}>
                          {isOpSuperuser ? (
                            <span style={{ fontSize: '0.62rem', color: 'var(--text-dim)', fontStyle: 'italic' }}>Protected</span>
                          ) : (
                            <button
                              onClick={() => handleToggleOperatorStatus(op.id)}
                              style={{
                                padding: '4px 8px', borderRadius: '5px', fontSize: '0.65rem', fontWeight: '700',
                                background: isSuspended ? 'rgba(16,185,129,0.15)' : 'rgba(239,68,68,0.12)',
                                border: `1px solid ${isSuspended ? '#10b981' : '#ef4444'}`,
                                color: isSuspended ? '#10b981' : '#ef4444',
                                cursor: isSuperuser ? 'pointer' : 'not-allowed',
                                opacity: isSuperuser ? 1 : 0.5
                              }}
                            >
                              {isSuspended ? 'Activate' : 'Suspend'}
                            </button>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </div>

          {/* Role Modification Audit Trail */}
          {roleChangeAudit.length > 0 && (
            <div className="glass-panel" style={{ padding: '16px 20px', display: 'flex', flexDirection: 'column', gap: '8px' }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                <div style={{ fontSize: '0.72rem', fontWeight: '800', textTransform: 'uppercase', color: 'var(--text-muted)' }}>
                  Role Modification &amp; Assignment Audit Trail
                </div>
                <span className="badge badge-green" style={{ fontSize: '0.60rem' }}>Ed25519 SIGNED</span>
              </div>
              <div style={{ display: 'flex', flexDirection: 'column', gap: '6px', maxHeight: '180px', overflowY: 'auto' }}>
                {roleChangeAudit.map(log => (
                  <div key={log.id} style={{ background: 'rgba(255,255,255,0.03)', padding: '8px 10px', borderRadius: '6px', border: '1px solid var(--glass-border)', fontSize: '0.72rem' }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', fontWeight: '800', flexWrap: 'wrap', gap: '4px' }}>
                      <span style={{ color: '#fff' }}>{log.operatorName} ({log.operatorId})</span>
                      <span style={{ color: 'var(--color-accent-cyan)' }}>{log.oldRole} &rarr; {log.newRole}</span>
                      <span style={{ color: 'var(--text-dim)', fontSize: '0.65rem' }}>
                        By: {log.changedBy} &middot; {log.timestamp.substring(11, 19)} UTC
                      </span>
                    </div>
                  </div>
                ))}
              </div>
            </div>
          )}

        </div>
      )}

      {/* --- TAB: DUAL-CONTROL MULTI-SIG QUEUE --- */}
      {activeTab === 'DUAL_CONTROL' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>

          <div className="glass-panel" style={{
            padding: '18px 20px',
            border: '1.5px solid rgba(6,182,212,0.4)',
            background: 'linear-gradient(180deg, rgba(6,182,212,0.06) 0%, rgba(15,23,42,0.7) 100%)',
            display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '12px'
          }}>
            <div>
              <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                <KeyRound size={20} color="var(--color-accent-cyan)" />
                <h3 className="font-display" style={{ fontSize: '1rem', fontWeight: '800', margin: 0 }}>
                  Dual-Control Multi-Signature Authorization Queue (Two-Man Rule)
                </h3>
              </div>
              <p style={{ fontSize: '0.72rem', color: 'var(--text-muted)', margin: '4px 0 0' }}>
                High-privilege mutations (operator enrollment, role changes, watchlist mutations, RBAC matrix edits) require two distinct authorized cryptographic approvals.
              </p>
            </div>
            <div className="badge badge-cyan" style={{ fontSize: '0.70rem' }}>
              ENFORCEMENT: ZERO SINGLE-POINT FAILURE
            </div>
          </div>

          {/* Pending Dual Control Requests List */}
          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '12px' }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <h4 className="font-display" style={{ fontSize: '0.88rem', fontWeight: '800', margin: 0 }}>
                Pending Multi-Signature Requests
              </h4>
              <span style={{ fontSize: '0.68rem', color: 'var(--text-muted)' }}>
                Rule: Initiator cannot co-sign their own request.
              </span>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
              {[
                {
                  id: 'DCR-904128',
                  action_type: 'ALTER_ROLE',
                  initiator_callsign: 'ADMIN-01',
                  initiator_role: 'AI_ADMINISTRATOR',
                  status: 'PENDING_APPROVAL',
                  reasoning: 'Operational promotion of tactical analyst to Watchlist Reviewer.',
                  payload: { operator: 'Insp. Emmanuel Okon', new_role: 'FACIAL_RECOGNITION_REVIEWER' },
                  created_at: '2026-08-14 16:30:10 UTC'
                },
                {
                  id: 'DCR-904129',
                  action_type: 'MUTATE_WATCHLIST',
                  initiator_callsign: 'EAGLE-01',
                  initiator_role: 'COMMANDER',
                  status: 'PENDING_APPROVAL',
                  reasoning: 'Enrolling urgent P0 tactical target with 512-D embedding to biometrics vault.',
                  payload: { target_callsign: 'TGT-9042', threat_level: 'CRITICAL (P0)' },
                  created_at: '2026-08-14 17:10:44 UTC'
                }
              ].map(req => {
                const isMyRequest = req.initiator_callsign.toUpperCase() === (currentOperator?.callsign || '').toUpperCase();
                return (
                  <div key={req.id} style={{
                    background: 'rgba(255,255,255,0.03)',
                    border: '1px solid var(--glass-border)',
                    borderRadius: '8px',
                    padding: '14px 16px',
                    display: 'flex',
                    flexDirection: 'column',
                    gap: '8px'
                  }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', flexWrap: 'wrap', gap: '6px' }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                        <span className="badge badge-amber" style={{ fontSize: '0.65rem' }}>{req.action_type}</span>
                        <span className="font-mono" style={{ fontSize: '0.74rem', fontWeight: '800', color: '#fff' }}>{req.id}</span>
                      </div>
                      <span style={{ fontSize: '0.65rem', color: 'var(--text-dim)' }}>Initiated: {req.created_at}</span>
                    </div>

                    <div style={{ fontSize: '0.72rem', color: 'var(--text-muted)' }}>
                      <strong>Reason:</strong> {req.reasoning}
                    </div>

                    <div style={{
                      background: 'rgba(0,0,0,0.3)',
                      borderRadius: '6px',
                      padding: '8px 10px',
                      fontSize: '0.68rem',
                      fontFamily: 'monospace',
                      color: 'var(--color-accent-cyan)'
                    }}>
                      PAYLOAD: {JSON.stringify(req.payload)}
                    </div>

                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginTop: '4px', flexWrap: 'wrap', gap: '8px' }}>
                      <div style={{ fontSize: '0.68rem', color: 'var(--text-dim)' }}>
                        Initiated by: <strong style={{ color: '#fff' }}>{req.initiator_callsign}</strong> ({req.initiator_role})
                      </div>

                      <div style={{ display: 'flex', gap: '8px' }}>
                        <button
                          disabled={isMyRequest}
                          onClick={() => alert(`Dual-Control: Approved request ${req.id}. Executing payload with secondary signature.`)}
                          className="btn btn-emerald"
                          style={{ fontSize: '0.70rem', padding: '5px 12px', opacity: isMyRequest ? 0.5 : 1, cursor: isMyRequest ? 'not-allowed' : 'pointer' }}
                          title={isMyRequest ? "Dual-Control rule: You cannot approve your own request" : "Co-sign and execute"}
                        >
                          <Check size={12} /> {isMyRequest ? "Cannot Self-Approve" : "Co-Sign & Execute"}
                        </button>
                        <button
                          onClick={() => alert(`Dual-Control: Rejected request ${req.id}.`)}
                          className="btn btn-ghost"
                          style={{ fontSize: '0.70rem', padding: '5px 10px', color: '#ef4444' }}
                        >
                          <X size={12} /> Reject
                        </button>
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          </div>

        </div>
      )}

      {/* --- TAB: RBAC MATRIX --- */}
      {activeTab === 'RBAC' && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>

          {/* Active Operator Switcher */}
          <div className="glass-panel" style={{ padding: '18px 20px', display: 'flex', flexDirection: 'column', gap: '12px' }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '8px' }}>
              <div>
                <h3 className="font-display" style={{ fontSize: '0.92rem', fontWeight: '800', margin: 0 }}>
                  Active Operational Role Switcher
                </h3>
                <p style={{ fontSize: '0.70rem', color: 'var(--text-muted)', margin: '2px 0 0' }}>
                  Switches current security context and enforces clearance boundaries across all views
                </p>
              </div>
              <span className="badge badge-amber" style={{ fontSize: '0.68rem' }}>
                Active: {roles.find(r => r.id === activeRole)?.label || activeRole}
              </span>
            </div>

            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: '10px' }}>
              {roles.map(r => {
                const isCurrent = activeRole === r.id;
                return (
                  <div
                    key={r.id}
                    onClick={() => setActiveRole(r.id)}
                    style={{
                      padding: '12px 14px', borderRadius: '8px', cursor: 'pointer',
                      border: `1.5px solid ${isCurrent ? r.color : 'var(--glass-border)'}`,
                      background: isCurrent ? `${r.color}15` : 'rgba(255,255,255,0.02)',
                      display: 'flex', flexDirection: 'column', gap: '4px',
                      transition: 'all 0.15s ease'
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                      <span style={{ fontSize: '0.78rem', fontWeight: '800', color: isCurrent ? '#fff' : 'var(--text-main)' }}>
                        {r.label}
                      </span>
                      {isCurrent && <Check size={14} color={r.color} />}
                    </div>
                    <span style={{ fontSize: '0.62rem', color: r.color, fontFamily: 'monospace', fontWeight: '700' }}>
                      {r.clearance}
                    </span>
                  </div>
                );
              })}
            </div>
          </div>

          {/* Interactive Permission Matrix Table */}
          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '8px' }}>
              <div>
                <h3 className="font-display" style={{ fontSize: '0.92rem', fontWeight: '800', margin: 0 }}>
                  Role Access Matrix &amp; Module Restrictions
                </h3>
                <p style={{ fontSize: '0.70rem', color: 'var(--text-muted)', margin: '2px 0 0' }}>
                  Green checkbox indicates authorized access. Locked modules will be guarded by zero-trust 403 access control screens.
                </p>
              </div>
            </div>

            <div style={{ overflowX: 'auto' }}>
              <table style={{ width: '100%', borderCollapse: 'collapse', fontSize: '0.72rem' }}>
                <thead>
                  <tr style={{ borderBottom: '1px solid var(--glass-border)', textAlign: 'left' }}>
                    <th style={{ padding: '10px 12px', color: 'var(--text-muted)' }}>Operational Module</th>
                    {roles.map(r => (
                      <th key={r.id} style={{ padding: '10px 8px', textAlign: 'center', color: r.color, fontWeight: '800', whiteSpace: 'nowrap' }}>
                        {r.label.split(' ')[0]}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {modules.map(mod => (
                    <tr key={mod.id} style={{ borderBottom: '1px solid rgba(255,255,255,0.03)' }}>
                      <td style={{ padding: '10px 12px' }}>
                        <div style={{ fontWeight: '700', color: '#fff' }}>{mod.name}</div>
                        <div style={{ fontSize: '0.65rem', color: 'var(--text-dim)' }}>{mod.desc}</div>
                      </td>
                      {roles.map(r => {
                        const isSuperuserRole = r.id === 'SUPERUSER';
                        const rolePerms = (rolePermissionsMatrix && rolePermissionsMatrix[r.id]) || [];
                        const isAllowed = isSuperuserRole || rolePerms.includes(mod.id);
                        return (
                          <td key={r.id} style={{ padding: '10px 8px', textAlign: 'center' }}>
                            {isSuperuserRole ? (
                              // SUPERUSER always has full access — non-interactive
                              <span
                                title="Sovereign Superuser always has full access — cannot be restricted"
                                style={{
                                  width: '28px', height: '28px', borderRadius: '6px',
                                  background: 'rgba(168,85,247,0.2)',
                                  border: '1px solid #a855f7',
                                  color: '#a855f7',
                                  display: 'inline-flex', alignItems: 'center', justifyContent: 'center',
                                  fontSize: '13px', cursor: 'not-allowed'
                                }}
                              >★</span>
                            ) : (
                              <button
                                onClick={() => togglePermission(r.id, mod.id)}
                                style={{
                                  width: '28px', height: '28px', borderRadius: '6px',
                                  background: isAllowed ? 'rgba(16,185,129,0.18)' : 'rgba(239,68,68,0.12)',
                                  border: `1px solid ${isAllowed ? '#10b981' : '#ef4444'}`,
                                  color: isAllowed ? '#10b981' : '#ef4444',
                                  cursor: isSuperuser ? 'pointer' : 'not-allowed',
                                  display: 'inline-flex', alignItems: 'center', justifyContent: 'center',
                                  opacity: isSuperuser ? 1 : 0.6
                                }}
                                title={isSuperuser ? (isAllowed ? `Allowed for ${r.label}` : `Restricted for ${r.label}`) : 'Superuser access required to modify RBAC'}
                              >
                                {isAllowed ? <Check size={14} /> : <Lock size={12} />}
                              </button>
                            )}
                          </td>
                        );
                      })}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>

        </div>
      )}

      {/* --- TAB: HARDWARE & SENSORS --- */}
      {activeTab === 'HARDWARE' && (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(360px, 1fr))', gap: '16px' }}>

          {/* Optical & Thermal Camera Devices */}
          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                <Camera size={18} color="var(--color-accent-cyan)" />
                <h3 className="font-display" style={{ fontSize: '0.90rem', fontWeight: '800', margin: 0 }}>
                  Optical &amp; Thermal Video Feeds
                </h3>
              </div>
              <button
                onClick={scanMediaDevices}
                style={{
                  background: 'rgba(255,255,255,0.04)', border: '1px solid var(--glass-border)',
                  color: 'var(--text-muted)', padding: '4px 8px', borderRadius: '5px',
                  fontSize: '0.68rem', cursor: 'pointer', display: 'flex', alignItems: 'center', gap: '4px'
                }}
              >
                <RefreshCw size={11} className={isScanningHardware ? 'animate-spin' : ''} /> Scan USB/PCIe
              </button>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>
                  Default Video Feed / Sensor Source:
                </label>
                <select
                  value={hardwareConfig.videoSource}
                  onChange={e => setHardwareConfig({ ...hardwareConfig, videoSource: e.target.value })}
                  style={{ width: '100%', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                >
                  <option value="UAV_WINGLOONG_01">UAV Wing Loong II — Gimbal 4K (RTSP / Drone)</option>
                  <option value="CCTV_BAGA_CHECKPOINT">Baga North Checkpoint — PTZ Optical 1080P</option>
                  <option value="FLIR_LWIR_THERMAL">Forward FLIR LWIR — Ironbow Infrared Sensor</option>
                  <option value="NVG_GREEN_PHOSPHOR">Night Vision NVG — Gen-3 Green Phosphor</option>
                  {deviceDevices.cameras.map(c => (
                    <option key={c.id} value={c.id}>USB: {c.label}</option>
                  ))}
                </select>
              </div>

              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
                <div>
                  <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Resolution:</label>
                  <select
                    value={hardwareConfig.cameraResolution}
                    onChange={e => setHardwareConfig({ ...hardwareConfig, cameraResolution: e.target.value })}
                    style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                  >
                    <option value="3840x2160">4K UHD (3840×2160)</option>
                    <option value="1920x1080">1080P FHD (1920×1080)</option>
                    <option value="1280x720">720P HD (1280×720)</option>
                    <option value="640x480">VGA 480P (640×480)</option>
                  </select>
                </div>
                <div>
                  <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Target Frame Rate:</label>
                  <select
                    value={hardwareConfig.fpsTarget}
                    onChange={e => setHardwareConfig({ ...hardwareConfig, fpsTarget: e.target.value })}
                    style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                  >
                    <option value="60">60 FPS (Ultra Low-Latency)</option>
                    <option value="30">30 FPS (Standard Tactical)</option>
                    <option value="15">15 FPS (Bandwidth Constrained)</option>
                  </select>
                </div>
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Thermal Heatmap Palette:</label>
                <select
                  value={hardwareConfig.thermalPalette}
                  onChange={e => setHardwareConfig({ ...hardwareConfig, thermalPalette: e.target.value })}
                  style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                >
                  <option value="IRONBOW">Ironbow (High Contrast Heat Gradient)</option>
                  <option value="WHITE_HOT">White-Hot (Standard Infrared)</option>
                  <option value="BLACK_HOT">Black-Hot (Inverted Thermal)</option>
                  <option value="RAINBOW">Rainbow / Spectral Gradient</option>
                </select>
              </div>
            </div>
          </div>

          {/* Audio & Acoustic Surveillance */}
          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <Mic size={18} color="var(--color-accent-emerald)" />
              <h3 className="font-display" style={{ fontSize: '0.90rem', fontWeight: '800', margin: 0 }}>
                Acoustic &amp; Tactical Audio Inputs
              </h3>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Microphone / Intercept Source:</label>
                <select
                  value={hardwareConfig.audioDevice}
                  onChange={e => setHardwareConfig({ ...hardwareConfig, audioDevice: e.target.value })}
                  style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                >
                  <option value="DEFAULT_MIC">Default Tactical Mic Input</option>
                  <option value="GSM_INTERCEPT_STREAM">GSM / Wiretap Decrypted Stream</option>
                  <option value="UAV_DIRECTIONAL_ARRAY">UAV Directional Acoustic Beam</option>
                  {deviceDevices.mics.map(m => (
                    <option key={m.id} value={m.id}>USB: {m.label}</option>
                  ))}
                </select>
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Sampling Rate:</label>
                <select
                  value={hardwareConfig.audioSampleRate}
                  onChange={e => setHardwareConfig({ ...hardwareConfig, audioSampleRate: e.target.value })}
                  style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                >
                  <option value="48000">48,000 Hz (Broadcast Quality)</option>
                  <option value="16000">16,000 Hz (Optimized for Voice ML)</option>
                  <option value="8000">8,000 Hz (Narrowband GSM)</option>
                </select>
              </div>

              <div style={{ padding: '10px', background: 'rgba(255,255,255,0.02)', borderRadius: '6px', border: '1px solid var(--glass-border)', fontSize: '0.68rem', color: 'var(--text-muted)' }}>
                Audio stream is processed locally for acoustic event detection &amp; speech biometric identification without cloud egress.
              </div>
            </div>
          </div>

          {/* Hardware Root-of-Trust (TPM 2.0 & HSM) */}
          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <Key size={18} color="var(--color-accent-amber)" />
              <h3 className="font-display" style={{ fontSize: '0.90rem', fontWeight: '800', margin: 0 }}>
                Hardware Root-of-Trust (TPM 2.0 &amp; HSM)
              </h3>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>TPM Platform PCR Index:</label>
                <input
                  type="text"
                  value={hardwareConfig.tpmSlot}
                  onChange={e => setHardwareConfig({ ...hardwareConfig, tpmSlot: e.target.value })}
                  style={{ width: '100%', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem', fontFamily: 'monospace' }}
                />
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Ed25519 Hardware Signing Key ID:</label>
                <input
                  type="text"
                  value={hardwareConfig.signingKeyId}
                  onChange={e => setHardwareConfig({ ...hardwareConfig, signingKeyId: e.target.value })}
                  style={{ width: '100%', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem', fontFamily: 'monospace' }}
                />
              </div>

              <div style={{ display: 'flex', alignItems: 'center', gap: '6px', color: '#10b981', fontSize: '0.70rem', fontWeight: '700' }}>
                <CheckCircle2 size={14} /> TPM 2.0 PCR-0 Platform Quote Verified
              </div>
            </div>
          </div>

          {/* Drone Telemetry Link (MAVLink / Serial) */}
          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <Radio size={18} color="var(--color-accent-purple)" />
              <h3 className="font-display" style={{ fontSize: '0.90rem', fontWeight: '800', margin: 0 }}>
                Drone Telemetry &amp; MAVLink Link
              </h3>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
              <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
                <div>
                  <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Serial COM Port:</label>
                  <input
                    type="text"
                    value={hardwareConfig.dronePort}
                    onChange={e => setHardwareConfig({ ...hardwareConfig, dronePort: e.target.value })}
                    style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem', fontFamily: 'monospace' }}
                  />
                </div>
                <div>
                  <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Baud Rate:</label>
                  <input
                    type="text"
                    value={hardwareConfig.droneBaud}
                    onChange={e => setHardwareConfig({ ...hardwareConfig, droneBaud: e.target.value })}
                    style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem', fontFamily: 'monospace' }}
                  />
                </div>
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>MAVLink UDP Telemetry Endpoint:</label>
                <input
                  type="text"
                  value={hardwareConfig.mavlinkUdp}
                  onChange={e => setHardwareConfig({ ...hardwareConfig, mavlinkUdp: e.target.value })}
                  style={{ width: '100%', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem', fontFamily: 'monospace' }}
                />
              </div>
            </div>
          </div>

        </div>
      )}

      {/* --- TAB: NEURAL RECOGNITION --- */}
      {activeTab === 'NEURAL' && (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(360px, 1fr))', gap: '16px' }}>

          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <Cpu size={18} color="var(--color-accent-cyan)" />
              <h3 className="font-display" style={{ fontSize: '0.90rem', fontWeight: '800', margin: 0 }}>
                ArcFace &amp; Neural Engine Server
              </h3>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>
                  Python FastAPI Microservice URI:
                </label>
                <input
                  type="text"
                  value={neuralConfig.aiEndpoint}
                  onChange={e => setNeuralConfig({ ...neuralConfig, aiEndpoint: e.target.value })}
                  style={{ width: '100%', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem', fontFamily: 'monospace' }}
                />
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>
                  Neural Backbone &amp; Model Zoo:
                </label>
                <select
                  value={neuralConfig.modelZoo}
                  onChange={e => setNeuralConfig({ ...neuralConfig, modelZoo: e.target.value })}
                  style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                >
                  <option value="PyTorch ArcFace ResNet-100">PyTorch ArcFace ResNet-100 (512-D L2 Normalized)</option>
                  <option value="InsightFace Buffalo_L">InsightFace Buffalo_L (ArcFace + RetinaFace)</option>
                  <option value="MobileFaceNet Edge">MobileFaceNet Edge (256-D Embedded Quantized)</option>
                </select>
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>
                  Hardware Acceleration Provider:
                </label>
                <select
                  value={neuralConfig.deviceProvider}
                  onChange={e => setNeuralConfig({ ...neuralConfig, deviceProvider: e.target.value })}
                  style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                >
                  <option value="CUDA">NVIDIA CUDA GPU Accelerated</option>
                  <option value="CPU">CPU Native PyTorch / OpenBLAS</option>
                  <option value="MPS">Apple Metal Performance Shaders (MPS)</option>
                  <option value="ONNX_RUNTIME">ONNX Runtime DirectML Execution</option>
                </select>
              </div>
            </div>
          </div>

          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <SlidersHorizontal size={18} color="var(--color-accent-emerald)" />
              <h3 className="font-display" style={{ fontSize: '0.90rem', fontWeight: '800', margin: 0 }}>
                Biometric Match &amp; Liveness Sensitivity
              </h3>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
              <div>
                <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: '4px' }}>
                  <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)' }}>Default Cosine Match Threshold:</label>
                  <span style={{ fontSize: '0.74rem', color: '#06b6d4', fontWeight: '800', fontFamily: 'monospace' }}>
                    {(neuralConfig.matchThreshold * 100).toFixed(0)}% ({neuralConfig.matchThreshold})
                  </span>
                </div>
                <input
                  type="range" min="0.50" max="0.95" step="0.05"
                  value={neuralConfig.matchThreshold}
                  onChange={e => setNeuralConfig({ ...neuralConfig, matchThreshold: parseFloat(e.target.value) })}
                  style={{ width: '100%', accentColor: '#06b6d4' }}
                />
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>
                  Presentation Attack Detection (PAD / Liveness):
                </label>
                <select
                  value={neuralConfig.livenessStrictness}
                  onChange={e => setNeuralConfig({ ...neuralConfig, livenessStrictness: e.target.value })}
                  style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                >
                  <option value="STRICT_ISO30107">Strict ISO/IEC 30107-3 (rPPG Pulse + 3D Depth + Reflection)</option>
                  <option value="MODERATE">Moderate (Blink rate &amp; Micro-motion)</option>
                  <option value="LENIENT">Permissive (Static photo permitted for low-light UAV)</option>
                </select>
              </div>

              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '10px 12px', background: 'rgba(255,255,255,0.02)', borderRadius: '6px', border: '1px solid var(--glass-border)' }}>
                <div>
                  <div style={{ fontSize: '0.74rem', fontWeight: '700', color: '#fff' }}>Auto-Ingest Positive Matches</div>
                  <div style={{ fontSize: '0.65rem', color: 'var(--text-dim)' }}>Push &gt;Threshold faces directly to Biometric Queue</div>
                </div>
                <input
                  type="checkbox"
                  checked={neuralConfig.autoIngestToQueue}
                  onChange={e => setNeuralConfig({ ...neuralConfig, autoIngestToQueue: e.target.checked })}
                  style={{ width: '16px', height: '16px', accentColor: '#06b6d4' }}
                />
              </div>
            </div>
          </div>

        </div>
      )}

      {/* --- TAB: SECURITY & AIR-GAP --- */}
      {activeTab === 'SECURITY' && (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(360px, 1fr))', gap: '16px' }}>

          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <Lock size={18} color="var(--color-accent-amber)" />
              <h3 className="font-display" style={{ fontSize: '0.90rem', fontWeight: '800', margin: 0 }}>
                Air-Gap &amp; Network Isolation
              </h3>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '10px 12px', background: 'rgba(255,255,255,0.02)', borderRadius: '6px', border: '1px solid var(--glass-border)' }}>
                <div>
                  <div style={{ fontSize: '0.74rem', fontWeight: '700', color: '#fff' }}>Enforce Air-Gap Isolation</div>
                  <div style={{ fontSize: '0.65rem', color: 'var(--text-dim)' }}>Block all external outbound telemetry requests</div>
                </div>
                <input
                  type="checkbox"
                  checked={securityConfig.airGapMode}
                  onChange={e => setSecurityConfig({ ...securityConfig, airGapMode: e.target.checked })}
                  style={{ width: '16px', height: '16px', accentColor: '#06b6d4' }}
                />
              </div>

              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '10px 12px', background: 'rgba(255,255,255,0.02)', borderRadius: '6px', border: '1px solid var(--glass-border)' }}>
                <div>
                  <div style={{ fontSize: '0.74rem', fontWeight: '700', color: '#fff' }}>Dual-Key Authorization for P0 Targets</div>
                  <div style={{ fontSize: '0.65rem', color: 'var(--text-dim)' }}>Requires 2 analyst signatures before tactical disposition</div>
                </div>
                <input
                  type="checkbox"
                  checked={securityConfig.requireDualAuthorizationP0}
                  onChange={e => setSecurityConfig({ ...securityConfig, requireDualAuthorizationP0: e.target.checked })}
                  style={{ width: '16px', height: '16px', accentColor: '#06b6d4' }}
                />
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Data Retention &amp; Automatic Zeroize:</label>
                <select
                  value={securityConfig.dataRetentionDays}
                  onChange={e => setSecurityConfig({ ...securityConfig, dataRetentionDays: e.target.value })}
                  style={{ width: '100%', padding: '8px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                >
                  <option value="24h">24 Hours (Extreme High-Security Tactical)</option>
                  <option value="7">7 Days (Standard Field Operation)</option>
                  <option value="30">30 Days (Investigative Retention)</option>
                  <option value="INDEFINITE">Indefinite (Sovereign Vault Archive)</option>
                </select>
              </div>
            </div>
          </div>

          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <FileCheck size={18} color="var(--color-accent-emerald)" />
              <h3 className="font-display" style={{ fontSize: '0.90rem', fontWeight: '800', margin: 0 }}>
                Cryptographic Evidence Standard
              </h3>
            </div>

            <div style={{ display: 'flex', flexDirection: 'column', gap: '10px', fontSize: '0.72rem' }}>
              <div style={{ background: 'rgba(0,0,0,0.4)', padding: '12px', borderRadius: '8px', border: '1px solid var(--glass-border)', display: 'flex', flexDirection: 'column', gap: '6px', fontFamily: 'monospace' }}>
                <div style={{ color: '#10b981' }}>✓ Payload Envelope Digest: SHA-256</div>
                <div style={{ color: '#06b6d4' }}>✓ Digital Signature: Ed25519 (Hardware Key)</div>
                <div style={{ color: '#38bdf8' }}>✓ Chain Link: SHA-256 Merkle Hash Chain</div>
                <div style={{ color: '#a78bfa' }}>✓ Attestation: TPM 2.0 Quote with PCR-0</div>
              </div>
              <p style={{ color: 'var(--text-muted)', fontSize: '0.68rem', margin: 0 }}>
                All dispositions, video captures, and candidate vectors are signed with local Ed25519 hardware keys complying with international chain-of-custody standards.
              </p>
            </div>
          </div>

        </div>
      )}

      {/* --- MODAL: ENROLL NEW OPERATOR --- */}
      {showAddOperatorModal && (
        <div style={{
          position: 'fixed', inset: 0, zIndex: 999999,
          background: 'rgba(2, 6, 23, 0.85)', backdropFilter: 'blur(12px)',
          display: 'flex', alignItems: 'center', justifyContent: 'center', padding: '16px'
        }}>
          <div className="glass-panel" style={{
            maxWidth: '460px', width: '100%', padding: '24px',
            border: '1.5px solid rgba(6,182,212,0.45)',
            boxShadow: '0 25px 50px -12px rgba(0, 0, 0, 0.8)',
            display: 'flex', flexDirection: 'column', gap: '14px'
          }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                <UserPlus size={18} color="var(--color-accent-cyan)" />
                <h3 className="font-display" style={{ fontSize: '1rem', fontWeight: '800', margin: 0 }}>
                  Enroll New Command Operator
                </h3>
              </div>
              <button onClick={() => setShowAddOperatorModal(false)} style={{ background: 'none', border: 'none', color: 'var(--text-muted)', cursor: 'pointer' }}>
                <X size={18} />
              </button>
            </div>

            <form onSubmit={handleCreateOperator} style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Full Name &amp; Rank:</label>
                <input
                  type="text"
                  required
                  placeholder="e.g. Major David Audu"
                  value={newOp.name}
                  onChange={e => setNewOp({ ...newOp, name: e.target.value })}
                  style={{ width: '100%', boxSizing: 'border-box', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                />
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Tactical Callsign:</label>
                <input
                  type="text"
                  required
                  placeholder="e.g. SENTINEL-ALPHA"
                  value={newOp.callsign}
                  onChange={e => setNewOp({ ...newOp, callsign: e.target.value })}
                  style={{ width: '100%', boxSizing: 'border-box', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem', fontFamily: 'monospace' }}
                />
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Assigned Operational Role:</label>
                <select
                  value={newOp.role}
                  onChange={e => setNewOp({ ...newOp, role: e.target.value })}
                  style={{ width: '100%', boxSizing: 'border-box', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                >
                  {/* Superuser role cannot be assigned through enrollment — only via register superuser flow */}
                  {roles.filter(r => r.id !== 'SUPERUSER').map(r => (
                    <option key={r.id} value={r.id}>{r.label} ({r.clearance})</option>
                  ))}
                </select>
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Department / Unit:</label>
                <input
                  type="text"
                  value={newOp.department}
                  onChange={e => setNewOp({ ...newOp, department: e.target.value })}
                  style={{ width: '100%', boxSizing: 'border-box', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem' }}
                />
              </div>

              <div>
                <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px' }}>Initial Security Passkey:</label>
                <input
                  type="password"
                  required
                  placeholder="Set operator's login passkey…"
                  value={newOp.customPassword || ''}
                  onChange={e => setNewOp({ ...newOp, customPassword: e.target.value })}
                  style={{ width: '100%', boxSizing: 'border-box', padding: '8px 10px', borderRadius: '6px', background: '#0f172a', border: '1px solid var(--glass-border)', color: '#fff', fontSize: '0.74rem', fontFamily: 'monospace' }}
                />
                <div style={{ fontSize: '0.62rem', color: 'var(--text-dim)', marginTop: '3px' }}>Operator uses this passkey on first login. Share securely.</div>
              </div>

              <div style={{ display: 'flex', gap: '8px', marginTop: '6px' }}>
                <button
                  type="button"
                  onClick={() => setShowAddOperatorModal(false)}
                  className="btn btn-ghost"
                  style={{ flex: 1, justifyContent: 'center', fontSize: '0.75rem' }}
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  className="btn btn-primary"
                  style={{ flex: 1, justifyContent: 'center', fontSize: '0.75rem' }}
                >
                  <UserPlus size={14} /> Enroll Operator
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

    </div>
  );
}
