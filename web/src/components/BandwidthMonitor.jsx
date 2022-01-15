import React, { useState, useEffect } from 'react';
import {
  Radio, Wifi, Activity, Database, ArrowUpRight, CheckCircle2,
  ArrowDownRight, Signal, Globe, Satellite, Zap, Clock,
  BarChart2, AlertTriangle, Server, ArrowDown, Timer
} from 'lucide-react';

const CARRIER_COLORS = {
  'Private LTE/5G': '#0284c7',
  'Tactical Radio Mesh': '#7c3aed',
  'SATCOM (Thuraya)': '#d97706',
  'Microwave Line-of-Sight': '#059669'
};

export default function BandwidthMonitor() {
  const [selectedBearer, setSelectedBearer] = useState('Private LTE/5G');
  const [bearerTick, setBearerTick] = useState(0);
  const [bearers, setBearers] = useState([
    {
      name: 'Private LTE/5G',
      carrier: 'MTN Nigeria Private APN (APN: sentinel.corp)',
      status: 'ACTIVE',
      bwMbps: 45.2,
      latencyMs: 12,
      packetLoss: 0.01,
      type: 'High Throughput (Primary)',
      uplinkMbps: 18.4,
      downlinkMbps: 45.2,
      frequency: '2600 MHz (Band 7)',
      nodes: ['UAV-WINGLOONG-01', 'CCTV-PTZ-BAGA-01', 'MOBILE-OFFICER-07'],
      icon: Signal
    },
    {
      name: 'Tactical Radio Mesh',
      carrier: 'Harris AN/PRC-117G Mesh (900 MHz)',
      status: 'STANDBY',
      bwMbps: 1.2,
      latencyMs: 65,
      packetLoss: 0.8,
      type: 'Resilient Fallback',
      uplinkMbps: 0.6,
      downlinkMbps: 1.2,
      frequency: '900 MHz (FHSS)',
      nodes: ['UAV-BAYRAKTAR-03', 'SENSOR-FWD-DISCONNECTED'],
      icon: Radio
    },
    {
      name: 'SATCOM (Thuraya)',
      carrier: 'Thuraya XT-PRO Satellite (Geostationary)',
      status: 'STANDBY',
      bwMbps: 0.256,
      latencyMs: 580,
      packetLoss: 1.2,
      type: 'Constrained Emergency Bearer',
      uplinkMbps: 0.128,
      downlinkMbps: 0.256,
      frequency: 'L-Band 1525–1559 MHz',
      nodes: ['GSM-SIGINT-BAGA-01'],
      icon: Satellite
    },
    {
      name: 'Microwave Line-of-Sight',
      carrier: 'Ubiquiti AirFiber 11X (11 GHz LoS)',
      status: 'STANDBY',
      bwMbps: 100,
      latencyMs: 5,
      packetLoss: 0.0,
      type: 'High-Throughput Backbone',
      uplinkMbps: 50,
      downlinkMbps: 100,
      frequency: '11 GHz (Licensed)',
      nodes: ['CCTV-BONNY-TERM-N'],
      icon: Wifi
    }
  ]);

  const [queues, setQueues] = useState([
    { priority: 'P1 — Immediate Command (FLASH)', items: 0, bytes: '0 KB', desc: 'Critical alert headers, FSM state triggers, MEDEVAC/EXFIL signals', color: '#ef4444', sent: 100 },
    { priority: 'P2 — Compressed Evidence Clips', items: 4, bytes: '320 KB', desc: 'H.265-encoded 10s target clips from drones and CCTVs', color: '#f59e0b', sent: 78 },
    { priority: 'P3 — Biometric Frame Extracts', items: 12, bytes: '180 KB', desc: 'AI-cropped face detection frames for biometric review', color: '#0284c7', sent: 45 },
    { priority: 'P4 — Full Resolution Raw Media', items: 2, bytes: '4.2 MB', desc: 'Uncompressed original drone sensor frames (chain of custody)', color: '#7c3aed', sent: 12 },
    { priority: 'P5 — Routine Telemetry Logs', items: 45, bytes: '1.1 MB', desc: 'Battery, GPS, temperature, and heartbeat from all nodes', color: '#059669', sent: 92 }
  ]);

  const [liveChartData, setLiveChartData] = useState(Array(30).fill(0).map(() => Math.random() * 40 + 10));
  const [totalUplinkGB, setTotalUplinkGB] = useState(1.84);
  const [totalDownGB, setTotalDownGB] = useState(4.27);

  useEffect(() => {
    const t = setInterval(() => {
      setBearers(prev => prev.map(b => ({
        ...b,
        bwMbps: b.status === 'ACTIVE' ? Math.max(5, b.bwMbps + (Math.random() - 0.5) * 4) : b.bwMbps,
        latencyMs: Math.max(1, b.latencyMs + (Math.random() - 0.5) * 5)
      })));
      setLiveChartData(prev => {
        const next = [...prev.slice(1), Math.random() * 40 + 10];
        return next;
      });
      setTotalUplinkGB(n => n + 0.001);
      setTotalDownGB(n => n + 0.003);
      setBearerTick(n => n + 1);
    }, 1500);
    return () => clearInterval(t);
  }, []);

  const active = bearers.find(b => b.name === selectedBearer);
  const activeBw = bearers.find(b => b.status === 'ACTIVE');
  const maxChart = Math.max(...liveChartData, 1);

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>

      {/* Header */}
      <div className="glass-panel" style={{ padding: '14px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
          <Radio color="var(--color-accent-cyan)" size={22} />
          <div>
            <h3 className="font-display" style={{ fontSize: '1rem', fontWeight: '800' }}>
              Comms & Bandwidth Scheduler
            </h3>
            <p style={{ fontSize: '0.72rem', color: 'var(--text-muted)' }}>
              Transport-agnostic bearer switching · Priority queue (P1–P5) · Store-and-Forward when offline
            </p>
          </div>
        </div>
        <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
          <span className="badge badge-cyan">Active Bearer: {activeBw?.name}</span>
          <span className="badge badge-green">Scheduler: Optimal</span>
        </div>
      </div>

      {/* Live bandwidth summary stats */}
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4, 1fr)', gap: '10px' }}>
        {[
          { label: 'Live Downlink', val: `${(activeBw?.bwMbps || 0).toFixed(1)} Mbps`, sub: `${activeBw?.frequency}`, color: '#10b981', icon: <ArrowDownRight size={18} /> },
          { label: 'Live Uplink', val: `${(activeBw?.uplinkMbps || 0).toFixed(1)} Mbps`, sub: `${activeBw?.carrier?.split(' ')[0]}`, color: '#06b6d4', icon: <ArrowUpRight size={18} /> },
          { label: 'Session Downloaded', val: `${totalDownGB.toFixed(2)} GB`, sub: 'All bearers combined', color: '#8b5cf6', icon: <Database size={18} /> },
          { label: 'Round-Trip Latency', val: `${Math.round(activeBw?.latencyMs || 0)} ms`, sub: activeBw?.type, color: activeBw?.latencyMs < 50 ? '#10b981' : '#f59e0b', icon: <Zap size={18} /> }
        ].map((stat, i) => (
          <div key={i} className="glass-panel" style={{ padding: '14px 16px' }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
              <div style={{ fontSize: '0.70rem', color: 'var(--text-muted)', fontWeight: '700', textTransform: 'uppercase' }}>{stat.label}</div>
              <div style={{ color: stat.color }}>{stat.icon}</div>
            </div>
            <div style={{ fontSize: '1.4rem', fontWeight: '800', color: stat.color, marginTop: '6px', fontFamily: 'var(--font-mono)' }}>{stat.val}</div>
            <div style={{ fontSize: '0.65rem', color: 'var(--text-dim)', marginTop: '2px' }}>{stat.sub}</div>
          </div>
        ))}
      </div>

      {/* Live throughput chart */}
      <div className="glass-panel" style={{ padding: '16px' }}>
        <div style={{ fontSize: '0.72rem', fontWeight: '800', textTransform: 'uppercase', color: 'var(--text-muted)', marginBottom: '10px', display: 'flex', justifyContent: 'space-between' }}>
          <span>Live Throughput — Primary Bearer (LTE/5G)</span>
          <span className="font-mono" style={{ color: '#10b981' }}>LIVE · Updates every 1.5s</span>
        </div>
        <div style={{ height: '70px', display: 'flex', alignItems: 'flex-end', gap: '3px' }}>
          {liveChartData.map((val, i) => (
            <div
              key={i}
              style={{
                flex: 1,
                height: `${(val / maxChart) * 100}%`,
                background: i === liveChartData.length - 1
                  ? '#06b6d4'
                  : `rgba(6, 182, 212, ${0.2 + (i / liveChartData.length) * 0.6})`,
                borderRadius: '2px 2px 0 0',
                transition: 'height 0.4s ease'
              }}
            />
          ))}
        </div>
        <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '0.62rem', color: 'var(--text-dim)', marginTop: '4px', fontFamily: 'monospace' }}>
          <span>45s ago</span><span>30s ago</span><span>15s ago</span><span>Now</span>
        </div>
      </div>

      {/* Bearers + Queue grid */}
      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '14px' }}>

        {/* Transport Bearers */}
        <div className="glass-panel" style={{ padding: '18px' }}>
          <div style={{ fontSize: '0.72rem', fontWeight: '800', textTransform: 'uppercase', color: 'var(--text-muted)', marginBottom: '12px' }}>
            Transport Bearers — Click to Inspect
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
            {bearers.map(b => (
              <div
                key={b.name}
                onClick={() => setSelectedBearer(b.name)}
                className="glass-panel"
                style={{
                  padding: '12px 14px', cursor: 'pointer',
                  borderColor: selectedBearer === b.name ? CARRIER_COLORS[b.name] : 'var(--glass-border)',
                  background: selectedBearer === b.name ? `${CARRIER_COLORS[b.name]}12` : 'rgba(255,255,255,0.02)',
                  transition: 'all 0.15s'
                }}
              >
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                    <div style={{ color: CARRIER_COLORS[b.name], display: 'flex', alignItems: 'center' }}>
                      {React.createElement(b.icon || Signal, { size: 20 })}
                    </div>
                    <div>
                      <div style={{ fontSize: '0.83rem', fontWeight: '800', color: '#fff' }}>{b.name}</div>
                      <div style={{ fontSize: '0.65rem', color: 'var(--text-dim)', marginTop: '1px' }}>{b.carrier}</div>
                    </div>
                  </div>
                  <span className={`badge ${b.status === 'ACTIVE' ? 'badge-green' : 'badge-amber'}`} style={{ fontSize: '0.62rem' }}>
                    {b.status}
                  </span>
                </div>
                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(3, 1fr)', gap: '6px', marginTop: '8px', fontSize: '0.68rem', color: 'var(--text-muted)' }}>
                  <span style={{ display: 'flex', alignItems: 'center', gap: '3px' }}><ArrowDown size={11} color="#10b981" /> {b.bwMbps.toFixed(1)} Mbps</span>
                  <span style={{ display: 'flex', alignItems: 'center', gap: '3px' }}><Timer size={11} color="#f59e0b" /> {Math.round(b.latencyMs)} ms</span>
                  <span style={{ display: 'flex', alignItems: 'center', gap: '3px' }}><Activity size={11} color="#06b6d4" /> {b.packetLoss.toFixed(1)}% loss</span>
                </div>
                {/* Connected nodes */}
                <div style={{ marginTop: '6px', display: 'flex', flexWrap: 'wrap', gap: '4px' }}>
                  {b.nodes.map(n => (
                    <span key={n} style={{ fontSize: '0.60rem', background: `${CARRIER_COLORS[b.name]}18`, color: CARRIER_COLORS[b.name], border: `1px solid ${CARRIER_COLORS[b.name]}44`, padding: '1px 5px', borderRadius: '4px' }}>
                      {n}
                    </span>
                  ))}
                </div>
              </div>
            ))}
          </div>
        </div>

        {/* Priority Queue Scheduler */}
        <div className="glass-panel" style={{ padding: '18px' }}>
          <div style={{ fontSize: '0.72rem', fontWeight: '800', textTransform: 'uppercase', color: 'var(--text-muted)', marginBottom: '12px' }}>
            Priority Queue Scheduler — P1 (Immediate) → P5 (Routine)
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
            {queues.map((q, i) => (
              <div key={i} style={{ background: 'rgba(255,255,255,0.03)', padding: '12px', borderRadius: '8px', border: `1px solid ${q.color}22` }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '5px' }}>
                  <span className="font-mono" style={{ fontWeight: '800', fontSize: '0.75rem', color: q.color }}>{q.priority}</span>
                  <span style={{ fontSize: '0.65rem', color: 'var(--text-dim)', fontFamily: 'monospace' }}>{q.items} items · {q.bytes}</span>
                </div>
                <div style={{ fontSize: '0.68rem', color: 'var(--text-muted)', marginBottom: '6px' }}>{q.desc}</div>
                {/* Transmission progress bar */}
                <div>
                  <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: '0.62rem', color: 'var(--text-dim)', marginBottom: '2px' }}>
                    <span>Transmitted</span><span style={{ color: q.color }}>{q.sent}%</span>
                  </div>
                  <div style={{ height: '4px', background: 'rgba(255,255,255,0.07)', borderRadius: '3px', overflow: 'hidden' }}>
                    <div style={{ height: '100%', width: `${q.sent}%`, background: q.color, borderRadius: '3px', transition: 'width 0.5s' }} />
                  </div>
                </div>
              </div>
            ))}
          </div>
        </div>

      </div>
    </div>
  );
}
