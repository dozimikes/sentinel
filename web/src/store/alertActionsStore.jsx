import React from 'react';
import { create } from 'zustand';
import { persist } from 'zustand/middleware';
import { toast } from 'sonner';

const SEVERITY_RANK = { LOW: 0, MEDIUM: 1, HIGH: 2, CRITICAL: 3 };

const makeId = (prefix = 'ALR') =>
  `${prefix}-${Date.now().toString(36).toUpperCase()}-${Math.random().toString(36).substring(2, 6).toUpperCase()}`;

const initialState = () => ({
  alerts: [],
  dismissed: [],
  acknowledged: [],
  escalated: [],
  undoStack: [],
  filters: {
    severity: new Set(['HIGH', 'CRITICAL']),
    modules: new Set(),
    onlyUnread: true,
    query: '',
  },
  stats: { total: 0, open: 0, acked: 0, dismissed: 0, escalated: 0 },
  soundEnabled: true,
});

function pushUndo(state, inverse) {
  const next = [...state.undoStack, inverse].slice(-20);
  return { ...state, undoStack: next };
}

function recalcStats(alerts, acknowledged, dismissed, escalated) {
  return {
    total: alerts.length,
    open: alerts.filter((a) => a.status === 'OPEN').length,
    acked: acknowledged.length,
    dismissed: dismissed.length,
    escalated: escalated.length,
  };
}

function makeToastForAlert(alert, actions) {
  const variantMap = {
    CRITICAL: { variant: 'danger', cls: 'border-l-4', borderColor: '#dc2626' },
    HIGH: { variant: 'amber', cls: 'border-l-4', borderColor: '#d97706' },
    MEDIUM: { variant: 'primary', cls: 'border-l-4', borderColor: '#0284c7' },
    LOW: { variant: 'ghost', cls: 'border-l-4', borderColor: '#64748b' },
  };
  const cfg = variantMap[alert.severity] || variantMap.MEDIUM;
  const title = {
    CRITICAL: '🚨 CRITICAL ALERT',
    HIGH: '⚠ HIGH PRIORITY ALERT',
    MEDIUM: 'ℹ TACTICAL NOTICE',
    LOW: '• LOW PRIORITY UPDATE',
  }[alert.severity] || 'ALERT';
  const subtitle = [alert.moduleId ? `[${alert.moduleId.toUpperCase()}]` : null, alert.classification || null]
    .filter(Boolean)
    .join(' ');

  const id = toast.custom(
    (t) => {
      const visible = toast.getHistory().some((x) => x.id === t);
      if (!visible) return null;
      const { variant, cls, borderColor } = cfg;
      return (
        <div
          role="alert"
          aria-live="assertive"
          className={`glass-panel padding-md ${cls}`}
          style={{ borderLeftColor: borderColor, minWidth: 360, maxWidth: 520 }}
        >
          <div className="row align-start justify-between gap-sm mb-xs">
            <div className="row align-center gap-xs wrap">
              <span className="font-800 text-sm text-white">{title}</span>
              {subtitle && <span className="text-2xs text-slate-400 font-mono">{subtitle}</span>}
              {alert.callsign && (
                <span className="text-2xs text-cyan-400 font-mono">◦ {alert.callsign}</span>
              )}
            </div>
            <button
              aria-label="Dismiss alert toast"
              onClick={() => { toast.dismiss(t); }}
              className="btn btn-ghost btn-sm text-slate-400"
            >
              ✕
            </button>
          </div>
          <div className="text-xs text-slate-200 mb-sm leading-relaxed">{alert.message || alert.title}</div>
          {alert.evidence && (
            <div className="text-2xs font-mono text-slate-500 mb-sm bg-slate-900 bg-opacity-60 padding-xs rounded-sm">
              EVIDENCE:{alert.evidence}
            </div>
          )}
          <div className="row gap-xs wrap">
            <button
              className="btn btn-success btn-sm"
              onClick={() => { toast.dismiss(t); actions.acknowledge(alert.id); }}
            >
              ✓ ACK
            </button>
            <button
              className="btn btn-ghost btn-sm"
              onClick={() => { toast.dismiss(t); actions.dismiss(alert.id); }}
            >
              ✕ DISMISS
            </button>
            <button
              className="btn btn-danger btn-sm"
              onClick={() => { toast.dismiss(t); actions.escalate(alert.id); }}
            >
              ⚠ ESCALATE
            </button>
          </div>
        </div>
      );
    },
    { duration: alert.severity === 'CRITICAL' ? 30000 : 15000, closeButton: false }
  );
  return id;
}

export const useAlertActionsStore = create(
  persist(
    (set, get) => ({
      ...initialState(),

      // ─── UI settings ──────────────────────────────────────────────
      toggleSound: () => set((s) => ({ soundEnabled: !s.soundEnabled })),
      setFilter: (patch) =>
        set((s) => ({
          filters: {
            ...s.filters,
            ...(patch.severity ? { severity: new Set(patch.severity) } : {}),
            ...(patch.modules ? { modules: new Set(patch.modules) } : {}),
            ...(typeof patch.onlyUnread === 'boolean' ? { onlyUnread: patch.onlyUnread } : {}),
            ...(typeof patch.query === 'string' ? { query: patch.query } : {}),
          },
        })),

      // ─── Ingest ──────────────────────────────────────────────────
      ingestAlert: (raw) => {
        const alert = {
          id: raw.id || makeId(),
          title: raw.title || raw.message || 'Untitled Alert',
          message: raw.message || raw.title || '',
          severity: raw.severity || 'MEDIUM',
          moduleId: raw.moduleId || raw.source || null,
          classification: raw.classification || null,
          callsign: raw.callsign || raw.operator || null,
          mission_id: raw.mission_id || null,
          evidence: raw.evidence || null,
          latitude: raw.latitude ?? raw.lat ?? null,
          longitude: raw.longitude ?? raw.lng ?? null,
          status: 'OPEN',
          createdAt: raw.createdAt || new Date().toISOString(),
          meta: raw.meta || {},
        };

        set((s) => {
          const deduped = s.alerts.some(
            (a) =>
              (raw.id && a.id === raw.id) ||
              (raw.dedupKey && a.meta?.dedupKey === raw.dedupKey)
          );
          if (deduped) return s;
          const alerts = [alert, ...s.alerts].slice(0, 500);
          return {
            alerts,
            stats: recalcStats(alerts, s.acknowledged, s.dismissed, s.escalated),
          };
        });

        // Fire toast for medium+; low priority don't pop, stay in queue
        if (SEVERITY_RANK[alert.severity] >= SEVERITY_RANK.MEDIUM) {
          const actions = {
            acknowledge: (id) => get().acknowledge(id),
            dismiss: (id) => get().dismiss(id),
            escalate: (id) => get().escalate(id),
          };
          const tid = makeToastForAlert(alert, actions);
          set((s) => pushUndo(s, { type: 'removeToast', toastId: tid, alertId: alert.id }));

          if (get().soundEnabled) {
            try {
              const AudioCtx = window.AudioContext || window.webkitAudioContext;
              if (AudioCtx) {
                const ctx = new AudioCtx();
                const osc = ctx.createOscillator();
                const gain = ctx.createGain();
                osc.type = alert.severity === 'CRITICAL' ? 'sawtooth' : 'sine';
                const freq = alert.severity === 'CRITICAL' ? 880 : 520;
                osc.frequency.setValueAtTime(freq, ctx.currentTime);
                osc.frequency.exponentialRampToValueAtTime(freq / 2, ctx.currentTime + 0.25);
                gain.gain.setValueAtTime(0.15, ctx.currentTime);
                gain.gain.exponentialRampToValueAtTime(0.0001, ctx.currentTime + 0.35);
                osc.connect(gain);
                gain.connect(ctx.destination);
                osc.start();
                osc.stop(ctx.currentTime + 0.4);
                setTimeout(() => ctx.close(), 800);
              }
            } catch { /* ignore */ }
          }
        }

        return alert.id;
      },

      ingestBatch: (items = []) => {
        const ids = items.map((x) => get().ingestAlert(x));
        return ids;
      },

      // ─── Actions: ACK / DISMISS / ESCALATE ──────────────────────
      acknowledge: (id) => {
        const s = get();
        const alert = s.alerts.find((a) => a.id === id) || s.dismissed.find((a) => a.id === id) || s.escalated.find((a) => a.id === id);
        if (!alert) return;
        const ts = new Date().toISOString();
        const acked = { ...alert, status: 'ACKNOWLEDGED', acknowledgedAt: ts, ackedBy: (s._operatorCallsign) || 'LOCAL-OP' };
        const undoOp = {
          type: 'revertAck',
          alertId: id,
          prevStatus: alert.status,
          snapshot: {
            alerts: s.alerts,
            acknowledged: s.acknowledged,
            dismissed: s.dismissed,
            escalated: s.escalated,
          },
        };
        set((prev) => {
          const next = {
            alerts: prev.alerts.filter((a) => a.id !== id),
            acknowledged: [acked, ...prev.acknowledged.filter((a) => a.id !== id)].slice(0, 300),
            dismissed: prev.dismissed.filter((a) => a.id !== id),
            escalated: prev.escalated.filter((a) => a.id !== id),
          };
          return {
            ...next,
            stats: recalcStats(next.alerts, next.acknowledged, next.dismissed, next.escalated),
            undoStack: [...prev.undoStack, undoOp].slice(-20),
          };
        });
        toast.success(`Alert ${id} acknowledged`, {
          description: `Moved to ACK queue by ${get()._operatorCallsign || 'operator'}`,
          action: { label: 'UNDO', onClick: () => get().undo() },
        });
      },

      dismiss: (id) => {
        const s = get();
        const alert = s.alerts.find((a) => a.id === id) || s.acknowledged.find((a) => a.id === id) || s.escalated.find((a) => a.id === id);
        if (!alert) return;
        const ts = new Date().toISOString();
        const dis = { ...alert, status: 'DISMISSED', dismissedAt: ts, dismissedBy: s._operatorCallsign || 'LOCAL-OP' };
        const undoOp = {
          type: 'revertDismiss',
          alertId: id,
          prevStatus: alert.status,
          snapshot: {
            alerts: s.alerts,
            acknowledged: s.acknowledged,
            dismissed: s.dismissed,
            escalated: s.escalated,
          },
        };
        set((prev) => {
          const next = {
            alerts: prev.alerts.filter((a) => a.id !== id),
            dismissed: [dis, ...prev.dismissed.filter((a) => a.id !== id)].slice(0, 300),
            acknowledged: prev.acknowledged.filter((a) => a.id !== id),
            escalated: prev.escalated.filter((a) => a.id !== id),
          };
          return {
            ...next,
            stats: recalcStats(next.alerts, next.acknowledged, next.dismissed, next.escalated),
            undoStack: [...prev.undoStack, undoOp].slice(-20),
          };
        });
        toast(`Alert ${id} dismissed`, {
          description: 'Moved out of triage queue',
          action: { label: 'UNDO', onClick: () => get().undo() },
        });
      },

      escalate: (id) => {
        const s = get();
        const alert = s.alerts.find((a) => a.id === id) || s.acknowledged.find((a) => a.id === id) || s.dismissed.find((a) => a.id === id);
        if (!alert) return;
        const ts = new Date().toISOString();
        const esc = {
          ...alert,
          status: 'ESCALATED',
          escalatedAt: ts,
          escalatedBy: s._operatorCallsign || 'LOCAL-OP',
          escalationTicket: `ESC-${Date.now().toString(36).toUpperCase()}`,
        };
        const undoOp = {
          type: 'revertEscalate',
          alertId: id,
          prevStatus: alert.status,
          snapshot: {
            alerts: s.alerts,
            acknowledged: s.acknowledged,
            dismissed: s.dismissed,
            escalated: s.escalated,
          },
        };
        set((prev) => {
          const next = {
            alerts: prev.alerts.filter((a) => a.id !== id),
            escalated: [esc, ...prev.escalated.filter((a) => a.id !== id)].slice(0, 300),
            acknowledged: prev.acknowledged.filter((a) => a.id !== id),
            dismissed: prev.dismissed.filter((a) => a.id !== id),
          };
          return {
            ...next,
            stats: recalcStats(next.alerts, next.acknowledged, next.dismissed, next.escalated),
            undoStack: [...prev.undoStack, undoOp].slice(-20),
          };
        });
        toast.warning(`Alert ${id} ESCALATED`, {
          description: `Ticket ${esc.escalationTicket} sent to Shift Supervisor & COMMS via SIP/Webhook`,
          action: { label: 'UNDO', onClick: () => get().undo() },
        });
      },

      undo: () => {
        const s = get();
        if (!s.undoStack.length) {
          toast.message('Nothing to undo');
          return;
        }
        const last = s.undoStack[s.undoStack.length - 1];
        if (last?.snapshot) {
          const { alerts, acknowledged, dismissed, escalated } = last.snapshot;
          set((prev) => ({
            alerts: alerts.slice(0, 500),
            acknowledged: acknowledged.slice(0, 300),
            dismissed: dismissed.slice(0, 300),
            escalated: escalated.slice(0, 300),
            stats: recalcStats(alerts, acknowledged, dismissed, escalated),
            undoStack: prev.undoStack.slice(0, -1),
          }));
        } else {
          set((prev) => ({ undoStack: prev.undoStack.slice(0, -1) }));
        }
        toast('Undo applied', { description: `Reverted ${last?.type || 'previous action'}` });
      },

      clearAllOpen: () => {
        set((s) => ({ alerts: [] }));
      },

      reset: () => set(initialState()),

      setOperatorCallsign: (callsign) => set({ _operatorCallsign: callsign }),
    }),
    {
      name: 'sentinel_alert_actions_v1',
      partialize: (state) => ({
        alerts: state.alerts.slice(0, 50),
        acknowledged: state.acknowledged.slice(0, 50),
        dismissed: state.dismissed.slice(0, 50),
        escalated: state.escalated.slice(0, 50),
        filters: {
          severity: [...state.filters.severity],
          modules: [...state.filters.modules],
          onlyUnread: state.filters.onlyUnread,
          query: state.filters.query,
        },
        soundEnabled: state.soundEnabled,
      }),
      onRehydrateStorage: () => (state) => {
        if (state?.filters) {
          try {
            state.filters.severity = new Set(state.filters.severity || ['HIGH', 'CRITICAL']);
            state.filters.modules = new Set(state.filters.modules || []);
            state.stats = recalcStats(state.alerts || [], state.acknowledged || [], state.dismissed || [], state.escalated || []);
          } catch { /* ignore */ }
        }
      },
    }
  )
);

export default useAlertActionsStore;
