import React, { useMemo } from 'react';
import {
  MapPin,
  Network,
  UserCheck,
  ShieldCheck,
  Server,
  Radio,
  FileSearch,
  ScanFace,
  Settings,
  Lock,
  PanelLeftClose,
  PanelLeftOpen,
  PhoneCall,
  Bell,
  Cpu,
  Satellite,
} from 'lucide-react';
import { useAuthStore } from '@/store/authStore';
import { MODULE_META } from '@/utils/rbacConstants';
import { Badge } from '@/components/ui/Panel';

const ICON_MAP = {
  MapPin,
  Network,
  UserCheck,
  ShieldCheck,
  Server,
  Radio,
  FileSearch,
  ScanFace,
  Settings,
  PhoneCall,
  Bell,
  Cpu,
  Satellite,
};

export default function Sidebar({ onNav }) {
  const activeTab = useAuthStore((s) => s.activeTab);
  const setActiveTab = useAuthStore((s) => s.setActiveTab);
  const isCollapsed = useAuthStore((s) => s.isSidebarCollapsed);
  const toggleSidebar = useAuthStore((s) => s.toggleSidebar);
  const canAccessModule = useAuthStore((s) => s.canAccessModule);

  const menuItems = useMemo(
    () =>
      Object.entries(MODULE_META).map(([id, meta]) => ({
        id,
        label: meta.label,
        icon: ICON_MAP[meta.icon] || MapPin,
        badge: meta.badge,
        route: meta.route,
      })),
    []
  );

  const handleClick = (item) => {
    setActiveTab(item.id);
    if (onNav && item.route) {
      onNav(item.route);
    }
  };

  return (
    <aside
      id="sidebar-nav"
      className="glass-panel sidebar-root"
      aria-label="Operational module navigation"
    >
      <div className="sidebar-top">
        {/* Module Section Header / Toggle button */}
        <div className="sidebar-header">
          {!isCollapsed && (
            <span className="sidebar-section-label">
              Operational Modules
            </span>
          )}
          <button
            onClick={toggleSidebar}
            aria-label={isCollapsed ? 'Expand sidebar navigation' : 'Collapse sidebar navigation'}
            aria-expanded={!isCollapsed}
            className="btn btn-ghost btn-sm sidebar-toggle"
          >
            {isCollapsed ? (
              <PanelLeftOpen size={16} className="text-cyan" aria-hidden="true" />
            ) : (
              <PanelLeftClose size={16} aria-hidden="true" />
            )}
          </button>
        </div>

        {/* Navigation Items */}
        <nav aria-label="Module list" className="sidebar-nav-list">
          {menuItems.map((item) => {
            const Icon = item.icon;
            const isActive = activeTab === item.id;
            const isAllowed = canAccessModule(item.id);

            return (
              <button
                key={item.id}
                onClick={() => handleClick(item)}
                title={
                  isCollapsed
                    ? isAllowed
                      ? item.label
                      : `${item.label} (Restricted)`
                    : undefined
                }
                aria-current={isActive ? 'page' : undefined}
                aria-disabled={!isAllowed}
                disabled={!isAllowed && !isActive}
                className={[
                  'sidebar-nav-item',
                  isActive ? 'sidebar-nav-item-active' : '',
                  !isAllowed && !isActive ? 'sidebar-nav-item-locked' : '',
                  isCollapsed ? 'sidebar-nav-item-collapsed' : '',
                ].join(' ')}
              >
                <div className="row align-center gap-xs">
                  <Icon
                    size={18}
                    aria-hidden="true"
                    className={
                      !isAllowed
                        ? 'text-dim'
                        : isActive
                        ? 'text-cyan'
                        : 'text-muted'
                    }
                  />
                  {!isCollapsed && (
                    <span className="sidebar-nav-item-label">{item.label}</span>
                  )}
                </div>

                {!isCollapsed && (
                  !isAllowed ? (
                    <span className="lock-badge" aria-label="Module locked, insufficient clearance">
                      <Lock size={9} aria-hidden="true" /> LOCK
                    </span>
                  ) : (
                    item.badge && (
                      <Badge
                        variant={isActive ? 'cyan' : 'amber'}
                        className="text-2xs sidebar-item-badge"
                      >
                        {item.badge}
                      </Badge>
                    )
                  )
                )}
              </button>
            );
          })}
        </nav>
      </div>

      {/* Bottom Node Health / Encryption Attestation */}
      <div className="sidebar-footer" aria-label="Sovereign node status">
        {!isCollapsed ? (
          <div className="font-mono text-2xs text-dim sidebar-node-info">
            <div>
              SOVEREIGN NODE: <strong className="text-main">#NG-ABJ-01</strong>
            </div>
            <div className="text-emerald mt-xs sidebar-node-attest">
              ● HSM PCR-0 VALID
            </div>
          </div>
        ) : (
          <div
            title="Node #NG-ABJ-01: HSM PCR-0 Valid"
            role="img"
            aria-label="Node health: HSM PCR-0 Valid"
            className="node-health-dot"
          />
        )}
      </div>
    </aside>
  );
}
