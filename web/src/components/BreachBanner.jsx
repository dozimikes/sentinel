import React, { useEffect, useState, useRef } from 'react';
import { AlertOctagon, Volume2, VolumeX, ShieldAlert, CheckCircle } from 'lucide-react';

export const BreachBanner = ({ breachEvent, onAcknowledge }) => {
  const [muted, setMuted] = useState(false);
  const audioContextRef = useRef(null);
  const intervalRef = useRef(null);

  const playSirenTone = () => {
    if (muted) return;
    try {
      if (!audioContextRef.current) {
        const AudioCtx = window.AudioContext || window.webkitAudioContext;
        if (AudioCtx) {
          audioContextRef.current = new AudioCtx();
        }
      }
      const ctx = audioContextRef.current;
      if (!ctx || ctx.state === 'suspended') {
        ctx?.resume();
      }

      if (ctx) {
        const osc = ctx.createOscillator();
        const gain = ctx.createGain();
        osc.type = 'sawtooth';
        osc.frequency.setValueAtTime(880, ctx.currentTime);
        osc.frequency.linearRampToValueAtTime(440, ctx.currentTime + 0.35);

        gain.gain.setValueAtTime(0.25, ctx.currentTime);
        gain.gain.linearRampToValueAtTime(0.01, ctx.currentTime + 0.45);

        osc.connect(gain);
        gain.connect(ctx.destination);
        osc.start();
        osc.stop(ctx.currentTime + 0.45);
      }
    } catch (e) {
      console.warn('Audio siren playback suppressed by browser policy:', e);
    }
  };

  useEffect(() => {
    if (breachEvent) {
      playSirenTone();
      intervalRef.current = setInterval(playSirenTone, 1500);
    } else {
      if (intervalRef.current) clearInterval(intervalRef.current);
    }
    return () => {
      if (intervalRef.current) clearInterval(intervalRef.current);
    };
  }, [breachEvent, muted]);

  if (!breachEvent) return null;

  return (
    <div
      style={{
        position: 'fixed',
        top: 0,
        left: 0,
        width: '100vw',
        zIndex: 99999,
        background: 'linear-gradient(90deg, #991b1b, #dc2626, #7f1d1d)',
        color: '#ffffff',
        padding: '12px 24px',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        boxShadow: '0 8px 32px rgba(220, 38, 38, 0.5)',
        borderBottom: '2px solid #f87171',
        animation: 'pulseGlow 1.5s infinite alternate',
        fontFamily: 'system-ui, -apple-system, sans-serif'
      }}
    >
      <style>{`
        @keyframes pulseGlow {
          0% { box-shadow: 0 4px 20px rgba(220, 38, 38, 0.4); background-color: #991b1b; }
          100% { box-shadow: 0 8px 40px rgba(239, 68, 68, 0.8); background-color: #b91c1c; }
        }
      `}</style>

      <div style={{ display: 'flex', alignItems: 'center', gap: '16px' }}>
        <div
          style={{
            background: 'rgba(255, 255, 255, 0.2)',
            padding: '8px',
            borderRadius: '8px',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center'
          }}
        >
          <ShieldAlert size={28} color="#FEF08A" />
        </div>

        <div>
          <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
            <span
              style={{
                fontSize: '11px',
                background: '#450a0a',
                color: '#fca5a5',
                padding: '2px 8px',
                borderRadius: '4px',
                fontWeight: 700,
                letterSpacing: '1px'
              }}
            >
              CRITICAL PERIMETER BREACH
            </span>
            <span style={{ fontSize: '13px', color: '#fecaca' }}>
              SOURCE SENSOR: <strong>{breachEvent.asset_id}</strong>
            </span>
          </div>

          <div style={{ fontSize: '16px', fontWeight: 700, marginTop: '2px', letterSpacing: '0.5px' }}>
            {breachEvent.detected_entity || 'UNAUTHORIZED TARGET'} IDENTIFIED (Confidence: {breachEvent.confidence_score || '98.5'}%)
          </div>
        </div>
      </div>

      <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
        <button
          onClick={() => setMuted(!muted)}
          title={muted ? 'Unmute Audio Siren' : 'Mute Audio Siren'}
          style={{
            background: 'rgba(0,0,0,0.3)',
            border: '1px solid rgba(255,255,255,0.2)',
            color: '#ffffff',
            padding: '8px 12px',
            borderRadius: '6px',
            cursor: 'pointer',
            display: 'flex',
            alignItems: 'center',
            gap: '6px',
            fontSize: '12px'
          }}
        >
          {muted ? <VolumeX size={16} /> : <Volume2 size={16} />}
          {muted ? 'MUTED' : 'SIREN ACTIVE'}
        </button>

        <button
          onClick={onAcknowledge}
          style={{
            background: '#ffffff',
            border: 'none',
            color: '#991b1b',
            padding: '8px 16px',
            borderRadius: '6px',
            fontWeight: 700,
            fontSize: '13px',
            cursor: 'pointer',
            display: 'flex',
            alignItems: 'center',
            gap: '6px',
            boxShadow: '0 2px 8px rgba(0,0,0,0.2)'
          }}
        >
          <CheckCircle size={16} />
          ACKNOWLEDGE & ESCALATE
        </button>
      </div>
    </div>
  );
};
