import { useEffect, useRef } from 'react';
import { connectWS } from '@/utils/httpClient';
import useAlertActionsStore from '@/store/alertActionsStore';
import useAuthStore from '@/store/authStore';

/**
 * Connects to /ws/alerts (authenticated, token injected via query param by
 * connectWS) and pipes every incoming JSON frame into `ingestAlert` on the
 * alert-actions store. Includes a fallback simulator for local dev when the
 * WebSocket can't reach the backend — every few seconds it injects a
 * synthetic alert so the toaster UX is demonstrable offline.
 */
export function useRealTimeAlerts({ enableSimulator = true, simulatorIntervalMs = 14000 } = {}) {
  const socketRef = useRef(null);
  const simTimerRef = useRef(null);
  const connectedRef = useRef(false);

  const ingestAlert = useAlertActionsStore((s) => s.ingestAlert);
  const setOperatorCallsign = useAlertActionsStore((s) => s.setOperatorCallsign);
  const operator = useAuthStore((s) => s.currentOperator);
  const adminSess = useAuthStore((s) => s.adminSession);
  const activeRole = useAuthStore((s) => s.activeRole);

  useEffect(() => {
    const cs = operator?.callsign || adminSess?.operatorId || activeRole;
    if (cs) setOperatorCallsign(cs);
  }, [operator?.callsign, adminSess?.operatorId, activeRole, setOperatorCallsign]);

  useEffect(() => {
    let closedIntentionally = false;

    const start = async () => {
      try {
        const token =
          (typeof window !== 'undefined' ? window.__sentinelToken : null) ||
          adminSess?.token ||
          null;
        if (!token) {
          // No credentials yet — will retry on next login effect via deps
          return;
        }
        const socket = await connectWS('/ws/alerts', {
          protocols: ['sentinel-alerts-v1'],
          autoReconnect: true,
        });
        socketRef.current = socket;
        connectedRef.current = true;

        socket.on('open', () => {
          connectedRef.current = true;
        });

        socket.on('message', (data) => {
          if (!data || typeof data !== 'object') return;
          if (Array.isArray(data)) {
            data.forEach((a) => ingestAlert(a));
            return;
          }
          if (data.type === 'alert' || data.type === 'ALERT') {
            ingestAlert(data.payload || data);
          } else if (data.type === 'batch') {
            (data.payload || []).forEach((a) => ingestAlert(a));
          } else if (data.type === 'ping') {
            try { socket.send?.({ type: 'pong', ts: Date.now() }); } catch { /* ignore */ }
          } else {
            ingestAlert(data);
          }
        });

        socket.on('close', () => {
          connectedRef.current = false;
        });
      } catch (err) {
        console.warn('[useRealTimeAlerts] WS init failed — falling back to offline simulator:', err?.message || err);
        connectedRef.current = false;
      }
    };

    start();

    return () => {
      closedIntentionally = true;
      connectedRef.current = false;
      try { socketRef.current?.close?.(); } catch { /* ignore */ }
    };
  }, [adminSess?.token, ingestAlert]);

  // Offline/demo simulator: only fires when WS isn't connected.
  useEffect(() => {
    if (!enableSimulator) return;

    const MODULES = ['geo', 'satellite', 'ai_face', 'biometrics', 'graph', 'evidence', 'fleet', 'comms', 'verifier', 'local_match', 'alerts', 'sigint', 'settings'];
    const SEV = ['MEDIUM', 'HIGH', 'CRITICAL', 'LOW', 'HIGH', 'CRITICAL'];
    const TEMPLATES = [
      { severity: 'CRITICAL', title: 'Perimeter breach detected', message: 'AI-classified armed contact on thermal layer — Sector B, Grid 19-November. Recommend immediate QRF dispatch.' },
      { severity: 'HIGH', title: 'SIGINT intercept match', message: 'Watchlist correlation on IMSI {imsi} via cell tower {tower} — call duration 04:22, transcript flagged.' },
      { severity: 'HIGH', title: 'Facial recognition match', message: 'POI-{id} detected at location {loc} — confidence {conf}% (CCTV PTZ-ID-09, 4K optical zoom).' },
      { severity: 'MEDIUM', title: 'Biometric liveness challenged', message: 'Replay-attack risk flag raised on subject SUB-{id}. Subject re-verification recommended.' },
      { severity: 'MEDIUM', title: 'Graph path anomaly', message: 'Knowledge graph traversal depth exceeded threshold — entity link {a}→{b} scored 0.92 on risk axis.' },
      { severity: 'LOW', title: 'Evidence chain anchored', message: 'SHA-256 envelope #{id} appended to Trillian log — OS-A proof 0x{hex}.' },
      { severity: 'CRITICAL', title: 'Satellite SAR anomaly', message: 'Maxar Tier-1 acquisition over Lake Chad shows unregistered heavy convoy movement — dispatching Tier-2 UAV follow.' },
      { severity: 'HIGH', title: 'SIP trunk hand-off', message: 'Escalation ticket {ticket} routed to Shift Supervisor {csign} — acknowledge within 2 min.' },
    ];

    const tick = () => {
      if (connectedRef.current) return; // only simulate while disconnected
      const base = TEMPLATES[Math.floor(Math.random() * TEMPLATES.length)];
      const moduleId = MODULES[Math.floor(Math.random() * MODULES.length)];
      const severity = base.severity || SEV[Math.floor(Math.random() * SEV.length)];
      const message = (base.message || '')
        .replace('{imsi}', String(621000000000000 + Math.floor(Math.random() * 9e13)))
        .replace('{tower}', `BTS-${String.fromCharCode(65 + Math.floor(Math.random() * 6))}${String(Math.floor(Math.random() * 99)).padStart(2, '0')}`)
        .replace('{id}', String(Math.floor(Math.random() * 9000) + 1000))
        .replace('{loc}', `Grid ${String.fromCharCode(65 + Math.floor(Math.random() * 8))}${Math.floor(Math.random() * 9) + 1}`)
        .replace('{conf}', String(82 + Math.floor(Math.random() * 17)))
        .replace('{a}', ['ALPHA', 'BRAVO', 'CHARLIE', 'DELTA'][Math.floor(Math.random() * 4)])
        .replace('{b}', ['INDIA', 'JULIET', 'KILO', 'LIMA'][Math.floor(Math.random() * 4)])
        .replace('{hex}', Math.random().toString(16).slice(2, 10))
        .replace('{ticket}', `ESC-${Math.random().toString(36).slice(2, 6).toUpperCase()}`)
        .replace('{csign}', ['WARLOCK-01', 'CARDINAL-02', 'RAVEN-03'][Math.floor(Math.random() * 3)]);
      ingestAlert({
        title: base.title,
        message,
        severity,
        moduleId,
        classification: Math.random() > 0.5 ? 'TOP SECRET // NOFORN' : 'SECRET // FVEY',
        callsign: ['EAGLE-07', 'FALCON-12', 'MERIDIAN-01'][Math.floor(Math.random() * 3)],
        evidence: severity === 'CRITICAL' ? `sha256:${Math.random().toString(16).slice(2, 34)}…` : null,
        latitude: 4 + Math.random() * 10,
        longitude: 2 + Math.random() * 12,
        dedupKey: null,
      });
    };

    const first = setTimeout(tick, 3500);
    simTimerRef.current = setInterval(tick, simulatorIntervalMs);

    return () => {
      clearTimeout(first);
      if (simTimerRef.current) clearInterval(simTimerRef.current);
    };
  }, [enableSimulator, simulatorIntervalMs, ingestAlert]);

  return {
    connected: connectedRef.current,
    close: () => {
      try { socketRef.current?.close?.(); } catch { /* ignore */ }
      if (simTimerRef.current) clearInterval(simTimerRef.current);
    },
  };
}

export default useRealTimeAlerts;
