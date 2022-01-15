export const ROLE_PERMISSIONS = {
  SUPERUSER:                  { canDispose: true,  canViewEvidence: true,  canQuarantine: true,  canViewRaw: true,  canManageUsers: true,  canManageRoles: true,  canManageConfig: true,  label: 'Sovereign Superuser' },
  COMMANDER:                  { canDispose: true,  canViewEvidence: true,  canQuarantine: true,  canViewRaw: true,  canManageUsers: false, canManageRoles: false, canManageConfig: false, label: 'Theater Commander' },
  INTELLIGENCE_ANALYST:       { canDispose: true,  canViewEvidence: true,  canQuarantine: false, canViewRaw: false, canManageUsers: false, canManageRoles: false, canManageConfig: false, label: 'Intelligence Analyst' },
  FACIAL_RECOGNITION_REVIEWER:{ canDispose: true,  canViewEvidence: true,  canQuarantine: false, canViewRaw: false, canManageUsers: false, canManageRoles: false, canManageConfig: false, label: 'Biometric Reviewer' },
  AI_ADMINISTRATOR:           { canDispose: false, canViewEvidence: true,  canQuarantine: true,  canViewRaw: true,  canManageUsers: false, canManageRoles: false, canManageConfig: true,  label: 'AI Platform Admin' },
  SECURITY_AUDITOR:           { canDispose: false, canViewEvidence: true,  canQuarantine: false, canViewRaw: false, canManageUsers: false, canManageRoles: false, canManageConfig: false, label: 'Security Auditor' }
};

export const ALL_MODULES = [
  'geo', 'satellite', 'ai_face', 'biometrics', 'graph',
  'evidence', 'fleet', 'comms', 'verifier', 'local_match',
  'alerts', 'sigint', 'settings',
];

export const DEFAULT_ROLE_MATRIX = {
  SUPERUSER:                   ALL_MODULES,
  COMMANDER:                   ['geo', 'satellite', 'ai_face', 'biometrics', 'graph', 'evidence', 'fleet', 'comms', 'verifier', 'local_match', 'alerts', 'sigint', 'settings'],
  INTELLIGENCE_ANALYST:        ['geo', 'satellite', 'ai_face', 'biometrics', 'graph', 'evidence', 'comms', 'verifier', 'local_match', 'alerts', 'sigint'],
  FACIAL_RECOGNITION_REVIEWER: ['ai_face', 'biometrics', 'evidence', 'local_match'],
  AI_ADMINISTRATOR:            ['settings', 'satellite', 'ai_face', 'fleet', 'comms', 'evidence', 'verifier'],
  SECURITY_AUDITOR:            ['evidence', 'verifier', 'graph']
};

export const MODULE_META = {
  geo:         { label: 'Tactical Geospatial Map',          route: '/geo',         icon: 'MapPin',     badge: 'LIVE' },
  satellite:   { label: 'Satellite Fusion HQ',              route: '/satellite',   icon: 'Satellite',  badge: 'TIER 1-3' },
  ai_face:     { label: 'AI Facial Recognition Engine',     route: '/ai-face',     icon: 'ScanFace',   badge: '99.8% ML' },
  biometrics:  { label: 'Biometric Review Queue',           route: '/biometrics',  icon: 'UserCheck',  badge: 'CLASS-B' },
  sigint:      { label: 'SIGINT Call Tracing',              route: '/sigint',      icon: 'PhoneCall',  badge: 'LIVE' },
  alerts:      { label: 'Alert Triage Queue',               route: '/alerts',      icon: 'Bell' },
  graph:       { label: 'Knowledge Graph Nexus',            route: '/graph',       icon: 'Network' },
  evidence:    { label: 'Evidence Chain Inspector',         route: '/evidence',    icon: 'ShieldCheck' },
  fleet:       { label: 'Fleet Control Plane',              route: '/fleet',       icon: 'Server' },
  comms:       { label: 'Bandwidth Scheduler',              route: '/comms',       icon: 'Radio' },
  verifier:    { label: 'Offline Verifier',                 route: '/verifier',    icon: 'FileSearch' },
  local_match: { label: 'Local Face Matcher (WASM)',        route: '/local-match', icon: 'Cpu',        badge: 'WASM' },
  settings:    { label: 'Operational Settings & Hardware',  route: '/settings',    icon: 'Settings',   badge: 'RBAC' }
};

export const ROLE_OPTIONS = [
  { id: 'SUPERUSER',                   label: 'Sovereign Superuser (Full Clearance)' },
  { id: 'COMMANDER',                   label: 'Theater Commander' },
  { id: 'INTELLIGENCE_ANALYST',        label: 'Intelligence Analyst (Class B)' },
  { id: 'FACIAL_RECOGNITION_REVIEWER', label: 'Biometric Reviewer' },
  { id: 'SECURITY_AUDITOR',            label: 'Security & Provenance Auditor' },
  { id: 'AI_ADMINISTRATOR',            label: 'AI Platform Admin' },
];

export const SEVERITY_ORDER = { CRITICAL: 0, HIGH: 1, MEDIUM: 2, LOW: 3, INFO: 4 };
export const SEVERITY_COLORS = {
  CRITICAL: 'var(--color-accent-red, #ef4444)',
  HIGH:     'var(--color-accent-amber, #f59e0b)',
  MEDIUM:   'var(--color-accent-cyan, #06b6d4)',
  LOW:      'var(--color-accent-purple, #8b5cf6)',
  INFO:     'var(--text-muted)',
};
export const SEVERITY_BADGE_CLASS = {
  CRITICAL: 'badge-red',
  HIGH:     'badge-amber',
  MEDIUM:   'badge-cyan',
  LOW:      'badge-purple',
  INFO:     '',
};
