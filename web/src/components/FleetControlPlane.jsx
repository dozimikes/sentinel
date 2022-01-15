import React, { useState, useEffect, useRef } from 'react';
import {
  Server, ShieldCheck, AlertOctagon, RefreshCw, Cpu, HardDrive, ShieldAlert, CheckCircle2,
  Wifi, Battery, Thermometer, Camera, Radio, Smartphone, Plane, RotateCcw, Upload,
  AlertTriangle, Activity, Lock, MapPin, Link, Plug, Signal, Video, Monitor
} from 'lucide-react';

const DEVICE_TYPES = {
  DRONE_UAV: { label: 'UAV / Drone', icon: Plane, color: '#0284c7' },
  CCTV_FIXED: { label: 'Fixed CCTV', icon: Camera, color: '#7c3aed' },
  MOBILE_CAM: { label: 'Mobile Camera Tap', icon: Smartphone, color: '#059669' },
  SIGINT_GSM: { label: 'GSM SIGINT Node', icon: Radio, color: '#d97706' },
  RADAR: { label: 'Radar / Sensor', icon: Wifi, color: '#0891b2' },
  ANALYST_WKS: { label: 'Analyst Workstation', icon: Monitor, color: '#6366f1' }
};

const VERDICT_COLOR = { GREEN: '#10b981', AMBER: '#f59e0b', RED: '#ef4444' };

export default function FleetControlPlane() {
  const [devices, setDevices] = useState([
    {
      id: 'UAV-WINGLOONG-01',
      friendlyName: 'Wing Loong II — Lake Chad Gimbal',
      type: 'DRONE_UAV',
      zone: 'Lake Chad Basin Sector',
      location: '13.228°N, 13.718°E',
      rotKind: 'TPM 2.0 (Hardware)',
      verdict: 'GREEN',
      firmware: 'fw-v3.2.1 (Mono: 142)',
      protocol: 'MAVLink / RTSP 4K',
      battery: 88,
      tempC: 42,
      signalDbm: -65,
      certValidDays: 84,
      uptime: '4h 12m',
      quarantined: false,
      streaming: true,
      lastSeen: '2026-08-14 14:14:02 UTC'
    },
    {
      id: 'UAV-BAYRAKTAR-03',
      friendlyName: 'Bayraktar TB2 — Sambisa Forward',
      type: 'DRONE_UAV',
      zone: 'Sambisa Operational Area',
      location: '11.358°N, 13.208°E',
      rotKind: 'TPM 2.0 (Hardware)',
      verdict: 'GREEN',
      firmware: 'fw-v3.1.8 (Mono: 140)',
      protocol: 'MAVLink / FLIR Thermal',
      battery: 74,
      tempC: 51,
      signalDbm: -78,
      certValidDays: 72,
      uptime: '6h 44m',
      quarantined: false,
      streaming: true,
      lastSeen: '2026-08-14 14:14:05 UTC'
    },
    {
      id: 'CCTV-PTZ-BAGA-01',
      friendlyName: 'PTZ CCTV — Baga North Checkpoint',
      type: 'CCTV_FIXED',
      zone: 'Lake Chad Basin Sector',
      location: '13.092°N, 13.818°E',
      rotKind: 'Secure Element (SE050)',
      verdict: 'GREEN',
      firmware: 'fw-v2.4.0 (ONVIF)',
      protocol: 'ONVIF / RTSP 1080p',
      battery: 100,
      tempC: 38,
      signalDbm: -55,
      certValidDays: 120,
      uptime: '22d 11h',
      quarantined: false,
      streaming: true,
      lastSeen: '2026-08-14 14:14:08 UTC'
    },
    {
      id: 'CCTV-BONNY-TERM-N',
      friendlyName: 'CCTV 4K — Bonny Terminal North',
      type: 'CCTV_FIXED',
      zone: 'Niger Delta Maritime Grid',
      location: '4.462°N, 7.172°E',
      rotKind: 'Secure Element (SE050)',
      verdict: 'AMBER',
      firmware: 'fw-v2.3.1 (ONVIF)',
      protocol: 'ONVIF / RTSP 4K',
      battery: 100,
      tempC: 45,
      signalDbm: -72,
      certValidDays: 14,
      uptime: '4d 6h',
      quarantined: false,
      streaming: true,
      lastSeen: '2026-08-14 14:14:03 UTC'
    },
    {
      id: 'MOBILE-OFFICER-07',
      friendlyName: 'Patrol Officer Phone Camera — Unit 07',
      type: 'MOBILE_CAM',
      zone: 'Lake Chad Basin Sector',
      location: '13.219°N, 13.709°E',
      rotKind: 'Software Enclave (TEE)',
      verdict: 'GREEN',
      firmware: 'SENTINEL Mobile App v1.4.2',
      protocol: 'Encrypted WebRTC',
      battery: 92,
      tempC: 36,
      signalDbm: -68,
      certValidDays: 365,
      uptime: '2h 5m',
      quarantined: false,
      streaming: true,
      lastSeen: '2026-08-14 14:14:09 UTC'
    },
    {
      id: 'GSM-SIGINT-BAGA-01',
      friendlyName: 'GSM SIGINT Intercept Node — Baga',
      type: 'SIGINT_GSM',
      zone: 'Lake Chad Basin Sector',
      location: '13.090°N, 13.815°E',
      rotKind: 'TPM 2.0 (Hardware)',
      verdict: 'GREEN',
      firmware: 'SIGINT-fw-v1.0.9',
      protocol: 'ETSI LI Interface (X1/X2/X3)',
      battery: 100,
      tempC: 43,
      signalDbm: -61,
      certValidDays: 48,
      uptime: '18d 2h',
      quarantined: false,
      streaming: true,
      lastSeen: '2026-08-14 14:14:01 UTC'
    },
    {
      id: 'SENSOR-FWD-DISCONNECTED',
      friendlyName: 'Forward Deployed Sensor (Disconnected)',
      type: 'RADAR',
      zone: 'Sambisa Operational Area',
      location: '11.280°N, 13.250°E',
      rotKind: 'Software Emulated (Dev)',
      verdict: 'RED',
      firmware: 'fw-v0.9.0 (Mono: 20)',
      protocol: 'Offline / Store-and-Forward',
      battery: 12,
      tempC: 78,
      signalDbm: -98,
      certValidDays: 0,
      uptime: 'OFFLINE',
      quarantined: true,
      streaming: false,
      lastSeen: '2026-08-13 22:41:10 UTC'
    }
  ]);

  const [selectedId, setSelectedId] = useState('UAV-WINGLOONG-01');
  const [filterType, setFilterType] = useState('ALL');
  const [tick, setTick] = useState(0);

  // Simulate live telemetry updates
  useEffect(() => {
    const t = setInterval(() => {
      setDevices(prev => prev.map(d => {
        if (d.quarantined || !d.streaming) return d;
        return {
          ...d,
          signalDbm: d.signalDbm + Math.round((Math.random() - 0.5) * 3),
          tempC: Math.min(90, Math.max(30, d.tempC + (Math.random() > 0.7 ? 1 : -1))),
          battery: d.type !== 'CCTV_FIXED' && d.type !== 'SIGINT_GSM'
            ? Math.max(5, d.battery - (Math.random() < 0.1 ? 1 : 0))
            : d.battery
        };
      }));
      setTick(n => n + 1);
    }, 2000);
    return () => clearInterval(t);
  }, []);

  const toggleQuarantine = (id) => {
    setDevices(prev => prev.map(d => d.id === id ? {
      ...d,
      quarantined: !d.quarantined,
      verdict: !d.quarantined ? 'RED' : 'AMBER',
      streaming: d.quarantined
    } : d));
  };

  const filtered = filterType === 'ALL' ? devices : devices.filter(d => d.type === filterType);
  const selected = devices.find(d => d.id === selectedId);

  const batteryColor = (b) => b > 50 ? '#10b981' : b > 20 ? '#f59e0b' : '#ef4444';

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>

      {/* Header */}
      <div className="glass-panel" style={{ padding: '14px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
          <Server color="var(--color-accent-blue)" size={22} />
          <div>
            <h3 className="font-display" style={{ fontSize: '1rem', fontWeight: '800' }}>
              Hardware Device Fleet Control Plane
            </h3>
            <p style={{ fontSize: '0.72rem', color: 'var(--text-muted)' }}>
              Manage all connected drones, CCTVs, mobile cameras, and SIGINT nodes · Live telemetry · RoT attestation · Remote quarantine
            </p>
          </div>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
          <span className="badge badge-green">{devices.filter(d => d.verdict === 'GREEN').length} Nominal</span>
          <span className="badge badge-amber">{devices.filter(d => d.verdict === 'AMBER').length} Warning</span>
          <span className="badge badge-rose">{devices.filter(d => d.verdict === 'RED').length} Critical</span>
        </div>
      </div>

      {/* How to Connect Hardware Banner */}
      <div style={{ padding: '12px 16px', borderRadius: '8px', background: 'rgba(6,182,212,0.08)', border: '1.5px solid rgba(6,182,212,0.3)', fontSize: '0.75rem', color: 'var(--text-muted)' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '8px', color: 'var(--color-accent-cyan)', fontWeight: '800', marginBottom: '6px' }}>
          <Plug size={15} /> How to Connect Real Hardware Devices to SENTINEL:
        </div>
        <div style={{ display: 'flex', gap: '20px', flexWrap: 'wrap' }}>
          <span style={{ display: 'flex', alignItems: 'center', gap: '5px' }}>
            <Plane size={14} color="#0284c7" /> <strong style={{ color: '#fff' }}>Drones:</strong> RTSP <code style={{ color: '#06b6d4' }}>rtsp://&lt;gcs-ip&gt;:554/live</code> or MAVLink UDP <code style={{ color: '#06b6d4' }}>14550</code>
          </span>
          <span style={{ display: 'flex', alignItems: 'center', gap: '5px' }}>
            <Camera size={14} color="#7c3aed" /> <strong style={{ color: '#fff' }}>CCTV:</strong> ONVIF <code style={{ color: '#06b6d4' }}>http://&lt;cam-ip&gt;/onvif/device_service</code>
          </span>
          <span style={{ display: 'flex', alignItems: 'center', gap: '5px' }}>
            <Smartphone size={14} color="#059669" /> <strong style={{ color: '#fff' }}>Mobile:</strong> SENTINEL Mobile App (Direct Command Pair)
          </span>
          <span style={{ display: 'flex', alignItems: 'center', gap: '5px' }}>
            <Radio size={14} color="#d97706" /> <strong style={{ color: '#fff' }}>SIGINT:</strong> ETSI LI X1/X2/X3 or SDR (USRP/BladeRF)
          </span>
        </div>
      </div>

      <div style={{ display: 'grid', gridTemplateColumns: '1fr 320px', gap: '14px' }}>

        {/* Device Inventory */}
        <div className="glass-panel" style={{ padding: '16px' }}>
          {/* Filter tabs */}
          <div style={{ display: 'flex', gap: '6px', marginBottom: '14px', flexWrap: 'wrap' }}>
            {['ALL', ...Object.keys(DEVICE_TYPES)].map(type => {
              const TabIcon = type !== 'ALL' ? DEVICE_TYPES[type]?.icon : Server;
              return (
                <button
                  key={type}
                  onClick={() => setFilterType(type)}
                  style={{
                    padding: '5px 10px', borderRadius: '6px', fontSize: '0.70rem', fontWeight: '700',
                    background: filterType === type ? 'var(--color-accent-cyan)' : 'rgba(255,255,255,0.05)',
                    color: filterType === type ? '#fff' : 'var(--text-muted)',
                    border: `1px solid ${filterType === type ? 'var(--color-accent-cyan)' : 'var(--glass-border)'}`,
                    cursor: 'pointer',
                    display: 'flex',
                    alignItems: 'center',
                    gap: '6px'
                  }}
                >
                  <TabIcon size={13} />
                  <span>{type === 'ALL' ? 'All Devices' : DEVICE_TYPES[type]?.label}</span>
                </button>
              );
            })}
          </div>

          {/* Device rows */}
          <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
            {filtered.map(d => {
              const dtype = DEVICE_TYPES[d.type];
              const DeviceIcon = dtype.icon;
              return (
                <div
                  key={d.id}
                  onClick={() => setSelectedId(d.id)}
                  style={{
                    padding: '12px 14px',
                    borderRadius: '8px',
                    cursor: 'pointer',
                    background: selectedId === d.id ? `${dtype.color}10` : 'rgba(255,255,255,0.02)',
                    border: `1.5px solid ${selectedId === d.id ? dtype.color : d.verdict === 'RED' ? '#ef444444' : 'var(--glass-border)'}`,
                    display: 'grid',
                    gridTemplateColumns: '32px 1fr auto',
                    gap: '12px',
                    alignItems: 'center',
                    transition: 'all 0.15s'
                  }}
                >
                  {/* Type Icon */}
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', color: dtype.color }}>
                    <DeviceIcon size={20} />
                  </div>

                  {/* Info */}
                  <div>
                    <div style={{ fontSize: '0.83rem', fontWeight: '800', color: '#fff' }}>{d.friendlyName}</div>
                    <div className="font-mono" style={{ fontSize: '0.65rem', color: 'var(--text-dim)', marginTop: '1px' }}>{d.id}</div>
                    <div style={{ display: 'flex', gap: '8px', marginTop: '5px', flexWrap: 'wrap' }}>
                      <span style={{ fontSize: '0.65rem', color: '#94a3b8', display: 'flex', alignItems: 'center', gap: '3px' }}><MapPin size={10} /> {d.zone}</span>
                      <span style={{ fontSize: '0.65rem', color: '#06b6d4' }}>{d.protocol}</span>
                      <span style={{ fontSize: '0.65rem', color: '#94a3b8' }}>Cert: {d.certValidDays}d</span>
                    </div>
                  </div>

                  {/* Status & Quick Metrics */}
                  <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-end', gap: '4px' }}>
                    <span style={{ fontSize: '0.68rem', fontWeight: '800', padding: '2px 7px', borderRadius: '12px', background: `${VERDICT_COLOR[d.verdict]}18`, color: VERDICT_COLOR[d.verdict], border: `1px solid ${VERDICT_COLOR[d.verdict]}44`, display: 'flex', alignItems: 'center', gap: '4px' }}>
                      {d.quarantined ? <><Lock size={10} /> QUARANTINED</> : d.verdict}
                    </span>
                    <div style={{ display: 'flex', gap: '6px', alignItems: 'center' }}>
                      {d.type !== 'CCTV_FIXED' && d.type !== 'SIGINT_GSM' && (
                        <span style={{ fontSize: '0.62rem', color: batteryColor(d.battery), fontFamily: 'monospace', display: 'flex', alignItems: 'center', gap: '3px' }}>
                          <Battery size={11} /> {d.battery}%
                        </span>
                      )}
                      <span style={{ fontSize: '0.62rem', color: '#94a3b8', fontFamily: 'monospace', display: 'flex', alignItems: 'center', gap: '3px' }}>
                        <Signal size={10} /> {d.signalDbm} dBm
                      </span>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        </div>

        {/* Right: Selected Device Detail */}
        {selected && (
          <div style={{ display: 'flex', flexDirection: 'column', gap: '12px' }}>
            <div className="glass-panel" style={{ padding: '16px', display: 'flex', flexDirection: 'column', gap: '10px' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
                <div>
                  <div style={{ color: DEVICE_TYPES[selected.type]?.color }}>
                    {React.createElement(DEVICE_TYPES[selected.type]?.icon || Server, { size: 24 })}
                  </div>
                  <div style={{ fontSize: '0.85rem', fontWeight: '800', color: '#fff', marginTop: '4px' }}>{selected.friendlyName}</div>
                  <div className="font-mono" style={{ fontSize: '0.67rem', color: 'var(--text-dim)', marginTop: '2px' }}>{selected.id}</div>
                </div>
                <span style={{ fontSize: '0.73rem', fontWeight: '800', padding: '3px 8px', borderRadius: '12px', background: `${VERDICT_COLOR[selected.verdict]}18`, color: VERDICT_COLOR[selected.verdict], border: `1px solid ${VERDICT_COLOR[selected.verdict]}44` }}>
                  {selected.verdict}
                </span>
              </div>

              {/* Live Telemetry Bars */}
              <div style={{ display: 'flex', flexDirection: 'column', gap: '6px' }}>
                {selected.type !== 'CCTV_FIXED' && selected.type !== 'SIGINT_GSM' && (
                  <div>
                    <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '0.68rem', color: 'var(--text-muted)', marginBottom: '3px' }}>
                      <span>Battery</span><span style={{ color: batteryColor(selected.battery), fontWeight: '700' }}>{selected.battery}%</span>
                    </div>
                    <div style={{ height: '5px', background: 'rgba(255,255,255,0.07)', borderRadius: '4px', overflow: 'hidden' }}>
                      <div style={{ height: '100%', width: `${selected.battery}%`, background: batteryColor(selected.battery), borderRadius: '4px', transition: 'width 0.5s' }} />
                    </div>
                  </div>
                )}
                <div>
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '0.68rem', color: 'var(--text-muted)', marginBottom: '3px' }}>
                    <span>Signal Strength</span><span style={{ color: selected.signalDbm > -75 ? '#10b981' : '#f59e0b', fontWeight: '700' }}>{selected.signalDbm} dBm</span>
                  </div>
                  <div style={{ height: '5px', background: 'rgba(255,255,255,0.07)', borderRadius: '4px', overflow: 'hidden' }}>
                    <div style={{ height: '100%', width: `${Math.max(5, Math.min(100, (selected.signalDbm + 100) * 2))}%`, background: selected.signalDbm > -75 ? '#10b981' : '#f59e0b', borderRadius: '4px', transition: 'width 0.5s' }} />
                  </div>
                </div>
                <div>
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '0.68rem', color: 'var(--text-muted)', marginBottom: '3px' }}>
                    <span>Temperature</span><span style={{ color: selected.tempC > 70 ? '#ef4444' : '#10b981', fontWeight: '700' }}>{selected.tempC}°C</span>
                  </div>
                  <div style={{ height: '5px', background: 'rgba(255,255,255,0.07)', borderRadius: '4px', overflow: 'hidden' }}>
                    <div style={{ height: '100%', width: `${Math.min(100, selected.tempC)}%`, background: selected.tempC > 70 ? '#ef4444' : '#10b981', borderRadius: '4px', transition: 'width 0.5s' }} />
                  </div>
                </div>
              </div>

              {/* Meta grid */}
              <div style={{ display: 'flex', flexDirection: 'column', gap: '5px', fontSize: '0.72rem' }}>
                {[
                  ['Protocol', selected.protocol],
                  ['Location', selected.location],
                  ['RoT / HSM', selected.rotKind],
                  ['Firmware', selected.firmware],
                  ['Cert Valid', `${selected.certValidDays} days remaining`],
                  ['Uptime', selected.uptime],
                  ['Last Seen', selected.lastSeen]
                ].map(([k, v]) => (
                  <div key={k} style={{ display: 'flex', justifyContent: 'space-between', borderBottom: '1px solid var(--glass-border)', paddingBottom: '4px' }}>
                    <span style={{ color: 'var(--text-dim)' }}>{k}</span>
                    <span style={{ color: '#fff', fontWeight: '600', fontFamily: k === 'Location' || k === 'Firmware' ? 'monospace' : 'inherit', fontSize: k === 'Location' ? '0.67rem' : 'inherit' }}>{v}</span>
                  </div>
                ))}
              </div>

              {/* Quarantine / Release Button */}
              <button
                onClick={() => toggleQuarantine(selected.id)}
                style={{
                  display: 'flex', alignItems: 'center', justifyContent: 'center', gap: '6px',
                  padding: '8px', borderRadius: '7px', width: '100%',
                  background: selected.quarantined ? '#059669' : '#dc2626',
                  color: '#fff', border: 'none', cursor: 'pointer',
                  fontSize: '0.76rem', fontWeight: '800'
                }}
              >
                {selected.quarantined ? <><CheckCircle2 size={14} /> Release from Quarantine</> : <><AlertOctagon size={14} /> Quarantine Device</>}
              </button>
            </div>
          </div>
        )}

      </div>
    </div>
  );
}
