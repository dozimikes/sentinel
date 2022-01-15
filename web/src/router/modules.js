import React from 'react';

import GeospatialMap from '@/components/GeospatialMap';
import UnifiedTacticalMap from '@/components/UnifiedTacticalMap';
import FacialRecognitionEngine from '@/components/FacialRecognitionEngine';
import BiometricCandidateQueue from '@/components/BiometricCandidateQueue';
import KnowledgeGraphView from '@/components/KnowledgeGraphView';
import EvidenceChainInspector from '@/components/EvidenceChainInspector';
import FleetControlPlane from '@/components/FleetControlPlane';
import BandwidthMonitor from '@/components/BandwidthMonitor';
import LocalFaceMatcher from '@/components/LocalFaceMatcher';
import AlertTriageQueue from '@/components/AlertTriageQueue';
import CallTracingPanel from '@/components/CallTracingPanel';
import Settings from '@/components/Settings';
import OfflineVerifier from '@/components/OfflineVerifier';

const MODULE_COMPONENTS = {
  geo: UnifiedTacticalMap,
  satellite: UnifiedTacticalMap,
  ai_face: FacialRecognitionEngine,
  biometrics: BiometricCandidateQueue,
  graph: KnowledgeGraphView,
  evidence: EvidenceChainInspector,
  fleet: FleetControlPlane,
  comms: BandwidthMonitor,
  verifier: OfflineVerifier,
  local_match: LocalFaceMatcher,
  alerts: AlertTriageQueue,
  sigint: CallTracingPanel,
  settings: Settings,
};

export default MODULE_COMPONENTS;
