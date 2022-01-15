import React, { useEffect } from 'react';
import { toast } from 'sonner';
import Navbar from './components/Navbar';
import Sidebar from './components/Sidebar';
import LoginScreen from './components/LoginScreen';
import AdminLoginModal from './components/AdminLoginModal';
import TitleBar from './components/TitleBar';
import AccessDeniedScreen from './components/AccessDeniedScreen';
import MODULE_COMPONENTS from './router/modules';
import { useAuthStore } from './store/authStore';
import { MODULE_META } from './utils/rbacConstants';
import { api } from './utils/httpClient';

const moduleNames = {
  geo: 'Tactical Geospatial Map',
  satellite: 'Satellite Fusion HQ',
  ai_face: 'AI Facial Recognition Engine',
  biometrics: 'Biometric Review Queue',
  graph: 'Knowledge Graph Nexus',
  evidence: 'Evidence Chain Inspector',
  fleet: 'Fleet Control Plane',
  comms: 'Bandwidth Scheduler',
  verifier: 'Offline Verifier',
  local_match: 'Local Face Matcher (WebAssembly)',
  alerts: 'Alert Triage Queue',
  sigint: 'SIGINT Call Tracing',
  settings: 'Operational Settings & Hardware',
};

export default function App() {
  const isAuthenticated = useAuthStore((s) => s.isAuthenticated);
  const activeTab = useAuthStore((s) => s.activeTab);
  const isSidebarCollapsed = useAuthStore((s) => s.isSidebarCollapsed);
  const isSuperuser = useAuthStore((s) => s.isSuperuser());
  const permissions = useAuthStore((s) => s.permissions());
  const allowedModules = useAuthStore((s) => s.allowedModules());
  const canAccessModule = useAuthStore((s) => s.canAccessModule);
  const adminSession = useAuthStore((s) => s.adminSession);
  const currentOperator = useAuthStore((s) => s.currentOperator);
  const rolePermissionsMatrix = useAuthStore((s) => s.rolePermissionsMatrix);
  const registeredOperators = useAuthStore((s) => s.registeredOperators);
  const appConfig = useAuthStore((s) => s.appConfig);
  const showAdminLoginModal = useAuthStore((s) => s.showAdminLoginModal);

  const setActiveTab = useAuthStore((s) => s.setActiveTab);
  const setActiveRole = useAuthStore((s) => s.setActiveRole);
  const setSidebarCollapsed = useAuthStore((s) => s.setSidebarCollapsed);
  const setShowAdminLoginModal = useAuthStore((s) => s.setShowAdminLoginModal);
  const setRolePermissionsMatrix = useAuthStore((s) => s.setRolePermissionsMatrix);
  const setRegisteredOperators = useAuthStore((s) => s.setRegisteredOperators);
  const setAppConfig = useAuthStore((s) => s.setAppConfig);
  const syncBackendOperators = useAuthStore((s) => s.syncBackendOperators);
  const syncBackendRBAC = useAuthStore((s) => s.syncBackendRBAC);
  const login = useAuthStore((s) => s.login);
  const logout = useAuthStore((s) => s.logout);
  const elevateAdmin = useAuthStore((s) => s.elevateAdmin);
  const registerSuperuser = useAuthStore((s) => s.registerSuperuser);

  const isCurrentModuleAllowed = canAccessModule(activeTab);

  useEffect(() => {
    if (!adminSession?.token) return;
    let cancelled = false;
    (async () => {
      try {
        const [opsData, rbacData] = await Promise.all([
          api.get('/api/v1/operators').catch(() => null),
          api.get('/api/v1/rbac').catch(() => null),
        ]);
        if (cancelled) return;
        if (opsData?.operators) syncBackendOperators(opsData.operators);
        if (rbacData?.matrix) syncBackendRBAC(rbacData.matrix);
      } catch {
        /* resilient fallback to pre-seeded defaults */
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [adminSession?.token]);

  const handleAdminElevationSuccess = (session) => {
    elevateAdmin(session);
    toast.success('Admin elevation granted', {
      description: session.operatorId,
      duration: 3000,
    });
  };

  if (!isAuthenticated) {
    return (
      <LoginScreen
        onLoginSuccess={login}
        registeredOperators={registeredOperators}
        onRegisterSuperuser={registerSuperuser}
      />
    );
  }

  const panelWidth = isSidebarCollapsed ? '64px' : '240px';
  const mainPadding = activeTab === 'geo' && isCurrentModuleAllowed ? '12px' : '20px';

  const renderModule = () => {
    const Component = MODULE_COMPONENTS[activeTab];
    if (!Component) return null;
    const common = { permissions, adminSession };
    const extra = {};
    switch (activeTab) {
      case 'geo':
        extra.isSidebarCollapsed = isSidebarCollapsed;
        break;
      case 'satellite':
        extra.defaultTab = 'satellite';
        extra.isSidebarCollapsed = isSidebarCollapsed;
        break;
      case 'ai_face':
        break;
      case 'biometrics':
        extra.activeRole = currentOperator?.role;
        extra.onNavigateToLiveFeed = () => setActiveTab('ai_face');
        break;
      case 'evidence':
        break;
      case 'fleet':
        break;
      case 'local_match':
        break;
      case 'alerts':
        extra.activeRole = currentOperator?.role;
        break;
      case 'sigint':
        break;
      case 'settings':
        extra.activeRole = currentOperator?.role;
        extra.setActiveRole = setActiveRole;
        extra.currentOperator = currentOperator;
        extra.rolePermissionsMatrix = rolePermissionsMatrix;
        extra.setRolePermissionsMatrix = setRolePermissionsMatrix;
        extra.registeredOperators = registeredOperators;
        extra.setRegisteredOperators = setRegisteredOperators;
        extra.appConfig = appConfig;
        extra.setAppConfig = setAppConfig;
        extra.onOpenAdminLogin = () => setShowAdminLoginModal(true);
        extra.onAdminLogout = logout;
        break;
      default:
        break;
    }
    return <Component {...common} {...extra} />;
  };

  return (
    <div className="app-container">
      <TitleBar />
      <Navbar />
      <div
        className="main-layout"
        style={{
          gridTemplateColumns: `${panelWidth} 1fr`,
          transition: 'grid-template-columns 0.3s cubic-bezier(0.4, 0, 0.2, 1)',
        }}
      >
        <Sidebar />
        <main
          className="main-content scroll-thin"
          style={{
            padding: mainPadding,
            overflowY: 'auto',
            maxHeight: 'calc(100vh - 64px)',
            transition: 'all 0.3s ease',
          }}
        >
          {!isCurrentModuleAllowed ? (
            <AccessDeniedScreen
              moduleName={moduleNames[activeTab] || activeTab}
              activeRole={currentOperator?.role}
              onGoHome={() => setActiveTab('geo')}
              onSwitchRole={() => setActiveTab('settings')}
              onOpenAdminLogin={() => setShowAdminLoginModal(true)}
            />
          ) : (
            renderModule()
          )}
        </main>
      </div>

      <AdminLoginModal
        isOpen={showAdminLoginModal}
        onClose={() => setShowAdminLoginModal(false)}
        onLoginSuccess={handleAdminElevationSuccess}
        currentAdminSession={adminSession}
      />
    </div>
  );
}
