import React from 'react';
import { ShieldAlert, ArrowLeft, KeyRound } from 'lucide-react';
import { Button } from '@/components/ui/Panel';

export default function AccessDeniedScreen({
  moduleName = 'Requested Module',
  activeRole = 'UNKNOWN ROLE',
  requiredClearance = 'COMMANDER / ADMIN LEVEL',
  onGoHome,
  onSwitchRole,
  onOpenAdminLogin,
}) {
  const logId = `SEC-AUD-${Math.random().toString(16).substring(2, 8).toUpperCase()}`;

  return (
    <div className="screen-center" role="alert" aria-live="assertive">
      <section
        className="glass-panel access-denied-card"
        aria-labelledby="ad-title"
        aria-describedby="ad-desc ad-policy"
      >
        <div
          className="access-denied-icon"
          aria-hidden="true"
        >
          <ShieldAlert size={36} color="#ef4444" />
        </div>

        <div className="text-center layout-stack-xs">
          <span className="badge badge-rose text-xs inline-flex align-center justify-center mx-auto">
            HTTP 403 // RESTRICTED OPERATIONAL MODULE
          </span>
          <h2 id="ad-title" className="font-display text-lg font-800 text-white my-xs">
            Classification Clearance Required
          </h2>
          <p id="ad-desc" className="text-sm text-muted line-height-relaxed">
            Access to <strong>{moduleName}</strong> is restricted under Section 4.5 Sovereign Security Protocol.
            Your current security context (<strong>{activeRole}</strong>) lacks authorized clearance.
          </p>
        </div>

        <div id="ad-policy" className="policy-box font-mono text-2xs" role="group" aria-label="Enforcement policy details">
          <div className="row justify-between">
            <span className="text-dim">ENFORCEMENT POLICY:</span>
            <span className="text-red font-700">MANDATORY ZERO-TRUST</span>
          </div>
          <div className="row justify-between mt-xs">
            <span className="text-dim">REQUIRED CLEARANCE:</span>
            <span className="text-amber font-700">{requiredClearance}</span>
          </div>
          <div className="row justify-between mt-xs">
            <span className="text-dim">SECURITY LOG ID:</span>
            <span className="text-cyan font-700">{logId}</span>
          </div>
        </div>

        <div className="row-gap-xs wrap justify-center mt-md" role="group" aria-label="Recovery actions">
          <Button
            variant="ghost"
            size="sm"
            onClick={onGoHome}
            aria-label="Return to tactical map home screen"
          >
            <ArrowLeft size={14} aria-hidden="true" /> Return to Map
          </Button>
          {onSwitchRole && (
            <Button
              variant="ghost"
              size="sm"
              onClick={onSwitchRole}
              aria-label="Open role switcher in settings"
            >
              Change Role
            </Button>
          )}
          <Button
            variant="primary"
            size="sm"
            onClick={onOpenAdminLogin}
            aria-label="Open administrator authentication elevation dialog"
          >
            <KeyRound size={14} aria-hidden="true" /> Authenticate Admin
          </Button>
        </div>
      </section>
    </div>
  );
}
