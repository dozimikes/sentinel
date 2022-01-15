import React, { Suspense, lazy, useEffect } from 'react';
import {
  HashRouter as Router,
  Routes,
  Route,
  Navigate,
  useLocation,
  useNavigate,
} from 'react-router-dom';
import { Toaster } from 'sonner';
import { toast } from 'sonner';

import { useAuthStore } from '@/store/authStore';
import useRealTimeAlerts from '@/hooks/useRealTimeAlerts';
import { MODULE_META, ALL_MODULES } from '@/utils/rbacConstants';

import LoginScreen from '@/components/LoginScreen';
import AccessDeniedScreen from '@/components/AccessDeniedScreen';
import { LoadingPanel } from '@/components/ui/Panel';

import Navbar from '@/components/Navbar';
import Sidebar from '@/components/Sidebar';
import TitleBar from '@/components/TitleBar';
import AdminLoginModal from '@/components/AdminLoginModal';

const UnifiedTacticalMap = lazy(() => import('@/components/UnifiedTacticalMap'));
const FacialRecognitionEngine = lazy(() => import('@/components/FacialRecognitionEngine'));
const BiometricCandidateQueue = lazy(() => import('@/components/BiometricCandidateQueue'));
const KnowledgeGraphView = lazy(() => import('@/components/KnowledgeGraphView'));
const EvidenceChainInspector = lazy(() => import('@/components/EvidenceChainInspector'));
const FleetControlPlane = lazy(() => import('@/components/FleetControlPlane'));
const BandwidthMonitor = lazy(() => import('@/components/BandwidthMonitor'));
const LocalFaceMatcher = lazy(() => import('@/components/LocalFaceMatcher'));
const AlertTriageQueue = lazy(() => import('@/components/AlertTriageQueue'));
const CallTracingPanel = lazy(() => import('@/components/CallTracingPanel'));
const Settings = lazy(() => import('@/components/Settings'));
const OfflineVerifier = lazy(() => import('@/components/OfflineVerifier'));

function ClearanceGuard({ moduleId, children }) {
  const location = useLocation();
  const navigate = useNavigate();
  const canAccess = useAuthStore((s) => s.canAccessModule(moduleId));
  const activeRole = useAuthStore((s) => s.activeRole);
  const setShowAdminLoginModal = useAuthStore((s) => s.setShowAdminLoginModal);
  const meta = MODULE_META[moduleId];

  if (!canAccess) {
    return (
      <AccessDeniedScreen
        moduleName={meta?.label || moduleId}
        activeRole={activeRole}
        onGoHome={() => navigate('/geo', { replace: true })}
        onSwitchRole={() => navigate('/settings', { replace: true })}
        onOpenAdminLogin={() => setShowAdminLoginModal(true)}
      />
    );
  }
  return <>{children}</>;
}

function ModuleWrap({ children }) {
  return (
    <Suspense fallback={<LoadingPanel title="Loading secure module…" lines={5} />}>
      {children}
    </Suspense>
  );
}

function withProps(Component, props) {
  return <Component {...props} />;
}

function InnerAppShell() {
  const isAuthenticated = useAuthStore((s) => s.isAuthenticated);
  const isSidebarCollapsed = useAuthStore((s) => s.isSidebarCollapsed);
  const activeTab = useAuthStore((s) => s.activeTab);
  const setActiveTab = useAuthStore((s) => s.setActiveTab);
  const setShowAdminLoginModal = useAuthStore((s) => s.setShowAdminLoginModal);
  const showAdminLoginModal = useAuthStore((s) => s.showAdminLoginModal);
  const location = useLocation();
  const navigate = useNavigate();

  useRealTimeAlerts({ enableSimulator: true, simulatorIntervalMs: 16000 });

  useEffect(() => {
    const pathModule = Object.entries(MODULE_META).find(
      ([, v]) => v.route === location.pathname
    );
    if (pathModule && pathModule[0] !== activeTab) {
      setActiveTab(pathModule[0]);
    } else if (location.pathname === '/' || !pathModule === undefined) {
      // no-op
    }
  }, [location.pathname]);

  if (!isAuthenticated) {
    const login = useAuthStore.getState().login;
    const registerSuperuser = useAuthStore.getState().registerSuperuser;
    const registeredOperators = useAuthStore.getState().registeredOperators;
    return (
      <LoginScreen
      onLoginSuccess={login}
      registeredOperators={registeredOperators}
      onRegisterSuperuser={registerSuperuser}
    />
    );
  }

  const mainPadding = activeTab === 'geo' ? '12px' : '20px';
  const panelWidth = isSidebarCollapsed ? '64px' : '240px';

  return (
    <div className="app-container" style={{ minHeight: '100vh' }}>
      <TitleBar />
      <Navbar onNav={navigate} />
      <div
        className="main-layout"
        style={{
          gridTemplateColumns: `${panelWidth} 1fr`,
          transition: 'grid-template-columns 0.3s cubic-bezier(0.4, 0, 0.2, 1)',
        }}
      >
        <Sidebar onNav={navigate} />
        <main
          id="main-content"
          role="main"
          tabIndex={-1}
          className="main-content scroll-thin"
          style={{
            padding: mainPadding,
            overflowY: 'auto',
            maxHeight: 'calc(100vh - 64px)',
            transition: 'all 0.3s ease',
          }}
        >
          <Routes>
            <Route path="/" element={<Navigate to="/geo" replace />} />
            <Route
              path="/geo"
              element={
                <ClearanceGuard moduleId="geo">
                  <ModuleWrap><UnifiedTacticalMap isSidebarCollapsed={isSidebarCollapsed} /></ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/satellite"
              element={
                <ClearanceGuard moduleId="satellite">
                  <ModuleWrap><UnifiedTacticalMap defaultTab="satellite" isSidebarCollapsed={isSidebarCollapsed} /></ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/ai-face"
              element={
                <ClearanceGuard moduleId="ai_face">
                  <ModuleWrap>
                    {withPropsRouted(FacialRecognitionEngine, 'ai_face')}
                  </ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/biometrics"
              element={
                <ClearanceGuard moduleId="biometrics">
                  <ModuleWrap>
                    {withPropsRouted(BiometricCandidateQueue, 'biometrics')}
                  </ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/graph"
              element={
                <ClearanceGuard moduleId="graph">
                  <ModuleWrap><KnowledgeGraphView /></ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/evidence"
              element={
                <ClearanceGuard moduleId="evidence">
                  <ModuleWrap>
                    {withPropsRouted(EvidenceChainInspector, 'evidence')}
                  </ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/fleet"
              element={
                <ClearanceGuard moduleId="fleet">
                  <ModuleWrap>
                    {withPropsRouted(FleetControlPlane, 'fleet')}
                  </ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/comms"
              element={
                <ClearanceGuard moduleId="comms">
                  <ModuleWrap><BandwidthMonitor /></ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/verifier"
              element={
                <ClearanceGuard moduleId="verifier">
                  <ModuleWrap><OfflineVerifier /></ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/local-match"
              element={
                <ClearanceGuard moduleId="local_match">
                  <ModuleWrap>
                    {withPropsRouted(LocalFaceMatcher, 'local_match')}
                  </ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/alerts"
              element={
                <ClearanceGuard moduleId="alerts">
                  <ModuleWrap>
                    {withPropsRouted(AlertTriageQueue, 'alerts')}
                  </ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/sigint"
              element={
                <ClearanceGuard moduleId="sigint">
                  <ModuleWrap>
                    {withPropsRouted(CallTracingPanel, 'sigint')}
                  </ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route
              path="/settings"
              element={
                <ClearanceGuard moduleId="settings">
                  <ModuleWrap>
                    {withPropsRouted(Settings, 'settings')}
                  </ModuleWrap>
                </ClearanceGuard>
              }
            />
            <Route path="*" element={<Navigate to="/geo" replace />} />
          </Routes>
        </main>
      </div>
      <AdminLoginModal
        isOpen={showAdminLoginModal}
        onClose={() => setShowAdminLoginModal(false)}
        onLoginSuccess={(sess) => {
          useAuthStore.getState().elevateAdmin(sess);
          toast.success('Admin elevation granted', {
            description: sess.operatorId,
            duration: 3000,
          });
        }}
        currentAdminSession={useAuthStore.getState().adminSession}
      />
    </div>
  );
}

function withPropsRouted(Component, moduleId) {
  return <WithModuleProps Component={Component} moduleId={moduleId} />;
}

function WithModuleProps({ Component, moduleId }) {
  const store = useAuthStore.getState();
  const activeRole = useAuthStore((s) => s.activeRole);
  const permissions = useAuthStore((s) => s.permissions());
  const adminSession = useAuthStore((s) => s.adminSession);
  const setActiveTab = useAuthStore((s) => s.setActiveTab);
  const navigate = useNavigate();

  const common = { permissions, activeRole, adminSession };
  switch (moduleId) {
    case 'ai_face':
      return <Component {...common} />;
    case 'biometrics':
      return (
        <Component
          {...common}
          onNavigateToLiveFeed={() => { setActiveTab('ai_face'); navigate('/ai-face'); }}
        />
      );
    case 'evidence':
      return <Component {...common} />;
    case 'fleet':
      return <Component {...common} />;
    case 'local_match':
      return <Component {...common} />;
    case 'alerts':
      return <Component {...common} />;
    case 'sigint':
      return <Component {...common} />;
    case 'settings':
      return (
      <SettingsComponentShell />
    );
    default:
      return <Component {...common} />;
  }
}

function SettingsComponentShell() {
  const activeRole = useAuthStore((s) => s.activeRole);
  const setActiveRole = useAuthStore((s) => s.setActiveRole);
  const permissions = useAuthStore((s) => s.permissions());
  const currentOperator = useAuthStore((s) => s.currentOperator);
  const rolePermissionsMatrix = useAuthStore((s) => s.rolePermissionsMatrix);
  const setRolePermissionsMatrix = useAuthStore((s) => s.setRolePermissionsMatrix);
  const registeredOperators = useAuthStore((s) => s.registeredOperators);
  const setRegisteredOperators = useAuthStore((s) => s.setRegisteredOperators);
  const appConfig = useAuthStore((s) => s.appConfig);
  const setAppConfig = useAuthStore((s) => s.setAppConfig);
  const adminSession = useAuthStore((s) => s.adminSession);
  const setShowAdminLoginModal = useAuthStore((s) => s.setShowAdminLoginModal);
  const logout = useAuthStore((s) => s.logout);

  return (
    <Settings
      activeRole={activeRole}
      setActiveRole={setActiveRole}
      permissions={permissions}
      currentOperator={currentOperator}
      rolePermissionsMatrix={rolePermissionsMatrix}
      setRolePermissionsMatrix={setRolePermissionsMatrix}
      registeredOperators={registeredOperators}
      setRegisteredOperators={setRegisteredOperators}
      appConfig={appConfig}
      setAppConfig={setAppConfig}
      adminSession={adminSession}
      onOpenAdminLogin={() => setShowAdminLoginModal(true)}
      onAdminLogout={logout}
    />
  );
}

export default function AppRouter() {
  return (
    <Router>
      <a href="#main-content" className="skip-link">
        Skip to main content
      </a>
      <InnerAppShell />
      <Toaster
        position="bottom-right"
        theme="dark"
        richColors
        closeButton
        toastOptions={{
          style: {
            background: 'rgba(15,23,42,0.95)',
            border: '1px solid rgba(255,255,255,0.08)',
            color: '#f8fafc',
            fontSize: '0.82rem',
          },
          classNames: {
            toast: 'font-sans',
          },
        }}
      />
    </Router>
  );
}
