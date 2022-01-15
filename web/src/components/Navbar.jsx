import React, { useState, useEffect, useCallback } from 'react';
import {
  ShieldCheck,
  Database,
  Lock,
  UserCheck,
  PanelLeftClose,
  PanelLeftOpen,
  KeyRound,
  ShieldAlert,
} from 'lucide-react';
import { useAuthStore } from '@/store/authStore';
import { ROLE_OPTIONS } from '@/utils/rbacConstants';
import { Badge, Button } from '@/components/ui/Panel';

function useUtcClock() {
  const [timeStr, setTimeStr] = useState('');
  useEffect(() => {
    const updateTime = () => {
      const now = new Date();
      setTimeStr(now.toISOString().substring(0, 19).replace('T', ' ') + ' UTC');
    };
    updateTime();
    const timer = setInterval(updateTime, 1000);
    return () => clearInterval(timer);
  }, []);
  return timeStr;
}

export default function Navbar({ onNav }) {
  const timeStr = useUtcClock();

  const activeRole = useAuthStore((s) => s.activeRole);
  const setActiveRole = useAuthStore((s) => s.setActiveRole);
  const isSidebarCollapsed = useAuthStore((s) => s.isSidebarCollapsed);
  const toggleSidebar = useAuthStore((s) => s.toggleSidebar);
  const adminSession = useAuthStore((s) => s.adminSession);
  const currentOperator = useAuthStore((s) => s.currentOperator);
  const setShowAdminLoginModal = useAuthStore((s) => s.setShowAdminLoginModal);
  const logout = useAuthStore((s) => s.logout);

  return (
    <header
      className="glass-panel navbar-root"
      role="banner"
      aria-label="SENTINEL top navigation bar"
    >
      <div className="navbar-inner">
        {/* Left: Brand & Sidebar Collapse Toggle */}
        <div className="row align-center gap-md">
          <button
            onClick={toggleSidebar}
            aria-label={isSidebarCollapsed ? 'Expand sidebar navigation' : 'Collapse sidebar navigation'}
            aria-expanded={!isSidebarCollapsed}
            aria-controls="sidebar-nav"
            className="btn btn-ghost btn-sm navbar-toggle"
          >
            {isSidebarCollapsed ? (
              <PanelLeftOpen size={18} className="text-cyan" aria-hidden="true" />
            ) : (
              <PanelLeftClose size={18} aria-hidden="true" />
            )}
          </button>

          <div
            className="brand-logo"
            aria-hidden="true"
          >
            <ShieldCheck size={22} color="#fff" />
          </div>

          <div>
            <div className="row align-center gap-xs">
              <h1 className="font-display navbar-title">
                SENTINEL
              </h1>
              <Badge variant="cyan" className="text-2xs">
                v0.4.0-SOVEREIGN
              </Badge>
            </div>
            <p className="text-2xs text-dim font-mono navbar-subtitle">
              ZERO-TRUST EDGE INTELLIGENCE &amp; EVIDENCE FABRIC
            </p>
          </div>
        </div>

        {/* Center: Live Attestation &amp; PQC Security Indicators */}
        <div className="row align-center gap-sm wrap navbar-indicators" role="group" aria-label="Security posture indicators">
          <Badge variant="green" className="text-2xs">
            <span className="pulse-dot pulse-dot-green" aria-hidden="true" />
            ROOT ATTESTATION: GREEN
          </Badge>
          <Badge variant="cyan" className="text-2xs">
            <Database size={12} aria-hidden="true" />
            MERKLE LEDGER: ANCHORED
          </Badge>
          <Badge variant="purple" className="text-2xs">
            <Lock size={12} aria-hidden="true" />
            HYBRID PQC: ACTIVE
          </Badge>
        </div>

        {/* Right: Admin Auth Button, ABAC Role Switcher &amp; Live UTC Clock */}
        <div className="row align-center gap-sm wrap navbar-actions" role="group" aria-label="Account and role actions">
          {/* Admin Auth Status / Action */}
          {adminSession?.isAdmin ? (
            <div className="admin-status" role="status" aria-live="polite">
              <ShieldCheck size={14} aria-hidden="true" />
              <span>ADMIN: {adminSession.operatorId}</span>
              <button
                onClick={logout}
                className="admin-logout-link"
                aria-label="Admin session logout"
              >
                Logout
              </button>
            </div>
          ) : (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => setShowAdminLoginModal(true)}
              aria-label="Open administrator elevation login dialog"
            >
              <KeyRound size={13} className="text-cyan" aria-hidden="true" />
              <span>Admin Login</span>
            </Button>
          )}

          {/* ABAC Role Switcher */}
          <div className="role-switcher" role="group" aria-label="Current role switcher">
            <UserCheck size={15} className="text-cyan" aria-hidden="true" />
            <label htmlFor="role-select" className="sr-only">
              Active security role
            </label>
            <select
              id="role-select"
              value={activeRole}
              onChange={(e) => setActiveRole(e.target.value)}
              className="role-select"
              aria-label="Select active security clearance role"
            >
              {ROLE_OPTIONS.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.label}
                </option>
              ))}
            </select>
          </div>

          {/* UTC Clock */}
          <div
            className="utc-clock font-mono"
            aria-live="off"
            aria-label={`Current universal coordinated time: ${timeStr}`}
          >
            {timeStr}
          </div>
        </div>
      </div>
    </header>
  );
}
