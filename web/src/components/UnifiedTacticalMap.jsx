import React, { useState, useEffect, useRef, useCallback, useMemo } from 'react';
import {
  MapContainer,
  TileLayer,
  Marker,
  Popup,
  Circle,
  Polyline,
  useMap,
  useMapEvents,
  ZoomControl,
} from 'react-leaflet';
import L from 'leaflet';
import 'leaflet/dist/leaflet.css';
import {
  AlertTriangle,
  Target,
  Satellite,
  Radio,
  Eye,
  Crosshair,
  Activity,
  Shield,
  MapPin,
  Zap,
  Navigation,
  Maximize2,
  Minimize2,
  PhoneCall,
  Video,
  Layers,
  Search,
  Camera,
  Compass,
  Radar,
  Grid,
  Tv,
  Battery,
  Volume2,
  VolumeX,
  Play,
  Pause,
  Headphones,
  Mic,
  MicOff,
  Upload,
  Link,
  ChevronRight,
  ChevronLeft,
  X,
  Plane,
  Smartphone,
  Phone,
  Globe,
  Map as MapIcon,
  AlertOctagon,
  ShieldAlert,
  CheckCircle,
  Lock,
} from 'lucide-react';
import AnimatedVideoFeed from './AnimatedVideoFeed';
import { BreachBanner } from './BreachBanner';
import { Button, Badge, Panel, PanelHeader, PanelBody } from './ui/Panel';
import { connectTelemetryStream, triggerSatelliteAnomaly } from '../utils/authStream';
import { toast } from 'sonner';

delete L.Icon.Default.prototype._getIconUrl;
L.Icon.Default.mergeOptions({
  iconRetinaUrl: 'https://unpkg.com/leaflet@1.9.4/dist/images/marker-icon-2x.png',
  iconUrl: 'https://unpkg.com/leaflet@1.9.4/dist/images/marker-icon.png',
  shadowUrl: 'https://unpkg.com/leaflet@1.9.4/dist/images/marker-shadow.png',
});

const TILE_PROVIDERS = {
  googleHybrid: {
    name: 'Google 4K Satellite (Sharp Aerial + Roads)',
    url: 'https://mt1.google.com/vt/lyrs=y&x={x}&y={y}&z={z}',
    attribution: '&copy; Google Maps Satellite Imagery & Street Data',
    maxZoom: 21,
    maxNativeZoom: 20,
  },
  esriClarity: {
    name: 'Esri Clarity Aerial (Sub-Meter Photorealistic)',
    url: 'https://clarity.maptiles.arcgis.com/arcgis/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}',
    attribution: '&copy; Esri Clarity Sub-Meter Imagery',
    maxZoom: 20,
    maxNativeZoom: 19,
  },
  daylightRoads: {
    name: 'Daylight Tactical (Streets & Infrastructure)',
    url: 'https://mt1.google.com/vt/lyrs=m&x={x}&y={y}&z={z}',
    attribution: '&copy; Google Maps Tactical Daylight Roads',
    maxZoom: 21,
    maxNativeZoom: 20,
  },
  osmDetail: {
    name: 'OpenStreetMap HD',
    url: 'https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png',
    attribution: '&copy; OpenStreetMap contributors',
    maxZoom: 20,
    maxNativeZoom: 19,
  },
};

const makeTargetIcon = (label, color, shape = 'circle', size = 32, isCalling = false, heading = 0) =>
  L.divIcon({
    className: 'target-marker',
    iconSize: [size, size],
    iconAnchor: [size / 2, size / 2],
    html: `
      <div style="position:relative;width:${size}px;height:${size}px;display:flex;align-items:center;justify-content:center;">
        ${isCalling
          ? `<div style="position:absolute;width:${size + 20}px;height:${size + 20}px;border-radius:50%;border:2px solid #22c55e;animation:pulse-ring 1s ease-out infinite;"></div>`
          : ''}
        <div style="position:absolute;width:${size}px;height:${size}px;border-radius:${shape === 'circle' ? '50%' : '4px'};background:${color};border:2px solid #ffffff;box-shadow:0 4px 14px rgba(0,0,0,0.6),0 0 15px ${color};transform:rotate(${
      shape === 'triangle' ? heading : 0
    }deg);display:flex;align-items:center;justify-content:center;"></div>
        <div style="position:absolute;bottom:-20px;background:rgba(15,23,42,0.95);color:#ffffff;border:1.5px solid ${color};border-radius:4px;padding:1px 6px;font-family:monospace;font-size:10px;font-weight:800;white-space:nowrap;box-shadow:0 2px 6px rgba(0,0,0,0.5);">
          ${isCalling
            ? '<svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" style="display:inline-block;vertical-align:middle;margin-right:3px"><path d="M22 16.92v3a2 2 0 0 1-2.18 2 19.79 19.79 0 0 1-8.63-3.07 19.5 19.5 0 0 1-6-6 19.79 19.79 0 0 1-3.07-8.67A2 2 0 0 1 4.11 2h3a2 2 0 0 1 2 1.72 12.84 12.84 0 0 0 .7 2.81 2 2 0 0 1-.45 2.11L8.09 9.91a16 16 0 0 0 6 6l1.27-1.27a2 2 0 0 1 2.11-.45 12.84 12.84 0 0 0 2.81.7A2 2 0 0 1 22 16.92z"></path></svg>'
            : ''}${label}
        </div>
      </div>
    `,
  });

const makeCameraIcon = (label, type, color = '#0284c7') =>
  L.divIcon({
    className: 'camera-marker',
    iconSize: [28, 28],
    iconAnchor: [14, 14],
    html: `
      <div style="width:28px;height:28px;background:${color};border:2px solid #ffffff;border-radius:6px;display:flex;align-items:center;justify-content:center;box-shadow:0 3px 10px rgba(0,0,0,0.4);color:#fff;font-size:13px;">
        ${type === 'DRONE'
          ? '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2.5"><polygon points="12 2 19 21 12 17 5 21 12 2"></polygon></svg>'
          : type === 'CCTV'
          ? '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2.5"><path d="M23 7l-7 5 7 5V7z"></path><rect x="1" y="5" width="15" height="14" rx="2" ry="2"></rect></svg>'
          : '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2.5"><rect x="5" y="2" width="14" height="20" rx="2" ry="2"></rect><line x1="12" y1="18" x2="12.01" y2="18"></line></svg>'}
        <span style="position:absolute;top:-16px;background:#0f172a;color:#ffffff;border:1px solid ${color};border-radius:3px;padding:0 4px;font-size:8px;font-family:monospace;font-weight:800;white-space:nowrap;">${label}</span>
      </div>
    `,
  });

const INITIAL_CAMERAS = [
  {
    id: 'cam-drone-01',
    name: 'UAV-WINGLOONG-01 (Lake Chad Gimbal)',
    type: 'DRONE',
    protocol: 'RTSP / WebRTC 4K',
    lat: 13.228,
    lng: 13.718,
    altM: 420,
    heading: 195,
    fov: 48,
    zoom: '24x Optical',
    battery: 88,
    status: 'STREAMING',
    color: '#0284c7',
    resolution: '4K (3840x2160) 60fps',
    detectedObjects: ['1 Hilux Gun Truck (94%)', '2 Armed Persons (89%)'],
    isRealWebcam: false,
  },
  {
    id: 'cam-drone-02',
    name: 'UAV-BAYRAKTAR-03 (Sambisa Forward)',
    type: 'DRONE',
    protocol: 'MAVLink / FLIR Thermal',
    lat: 11.358,
    lng: 13.208,
    altM: 650,
    heading: 318,
    fov: 40,
    zoom: '32x Optical',
    battery: 74,
    status: 'STREAMING',
    color: '#0284c7',
    resolution: 'FLIR Thermal HD',
    detectedObjects: ['Convoy 3 Vehicles (91%)'],
    isRealWebcam: false,
  },
  {
    id: 'cam-cctv-01',
    name: 'CCTV-PTZ-BAGA-CHECKPOINT',
    type: 'CCTV',
    protocol: 'ONVIF / RTSP 1080p',
    lat: 13.092,
    lng: 13.818,
    altM: 18,
    heading: 45,
    fov: 90,
    zoom: '10x Optical PTZ',
    battery: 100,
    status: 'STREAMING',
    color: '#7c3aed',
    resolution: '1080p HD 30fps',
    detectedObjects: ['License Plate: NGN-492-ABJ'],
    isRealWebcam: false,
  },
  {
    id: 'cam-cctv-02',
    name: 'CCTV-BONNY-TERMINAL-NORTH',
    type: 'CCTV',
    protocol: 'ONVIF / RTSP 4K',
    lat: 4.462,
    lng: 7.172,
    altM: 25,
    heading: 180,
    fov: 110,
    zoom: 'Fixed Wide',
    battery: 100,
    status: 'STREAMING',
    color: '#7c3aed',
    resolution: '4K UltraHD 30fps',
    detectedObjects: ['Barge Delta-09 Moving Out (78%)'],
    isRealWebcam: false,
  },
  {
    id: 'cam-mobile-01',
    name: 'MOBILE-CAM-PATROL-OFFICER-07',
    type: 'MOBILE',
    protocol: 'Encrypted WebRTC Tap',
    lat: 13.219,
    lng: 13.709,
    altM: 2,
    heading: 190,
    fov: 75,
    zoom: '1x Camera',
    battery: 92,
    status: 'STREAMING',
    color: '#059669',
    resolution: '1080p 60fps',
    detectedObjects: ['Foot Patrol Moving North'],
    isRealWebcam: false,
  },
  {
    id: 'cam-mobile-02',
    name: 'TACTICAL-LIVE-DEVICE-CAMERA',
    type: 'MOBILE',
    protocol: 'Live Hardware WebRTC Stream',
    lat: 9.076,
    lng: 7.398,
    altM: 3,
    heading: 0,
    fov: 85,
    zoom: 'Native Optical',
    battery: 100,
    status: 'READY_TO_CONNECT',
    color: '#10b981',
    resolution: 'Live Hardware Video',
    detectedObjects: ['Operator Station Live Feed'],
    isRealWebcam: true,
  },
];

const CELL_TOWERS = [
  { id: 'bts-baga-01', name: 'BTS-BAGA-NORTH', carrier: 'MTN 4G', lat: 13.09, lng: 13.815, rangeM: 18000, freq: '1800 MHz' },
  { id: 'bts-sambisa-02', name: 'BTS-SAMBISA-EAST', carrier: 'Airtel 3G', lat: 11.28, lng: 13.25, rangeM: 22000, freq: '900 MHz' },
  { id: 'bts-gwoza-01', name: 'BTS-GWOZA-TOWER', carrier: 'Glo Mobile', lat: 11.085, lng: 13.69, rangeM: 15000, freq: '900 MHz' },
  { id: 'bts-kukaw-03', name: 'BTS-KUKAWA-CENTRAL', carrier: 'MTN 4G', lat: 12.92, lng: 13.56, rangeM: 20000, freq: '1800 MHz' },
  { id: 'bts-delta-04', name: 'BTS-BONNY-OFFSHORE', carrier: 'Airtel 4G', lat: 4.46, lng: 7.17, rangeM: 25000, freq: '2100 MHz' },
  { id: 'bts-katsina-01', name: 'BTS-KANKARA-RELAY', carrier: 'MTN 3G', lat: 12.82, lng: 7.46, rangeM: 19000, freq: '900 MHz' },
  { id: 'bts-abuja-09', name: 'BTS-FCT-COMMAND', carrier: '9mobile 4G', lat: 9.078, lng: 7.405, rangeM: 12000, freq: '2600 MHz' },
];

const ZONES = [
  { id: 'lake-chad', name: 'Lake Chad Basin Sector', lat: 13.15, lng: 13.75, risk: 'CRITICAL', radius: 75000 },
  { id: 'sambisa', name: 'Sambisa Operational Area', lat: 11.25, lng: 13.2, risk: 'CRITICAL', radius: 55000 },
  { id: 'borno-ne', name: 'Borno North-East Corridor', lat: 12.65, lng: 14.15, risk: 'CRITICAL', radius: 65000 },
  { id: 'niger-delta', name: 'Niger Delta Maritime Grid', lat: 5.15, lng: 6.1, risk: 'HIGH', radius: 85000 },
  { id: 'kankara', name: 'North-West Tactical Sector', lat: 12.8, lng: 7.45, risk: 'HIGH', radius: 50000 },
  { id: 'abuja', name: 'Abuja Federal Capital Territory', lat: 9.076, lng: 7.398, risk: 'MEDIUM', radius: 35000 },
  { id: 'lagos', name: 'Lagos Coastal & Maritime', lat: 6.524, lng: 3.379, risk: 'MEDIUM', radius: 40000 },
];

const ZONE_COLORS = { CRITICAL: '#e11d48', HIGH: '#d97706', MEDIUM: '#0284c7', LOW: '#059669' };

const INITIAL_TARGETS = [
  {
    id: 'tgt-001',
    label: 'POI-ALPHA-7',
    type: 'PERSON',
    lat: 13.2215,
    lng: 13.7112,
    risk: 'CRITICAL',
    confidence: 0.96,
    status: 'ACTIVE_CALL',
    zone: 'Lake Chad Basin Sector',
    speed: 0.00042,
    heading: 195,
    phone: '+234-803-914-8821',
    imei: '864920049281920',
    imsi: '621200948192031',
    towerId: 'bts-baga-01',
    callPartner: '+234-814-772-0091 (CONVOY-BRAVO-3)',
    callDuration: 42,
    transcript:
      'The northern crossing near Baga is open before dawn. Move the three Hilux units through the dry creek bed now.',
    telemetry: 'Speed: 4.8 km/h · Altitude: 284m · Signal: -78 dBm (MTN 4G)',
    nearestCamera: 'cam-drone-01',
  },
  {
    id: 'tgt-002',
    label: 'CONVOY-BRAVO-3',
    type: 'VEHICLE',
    lat: 11.351,
    lng: 13.2015,
    risk: 'CRITICAL',
    confidence: 0.93,
    status: 'ACTIVE_CALL',
    zone: 'Sambisa Operational Area',
    speed: 0.00088,
    heading: 320,
    phone: '+234-814-772-0091',
    imei: '358921098234190',
    imsi: '621300892019482',
    towerId: 'bts-sambisa-02',
    callPartner: '+234-803-914-8821 (POI-ALPHA-7)',
    callDuration: 42,
    transcript:
      'Received. Fuel reserves loaded. We depart checkpoint 4 as soon as the satellite pass clears the sector.',
    telemetry: 'Speed: 36.4 km/h · Heading: 320° NW · Signal: -84 dBm (Airtel)',
    nearestCamera: 'cam-drone-02',
  },
  {
    id: 'tgt-003',
    label: 'POI-CHARLIE-9',
    type: 'PERSON',
    lat: 12.651,
    lng: 14.152,
    risk: 'CRITICAL',
    confidence: 0.89,
    status: 'TRACKED',
    zone: 'Borno North-East Corridor',
    speed: 0.0003,
    heading: 240,
    phone: '+234-706-551-9284',
    imei: '869201948201923',
    imsi: '621200194820194',
    towerId: 'bts-kukaw-03',
    callPartner: null,
    callDuration: 0,
    transcript: 'Cargo arrived at sector B border point. Awaiting clearance.',
    telemetry: 'Speed: 3.2 km/h · Signal: -71 dBm (MTN 4G)',
    nearestCamera: 'cam-cctv-01',
  },
];

const INITIAL_TACTICAL_ASSETS = [
  { id: 'DRONE-SURVEILLANCE-01', type: 'DRONE', latitude: 9.0765, longitude: 7.3986, stream_url: 'ws://localhost:8080/ws?stream=CAM-001', is_active: true },
  { id: 'CCTV-ABUJA-102', type: 'CCTV', latitude: 9.082, longitude: 7.41, stream_url: 'rtsp://cctv102.local/h264', is_active: true },
  { id: 'DRONE-LAGOS-02', type: 'DRONE', latitude: 6.5244, longitude: 3.3792, stream_url: 'ws://localhost:8080/ws?stream=CAM-002', is_active: true },
  { id: 'CCTV-MAIDUGURI-201', type: 'CCTV', latitude: 11.8333, longitude: 13.15, stream_url: 'rtsp://cctv201.local/h264', is_active: true },
];

function MapController({ onZoomChange, focusTarget, followTarget, sidePanelOpen }) {
  const map = useMap();

  useMapEvents({
    zoomend: () => onZoomChange(map.getZoom()),
  });

  useEffect(() => {
    const t = setTimeout(() => map.invalidateSize(), 120);
    return () => clearTimeout(t);
  }, [sidePanelOpen, map]);

  useEffect(() => {
    if (focusTarget) {
      map.flyTo([focusTarget.lat, focusTarget.lng], 16, { duration: 1.6, easeLinearity: 0.25 });
    }
  }, [focusTarget, map]);

  useEffect(() => {
    if (followTarget) {
      map.panTo([followTarget.lat, followTarget.lng], { animate: true, duration: 0.8 });
    }
  }, [followTarget?.lat, followTarget?.lng, map]);

  return null;
}

const createGeoJSONCircle = (center, radiusInKm, points = 64) => {
  const [lng, lat] = center;
  const distanceX = radiusInKm / (111.32 * Math.cos((lat * Math.PI) / 180));
  const distanceY = radiusInKm / 110.57;
  const ret = [];
  for (let i = 0; i < points; i++) {
    const theta = (i / points) * (2 * Math.PI);
    const x = distanceX * Math.cos(theta);
    const y = distanceY * Math.sin(theta);
    ret.push([lng + x, lat + y]);
  }
  ret.push(ret[0]);
  return { type: 'Feature', geometry: { type: 'Polygon', coordinates: [ret] } };
};

export default function UnifiedTacticalMap({ defaultTab = 'geo', isSidebarCollapsed = false }) {
  const [activeTab, setActiveTab] = useState(defaultTab);
  const tabButtonsRef = useRef([]);

  const [targets, setTargets] = useState(INITIAL_TARGETS);
  const [cameras, setCameras] = useState(INITIAL_CAMERAS);
  const [trails, setTrails] = useState(() =>
    Object.fromEntries(INITIAL_TARGETS.map((t) => [t.id, [[t.lat, t.lng]]]))
  );
  const [selectedTarget, setSelectedTarget] = useState(INITIAL_TARGETS[0]);
  const [selectedCamera, setSelectedCamera] = useState(INITIAL_CAMERAS[0]);
  const [focusTarget, setFocusTarget] = useState(null);
  const [followTarget, setFollowTarget] = useState(null);
  const [currentZoom, setCurrentZoom] = useState(6);
  const [selectedLayer, setSelectedLayer] = useState('googleHybrid');
  const [showCallTraces, setShowCallTraces] = useState(true);
  const [showTowers, setShowTowers] = useState(true);
  const [showVideoMatrix, setShowVideoMatrix] = useState(false);
  const [cameraMode, setCameraMode] = useState('OPTICAL');
  const [activeCallWiretap, setActiveCallWiretap] = useState(INITIAL_TARGETS[0]);
  const [activityFeed, setActivityFeed] = useState([]);
  const [searchQuery, setSearchQuery] = useState('');
  const [sidePanelOpen, setSidePanelOpen] = useState(true);
  const [tick, setTick] = useState(0);
  const [pipSize, setPipSize] = useState('compact');
  const [isPipVisible, setIsPipVisible] = useState(true);

  const [isWebcamActive, setIsWebcamActive] = useState(false);
  const [webcamStream, setWebcamStream] = useState(null);
  const [isMicActive, setIsMicActive] = useState(false);
  const [audioLevel, setAudioLevel] = useState(0);

  const [liveIntercepts, setLiveIntercepts] = useState({});
  const sigintEsRef = useRef(null);

  const mapContainerRef = useRef(null);
  const mapboxContainerRef = useRef(null);
  const mapboxRef = useRef(null);
  const markersRef = useRef({});
  const videoRef = useRef(null);
  const matrixVideoRef = useRef(null);
  const audioContextRef = useRef(null);
  const analyserRef = useRef(null);
  const actIdRef = useRef(0);

  const [connectionStatus, setConnectionStatus] = useState('CONNECTING');
  const [tacticalAssets, setTacticalAssets] = useState(INITIAL_TACTICAL_ASSETS);
  const [selectedAsset, setSelectedAsset] = useState(null);
  const [activeBreach, setActiveBreach] = useState(null);
  const [activeAlert, setActiveAlert] = useState(null);
  const [satelliteAnomalies, setSatelliteAnomalies] = useState([]);
  const [recentIncidents, setRecentIncidents] = useState([]);
  const [isSimulating, setIsSimulating] = useState(false);

  const handleTabKeydown = useCallback((e, idx) => {
    const tabs = tabButtonsRef.current.filter(Boolean);
    if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
      e.preventDefault();
      const dir = e.key === 'ArrowRight' ? 1 : -1;
      const nextIdx = (idx + dir + tabs.length) % tabs.length;
      tabs[nextIdx]?.focus();
      tabs[nextIdx]?.click();
    } else if (e.key === 'Home') {
      e.preventDefault();
      tabs[0]?.focus();
      tabs[0]?.click();
    } else if (e.key === 'End') {
      e.preventDefault();
      tabs[tabs.length - 1]?.focus();
      tabs[tabs.length - 1]?.click();
    }
  }, []);

  useEffect(() => {
    const init = async () => {
      if (activeTab !== 'satellite' || !mapboxContainerRef.current) return;
      let mapInstance = null;
      try {
        const mapboxglModule = await import('mapbox-gl');
        const mapboxgl = mapboxglModule.default || mapboxglModule;
        const mbToken = import.meta.env.VITE_MAPBOX_TOKEN || 'pk.demo';
        mapboxgl.accessToken = mbToken;
        mapInstance = new mapboxgl.Map({
          container: mapboxContainerRef.current,
          style: 'mapbox://styles/mapbox/satellite-streets-v12',
          center: [7.3986, 9.0765],
          zoom: 7,
          pitch: 35,
          bearing: 0,
        });
        mapInstance.addControl(new mapboxgl.NavigationControl(), 'top-right');
        mapboxRef.current = mapInstance;
        mapInstance.on('load', () => {
          tacticalAssets.forEach((asset) => {
            const { id, latitude, longitude, type } = asset;
            const markerColor = type === 'DRONE' ? '#00E5FF' : type === 'CCTV' ? '#FFEA00' : '#00E676';
            const el = document.createElement('div');
            el.style.cssText = `width:18px;height:18px;background-color:${markerColor};border-radius:50%;border:2px solid #FFF;box-shadow:0 0 14px ${markerColor};cursor:pointer;transition:all 0.3s ease;`;
            el.addEventListener('click', () => {
              setSelectedAsset(asset);
              mapInstance.flyTo({ center: [longitude, latitude], zoom: 14, speed: 1.2 });
            });
            const marker = new mapboxgl.Marker(el)
              .setLngLat([longitude, latitude])
              .addTo(mapInstance);
            markersRef.current[id] = marker;
          });
          satelliteAnomalies.forEach((a) => highlightAnomalyZoneOnMapbox(a));
        });
      } catch (err) {
        console.warn('[Mapbox] init fallback mode:', err?.message || err);
      }
    };
    init();
    return () => {
      if (mapboxRef.current) {
        try { mapboxRef.current.remove(); } catch (e) { /* ignore */ }
        mapboxRef.current = null;
      }
      markersRef.current = {};
    };
  }, [activeTab]);

  const highlightAnomalyZoneOnMapbox = useCallback((alert) => {
    const map = mapboxRef.current;
    if (!map) return;
    const sourceId = `alert-source-${alert.id}`;
    const layerId = `alert-layer-${alert.id}`;
    try {
      if (map.getLayer(layerId)) map.removeLayer(layerId);
      if (map.getSource(sourceId)) map.removeSource(sourceId);
      map.addSource(sourceId, {
        type: 'geojson',
        data: createGeoJSONCircle([alert.longitude, alert.latitude], alert.radius_km || 15),
      });
      map.addLayer({
        id: layerId, type: 'fill', source: sourceId, layout: {},
        paint: { 'fill-color': '#FF1744', 'fill-opacity': 0.3, 'fill-outline-color': '#FF1744' },
      });
      map.flyTo({ center: [alert.longitude, alert.latitude], zoom: 11, duration: 2500 });
    } catch (e) {
      console.warn('[Mapbox] zone highlight error:', e);
    }
  }, []);

  useEffect(() => {
    let streamHandler = null;
    connectTelemetryStream({
      onStatusChange: (status) => setConnectionStatus(status),
      onMessage: (data) => {
        if (data.type === 'ASSET_UPDATE') {
          setTacticalAssets(data.payload);
          data.payload.forEach((asset) => {
            if (markersRef.current[asset.id]) {
              markersRef.current[asset.id].setLngLat([asset.longitude, asset.latitude]);
            }
          });
        } else if (data.type === 'SATELLITE_ALERT') {
          const alert = { ...data.payload, id: data.payload.id || `sat-alert-${Date.now()}` };
          setActiveAlert(alert);
          setSatelliteAnomalies((prev) => [alert, ...prev.slice(0, 4)]);
          highlightAnomalyZoneOnMapbox(alert);
          const promise = toast.custom(
            (t) => (
              <div className="glass-panel padding-md border-l-4" style={{ borderLeftColor: '#ff1744' }}>
                <div className="row align-center gap-sm mb-xs">
                  <Satellite size={18} className="text-rose" />
                  <span className="font-700 text-sm text-white">TIER 1 SATELLITE ANOMALY</span>
                  <Badge variant="red">ACTIVE</Badge>
                </div>
                <div className="text-xs text-muted mb-sm">
                  {alert.latitude?.toFixed(4)}°N {alert.longitude?.toFixed(4)}°E · Radius {alert.radius_km || 15}km
                </div>
                <div className="row gap-xs">
                  <Button size="sm" variant="danger" onClick={() => { toast.dismiss(t); handleEscalateAlert(alert); }}>ESCALATE</Button>
                  <Button size="sm" variant="ghost" onClick={() => { toast.dismiss(t); handleAckAlert(alert); }}>ACK</Button>
                  <Button size="sm" variant="amber" onClick={() => { toast.dismiss(t); handleDismissAlert(alert); }}>DISMISS</Button>
                </div>
              </div>
            ),
            { duration: 15000, position: 'bottom-right' }
          );
        } else if (data.type === 'CRITICAL_BREACH') {
          setActiveBreach(data.payload);
          setRecentIncidents((prev) => [data.payload, ...prev.slice(0, 9)]);
        }
      },
      onError: () => setConnectionStatus('ERROR'),
    }).then((handler) => { streamHandler = handler; });
    return () => { if (streamHandler) streamHandler.close(); };
  }, [highlightAnomalyZoneOnMapbox]);

  const handleAckAlert = useCallback((alert) => {
    toast.success(`Alert ${alert.id || 'satellite'} acknowledged`, {
      action: { label: 'UNDO', onClick: () => toast('Alert restored', { description: 'Re-queued for triage' }) },
    });
  }, []);

  const handleDismissAlert = useCallback((alert) => {
    toast(`Alert ${alert.id || 'satellite'} dismissed`, {
      description: 'Removed from active queue',
      action: { label: 'UNDO', onClick: () => setSatelliteAnomalies((p) => [alert, ...p]) },
    });
    setSatelliteAnomalies((prev) => prev.filter((a) => a.id !== alert.id));
  }, []);

  const handleEscalateAlert = useCallback((alert) => {
    toast(`Alert ${alert.id || 'satellite'} ESCALATED to COMMS`, {
      description: 'Shift supervisor notified via SIP + Webhook',
      action: { label: 'UNDO', onClick: () => toast('Escalation revoked', { description: 'Removed from supervisor queue' }) },
    });
    setSidePanelOpen(true);
  }, []);

  const handleSimulateSatelliteTrigger = useCallback(async () => {
    setIsSimulating(true);
    const result = await triggerSatelliteAnomaly(9.0765, 7.3986, 12.5);
    const alert = result?.alert || {
      id: `sat-manual-${Date.now()}`,
      latitude: 9.0765,
      longitude: 7.3986,
      radius_km: 12.5,
      source_id: 'SAT-SKYSAT-MANUAL',
    };
    setActiveAlert(alert);
    setSatelliteAnomalies((prev) => [alert, ...prev.slice(0, 4)]);
    highlightAnomalyZoneOnMapbox(alert);
    setIsSimulating(false);
  }, [highlightAnomalyZoneOnMapbox]);

  const handleSimulateBreach = useCallback(() => {
    const mockBreach = {
      asset_id: 'DRONE-SURVEILLANCE-01',
      detected_entity: 'ARMED CONVOY / VEHICLE',
      confidence_score: 96.8,
      timestamp: new Date().toISOString(),
      latitude: 9.0765,
      longitude: 7.3986,
    };
    setActiveBreach(mockBreach);
    setRecentIncidents((prev) => [mockBreach, ...prev.slice(0, 9)]);
  }, []);

  useEffect(() => {
    const token = window.__sentinelToken;
    if (!token) return;
    const ctrl = new AbortController();
    sigintEsRef.current = ctrl;
    (async () => {
      try {
        const res = await fetch('http://127.0.0.1:8000/api/v1/sigint/stream', {
          headers: { Authorization: `Bearer ${token}` },
          signal: ctrl.signal,
        });
        if (!res.ok) return;
        const reader = res.body.getReader();
        const dec = new TextDecoder();
        let buf = '';
        while (true) {
          const { value, done } = await reader.read();
          if (done) break;
          buf += dec.decode(value, { stream: true });
          const lines = buf.split('\n');
          buf = lines.pop();
          for (const line of lines) {
            if (!line.startsWith('data: ')) continue;
            try {
              const { type, payload } = JSON.parse(line.slice(6));
              if (type === 'sigint_call_new' || type === 'sigint_call_update') {
                const { cdr, call_state } = payload;
                setLiveIntercepts((prev) => ({ ...prev, [cdr.label]: { cdr, state: call_state || 'ACTIVE_CALL' } }));
                setTargets((prev) =>
                  prev.map((t) =>
                    t.label === cdr.label
                      ? { ...t, status: call_state || 'ACTIVE_CALL', towerId: cdr.tower_id || t.towerId }
                      : t
                  )
                );
              } else if (type === 'sigint_call_ended') {
                const { cdr } = payload;
                setTargets((prev) => prev.map((t) => (t.label === cdr.label ? { ...t, status: 'TRACKED' } : t)));
                setTimeout(
                  () =>
                    setLiveIntercepts((prev) => {
                      const n = { ...prev };
                      delete n[cdr.label];
                      return n;
                    }),
                  4000
                );
              } else if (type === 'sigint_tower_handoff') {
                setTargets((prev) =>
                  prev.map((t) =>
                    t.label === payload.label
                      ? { ...t, towerId: payload.to_tower, lat: payload.new_lat ?? t.lat, lng: payload.new_lng ?? t.lng }
                      : t
                  )
                );
              }
            } catch { /* skip */ }
          }
        }
      } catch (e) {
        if (e.name !== 'AbortError') console.warn('[SIGINT SSE]', e.message);
      }
    })();
    return () => ctrl.abort();
  }, []);

  const startRealWebcam = useCallback(async () => {
    try {
      if (navigator.mediaDevices?.getUserMedia) {
        const stream = await navigator.mediaDevices.getUserMedia({
          video: { width: { ideal: 1920 }, height: { ideal: 1080 } },
          audio: true,
        });
        setWebcamStream(stream);
        setIsWebcamActive(true);
        if (videoRef.current) videoRef.current.srcObject = stream;
        const AudioContext = window.AudioContext || window.webkitAudioContext;
        if (AudioContext) {
          const ctx = new AudioContext();
          const source = ctx.createMediaStreamSource(stream);
          const analyser = ctx.createAnalyser();
          analyser.fftSize = 64;
          source.connect(analyser);
          audioContextRef.current = ctx;
          analyserRef.current = analyser;
          setIsMicActive(true);
        }
        setCameras((prev) => prev.map((c) => (c.isRealWebcam ? { ...c, status: 'HARDWARE_LIVE_60FPS' } : c)));
      }
    } catch (err) {
      console.warn('Real webcam access denied:', err);
      toast.warning('Camera access required', { description: 'Allow camera permissions to stream live hardware into SENTINEL.' });
    }
  }, []);

  const stopRealWebcam = useCallback(() => {
    if (webcamStream) {
      webcamStream.getTracks().forEach((track) => track.stop());
      setWebcamStream(null);
      setIsWebcamActive(false);
      setIsMicActive(false);
      if (audioContextRef.current) audioContextRef.current.close();
      setCameras((prev) => prev.map((c) => (c.isRealWebcam ? { ...c, status: 'READY_TO_CONNECT' } : c)));
    }
  }, [webcamStream]);

  useEffect(() => {
    if (isWebcamActive && videoRef.current && webcamStream) videoRef.current.srcObject = webcamStream;
    if (isWebcamActive && matrixVideoRef.current && webcamStream) matrixVideoRef.current.srcObject = webcamStream;
  }, [isWebcamActive, webcamStream, selectedCamera, showVideoMatrix]);

  useEffect(() => {
    let animId;
    const update = () => {
      if (analyserRef.current && isMicActive) {
        const dataArray = new Uint8Array(analyserRef.current.frequencyBinCount);
        analyserRef.current.getByteFrequencyData(dataArray);
        const avg = dataArray.reduce((a, b) => a + b, 0) / dataArray.length;
        setAudioLevel(avg);
      }
      animId = requestAnimationFrame(update);
    };
    if (isMicActive) animId = requestAnimationFrame(update);
    return () => cancelAnimationFrame(animId);
  }, [isMicActive]);

  useEffect(() => {
    const timer = setInterval(() => {
      setTargets((prev) =>
        prev.map((t) => {
          const rad = (t.heading * Math.PI) / 180;
          const jitter = (Math.random() - 0.5) * 0.00005;
          const newLat = t.lat + Math.cos(rad) * t.speed + jitter;
          const newLng = t.lng + Math.sin(rad) * t.speed + jitter;
          const newHeading = (t.heading + (Math.random() - 0.5) * 5) % 360;
          return {
            ...t,
            lat: newLat,
            lng: newLng,
            heading: newHeading >= 0 ? newHeading : newHeading + 360,
            callDuration: t.status === 'ACTIVE_CALL' ? t.callDuration + 1 : t.callDuration,
          };
        })
      );
      setCameras((prev) =>
        prev.map((cam) => {
          if (cam.type === 'DRONE') {
            const droneRad = (cam.heading * Math.PI) / 180;
            return {
              ...cam,
              lat: cam.lat + Math.cos(droneRad) * 0.00035,
              lng: cam.lng + Math.sin(droneRad) * 0.00035,
              heading: (cam.heading + 1) % 360,
              battery: Math.max(15, cam.battery - (Math.random() < 0.05 ? 1 : 0)),
            };
          }
          return cam;
        })
      );
      setTrails((prev) => {
        const next = { ...prev };
        setTargets((curr) => {
          curr.forEach((t) => {
            const list = [...(next[t.id] || []), [t.lat, t.lng]];
            next[t.id] = list.slice(-60);
          });
          return curr;
        });
        return next;
      });
      setTick((n) => n + 1);
    }, 1000);
    return () => clearInterval(timer);
  }, []);

  useEffect(() => {
    const eventTimer = setInterval(() => {
      const t = targets[Math.floor(Math.random() * targets.length)];
      if (!t) return;
      const tower = CELL_TOWERS.find((tow) => tow.id === t.towerId) || CELL_TOWERS[0];
      const cam = cameras[Math.floor(Math.random() * cameras.length)];
      const possibleEvents = [
        { type: 'DRONE', text: `${cam.name} telemetry verified: Lat ${cam.lat.toFixed(4)} Lng ${cam.lng.toFixed(4)}`, risk: t.risk },
        { type: 'CCTV', text: `CCTV AI Motion Bounding Box confirmed on ${t.label}`, risk: 'HIGH' },
        { type: 'CALL', text: `Live Call Audio Active on ${t.phone} via ${tower.name} (${tower.freq})`, risk: t.risk },
      ];
      const ev = possibleEvents[Math.floor(Math.random() * possibleEvents.length)];
      const newActivity = {
        id: `act-${++actIdRef.current}`,
        target: t, camera: cam, type: ev.type, text: ev.text,
        time: new Date().toISOString().substring(11, 19),
        risk: ev.risk,
      };
      setActivityFeed((prev) => [newActivity, ...prev.slice(0, 29)]);
    }, 3500);
    return () => clearInterval(eventTimer);
  }, [targets, cameras]);

  const handleSelectTarget = useCallback(
    (target) => {
      setSelectedTarget(target);
      setFocusTarget({ lat: target.lat, lng: target.lng });
      if (target.status === 'ACTIVE_CALL') setActiveCallWiretap(target);
      const matchingCam = cameras.find((c) => c.id === target.nearestCamera);
      if (matchingCam) setSelectedCamera(matchingCam);
      setTimeout(() => setFocusTarget(null), 100);
    },
    [cameras]
  );

  const handleSelectCamera = useCallback((cam, expandMode = null) => {
    setSelectedCamera(cam);
    setIsPipVisible(true);
    if (expandMode) setPipSize(expandMode);
    setFocusTarget({ lat: cam.lat, lng: cam.lng });
    setTimeout(() => setFocusTarget(null), 100);
  }, []);

  const handleCycleCamera = useCallback(
    (direction) => {
      const currentIndex = cameras.findIndex((c) => c.id === selectedCamera?.id);
      const nextIndex = (currentIndex + direction + cameras.length) % cameras.length;
      const nextCam = cameras[nextIndex];
      setSelectedCamera(nextCam);
      setIsPipVisible(true);
      setFocusTarget({ lat: nextCam.lat, lng: nextCam.lng });
      setTimeout(() => setFocusTarget(null), 100);
    },
    [cameras, selectedCamera]
  );

  const handleToggleFollow = useCallback((target) => {
    setFollowTarget((prev) => (prev?.id === target.id ? null : target));
  }, []);

  const followedTarget = followTarget ? targets.find((t) => t.id === followTarget.id) : null;
  const filteredTargets = useMemo(
    () =>
      targets.filter(
        (t) =>
          t.label.toLowerCase().includes(searchQuery.toLowerCase()) ||
          t.phone.includes(searchQuery) ||
          t.zone.toLowerCase().includes(searchQuery.toLowerCase()) ||
          t.risk.toLowerCase().includes(searchQuery.toLowerCase())
      ),
    [targets, searchQuery]
  );

  const pipStyle = useMemo(() => {
    const base = { position: 'absolute', background: '#020617', border: `2px solid ${selectedCamera.color}`, zIndex: 1000, overflow: 'hidden', display: 'flex', flexDirection: 'column', transition: 'all 0.25s cubic-bezier(0.16, 1, 0.3, 1)' };
    if (pipSize === 'compact') return { ...base, bottom: 16, left: 16, width: 360, height: 240, maxWidth: 'calc(100% - 32px)', maxHeight: 'calc(100% - 32px)', borderRadius: 8, boxShadow: '0 8px 30px rgba(0,0,0,0.8), 0 0 20px rgba(2,132,199,0.2)' };
    if (pipSize === 'expanded') return { ...base, bottom: 16, left: 16, width: 640, height: 420, maxWidth: 'calc(100% - 32px)', maxHeight: 'calc(100% - 32px)', borderRadius: 8, boxShadow: '0 8px 30px rgba(0,0,0,0.8), 0 0 20px rgba(2,132,199,0.2)' };
    return { ...base, top: 20, bottom: 20, left: 20, right: 20, borderRadius: 12, zIndex: 1500, boxShadow: '0 20px 60px rgba(0,0,0,0.95), 0 0 40px rgba(2,132,199,0.3)' };
  }, [pipSize, selectedCamera]);

  return (
    <div
      ref={mapContainerRef}
      className="width-100 relative overflow-hidden bg-slate-950"
      style={{ height: 'calc(100vh - 110px)', minHeight: 0 }}
    >
      <BreachBanner breachEvent={activeBreach} onAcknowledge={() => setActiveBreach(null)} />

      {/* Mode Tab List (WCAG) */}
      <div
        role="tablist"
        aria-label="Tactical map mode"
        className="row align-center gap-none padding-xs padding-left-md padding-right-md border-b border-slate-800"
        style={{ background: 'linear-gradient(135deg, #0a0f1e 0%, #0d1526 60%, #0a1220 100%)', borderBottom: '1px solid rgba(2,132,199,0.35)', zIndex: 10, position: 'relative' }}
      >
        <div className="row align-center gap-xs mr-sm">
          <div className="width-9 height-9 flex align-center justify-center rounded border border-cyan-600 border-opacity-50" style={{ background: 'linear-gradient(135deg, rgba(2,132,199,0.3), rgba(124,58,237,0.2))' }}>
            <Radar size={18} className="text-cyan" />
          </div>
          <div>
            <div className="font-800 text-sm text-slate-100 tracking-wide">SENTINEL Unified Tactical Command</div>
            <div className="row align-center gap-md mt-xs">
              <span className="text-2xs text-slate-500 font-mono">Zoom {currentZoom}×</span>
              <span className="text-2xs text-slate-500"><Plane size={10} className="inline mr-xs text-cyan" />{cameras.filter((c) => c.type === 'DRONE').length} UAV</span>
              <span className="text-2xs text-slate-500"><Camera size={10} className="inline mr-xs text-purple" />{cameras.filter((c) => c.type === 'CCTV').length} CCTV</span>
              <span className="text-2xs text-slate-500"><Target size={10} className="inline mr-xs text-rose" />{targets.filter((t) => t.status !== 'INACTIVE').length} Targets</span>
              <span className="text-2xs text-slate-500"><Satellite size={10} className="inline mr-xs text-amber" />{satelliteAnomalies.length} Anomalies</span>
            </div>
          </div>
        </div>

        {[
          { id: 'geo', label: 'Tactical Mesh', Icon: Radar, hint: 'Leaflet · Sensors · SIGINT' },
          { id: 'satellite', label: 'Satellite Fusion', Icon: Satellite, hint: 'Mapbox · SAR · Tier 1-3' },
        ].map((t, idx) => {
          const isActive = activeTab === t.id;
          return (
            <button
              key={t.id}
              ref={(el) => { tabButtonsRef.current[idx] = el; }}
              role="tab"
              aria-selected={isActive}
              aria-controls={`panel-${t.id}`}
              id={`tab-${t.id}`}
              tabIndex={isActive ? 0 : -1}
              onKeyDown={(e) => handleTabKeydown(e, idx)}
              onClick={() => setActiveTab(t.id)}
              className={
                'btn font-700 text-xs tracking-wide ' +
                (isActive
                  ? 'btn-primary'
                  : 'btn-ghost text-slate-400 hover:text-slate-100')
              }
              style={{ marginLeft: idx === 0 ? 'auto' : undefined }}
            >
              <t.Icon size={13} className="mr-xs" />
              {t.label}
              <span className="ml-xs text-2xs opacity-60 font-mono">{t.hint}</span>
            </button>
          );
        })}

        <div className="row align-center gap-xs ml-sm">
          {isMicActive && (
            <div className="row align-center gap-xs padding-xs rounded border border-green-500 border-opacity-35" style={{ background: 'rgba(0,0,0,0.4)' }}>
              <Mic size={12} className="text-green-400" />
              <div className="row align-end gap-none height-3">
                {[...Array(12)].map((_, i) => {
                  const level = (audioLevel / 255) * 12;
                  return (
                    <div
                      key={i}
                      className="width-2 rounded-sm ml-xs"
                      style={{
                        height: `${Math.max(2, i < level ? 3 + i : 2)}px`,
                        background: i < level ? (i > 9 ? '#ef4444' : i > 6 ? '#f59e0b' : '#22c55e') : 'rgba(100,116,139,0.3)',
                        transition: 'height 0.05s',
                      }}
                    />
                  );
                })}
              </div>
              <span className="text-2xs text-green-400 font-800">MIC LIVE</span>
            </div>
          )}

          <Button
            size="sm"
            variant={isWebcamActive ? 'danger' : 'success'}
            onClick={isWebcamActive ? stopRealWebcam : startRealWebcam}
            title="Turns on real PC Webcam & Microphone for live ingest"
          >
            {isWebcamActive ? <MicOff size={12} className="mr-xs" /> : <Camera size={12} className="mr-xs" />}
            {isWebcamActive ? 'Stop Device Cam/Mic' : 'Connect Real Device Cam / Mic'}
          </Button>

          <Button
            size="sm"
            variant={showVideoMatrix ? 'primary' : 'ghost'}
            onClick={() => setShowVideoMatrix((v) => !v)}
          >
            <Grid size={12} className="mr-xs" />
            Multi-Camera Mix
          </Button>

          <Badge variant={isWebcamActive ? 'green' : 'muted'} className="ml-xs">
            <span
              className="inline-block width-1 height-1 rounded-full mr-xs"
              style={{
                background: isWebcamActive ? '#22c55e' : '#475569',
                boxShadow: isWebcamActive ? '0 0 4px #22c55e' : 'none',
                animation: isWebcamActive ? 'pulse 1.5s ease-in-out infinite' : 'none',
                verticalAlign: 'middle',
              }}
            />
            {isWebcamActive ? 'HARDWARE LIVE CAM & MIC' : 'READY FOR HARDWARE INPUT'}
          </Badge>
        </div>
      </div>

      {/* Body: Map + Side panel */}
      <div
        className="grid width-100"
        style={{
          gridTemplateColumns: sidePanelOpen ? (isSidebarCollapsed ? '1fr 340px' : '1fr 370px') : '1fr 0px',
          minHeight: 0,
          position: 'relative',
          transition: 'grid-template-columns 0.3s ease',
          height: 'calc(100% - 100px)',
        }}
      >
        {/* Map Canvas Area */}
        <div id={`panel-geo`} role="tabpanel" aria-labelledby="tab-geo" className="relative width-100 height-100 overflow-hidden">
          {activeTab === 'geo' ? (
            <MapContainer
              center={[9.082, 8.675]}
              zoom={6}
              maxZoom={TILE_PROVIDERS[selectedLayer].maxZoom}
              style={{ width: '100%', height: '100%', background: '#020617' }}
              zoomControl={false}
              attributionControl={true}
            >
              <TileLayer
                key={selectedLayer}
                url={TILE_PROVIDERS[selectedLayer].url}
                attribution={TILE_PROVIDERS[selectedLayer].attribution}
                maxZoom={TILE_PROVIDERS[selectedLayer].maxZoom}
                maxNativeZoom={TILE_PROVIDERS[selectedLayer].maxNativeZoom}
              />
              <ZoomControl position="bottomright" />
              <MapController onZoomChange={setCurrentZoom} focusTarget={focusTarget} followTarget={followedTarget} sidePanelOpen={sidePanelOpen} />

              {ZONES.map((zone) => (
                <Circle
                  key={zone.id}
                  center={[zone.lat, zone.lng]}
                  radius={zone.radius}
                  pathOptions={{
                    color: ZONE_COLORS[zone.risk],
                    fillColor: ZONE_COLORS[zone.risk],
                    fillOpacity: 0.08,
                    weight: 2,
                    dashArray: zone.risk === 'CRITICAL' ? '6 4' : '4 4',
                  }}
                />
              ))}

              {satelliteAnomalies.map((a) => (
                <Circle
                  key={`sat-z-${a.id}`}
                  center={[a.latitude, a.longitude]}
                  radius={(a.radius_km || 15) * 1000}
                  pathOptions={{ color: '#ff1744', fillColor: '#ff1744', fillOpacity: 0.2, weight: 3, dashArray: '8 4' }}
                />
              ))}

              {showTowers &&
                CELL_TOWERS.map((tow) => (
                  <Marker
                    key={tow.id}
                    position={[tow.lat, tow.lng]}
                    icon={L.divIcon({
                      className: 'tower-marker',
                      iconSize: [26, 26],
                      iconAnchor: [13, 13],
                      html: `<div style="width:26px;height:26px;background:#0284c7;border:2px solid #ffffff;border-radius:50%;display:flex;align-items:center;justify-content:center;box-shadow:0 2px 8px rgba(0,0,0,0.4);color:#fff;"><svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2.5"><path d="M4.9 19.1C1 15.2 1 8.8 4.9 4.9"/><path d="M7.8 16.2c-2.3-2.3-2.3-6.1 0-8.5"/><circle cx="12" cy="12" r="2"/><path d="M16.2 7.8c2.3 2.3 2.3 6.1 0 8.5"/><path d="M19.1 4.9C23 8.8 23 15.1 19.1 19"/></svg></div>`,
                    })}
                  />
                ))}

              {showCallTraces &&
                targets.map((t) => {
                  const tower = CELL_TOWERS.find((tow) => tow.id === t.towerId);
                  if (!tower) return null;
                  const isActive = t.status === 'ACTIVE_CALL';
                  const isLiveIntercept = liveIntercepts[t.id];
                  const color = isLiveIntercept ? '#f87171' : isActive ? '#22c55e' : '#f59e0b33';
                  if (!isActive && !isLiveIntercept) return null;
                  return (
                    <React.Fragment key={`ct-${t.id}`}>
                      <Polyline
                        positions={[[t.lat, t.lng], [tower.lat, tower.lng]]}
                        pathOptions={{ color, weight: isLiveIntercept ? 3 : 2, opacity: 0.95, dashArray: isLiveIntercept ? null : '8 5' }}
                      />
                      {isLiveIntercept && (
                        <Polyline
                          positions={[[t.lat, t.lng], [tower.lat, tower.lng]]}
                          pathOptions={{ color: '#f59e0b', weight: 6, opacity: 0.15 + (tick % 6) * 0.04, dashArray: '2 10' }}
                        />
                      )}
                      <Circle
                        center={[tower.lat, tower.lng]}
                        radius={8000 + (tick % 8) * 1200}
                        pathOptions={{ color, fillColor: color, fillOpacity: 0.04 - (tick % 8) * 0.004, weight: 1, opacity: 0.3 }}
                      />
                    </React.Fragment>
                  );
                })}

              {cameras.map((cam) => (
                <Marker
                  key={cam.id}
                  position={[cam.lat, cam.lng]}
                  icon={makeCameraIcon(cam.name.split(' ')[0], cam.type, cam.isRealWebcam && isWebcamActive ? '#10b981' : cam.color)}
                  eventHandlers={{ click: () => handleSelectCamera(cam) }}
                >
                  <Popup>
                    <div className="padding-sm min-width-56">
                      <div className="row justify-between align-center mb-xs">
                        <strong style={{ color: cam.color }}>{cam.name}</strong>
                        <Badge variant={cam.color === '#7c3aed' ? 'purple' : cam.color === '#059669' || cam.color === '#10b981' ? 'green' : 'cyan'}>{cam.type}</Badge>
                      </div>
                      <div className="layout-stack-xs text-xs text-slate-600">
                        <div>Protocol: <strong>{cam.protocol}</strong></div>
                        <div>Resolution: <strong>{cam.resolution}</strong></div>
                        <div>Status: <strong className="text-green-600">{cam.status}</strong></div>
                      </div>
                      {cam.isRealWebcam && !isWebcamActive && (
                        <Button size="sm" variant="success" className="mt-xs width-100" onClick={startRealWebcam}>
                          <Video size={12} className="mr-xs" />
                          Connect Device Camera
                        </Button>
                      )}
                    </div>
                  </Popup>
                </Marker>
              ))}

              {targets.map((t) => {
                const isSelected = selectedTarget?.id === t.id;
                const markerColor = ZONE_COLORS[t.risk];
                const shape = t.type === 'VEHICLE' ? 'triangle' : 'circle';
                const isCalling = t.status === 'ACTIVE_CALL';
                return (
                  <Marker
                    key={t.id}
                    position={[t.lat, t.lng]}
                    icon={makeTargetIcon(t.label, markerColor, shape, isSelected ? 36 : 28, isCalling, t.heading)}
                    eventHandlers={{ click: () => handleSelectTarget(t) }}
                  />
                );
              })}
            </MapContainer>
          ) : (
            <div ref={mapboxContainerRef} className="width-100 height-100" />
          )}

          {showVideoMatrix && (
            <div
              className="absolute rounded-lg border-2 border-cyan-600 flex flex-col padding-sm"
              style={{ top: 16, left: 16, right: 16, bottom: 16, background: 'rgba(2,6,23,0.95)', backdropFilter: 'blur(12px)', zIndex: 2000, boxShadow: '0 10px 40px rgba(0,0,0,0.8)' }}
            >
              <div className="row justify-between align-center mb-xs border-b border-slate-700 pb-xs">
                <div className="row align-center gap-sm">
                  <Tv size={18} className="text-cyan" />
                  <span className="font-800 text-sm text-white">SENTINEL Real-Time Video Matrix</span>
                </div>
                <div className="row gap-xs">
                  <Button size="sm" variant={isWebcamActive ? 'success' : 'primary'} onClick={isWebcamActive ? stopRealWebcam : startRealWebcam}>
                    {isWebcamActive ? 'Real Cam Active' : '+ Connect Hardware Cam'}
                  </Button>
                  <Button size="sm" variant="danger" onClick={() => setShowVideoMatrix(false)}>✕ Close Matrix</Button>
                </div>
              </div>
              <div className="flex-1 grid grid-3-cols gap-sm overflow-hidden">
                {cameras.map((cam) => {
                  const isSelected = selectedCamera?.id === cam.id;
                  return (
                    <div
                      key={cam.id}
                      onClick={() => handleSelectCamera(cam)}
                      className="relative rounded-lg flex flex-col overflow-hidden cursor-pointer transition"
                      style={{ background: '#07090e', border: isSelected ? '2px solid #38bdf8' : `1.5px solid ${cam.color}40`, boxShadow: isSelected ? '0 0 16px rgba(56,189,248,0.4)' : '0 4px 12px rgba(0,0,0,0.5)' }}
                    >
                      <div className="row justify-between align-center padding-xs" style={{ background: isSelected ? 'linear-gradient(135deg, #0369a1, #0f172a)' : 'rgba(15,23,42,0.95)', borderBottom: '1px solid rgba(255,255,255,0.08)', zIndex: 2 }}>
                        <div className="row align-center gap-xs">
                          {cam.type === 'DRONE' ? <Plane size={12} style={{ color: cam.color }} /> : cam.type === 'CCTV' ? <Camera size={12} style={{ color: cam.color }} /> : <Smartphone size={12} style={{ color: cam.color }} />}
                          <strong className="text-xs text-slate-100">{cam.name}</strong>
                          {isSelected && <Badge variant="cyan" className="ml-xs">SELECTED</Badge>}
                        </div>
                        <span className="text-2xs font-700 px-xs py-xs rounded-sm" style={{ background: `${cam.color}25`, color: cam.color, border: `1px solid ${cam.color}40` }}>
                          {cam.isRealWebcam && isWebcamActive ? 'LIVE WEBRTC' : cam.protocol.split(' ')[0]}
                        </span>
                      </div>
                      <div className="flex-1 relative overflow-hidden">
                        {cam.isRealWebcam && !isWebcamActive ? (
                          <div className="width-100 height-100 flex flex-col align-center justify-center gap-sm padding-sm text-center" style={{ background: 'linear-gradient(135deg, #022c22 0%, #064e3b 100%)' }}>
                            <Camera size={24} className="text-green-400" />
                            <span className="text-xs text-green-100 font-800">Local PC Webcam & Audio Ingest</span>
                            <span className="text-2xs text-green-300">Click to stream your computer camera into this multi-screen wall</span>
                            <Button
                              size="sm"
                              variant="success"
                              onClick={(e) => { e.stopPropagation(); startRealWebcam(); }}
                            >
                              <Camera size={11} className="mr-xs" /> Turn ON PC Webcam & Audio
                            </Button>
                          </div>
                        ) : cam.isRealWebcam && isWebcamActive ? (
                          <video ref={matrixVideoRef} autoPlay playsInline muted className="width-100 height-100" style={{ objectFit: 'cover', display: 'block' }} />
                        ) : (
                          <AnimatedVideoFeed camera={cam} mode={cam.type === 'DRONE' && cam.id.includes('02') ? 'THERMAL_FLIR' : 'OPTICAL'} />
                        )}
                        <div className="absolute top-xs left-xs text-2xs text-green-400 font-mono rounded-sm px-xs py-xs" style={{ background: 'rgba(0,0,0,0.65)', border: '1px solid rgba(34,197,94,0.3)', zIndex: 2 }}>
                          {cam.isRealWebcam && isWebcamActive ? 'REAL WEBCAM 60FPS' : `RES: ${cam.resolution.split(' ')[0]}`}
                        </div>
                        <div className="absolute top-xs right-xs text-2xs text-rose-500 font-700 font-mono rounded-sm px-xs py-xs" style={{ background: 'rgba(0,0,0,0.65)', border: '1px solid rgba(239,68,68,0.3)', zIndex: 2 }}>
                          ● LIVE FEED
                        </div>
                        <div className="absolute bottom-xs left-xs right-xs row justify-between align-center" style={{ zIndex: 2 }}>
                          <Button
                            size="sm"
                            variant="primary"
                            onClick={(e) => { e.stopPropagation(); handleSelectCamera(cam, 'expanded'); setShowVideoMatrix(false); }}
                          >
                            <Maximize2 size={10} className="mr-xs" /> Expand
                          </Button>
                          <Button size="sm" variant={isSelected ? 'success' : 'ghost'} onClick={(e) => { e.stopPropagation(); handleSelectCamera(cam); }}>
                            {isSelected ? '✓ Active Feed' : 'Select'}
                          </Button>
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {!showVideoMatrix && selectedCamera && isPipVisible && (
            <div style={pipStyle}>
              <div className="row justify-between align-center padding-xs border-b border-slate-700" style={{ background: 'linear-gradient(135deg, rgba(15,23,42,0.98), rgba(30,41,59,0.95))', zIndex: 3 }}>
                <div className="row align-center gap-xs">
                  <div className="row align-center gap-xs padding-xs rounded border border-slate-600" style={{ background: 'rgba(0,0,0,0.5)' }}>
                    <button aria-label="Previous camera" onClick={() => handleCycleCamera(-1)} className="bg-transparent border-none text-cyan-400 cursor-pointer padding-xs flex"><ChevronLeft size={13} /></button>
                    <button aria-label="Next camera" onClick={() => handleCycleCamera(1)} className="bg-transparent border-none text-cyan-400 cursor-pointer padding-xs flex"><ChevronRight size={13} /></button>
                  </div>
                  <div className="row align-center gap-xs">
                    {selectedCamera.type === 'DRONE' ? <Plane size={13} style={{ color: selectedCamera.color }} /> : selectedCamera.type === 'CCTV' ? <Camera size={13} style={{ color: selectedCamera.color }} /> : <Smartphone size={13} style={{ color: selectedCamera.color }} />}
                    <strong className="text-xs text-slate-100">{selectedCamera.name}</strong>
                    <span className="text-2xs font-800 px-xs py-xs rounded-sm" style={{ background: `${selectedCamera.color}25`, color: selectedCamera.color, border: `1px solid ${selectedCamera.color}40` }}>
                      {selectedCamera.type}
                    </span>
                  </div>
                </div>
                <div className="row align-center gap-xs">
                  {selectedCamera.isRealWebcam && (
                    <Button size="sm" variant={isWebcamActive ? 'danger' : 'success'} onClick={isWebcamActive ? stopRealWebcam : startRealWebcam}>
                      {isWebcamActive ? <MicOff size={10} className="mr-xs" /> : <Camera size={10} className="mr-xs" />}
                      {isWebcamActive ? 'Stop Cam' : 'Start Real Cam'}
                    </Button>
                  )}
                  <div className="row gap-none padding-xs rounded border border-slate-600" style={{ background: 'rgba(0,0,0,0.5)' }}>
                    <Button size="sm" variant={pipSize === 'compact' ? 'primary' : 'ghost'} onClick={() => setPipSize('compact')}>Compact</Button>
                    <Button size="sm" variant={pipSize === 'expanded' ? 'primary' : 'ghost'} onClick={() => setPipSize('expanded')}>Expanded</Button>
                    <Button size="sm" variant={pipSize === 'cinema' ? 'primary' : 'ghost'} onClick={() => setPipSize('cinema')}><Maximize2 size={10} className="mr-xs" /> Theater</Button>
                  </div>
                  <Button size="sm" variant="ghost" onClick={() => setShowVideoMatrix(true)}>
                    <Grid size={11} className="mr-xs" /> Matrix
                  </Button>
                  <button aria-label="Hide floating camera" onClick={() => setIsPipVisible(false)} className="btn btn-ghost btn-sm">
                    <X size={12} />
                  </button>
                </div>
              </div>
              <div className="flex-1 relative overflow-hidden">
                {selectedCamera.isRealWebcam && isWebcamActive ? (
                  <video ref={videoRef} autoPlay playsInline muted className="width-100 height-100" style={{ objectFit: 'cover', display: 'block' }} />
                ) : (
                  <AnimatedVideoFeed camera={selectedCamera} mode={cameraMode} />
                )}
                <div className="absolute top-xs left-xs font-mono text-green-400 rounded-sm px-xs py-xs" style={{ fontSize: pipSize === 'cinema' ? 11 : 9, background: 'rgba(0,0,0,0.6)', border: '1px solid rgba(34,197,94,0.3)', zIndex: 2 }}>
                  {selectedCamera.isRealWebcam && isWebcamActive ? 'REAL HARDWARE FEED (WEBRTC 60FPS)' : `RES: ${selectedCamera.resolution} | PROTOCOL: ${selectedCamera.protocol}`}
                </div>
                <div className="absolute top-xs right-xs font-mono text-cyan-400 rounded-sm px-xs py-xs" style={{ fontSize: pipSize === 'cinema' ? 11 : 9, background: 'rgba(0,0,0,0.6)', border: '1px solid rgba(56,189,248,0.3)', zIndex: 2 }}>
                  LAT {selectedCamera.lat.toFixed(4)}°N LNG {selectedCamera.lng.toFixed(4)}°E · ALT {selectedCamera.altM}m
                </div>
                <div className="absolute bottom-xs left-xs right-xs row justify-between align-center font-mono" style={{ zIndex: 2 }}>
                  <div className="text-2xs text-cyan-300 bg-slate-900 bg-opacity-75 px-xs py-xs rounded-sm">
                    ZOOM {selectedCamera.zoom} · AZIM {selectedCamera.heading}° · FOV {selectedCamera.fov}°
                  </div>
                  <div className="row align-center gap-xs">
                    <Battery size={10} className={selectedCamera.battery < 30 ? 'text-rose' : selectedCamera.battery < 60 ? 'text-amber' : 'text-green'} />
                    <span className={'text-2xs font-700 ' + (selectedCamera.battery < 30 ? 'text-rose' : selectedCamera.battery < 60 ? 'text-amber' : 'text-green')}>
                      {selectedCamera.battery}%
                    </span>
                    <span className={'text-2xs font-700 px-xs py-xs rounded-sm ' + (selectedCamera.status.startsWith('STREAMING') || selectedCamera.status.startsWith('HARDWARE') ? 'bg-green-500 bg-opacity-20 text-green-400' : 'bg-amber-500 bg-opacity-20 text-amber-400')}>
                      {selectedCamera.status}
                    </span>
                  </div>
                </div>
              </div>
            </div>
          )}

          {activeTab === 'satellite' && selectedAsset && (
            <div className="absolute bottom-sm right-sm glass-panel rounded-lg overflow-hidden" style={{ width: 360, zIndex: 1000, border: '1px solid #334155', boxShadow: '0 20px 40px rgba(0,0,0,0.7)' }}>
              <div className="row justify-between align-center padding-xs border-b border-slate-700" style={{ background: '#1C2541' }}>
                <div className="row align-center gap-xs">
                  <span className="width-2 height-2 rounded-full bg-green-500" />
                  <span className="font-700 text-xs text-white">📡 LIVE FEED: {selectedAsset.id}</span>
                </div>
                <button aria-label="Close asset info" onClick={() => setSelectedAsset(null)} className="btn btn-ghost btn-sm text-slate-400">
                  <X size={14} />
                </button>
              </div>
              <div className="flex flex-col align-center justify-center text-center padding-sm" style={{ minHeight: 200, background: '#000' }}>
                <Activity size={28} className="text-cyan mb-xs" />
                <div className="text-sm font-600 text-slate-200">Active Multiplexed Video Stream</div>
                <div className="text-2xs text-slate-500 mt-xs">Target: {selectedAsset.stream_url}</div>
              </div>
            </div>
          )}
        </div>

        {/* Side Panel */}
        <aside className="border-l border-slate-800 overflow-hidden flex flex-col" style={{ background: 'linear-gradient(180deg, #0B132B 0%, #0A0E17 100%)', transition: 'all 0.3s ease', minWidth: 0 }} aria-hidden={!sidePanelOpen}>
          {sidePanelOpen && (
            <div className="flex flex-col height-100 overflow-hidden">
              {/* Toggle + Search */}
              <div className="padding-sm border-b border-slate-800 layout-stack-xs">
                <div className="row justify-between align-center">
                  <div className="row align-center gap-xs">
                    <Satellite size={16} className="text-cyan" />
                    <h2 className="text-sm font-800 text-slate-100 tracking-wide">NIGERIA COMMAND</h2>
                  </div>
                  <Badge variant={connectionStatus === 'CONNECTED' ? 'green' : connectionStatus === 'CONNECTING' ? 'amber' : 'red'}>
                    <Lock size={9} className="inline mr-xs" />
                    {connectionStatus === 'CONNECTED' ? 'SECURE WSS' : connectionStatus}
                  </Badge>
                </div>
                <p className="text-2xs text-slate-500">Hierarchical Sensor Fusion Matrix (Tiers 1-3)</p>
                <div className="row gap-xs mt-xs">
                  <Button size="sm" variant="primary" onClick={handleSimulateSatelliteTrigger} disabled={isSimulating}>
                    <Satellite size={11} className="mr-xs" />
                    {isSimulating ? 'TRIGGERING...' : 'SIM SKYSAT SAR'}
                  </Button>
                  <Button size="sm" variant="danger" onClick={handleSimulateBreach}>
                    <AlertTriangle size={11} className="mr-xs" />
                    BREACH SIM
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setSidePanelOpen(false)} aria-label="Collapse side panel">
                    <ChevronRight size={11} />
                  </Button>
                </div>
              </div>

              {!sidePanelOpen && (
                <Button variant="ghost" size="sm" className="m-xs" onClick={() => setSidePanelOpen(true)} aria-label="Expand side panel">
                  <ChevronLeft size={11} /> Open Ops Panel
                </Button>
              )}

              <div className="flex-1 overflow-y-auto overflow-x-hidden padding-sm layout-stack-sm scroll-thin">
                {activeAlert && (
                  <Panel className="border-rose-500" style={{ borderLeft: '4px solid #ff1744', background: '#2D0F15' }}>
                    <PanelBody padding="sm" className="layout-stack-xs">
                      <div className="row justify-between align-center">
                        <h4 className="text-xs font-800 text-rose-400">🛰️ TIER 1 SATELLITE TRIGGER</h4>
                        <Badge variant="red">ACTIVE</Badge>
                      </div>
                      <div className="grid grid-2-cols gap-xs text-xs text-rose-200">
                        <div>Lat: {activeAlert.latitude?.toFixed(4)}</div>
                        <div>Lon: {activeAlert.longitude?.toFixed(4)}</div>
                        <div>Zone: {activeAlert.radius_km || 15} KM</div>
                        <div>Assets: Auto-Dispatched</div>
                      </div>
                      <div className="row gap-xs mt-xs">
                        <Button size="sm" variant="danger" onClick={() => handleEscalateAlert(activeAlert)}>ESCALATE</Button>
                        <Button size="sm" variant="ghost" onClick={() => handleAckAlert(activeAlert)}>ACK</Button>
                        <Button size="sm" variant="amber" onClick={() => handleDismissAlert(activeAlert)}>DISMISS</Button>
                      </div>
                    </PanelBody>
                  </Panel>
                )}

                {satelliteAnomalies.length > 0 && (
                  <Panel>
                    <PanelHeader>
                      <SectionTitleInline icon={Satellite} title={`SATELLITE ANOMALIES (${satelliteAnomalies.length})`} badge={<Badge variant="red">TIER 1</Badge>} />
                    </PanelHeader>
                    <PanelBody padding="sm" className="layout-stack-xs">
                      {satelliteAnomalies.map((a, i) => (
                        <div key={a.id || i} className="padding-xs rounded border border-slate-700 bg-slate-900 bg-opacity-50 layout-stack-xs">
                          <div className="row justify-between align-center">
                            <div className="row align-center gap-xs">
                              <Satellite size={12} className="text-rose" />
                              <span className="text-xs font-700 text-slate-100">{a.source_id || a.id}</span>
                            </div>
                            <Button size="sm" variant="ghost" onClick={() => { setActiveAlert(a); if (activeTab === 'geo') { setFocusTarget({ lat: a.latitude, lng: a.longitude }); setTimeout(() => setFocusTarget(null), 100); } }}>
                              <Crosshair size={10} className="mr-xs" /> FOCUS
                            </Button>
                          </div>
                          <div className="text-2xs text-slate-500 font-mono">
                            {a.latitude?.toFixed(4)}°N · {a.longitude?.toFixed(4)}°E · Ø{(a.radius_km || 15).toFixed(1)}km
                          </div>
                        </div>
                      ))}
                    </PanelBody>
                  </Panel>
                )}

                <div className="row justify-between align-center mt-sm">
                  <h3 className="text-xs font-700 text-slate-400 tracking-wide">
                    ACTIVE FIELD TRACKS ({tacticalAssets.length})
                  </h3>
                  <span className="text-2xs text-cyan-400">LIVE DISPATCH</span>
                </div>
                <div className="layout-stack-xs">
                  {tacticalAssets.map((asset) => {
                    const markerColor = asset.type === 'DRONE' ? '#00E5FF' : asset.type === 'CCTV' ? '#FFEA00' : '#00E676';
                    return (
                      <div
                        key={asset.id}
                        role="button"
                        tabIndex={0}
                        aria-label={`Focus asset ${asset.id}`}
                        onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setSelectedAsset(asset); } }}
                        onClick={() => {
                          setSelectedAsset(asset);
                          if (activeTab === 'geo') {
                            setFocusTarget({ lat: asset.latitude, lng: asset.longitude });
                            setTimeout(() => setFocusTarget(null), 100);
                          } else if (mapboxRef.current) {
                            mapboxRef.current.flyTo({ center: [asset.longitude, asset.latitude], zoom: 14 });
                          }
                        }}
                        className="padding-sm rounded border-top border-slate-700 cursor-pointer transition hover:bg-slate-800 bg-opacity-50 layout-stack-xs"
                        style={{ background: '#1C2541', borderLeft: `4px solid ${markerColor}` }}
                      >
                        <div className="row justify-between align-center">
                          <strong className="text-xs text-slate-100">{asset.id}</strong>
                          <span className="text-2xs font-700" style={{ color: markerColor }}>[{asset.type}]</span>
                        </div>
                        <div className="text-2xs text-slate-400 font-mono">
                          Lat {asset.latitude?.toFixed(4)} · Lon {asset.longitude?.toFixed(4)}
                        </div>
                      </div>
                    );
                  })}
                </div>

                <Panel>
                  <PanelHeader>
                    <SectionTitleInline icon={Layers} title="IMAGERY" badge={<Badge variant="cyan">{Object.keys(TILE_PROVIDERS).length} Sources</Badge>} />
                  </PanelHeader>
                  <PanelBody padding="sm" className="layout-stack-xs">
                    <div className="grid grid-2-cols gap-xs">
                      {Object.entries(TILE_PROVIDERS).map(([key]) => {
                        const isActive = selectedLayer === key;
                        return (
                          <Button
                            key={key}
                            size="sm"
                            variant={isActive ? 'primary' : 'ghost'}
                            onClick={() => setSelectedLayer(key)}
                            title={TILE_PROVIDERS[key].name}
                          >
                            {key === 'googleHybrid' ? <><Satellite size={10} className="mr-xs" /> 4K Satellite</> :
                             key === 'esriClarity' ? <><Globe size={10} className="mr-xs" /> Clarity Aerial</> :
                             key === 'daylightRoads' ? <><MapIcon size={10} className="mr-xs" /> Daylight</> :
                             <><MapPin size={10} className="mr-xs" /> OpenStreet</>}
                          </Button>
                        );
                      })}
                    </div>
                  </PanelBody>
                </Panel>

                <Panel>
                  <PanelHeader>
                    <SectionTitleInline icon={Video} title="CAMERAS" badge={<Badge variant="green">{cameras.length} Online</Badge>} />
                  </PanelHeader>
                  <PanelBody padding="sm" className="layout-stack-xs">
                    {cameras.map((cam) => {
                      const isActive = selectedCamera?.id === cam.id;
                      const shortLabel = cam.name.replace(/\s*\(.*\)/, '').replace('MOBILE-CAM-', '').replace('CCTV-PTZ-', 'PTZ-');
                      return (
                        <Button
                          key={cam.id}
                          size="sm"
                          variant={isActive ? 'primary' : 'ghost'}
                          onClick={() => handleSelectCamera(cam)}
                          className="row justify-between! width-100! text-left!"
                        >
                          <span className="row align-center gap-xs overflow-hidden">
                            {cam.type === 'DRONE' ? <Plane size={10} style={{ color: cam.color }} /> : cam.type === 'CCTV' ? <Camera size={10} style={{ color: cam.color }} /> : <Smartphone size={10} style={{ color: cam.color }} />}
                            <span className="truncate">{shortLabel}</span>
                          </span>
                          <span className="text-2xs font-800 px-xs rounded-sm" style={{ background: `${cam.color}25`, color: cam.color }}>
                            {cam.type}
                          </span>
                        </Button>
                      );
                    })}
                  </PanelBody>
                </Panel>

                <Panel>
                  <PanelHeader>
                    <SectionTitleInline icon={Eye} title="OVERLAYS" />
                  </PanelHeader>
                  <PanelBody padding="sm" className="row gap-sm">
                    {[
                      { label: 'Towers', active: showTowers, toggle: () => setShowTowers((v) => !v), color: 'amber', Icon: Radio },
                      { label: 'Call Traces', active: showCallTraces, toggle: () => setShowCallTraces((v) => !v), color: 'rose', Icon: PhoneCall },
                    ].map((ctrl) => (
                      <Button key={ctrl.label} size="sm" variant={ctrl.active ? ctrl.color === 'amber' ? 'amber' : 'primary' : 'ghost'} onClick={ctrl.toggle}>
                        <ctrl.Icon size={11} className="mr-xs" />
                        {ctrl.label}
                      </Button>
                    ))}
                    <Button
                      size="sm"
                      variant={cameraMode !== 'OPTICAL' ? 'amber' : 'ghost'}
                      onClick={() => setCameraMode((m) => (m === 'OPTICAL' ? 'THERMAL_FLIR' : m === 'THERMAL_FLIR' ? 'NIGHT_VISION' : 'OPTICAL'))}
                    >
                      <Eye size={11} className="mr-xs" />
                      {cameraMode === 'OPTICAL' ? 'Optical' : cameraMode === 'THERMAL_FLIR' ? '🔴 FLIR' : '🟢 Night'}
                    </Button>
                  </PanelBody>
                </Panel>

                <Panel>
                  <PanelHeader>
                    <SectionTitleInline icon={Search} title="TARGET SEARCH" />
                  </PanelHeader>
                  <PanelBody padding="sm" className="layout-stack-xs">
                    <input
                      type="search"
                      aria-label="Search targets"
                      placeholder="Label / Phone / Zone / Risk"
                      value={searchQuery}
                      onChange={(e) => setSearchQuery(e.target.value)}
                      className="input width-100"
                    />
                    <div className="max-height-56 overflow-y-auto scroll-thin layout-stack-xs">
                      {filteredTargets.slice(0, 12).map((t) => (
                        <div
                          key={t.id}
                          role="button"
                          tabIndex={0}
                          onKeyDown={(e) => { if (e.key === 'Enter') handleSelectTarget(t); }}
                          onClick={() => handleSelectTarget(t)}
                          className="padding-xs rounded cursor-pointer transition border border-slate-700 hover:border-cyan-600 layout-stack-xs"
                          style={{ background: selectedTarget?.id === t.id ? 'rgba(2,132,199,0.15)' : 'rgba(15,23,42,0.5)' }}
                        >
                          <div className="row justify-between align-center">
                            <span className="text-xs font-700 text-slate-100">{t.label}</span>
                            <Badge variant={t.risk === 'CRITICAL' ? 'red' : t.risk === 'HIGH' ? 'amber' : t.risk === 'MEDIUM' ? 'cyan' : 'green'}>{t.risk}</Badge>
                          </div>
                          <div className="text-2xs text-slate-500 font-mono">{t.phone} · {t.zone.split(' ')[0]}</div>
                          <div className="row align-center gap-xs">
                            <Target size={10} className="text-slate-500" />
                            <span className="text-2xs text-slate-400">{t.type}</span>
                            {t.status === 'ACTIVE_CALL' && <Badge variant="green">CALL · {formatDuration(t.callDuration)}</Badge>}
                            <button
                              aria-label={followTarget?.id === t.id ? `Stop following ${t.label}` : `Follow ${t.label}`}
                              className="btn btn-ghost btn-sm ml-auto"
                              onClick={(e) => { e.stopPropagation(); handleToggleFollow(t); }}
                            >
                              <Navigation size={10} className={followTarget?.id === t.id ? 'text-cyan' : 'text-slate-500'} />
                            </button>
                          </div>
                        </div>
                      ))}
                      {filteredTargets.length === 0 && (
                        <div className="text-xs text-slate-500 text-center padding-sm">No targets match “{searchQuery}”</div>
                      )}
                    </div>
                  </PanelBody>
                </Panel>

                {activityFeed.length > 0 && (
                  <Panel>
                    <PanelHeader>
                      <SectionTitleInline icon={Activity} title="LIVE ACTIVITY FEED" badge={<Badge variant="green">REAL-TIME</Badge>} />
                    </PanelHeader>
                    <PanelBody padding="none">
                      <div className="max-height-64 overflow-y-auto scroll-thin layout-stack-none" role="log" aria-live="polite">
                        {activityFeed.map((ev, i) => (
                          <div key={ev.id} className={'row gap-xs padding-xs border-b border-slate-800 ' + (i === 0 ? 'bg-cyan-950 bg-opacity-30' : '')}>
                            <span className={'font-mono text-2xs mt-xs ' + (ev.type === 'CALL' ? 'text-green-400' : ev.type === 'DRONE' ? 'text-cyan-400' : 'text-purple-400')}>
                              {ev.time}
                            </span>
                            <div className="flex-1 min-width-0">
                              <div className="row align-center gap-xs mb-xs">
                                <Badge variant={ev.risk === 'CRITICAL' ? 'red' : ev.risk === 'HIGH' ? 'amber' : 'cyan'}>{ev.type}</Badge>
                                <span className="text-2xs text-slate-300 truncate">{ev.target.label}</span>
                              </div>
                              <div className="text-xs text-slate-400 leading-snug">{ev.text}</div>
                            </div>
                          </div>
                        ))}
                      </div>
                    </PanelBody>
                  </Panel>
                )}

                {recentIncidents.length > 0 && (
                  <Panel>
                    <PanelHeader>
                      <SectionTitleInline icon={AlertOctagon} title="INCIDENT TIMELINE" />
                    </PanelHeader>
                    <PanelBody padding="sm" className="layout-stack-xs max-height-48 overflow-y-auto scroll-thin">
                      {recentIncidents.map((inc, i) => (
                        <div key={i} className="padding-xs rounded border border-rose-500 border-opacity-30" style={{ background: 'rgba(239,68,68,0.1)' }}>
                          <div className="text-xs font-700 text-rose-300">{inc.detected_entity}</div>
                          <div className="text-2xs text-slate-400 mt-xs">
                            By {inc.asset_id} · {inc.confidence_score}% · {new Date(inc.timestamp).toLocaleTimeString()}
                          </div>
                        </div>
                      ))}
                    </PanelBody>
                  </Panel>
                )}
              </div>
            </div>
          )}
          {!sidePanelOpen && (
            <div className="flex flex-col height-100 align-center padding-xs">
              <Button variant="ghost" size="sm" onClick={() => setSidePanelOpen(true)} aria-label="Expand operations side panel" title="Expand Ops Panel">
                <ChevronLeft size={14} />
              </Button>
            </div>
          )}
        </aside>
      </div>

      <style>{`
        @keyframes pulse-ring { 0% { transform: scale(0.6); opacity: 1; } 100% { transform: scale(1.4); opacity: 0; } }
      `}</style>
    </div>
  );
}

function formatDuration(s) {
  const m = Math.floor(s / 60);
  const sec = s % 60;
  return `${m}:${sec.toString().padStart(2, '0')}`;
}

function SectionTitleInline({ icon: Icon, title, badge }) {
  return (
    <div className="row align-center gap-xs">
      {Icon && <Icon size={14} className="text-cyan" />}
      <h3 className="text-xs font-700 text-slate-200 tracking-wide flex align-center gap-xs">
        {title}
        {badge}
      </h3>
    </div>
  );
}
