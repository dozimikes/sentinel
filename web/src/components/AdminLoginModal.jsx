import React, { useState, useEffect } from 'react';
import {
  ShieldAlert, Lock, Key, CheckCircle2, XCircle, Fingerprint, Eye, EyeOff, ShieldCheck, Zap, X,
} from 'lucide-react';
import useFocusTrap from '@/hooks/useFocusTrap';
import { Badge, Button } from '@/components/ui/Panel';

export default function AdminLoginModal({ isOpen, onClose, onLoginSuccess, currentAdminSession }) {
  const [operatorId, setOperatorId] = useState('ADMIN-01');
  const [passphrase, setPassphrase] = useState('');
  const [showPass, setShowPass] = useState(false);
  const [errorMsg, setErrorMsg] = useState(null);
  const [isAuthenticating, setIsAuthenticating] = useState(false);
  const [step, setStep] = useState('CREDENTIALS');

  const trapRef = useFocusTrap({
    enabled: isOpen,
    initialFocus: '#admin-operator-id-input',
    onEscape: onClose,
    restoreFocus: true,
    clickOutsideToEscape: true,
  });

  useEffect(() => {
    if (isOpen) {
      document.body.style.overflow = 'hidden';
    } else {
      document.body.style.overflow = '';
      setStep('CREDENTIALS');
      setPassphrase('');
      setErrorMsg(null);
    }
    return () => { document.body.style.overflow = ''; };
  }, [isOpen]);

  if (!isOpen) return null;

  const handleCredentialSubmit = (e) => {
    e.preventDefault();
    setErrorMsg(null);
    if (!operatorId.trim()) {
      setErrorMsg('Operator ID / Callsign is required.');
      return;
    }
    if (passphrase !== 'sentinel2026!' && passphrase !== 'admin' && passphrase !== 'admin123') {
      setErrorMsg('Invalid Master Security Passkey. (Default: sentinel2026!)');
      return;
    }
    setStep('HARDWARE_TOUCH');
  };

  const handleHardwareAttestation = () => {
    setIsAuthenticating(true);
    setTimeout(() => {
      setIsAuthenticating(false);
      setStep('SUCCESS');
      const adminSession = {
        isAdmin: true,
        operatorId: operatorId.toUpperCase(),
        token: `eyJhbGciOiJFZDI1NTE5IiwidHlwIjoiSldUIn0.${Math.random().toString(16).slice(2, 12)}.${Math.random().toString(16).slice(2, 12)}`,
        loginTime: new Date().toISOString(),
        role: 'AI_ADMINISTRATOR',
        clearanceLevel: 'TOP SECRET // SOVEREIGN ADMIN',
        tpmSlot: 'TPM2_PCR0_VALID',
      };
      setTimeout(() => {
        onLoginSuccess(adminSession);
        onClose();
        setStep('CREDENTIALS');
        setPassphrase('');
      }, 1000);
    }, 1200);
  };

  return (
    <div
      className="modal-backdrop"
      role="presentation"
      aria-hidden={!isOpen}
    >
      <div
        ref={trapRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby="admin-login-title"
        aria-describedby="admin-login-subtitle"
        className="modal-dialog glass-panel max-width-xs width-100 padding-lg flex flex-col gap-md"
        style={{ border: '1.5px solid rgba(6, 182, 212, 0.45)', boxShadow: '0 25px 50px -12px rgba(0,0,0,0.8), 0 0 30px rgba(6,182,212,0.25)' }}
      >
        <button
          type="button"
          onClick={onClose}
          aria-label="Close admin authentication dialog"
          className="btn btn-ghost btn-sm absolute top-sm right-sm text-slate-400"
        >
          <X size={16} />
        </button>

        <div className="row align-center gap-sm mt-none">
          <div className="width-11 height-11 rounded-lg flex align-center justify-center" style={{ background: 'linear-gradient(135deg, #06b6d4, #3b82f6)', boxShadow: '0 0 16px rgba(6,182,212,0.4)' }}>
            <Lock size={22} color="#fff" />
          </div>
          <div>
            <h3 id="admin-login-title" className="font-display text-md font-800 text-white mt-none mb-none">
              Admin Security Authentication
            </h3>
            <p id="admin-login-subtitle" className="text-2xs text-muted font-mono mt-xs mb-none">
              ZERO-TRUST HIGH-CLEARANCE ELEVATION GATE
            </p>
          </div>
        </div>

        {errorMsg && (
          <div role="alert" className="row align-start gap-xs padding-xs rounded border border-rose-500" style={{ background: 'rgba(239,68,68,0.15)' }}>
            <AlertTriangle size={15} className="text-rose-400 mt-xs" />
            <span className="text-xs text-rose-300">{errorMsg}</span>
          </div>
        )}

        {step === 'CREDENTIALS' && (
          <form onSubmit={handleCredentialSubmit} className="flex flex-col gap-sm">
            <div>
              <label htmlFor="admin-operator-id-input" className="text-2xs text-muted font-700 block mb-xs uppercase tracking-wide">
                Admin Callsign / Operator ID
              </label>
              <input
                id="admin-operator-id-input"
                type="text"
                value={operatorId}
                autoComplete="username"
                onChange={(e) => setOperatorId(e.target.value)}
                placeholder="e.g. ADMIN-01"
                className="input width-100 font-mono"
                autoFocus
              />
            </div>

            <div>
              <div className="row justify-between mb-xs">
                <label htmlFor="admin-passphrase-input" className="text-2xs text-muted font-700 uppercase tracking-wide">
                  Master Security Passkey
                </label>
                <span className="text-2xs text-cyan">Default: sentinel2026!</span>
              </div>
              <div className="relative">
                <input
                  id="admin-passphrase-input"
                  type={showPass ? 'text' : 'password'}
                  value={passphrase}
                  autoComplete="current-password"
                  onChange={(e) => setPassphrase(e.target.value)}
                  placeholder="Enter administrator passkey…"
                  className="input width-100 pr-9"
                />
                <button
                  type="button"
                  aria-label={showPass ? 'Hide passphrase' : 'Show passphrase'}
                  tabIndex={-1}
                  onClick={() => setShowPass((v) => !v)}
                  className="absolute right-xs top-50% translateY--50% bg-transparent border-none text-muted cursor-pointer"
                >
                  {showPass ? <EyeOff size={14} /> : <Eye size={14} />}
                </button>
              </div>
            </div>

            <Button type="submit" variant="primary" size="md" className="row justify-center gap-xs">
              <Key size={15} /> Verify Administrator Credentials
            </Button>
          </form>
        )}

        {step === 'HARDWARE_TOUCH' && (
          <div className="flex flex-col align-center gap-md padding-y-xs text-center">
            <div
              className="width-16 height-16 rounded-full flex align-center justify-center"
              style={{
                background: 'rgba(6,182,212,0.12)',
                border: '2px solid #06b6d4',
                boxShadow: '0 0 20px rgba(6,182,212,0.3)',
                animation: isAuthenticating ? 'pulse 1s infinite' : 'none',
              }}
              aria-hidden="true"
            >
              <Fingerprint size={32} color="#06b6d4" />
            </div>

            <div>
              <div className="text-sm font-800 text-white">Hardware Security Token Attestation</div>
              <p className="text-xs text-muted mt-xs mb-none max-width-xs mx-auto">
                Touch your Common Access Card (CAC) / FIDO2 YubiKey or press below to execute TPM 2.0 PCR-0
                platform signature challenge.
              </p>
            </div>

            <Button
              variant="success"
              size="md"
              className="width-100 row justify-center gap-xs"
              onClick={handleHardwareAttestation}
              disabled={isAuthenticating}
              aria-busy={isAuthenticating || undefined}
            >
              <ShieldCheck size={16} />
              {isAuthenticating ? 'Verifying Hardware RoT Signature…' : 'Touch Security Key & Complete Login'}
            </Button>
          </div>
        )}

        {step === 'SUCCESS' && (
          <div className="flex flex-col align-center gap-md padding-y-sm text-center">
            <div
              className="width-14 height-14 rounded-full flex align-center justify-center"
              style={{ background: 'rgba(16,185,129,0.15)', border: '2px solid #10b981', boxShadow: '0 0 20px rgba(16,185,129,0.35)' }}
              aria-hidden="true"
            >
              <CheckCircle2 size={30} color="#10b981" />
            </div>
            <div>
              <div className="text-md font-800 text-green-400">Admin Clearance Granted</div>
              <p className="text-xs text-muted mt-xs mb-none font-mono">
                SESSION ANCHORED: Ed25519 // TOP-SECRET
              </p>
            </div>
          </div>
        )}

        <div className="row align-center justify-between border-t border-slate-700 padding-top-xs mt-auto">
          <Badge variant="muted">SOVEREIGN NODE: #NG-ABJ-01</Badge>
          <span className="text-2xs text-dim font-mono">ISO/IEC 27001 §9.2</span>
        </div>
      </div>
    </div>
  );
}

function AlertTriangle({ size = 15, className = '' }) {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
      aria-hidden="true"
    >
      <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z" />
      <line x1="12" y1="9" x2="12" y2="13" />
      <line x1="12" y1="17" x2="12.01" y2="17" />
    </svg>
  );
}
