import { create } from 'zustand';
import { persist } from 'zustand/middleware';
import {
  ROLE_PERMISSIONS,
  DEFAULT_ROLE_MATRIX,
  ALL_MODULES,
} from '@/utils/rbacConstants';

const SESSION_STORAGE_KEY = 'sentinel_auth_session_v2';

export const DEFAULT_OPERATORS = [
  {
    id:             'OP-ROOT-001',
    name:           'Sovereign Administrator',
    callsign:       'SUPERUSER',
    department:     'Defense Headquarters — Joint Intelligence Operations',
    role:           'SUPERUSER',
    clearance:      'TOP SECRET // SOVEREIGN NIGERIAN EYES ONLY',
    cacId:          'MOD-CAC-ROOT-001',
    isSuperuser:    true,
    status:         'ACTIVE',
    lastActive:     'System boot',
  },
];

export function defaultAppConfig() {
  return {
    version: '0.4.0-SOVEREIGN',
    nodeId: '#NG-ABJ-01',
    hsmValid: true,
    merkleAnchored: true,
    pqcActive: true,
    theme: 'dark-ops',
  };
}

function todayStr() {
  const d = new Date();
  return d.toISOString().substring(0, 10);
}

export const useAuthStore = create(
  persist(
    (set, get) => ({
      // ─── Session ───────────────────────────────────────────────
      isAuthenticated: false,
      currentOperator: null,
      activeRole: 'INTELLIGENCE_ANALYST',

      // ─── Admin elevation ──────────────────────────────────────
      adminSession: { isAdmin: false, operatorId: null, token: null },

      // ─── RBAC Matrix & Operators ──────────────────────────────
      registeredOperators: DEFAULT_OPERATORS,
      rolePermissionsMatrix: DEFAULT_ROLE_MATRIX,

      // ─── Navigation & UI state ────────────────────────────────
      activeTab: 'geo',
      isSidebarCollapsed: false,
      appConfig: defaultAppConfig(),
      showAdminLoginModal: false,

      // ─── Derived: permission resolution ───────────────────────
      isSuperuser: () => {
        const s = get();
        return (
          s.currentOperator?.isSuperuser ||
          s.currentOperator?.role === 'SUPERUSER' ||
          s.activeRole === 'SUPERUSER'
        );
      },
      permissions: () => {
        const s = get();
        if (s.isSuperuser()) return ROLE_PERMISSIONS['SUPERUSER'];
        return ROLE_PERMISSIONS[s.activeRole] || ROLE_PERMISSIONS['INTELLIGENCE_ANALYST'];
      },
      allowedModules: () => {
        const s = get();
        if (s.isSuperuser()) return ALL_MODULES;
        return s.rolePermissionsMatrix[s.activeRole] || [];
      },
      canAccessModule: (moduleId) => {
        const s = get();
        if (s.isSuperuser()) return true;
        const allowed = s.rolePermissionsMatrix[s.activeRole] || [];
        return allowed.includes(moduleId);
      },

      // ─── Navigation actions ───────────────────────────────────
      setActiveTab: (tab) => set({ activeTab: tab }),
      setActiveRole: (role) => set({ activeRole: role }),
      setSidebarCollapsed: (collapsed) => set({ isSidebarCollapsed: collapsed }),
      toggleSidebar: () => set((s) => ({ isSidebarCollapsed: !s.isSidebarCollapsed })),
      setShowAdminLoginModal: (v) => set({ showAdminLoginModal: v }),
      setAppConfig: (c) => set((s) => ({ appConfig: { ...s.appConfig, ...c } })),

      // ─── RBAC Matrix mutations ────────────────────────────────
      setRolePermissionsMatrix: (matrix) =>
        set((s) => ({ rolePermissionsMatrix: { ...s.rolePermissionsMatrix, ...matrix } })),
      setRegisteredOperators: (ops) => set({ registeredOperators: ops }),
      registerOperator: (op) =>
        set((s) => ({
          registeredOperators: [
            { ...op, role: op.role === 'SUPERUSER' || op.isSuperuser ? 'SUPERUSER' : op.role, isSuperuser: op.role === 'SUPERUSER' || op.isSuperuser },
            ...s.registeredOperators,
          ],
        })),
      registerSuperuser: (op) =>
        set((s) => ({
          registeredOperators: [{ ...op, role: 'SUPERUSER', isSuperuser: true }, ...s.registeredOperators],
        })),

      // ─── Auth lifecycle ───────────────────────────────────────
      login: (session) => {
        const adminSess = session.adminSession || {
          isAdmin: !!session.operator.isSuperuser || session.operator.role === 'SUPERUSER',
          operatorId: session.operator.callsign,
          token: session.token || null,
        };
        // Token is kept only in Zustand in-memory state (and sessionStorage via
        // persist middleware for session-restore on page reload).  It is NOT
        // written to window.* — that would expose it to XSS, browser extensions,
        // and DevTools manipulation.
        set({
          isAuthenticated: true,
          currentOperator: session.operator,
          activeRole: session.operator.role || 'INTELLIGENCE_ANALYST',
          adminSession: adminSess,
        });
      },
      logout: () => {
        set({
          isAuthenticated: false,
          currentOperator: null,
          adminSession: { isAdmin: false, operatorId: null, token: null },
          activeRole: 'INTELLIGENCE_ANALYST',
          activeTab: 'geo',
        });
      },
      elevateAdmin: (session) => {
        const prev = get();
        set({
          adminSession: session,
          activeRole: !prev.isSuperuser() && prev.activeRole !== 'SUPERUSER' ? 'AI_ADMINISTRATOR' : prev.activeRole,
        });
      },

      // ─── Operator sync from backend ────────────────────────────
      syncBackendOperators: (operators) => {
        if (operators && operators.length > 0) {
          set({ registeredOperators: operators });
        }
      },
      syncBackendRBAC: (matrix) => {
        if (matrix && Object.keys(matrix).length > 0) {
          set((s) => ({ rolePermissionsMatrix: { ...s.rolePermissionsMatrix, ...matrix } }));
        }
      },
    }),
    {
      name: SESSION_STORAGE_KEY,
      partialize: (state) => ({
        isAuthenticated: state.isAuthenticated,
        currentOperator: state.currentOperator,
        activeRole: state.activeRole,
        adminSession: state.adminSession,
        activeTab: state.activeTab,
        isSidebarCollapsed: state.isSidebarCollapsed,
        appConfig: state.appConfig,
      }),
    }
  )
);

export default useAuthStore;
