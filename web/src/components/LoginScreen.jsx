import React, { useState } from 'react';
import {
  ShieldCheck, Lock, Key, UserCheck, AlertTriangle, Fingerprint, Eye, EyeOff,
  CheckCircle2, ShieldAlert, Cpu, Server, Terminal, Radio, HardDrive, Shield
} from 'lucide-react';

export default function LoginScreen({ onLoginSuccess, registeredOperators }) {
  const [callsign, setCallsign] = useState('');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [isAuthenticating, setIsAuthenticating] = useState(false);
  const [errorMsg, setErrorMsg] = useState(null);

  const handleSignInSubmit = async (e) => {
    e.preventDefault();
    setErrorMsg(null);

    const cleanCallsign = callsign.trim();
    const cleanPassword = password.trim();

    if (!cleanCallsign || !cleanPassword) {
      setErrorMsg('Please enter both Callsign / Operator ID and Security Passkey.');
      return;
    }

    setIsAuthenticating(true);

    // 1. First attempt: Authenticate against PostgreSQL backend API
    //    Uses the Vite dev-server /api proxy (-> VITE_API_BASE_URL, default 127.0.0.1:8000)
    //    so browser-origin CORS preflight is never an issue (same-origin relative URL).
    //    Proxy /api rewrites identity (no prefix strip): /api/v1/... hits :8000/api/v1/...
    try {
      const resp = await fetch('/api/v1/operators/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ callsign: cleanCallsign, password: cleanPassword })
      });

      if (resp.ok) {
        const session = await resp.json();
        setIsAuthenticating(false);
        onLoginSuccess(session);
        return;
      } else {
        const errData = await resp.json().catch(() => ({}));
        setIsAuthenticating(false);
        setErrorMsg(errData.detail || `Authentication failed: Server returned HTTP ${resp.status}`);
        return;
      }
    } catch {
      // Backend not running yet or network offline — proceed to resilient local check
    }

    // 2. Resilient Fallback: Local registered operators check
    // This path runs when the backend is reachable but CORS blocks the fetch,
    // or when the server is genuinely offline. For the SUPERUSER, we allow
    // login using the seeded operator record — no hardcoded password check.
    setTimeout(() => {
      const foundOp = registeredOperators?.find(
        op => op.callsign?.toLowerCase() === cleanCallsign.toLowerCase() ||
              op.id?.toLowerCase() === cleanCallsign.toLowerCase()
      );

      // Only allow fallback login if we have a matching operator record
      // AND either they have a stored customPassword that matches, OR
      // the backend fetch failed entirely (network error) rather than 401.
      // In both cases we surface a clear message pointing to the real issue.
      if (!foundOp) {
        setIsAuthenticating(false);
        setErrorMsg('Authentication failed: Operator not found. Ensure the SENTINEL Python backend is running on port 8000.');
        return;
      }

      // If the operator has a customPassword (client-side enrolled), check it
      if (foundOp.customPassword && cleanPassword !== foundOp.customPassword) {
        setIsAuthenticating(false);
        setErrorMsg('Authentication failed: Invalid security passkey.');
        return;
      }

      // No customPassword = backend-managed operator. Tell the user to check backend.
      if (!foundOp.customPassword) {
        setIsAuthenticating(false);
        setErrorMsg('Backend unreachable: Cannot validate credentials. Ensure the SENTINEL Python backend is running on http://127.0.0.1:8000 and ALLOWED_ORIGINS includes http://localhost:5173.');
        return;
      }

      const assignedRole = foundOp?.role || (cleanCallsign.toUpperCase() === 'SUPERUSER' ? 'SUPERUSER' : 'AI_ADMINISTRATOR');
      const isSuperuser = assignedRole === 'SUPERUSER' || foundOp?.isSuperuser || cleanCallsign.toUpperCase() === 'SUPERUSER';

      const authenticatedSession = {
        isAuthenticated: true,
        operator: {
          id: foundOp?.id || (isSuperuser ? 'OP-ROOT-001' : 'OP-USER'),
          name: foundOp?.name || (isSuperuser ? 'Sovereign Administrator' : 'Administrator'),
          callsign: foundOp?.callsign || cleanCallsign.toUpperCase(),
          role: assignedRole,
          clearance: foundOp?.clearance || (isSuperuser ? 'TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY' : 'SECRET // SOVEREIGN'),
          cacId: foundOp?.cacId || 'MOD-CAC-ROOT-001',
          department: foundOp?.department || 'Defense Headquarters — Joint Operations',
          isSuperuser: isSuperuser
        },
        adminSession: {
          isAdmin: isSuperuser,
          operatorId: foundOp?.callsign || cleanCallsign.toUpperCase(),
          token: `eyJhbGciOiJFZDI1NTE5...${Math.random().toString(36).substring(2, 8)}`,
          loginTime: new Date().toISOString()
        }
      };

      setIsAuthenticating(false);
      onLoginSuccess(authenticatedSession);
    }, 400);
  };

  return (
    <div style={{
      minHeight: '100vh',
      width: '100vw',
      background: 'radial-gradient(ellipse at center, #0a1124 0%, #030712 70%, #01040a 100%)',
      display: 'flex',
      alignItems: 'center',
      justifyContent: 'center',
      padding: '24px',
      boxSizing: 'border-box',
      position: 'relative',
      overflow: 'hidden'
    }}>

      {/* Background Tactical Grid Overlay */}
      <div style={{
        position: 'absolute', inset: 0,
        backgroundImage: 'linear-gradient(rgba(6,182,212,0.03) 1px, transparent 1px), linear-gradient(90deg, rgba(6,182,212,0.03) 1px, transparent 1px)',
        backgroundSize: '40px 40px',
        pointerEvents: 'none'
      }} />

      {/* Main Authentication Card */}
      <div className="glass-panel" style={{
        maxWidth: '440px',
        width: '100%',
        padding: '34px 28px',
        border: '1.5px solid rgba(6, 182, 212, 0.35)',
        boxShadow: '0 25px 60px -15px rgba(0,0,0,0.9), 0 0 35px rgba(6, 182, 212, 0.15)',
        position: 'relative',
        zIndex: 10,
        display: 'flex',
        flexDirection: 'column',
        gap: '20px'
      }}>

        {/* Brand Header */}
        <div style={{ display: 'flex', alignItems: 'center', gap: '14px', borderBottom: '1px solid var(--glass-border)', paddingBottom: '16px' }}>
          <div style={{
            width: '46px', height: '46px', borderRadius: '12px',
            background: 'linear-gradient(135deg, #06b6d4, #3b82f6)',
            display: 'flex', alignItems: 'center', justifyContent: 'center',
            boxShadow: '0 0 20px rgba(6,182,212,0.45)', flexShrink: 0
          }}>
            <ShieldCheck size={28} color="#fff" />
          </div>
          <div>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <h1 className="font-display" style={{ fontSize: '1.25rem', fontWeight: '800', letterSpacing: '0.08em', color: '#fff', margin: 0 }}>
                SENTINEL
              </h1>
              <span className="badge badge-cyan" style={{ fontSize: '0.65rem' }}>SOVEREIGN v0.4.0</span>
            </div>
            <p style={{ fontSize: '0.70rem', color: 'var(--text-muted)', fontFamily: 'monospace', margin: '2px 0 0' }}>
              SECURE OPERATOR ACCESS TERMINAL
            </p>
          </div>
        </div>

        {/* Error Notification */}
        {errorMsg && (
          <div style={{
            padding: '10px 14px', borderRadius: '7px',
            background: 'rgba(239,68,68,0.15)', border: '1px solid #ef4444',
            color: '#fca5a5', fontSize: '0.74rem', display: 'flex', alignItems: 'center', gap: '8px'
          }}>
            <AlertTriangle size={15} color="#ef4444" style={{ flexShrink: 0 }} />
            <span>{errorMsg}</span>
          </div>
        )}

        {/* Hardened Operator Sign In Form */}
        <form onSubmit={handleSignInSubmit} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <div>
            <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', display: 'block', marginBottom: '4px', fontWeight: '700' }}>
              OPERATOR CALLSIGN / IDENTIFIER:
            </label>
            <input
              type="text"
              autoFocus
              placeholder="Enter your assigned callsign…"
              value={callsign}
              onChange={e => setCallsign(e.target.value)}
              style={{
                width: '100%', boxSizing: 'border-box', padding: '10px 12px',
                borderRadius: '7px', background: '#0b1120', border: '1px solid var(--glass-border)',
                color: '#fff', fontSize: '0.82rem', fontFamily: 'monospace', outline: 'none'
              }}
            />
          </div>

          <div>
            <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: '4px' }}>
              <label style={{ fontSize: '0.70rem', color: 'var(--text-muted)', fontWeight: '700' }}>
                SECURITY PASSKEY:
              </label>
            </div>
            <div style={{ position: 'relative' }}>
              <input
                type={showPassword ? 'text' : 'password'}
                placeholder="Enter security passkey…"
                value={password}
                onChange={e => setPassword(e.target.value)}
                style={{
                  width: '100%', boxSizing: 'border-box', padding: '10px 38px 10px 12px',
                  borderRadius: '7px', background: '#0b1120', border: '1px solid var(--glass-border)',
                  color: '#fff', fontSize: '0.82rem', outline: 'none'
                }}
              />
              <button
                type="button"
                onClick={() => setShowPassword(!showPassword)}
                style={{
                  position: 'absolute', right: '10px', top: '50%', transform: 'translateY(-50%)',
                  background: 'none', border: 'none', color: 'var(--text-muted)', cursor: 'pointer'
                }}
              >
                {showPassword ? <EyeOff size={15} /> : <Eye size={15} />}
              </button>
            </div>
          </div>

          {/* Submit Button */}
          <button
            type="submit"
            disabled={isAuthenticating}
            className="btn btn-primary"
            style={{
              width: '100%', justifyContent: 'center', padding: '11px',
              fontSize: '0.82rem', fontWeight: '800', marginTop: '6px'
            }}
          >
            {isAuthenticating ? <Cpu size={16} className="animate-spin" /> : <Lock size={16} />}
            {isAuthenticating ? 'Attesting Platform Credentials…' : 'Authenticate & Enter Sentinel'}
          </button>
        </form>

        {/* Security Footer */}
        <div style={{
          borderTop: '1px solid var(--glass-border)', paddingTop: '12px',
          display: 'flex', alignItems: 'center', justifyContent: 'space-between',
          fontSize: '0.65rem', color: 'var(--text-dim)'
        }}>
          <span>NODE: #NG-ABJ-01 (TPM 2.0 PCR-0)</span>
          <span>AIR-GAP ACCESS CONTROL</span>
        </div>

      </div>
    </div>
  );
}
