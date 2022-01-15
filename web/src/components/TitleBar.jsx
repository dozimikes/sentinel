import React from 'react';
import { ShieldCheck, Minus, Square, X } from 'lucide-react';

/**
 * CustomTitlebar — renders a draggable frameless window titlebar for the
 * Tauri desktop build.  Falls back to invisible in web mode (no Tauri APIs).
 *
 * Tauri window controls use the @tauri-apps/api/window module which is only
 * present at runtime inside the Tauri shell; the import is guarded so it
 * doesn't break web builds.
 */
export default function TitleBar() {
  const isTauri = typeof window !== 'undefined' && '__TAURI__' in window;

  const minimize  = async () => { if (isTauri) { const { appWindow } = await import('@tauri-apps/api/window'); await appWindow.minimize(); } };
  const maximize  = async () => { if (isTauri) { const { appWindow } = await import('@tauri-apps/api/window'); await appWindow.toggleMaximize(); } };
  const close     = async () => { if (isTauri) { const { appWindow } = await import('@tauri-apps/api/window'); await appWindow.close(); } };

  if (!isTauri) return null;

  return (
    <div
      data-tauri-drag-region
      style={{
        height: '36px',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        background: 'rgba(7,9,14,0.95)',
        borderBottom: '1px solid rgba(255,255,255,0.06)',
        paddingLeft: '16px',
        paddingRight: '4px',
        flexShrink: 0,
        userSelect: 'none',
        WebkitUserSelect: 'none'
      }}
    >
      {/* Brand */}
      <div style={{ display: 'flex', alignItems: 'center', gap: '8px', pointerEvents: 'none' }}>
        <ShieldCheck size={14} color="var(--color-accent-cyan)" />
        <span style={{ fontFamily: 'var(--font-mono)', fontSize: '0.72rem', color: 'var(--text-muted)', letterSpacing: '0.06em' }}>
          SENTINEL — ANALYST COMMAND CONSOLE
        </span>
      </div>

      {/* Window Controls */}
      <div style={{ display: 'flex', alignItems: 'center' }}>
        {[
          { action: minimize, Icon: Minus, hoverBg: 'rgba(255,255,255,0.1)', label: 'Minimize' },
          { action: maximize, Icon: Square, hoverBg: 'rgba(255,255,255,0.1)', label: 'Maximize' },
          { action: close,   Icon: X,      hoverBg: 'rgba(244,63,94,0.7)',   label: 'Close'    }
        ].map(({ action, Icon, hoverBg, label }) => (
          <button
            key={label}
            title={label}
            onClick={action}
            style={{
              width: '40px',
              height: '36px',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              background: 'transparent',
              border: 'none',
              cursor: 'pointer',
              color: 'var(--text-muted)',
              transition: 'background 0.15s ease, color 0.15s ease'
            }}
            onMouseEnter={e => { e.currentTarget.style.background = hoverBg; e.currentTarget.style.color = '#fff'; }}
            onMouseLeave={e => { e.currentTarget.style.background = 'transparent'; e.currentTarget.style.color = 'var(--text-muted)'; }}
          >
            <Icon size={14} />
          </button>
        ))}
      </div>
    </div>
  );
}
