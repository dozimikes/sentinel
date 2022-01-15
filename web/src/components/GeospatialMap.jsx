import React, { useState, useEffect, useRef, useCallback } from 'react';
import {
  MapContainer,
  TileLayer,
  Marker,
  Popup,
  Circle,
  Polyline,
  Polygon,
  useMap,
  useMapEvents,
  ZoomControl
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
  Map as MapIcon
} from 'lucide-react';
import AnimatedVideoFeed from './AnimatedVideoFeed';

// - Fix Leaflet default marker icons -
delete L.Icon.Default.prototype._getIconUrl;
L.Icon.Default.mergeOptions({
  iconRetinaUrl: 'https://unpkg.com/leaflet@1.9.4/dist/images/marker-icon-2x.png',
  iconUrl: 'https://unpkg.com/leaflet@1.9.4/dist/images/marker-icon.png',
  shadowUrl: 'https://unpkg.com/leaflet@1.9.4/dist/images/marker-shadow.png',
});

// - High-Resolution Satellite & Daylight Providers -
const TILE_PROVIDERS = {
  googleHybrid: {
    name: 'Google 4K Satellite (Sharp Aerial + Roads)',
    url: 'https://mt1.google.com/vt/lyrs=y&x={x}&y={y}&z={z}',
    attribution: '&copy; Google Maps Satellite Imagery & Street Data',
    maxZoom: 21,
    maxNativeZoom: 20
  },
  esriClarity: {
    name: 'Esri Clarity Aerial (Sub-Meter Photorealistic)',
    url: 'https://clarity.maptiles.arcgis.com/arcgis/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}',
    attribution: '&copy; Esri Clarity Sub-Meter Imagery',
    maxZoom: 20,
    maxNativeZoom: 19
  },
  daylightRoads: {
    name: 'Daylight Tactical (Streets & Infrastructure)',
    url: 'https://mt1.google.com/vt/lyrs=m&x={x}&y={y}&z={z}',
    attribution: '&copy; Google Maps Tactical Daylight Roads',
    maxZoom: 21,
    maxNativeZoom: 20
  },
  osmDetail: {
    name: 'OpenStreetMap HD',
    url: 'https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png',
    attribution: '&copy; OpenStreetMap contributors',
    maxZoom: 20,
    maxNativeZoom: 19
  }
};

// - Custom Marker Generator -
const makeTargetIcon = (label, color, shape = 'circle', size = 32, isCalling = false, heading = 0) => L.divIcon({
  className: 'target-marker',
  iconSize: [size, size],
  iconAnchor: [size / 2, size / 2],
  html: `
    <div style="
      position: relative;
      width: ${size}px;
      height: ${size}px;
      display: flex;
      align-items: center;
      justify-content: center;
    ">
      ${isCalling ? `
        <div style="
          position: absolute;
          width: ${size + 20}px;
          height: ${size + 20}px;
          border-radius: 50%;
          border: 2px solid #22c55e;
          animation: pulse-ring 1s ease-out infinite;
        "></div>
      ` : ''}
      <div style="
        position: absolute;
        width: ${size}px;
        height: ${size}px;
        border-radius: ${shape === 'circle' ? '50%' : '4px'};
        background: ${color};
        border: 2px solid #ffffff;
        box-shadow: 0 4px 14px rgba(0,0,0,0.6), 0 0 15px ${color};
        transform: rotate(${shape === 'triangle' ? heading : 0}deg);
        display: flex;
        align-items: center;
        justify-content: center;
      "></div>
      <div style="
        position: absolute;
        bottom: -20px;
        background: rgba(15, 23, 42, 0.95);
        color: #ffffff;
        border: 1.5px solid ${color};
        border-radius: 4px;
        padding: 1px 6px;
        font-family: monospace;
        font-size: 10px;
        font-weight: 800;
        white-space: nowrap;
        box-shadow: 0 2px 6px rgba(0,0,0,0.5);
      ">
        ${isCalling ? '<svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" style="display:inline-block; vertical-align:middle; margin-right:3px"><path d="M22 16.92v3a2 2 0 0 1-2.18 2 19.79 19.79 0 0 1-8.63-3.07 19.5 19.5 0 0 1-6-6 19.79 19.79 0 0 1-3.07-8.67A2 2 0 0 1 4.11 2h3a2 2 0 0 1 2 1.72 12.84 12.84 0 0 0 .7 2.81 2 2 0 0 1-.45 2.11L8.09 9.91a16 16 0 0 0 6 6l1.27-1.27a2 2 0 0 1 2.11-.45 12.84 12.84 0 0 0 2.81.7A2 2 0 0 1 22 16.92z"></path></svg>' : ''}${label}
      </div>
    </div>
  `
});

const makeCameraIcon = (label, type, color = '#0284c7') => L.divIcon({
  className: 'camera-marker',
  iconSize: [28, 28],
  iconAnchor: [14, 14],
  html: `
    <div style="
      width: 28px;
      height: 28px;
      background: ${color};
      border: 2px solid #ffffff;
      border-radius: 6px;
      display: flex;
      align-items: center;
      justify-content: center;
      box-shadow: 0 3px 10px rgba(0,0,0,0.4);
      color: #fff;
      font-size: 13px;
    ">
      ${type === 'DRONE' 
        ? '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2.5"><polygon points="12 2 19 21 12 17 5 21 12 2"></polygon></svg>' 
        : type === 'CCTV' 
        ? '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2.5"><path d="M23 7l-7 5 7 5V7z"></path><rect x="1" y="5" width="15" height="14" rx="2" ry="2"></rect></svg>' 
        : '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2.5"><rect x="5" y="2" width="14" height="20" rx="2" ry="2"></rect><line x1="12" y1="18" x2="12.01" y2="18"></line></svg>'}
      <span style="
        position: absolute;
        top: -16px;
        background: #0f172a;
        color: #ffffff;
        border: 1px solid ${color};
        border-radius: 3px;
        padding: 0 4px;
        font-size: 8px;
        font-family: monospace;
        font-weight: 800;
        white-space: nowrap;
      ">${label}</span>
    </div>
  `
});

// - Connected Surveillance Sensors (Drones, CCTVs, Mobile Cameras) -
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
    isRealWebcam: false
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
    isRealWebcam: false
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
    isRealWebcam: false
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
    isRealWebcam: false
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
    isRealWebcam: false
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
    isRealWebcam: true
  }
];

// - GSM Cellular Towers -
const CELL_TOWERS = [
  { id: 'bts-baga-01',    name: 'BTS-BAGA-NORTH',     carrier: 'MTN 4G',     lat: 13.090, lng: 13.815, rangeM: 18000, freq: '1800 MHz' },
  { id: 'bts-sambisa-02', name: 'BTS-SAMBISA-EAST',   carrier: 'Airtel 3G',  lat: 11.280, lng: 13.250, rangeM: 22000, freq: '900 MHz' },
  { id: 'bts-gwoza-01',   name: 'BTS-GWOZA-TOWER',    carrier: 'Glo Mobile', lat: 11.085, lng: 13.690, rangeM: 15000, freq: '900 MHz' },
  { id: 'bts-kukaw-03',   name: 'BTS-KUKAWA-CENTRAL', carrier: 'MTN 4G',     lat: 12.920, lng: 13.560, rangeM: 20000, freq: '1800 MHz' },
  { id: 'bts-delta-04',   name: 'BTS-BONNY-OFFSHORE', carrier: 'Airtel 4G',  lat: 4.460,  lng: 7.170,  rangeM: 25000, freq: '2100 MHz' },
  { id: 'bts-katsina-01', name: 'BTS-KANKARA-RELAY',  carrier: 'MTN 3G',     lat: 12.820, lng: 7.460,  rangeM: 19000, freq: '900 MHz' },
  { id: 'bts-abuja-09',   name: 'BTS-FCT-COMMAND',    carrier: '9mobile 4G', lat: 9.078,  lng: 7.405,  rangeM: 12000, freq: '2600 MHz' },
];

// - Strategic Zones -
const ZONES = [
  { id: 'lake-chad',   name: 'Lake Chad Basin Sector', lat: 13.15, lng: 13.75, risk: 'CRITICAL', radius: 75000 },
  { id: 'sambisa',     name: 'Sambisa Operational Area', lat: 11.25, lng: 13.20, risk: 'CRITICAL', radius: 55000 },
  { id: 'borno-ne',    name: 'Borno North-East Corridor', lat: 12.65, lng: 14.15, risk: 'CRITICAL', radius: 65000 },
  { id: 'niger-delta', name: 'Niger Delta Maritime Grid', lat: 5.15,  lng: 6.10,  risk: 'HIGH',     radius: 85000 },
  { id: 'kankara',     name: 'North-West Tactical Sector', lat: 12.80, lng: 7.45,  risk: 'HIGH',     radius: 50000 },
  { id: 'abuja',       name: 'Abuja Federal Capital Territory', lat: 9.076, lng: 7.398, risk: 'MEDIUM',   radius: 35000 },
  { id: 'lagos',       name: 'Lagos Coastal & Maritime', lat: 6.524, lng: 3.379, risk: 'MEDIUM',   radius: 40000 },
];

const ZONE_COLORS = { CRITICAL: '#e11d48', HIGH: '#d97706', MEDIUM: '#0284c7', LOW: '#059669' };

// - Initial Live Surveillance Targets -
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
    transcript: '“The northern crossing near Baga is open before dawn. Move the three Hilux units through the dry creek bed now.”',
    telemetry: 'Speed: 4.8 km/h · Altitude: 284m · Signal: -78 dBm (MTN 4G)',
    nearestCamera: 'cam-drone-01'
  },
  {
    id: 'tgt-002',
    label: 'CONVOY-BRAVO-3',
    type: 'VEHICLE',
    lat: 11.3510,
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
    transcript: '“Received. Fuel reserves loaded. We depart checkpoint 4 as soon as the satellite pass clears the sector.”',
    telemetry: 'Speed: 36.4 km/h · Heading: 320° NW · Signal: -84 dBm (Airtel)',
    nearestCamera: 'cam-drone-02'
  },
  {
    id: 'tgt-003',
    label: 'POI-CHARLIE-9',
    type: 'PERSON',
    lat: 12.6510,
    lng: 14.1520,
    risk: 'CRITICAL',
    confidence: 0.89,
    status: 'TRACKED',
    zone: 'Borno North-East Corridor',
    speed: 0.00030,
    heading: 240,
    phone: '+234-706-551-9284',
    imei: '869201948201923',
    imsi: '621200194820194',
    towerId: 'bts-kukaw-03',
    callPartner: null,
    callDuration: 0,
    transcript: '“Cargo arrived at sector B border point. Awaiting clearance.”',
    telemetry: 'Speed: 3.2 km/h · Signal: -71 dBm (MTN 4G)',
    nearestCamera: 'cam-cctv-01'
  }
];

// - Map Event Controller -
function MapController({ onZoomChange, focusTarget, followTarget, isLargeView, sidePanelOpen }) {
  const map = useMap();

  useMapEvents({
    zoomend: () => {
      onZoomChange(map.getZoom());
    }
  });

  // Whenever isLargeView or sidePanel changes, invalidate Leaflet map dimensions
  useEffect(() => {
    const t = setTimeout(() => {
      map.invalidateSize();
    }, 120);
    return () => clearTimeout(t);
  }, [isLargeView, sidePanelOpen, map]);

  useEffect(() => {
    if (focusTarget) {
      map.flyTo([focusTarget.lat, focusTarget.lng], 16, {
        duration: 1.6,
        easeLinearity: 0.25
      });
    }
  }, [focusTarget, map]);

  useEffect(() => {
    if (followTarget) {
      map.panTo([followTarget.lat, followTarget.lng], { animate: true, duration: 0.8 });
    }
  }, [followTarget?.lat, followTarget?.lng, map]);

  return null;
}


// - Main Geospatial Multi-Camera Surveillance Component -
export default function GeospatialMap() {
  const [targets, setTargets] = useState(INITIAL_TARGETS);
  const [cameras, setCameras] = useState(INITIAL_CAMERAS);
  const [trails, setTrails] = useState(() => Object.fromEntries(INITIAL_TARGETS.map(t => [t.id, [[t.lat, t.lng]]])));
  const [selectedTarget, setSelectedTarget] = useState(INITIAL_TARGETS[0]);
  const [selectedCamera, setSelectedCamera] = useState(INITIAL_CAMERAS[0]);
  const [focusTarget, setFocusTarget] = useState(null);
  const [followTarget, setFollowTarget] = useState(null);
  const [currentZoom, setCurrentZoom] = useState(6);
  const [isLargeView, setIsLargeView] = useState(false);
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
  const [pipSize, setPipSize] = useState('compact'); // 'compact' | 'expanded' | 'cinema'
  const [isPipVisible, setIsPipVisible] = useState(true);

  // - Real Hardware Live Camera Stream State -
  const [isWebcamActive, setIsWebcamActive] = useState(false);
  const [webcamStream, setWebcamStream]     = useState(null);
  const [isMicActive, setIsMicActive]       = useState(false);
  const [audioLevel, setAudioLevel]         = useState(0);

  // - Live SIGINT intercept state fed from /api/v1/sigint/stream -
  // Maps target_id -> {cdr, state} so the map can highlight active intercepts
  const [liveIntercepts, setLiveIntercepts] = useState({});
  const sigintEsRef                         = useRef(null);

  const containerRef = useRef(null);
  const videoRef = useRef(null);
  const matrixVideoRef = useRef(null);
  const audioContextRef = useRef(null);
  const analyserRef = useRef(null);
  const actIdRef = useRef(0);

  // Sync fullscreen state with HTML5 fullscreenchange events (handles ESC key natively)
  useEffect(() => {
    const handleFullscreenChange = () => {
      const isFull = !!(document.fullscreenElement || document.webkitFullscreenElement);
      setIsLargeView(isFull);
    };
    document.addEventListener('fullscreenchange', handleFullscreenChange);
    document.addEventListener('webkitfullscreenchange', handleFullscreenChange);
    return () => {
      document.removeEventListener('fullscreenchange', handleFullscreenChange);
      document.removeEventListener('webkitfullscreenchange', handleFullscreenChange);
    };
  }, []);

  const toggleLargeView = () => {
    const next = !isLargeView;
    setIsLargeView(next);

    const elem = containerRef.current;
    if (next) {
      if (elem) {
        if (elem.requestFullscreen) elem.requestFullscreen().catch(() => {});
        else if (elem.webkitRequestFullscreen) elem.webkitRequestFullscreen().catch(() => {});
      }
    } else {
      if (document.fullscreenElement || document.webkitFullscreenElement) {
        if (document.exitFullscreen) document.exitFullscreen().catch(() => {});
        else if (document.webkitExitFullscreen) document.webkitExitFullscreen().catch(() => {});
      }
    }
  };


  // - SIGINT SSE: drives liveIntercepts overlay on map -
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
                setLiveIntercepts(prev => ({
                  ...prev,
                  [cdr.label]: { cdr, state: call_state || 'ACTIVE_CALL' },
                }));
                // Sync target status & tower on the tactical map
                setTargets(prev => prev.map(t =>
                  t.label === cdr.label
                    ? { ...t, status: call_state || 'ACTIVE_CALL', towerId: cdr.tower_id || t.towerId }
                    : t
                ));
              } else if (type === 'sigint_call_ended') {
                const { cdr } = payload;
                setTargets(prev => prev.map(t =>
                  t.label === cdr.label ? { ...t, status: 'TRACKED' } : t
                ));
                setTimeout(() => setLiveIntercepts(prev => {
                  const n = { ...prev }; delete n[cdr.label]; return n;
                }), 4000);
              } else if (type === 'sigint_tower_handoff') {
                // Animate the target moving toward new tower position
                setTargets(prev => prev.map(t =>
                  t.label === payload.label
                    ? { ...t, towerId: payload.to_tower, lat: payload.new_lat ?? t.lat, lng: payload.new_lng ?? t.lng }
                    : t
                ));
              }
            } catch { /* skip malformed line */ }
          }
        }
      } catch (e) {
        if (e.name !== 'AbortError') console.warn('[SIGINT SSE]', e.message);
      }
    })();

    return () => ctrl.abort();
  }, []);  // mounts once; token read from window.__sentinelToken set at login

  // - Start / Stop Actual Device Webcam Feed -
  const startRealWebcam = async () => {
    try {
      if (navigator.mediaDevices && navigator.mediaDevices.getUserMedia) {
        const stream = await navigator.mediaDevices.getUserMedia({
          video: { width: { ideal: 1920 }, height: { ideal: 1080 } },
          audio: true
        });
        setWebcamStream(stream);
        setIsWebcamActive(true);

        if (videoRef.current) {
          videoRef.current.srcObject = stream;
        }

        // Setup real Web Audio Analyser for live microphone audio level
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

        // Update the camera in the list to active
        setCameras(prev => prev.map(c => c.isRealWebcam ? { ...c, status: 'HARDWARE_LIVE_60FPS' } : c));
      }
    } catch (err) {
      console.warn('Real webcam access denied or not available:', err);
      alert('Camera access requested: Please allow camera permissions to stream your live hardware camera into SENTINEL.');
    }
  };

  const stopRealWebcam = () => {
    if (webcamStream) {
      webcamStream.getTracks().forEach(track => track.stop());
      setWebcamStream(null);
      setIsWebcamActive(false);
      setIsMicActive(false);
      if (audioContextRef.current) {
        audioContextRef.current.close();
      }
      setCameras(prev => prev.map(c => c.isRealWebcam ? { ...c, status: 'READY_TO_CONNECT' } : c));
    }
  };

  useEffect(() => {
    if (isWebcamActive && videoRef.current && webcamStream) {
      videoRef.current.srcObject = webcamStream;
    }
    if (isWebcamActive && matrixVideoRef.current && webcamStream) {
      matrixVideoRef.current.srcObject = webcamStream;
    }
  }, [isWebcamActive, webcamStream, selectedCamera, showVideoMatrix]);

  // - Audio Analyser Loop for Real Hardware Mic -
  useEffect(() => {
    let animId;
    const updateAudioMeter = () => {
      if (analyserRef.current && isMicActive) {
        const dataArray = new Uint8Array(analyserRef.current.frequencyBinCount);
        analyserRef.current.getByteFrequencyData(dataArray);
        let sum = 0;
        for (let i = 0; i < dataArray.length; i++) {
          sum += dataArray[i];
        }
        const avg = sum / dataArray.length;
        setAudioLevel(avg);
      }
      animId = requestAnimationFrame(updateAudioMeter);
    };
    if (isMicActive) {
      animId = requestAnimationFrame(updateAudioMeter);
    }
    return () => cancelAnimationFrame(animId);
  }, [isMicActive]);

  // - Real-Time 1-Second Position & Telemetry Engine -
  useEffect(() => {
    const timer = setInterval(() => {
      setTargets(prev => prev.map(t => {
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
          callDuration: t.status === 'ACTIVE_CALL' ? t.callDuration + 1 : t.callDuration
        };
      }));

      // Move Drones
      setCameras(prev => prev.map(cam => {
        if (cam.type === 'DRONE') {
          const droneRad = (cam.heading * Math.PI) / 180;
          return {
            ...cam,
            lat: cam.lat + Math.cos(droneRad) * 0.00035,
            lng: cam.lng + Math.sin(droneRad) * 0.00035,
            heading: (cam.heading + 1) % 360,
            battery: Math.max(15, cam.battery - (Math.random() < 0.05 ? 1 : 0))
          };
        }
        return cam;
      }));

      // Update trajectory trails
      setTrails(prev => {
        const next = { ...prev };
        setTargets(curr => {
          curr.forEach(t => {
            const list = [...(next[t.id] || []), [t.lat, t.lng]];
            next[t.id] = list.slice(-60);
          });
          return curr;
        });
        return next;
      });

      setTick(n => n + 1);
    }, 1000);

    return () => clearInterval(timer);
  }, []);

  // - Live Activity Event Generator -
  useEffect(() => {
    const eventTimer = setInterval(() => {
      const activeTargets = targets;
      const t = activeTargets[Math.floor(Math.random() * activeTargets.length)];
      const tower = CELL_TOWERS.find(tow => tow.id === t.towerId) || CELL_TOWERS[0];
      const cam = cameras[Math.floor(Math.random() * cameras.length)];

      const possibleEvents = [
        { type: 'DRONE', text: `${cam.name} telemetry verified: Lat ${cam.lat.toFixed(4)} Lng ${cam.lng.toFixed(4)}`, risk: t.risk },
        { type: 'CCTV', text: `CCTV AI Motion Bounding Box confirmed on ${t.label}`, risk: 'HIGH' },
        { type: 'CALL', text: `Live Call Audio Active on ${t.phone} via ${tower.name} (${tower.freq})`, risk: t.risk }
      ];

      const ev = possibleEvents[Math.floor(Math.random() * possibleEvents.length)];

      const newActivity = {
        id: `act-${++actIdRef.current}`,
        target: t,
        camera: cam,
        type: ev.type,
        text: ev.text,
        time: new Date().toISOString().substring(11, 19),
        risk: ev.risk
      };

      setActivityFeed(prev => [newActivity, ...prev.slice(0, 29)]);
    }, 3500);

    return () => clearInterval(eventTimer);
  }, [targets, cameras]);

  const handleSelectTarget = useCallback((target) => {
    setSelectedTarget(target);
    setFocusTarget({ lat: target.lat, lng: target.lng });
    if (target.status === 'ACTIVE_CALL') {
      setActiveCallWiretap(target);
    }
    const matchingCam = cameras.find(c => c.id === target.nearestCamera);
    if (matchingCam) {
      setSelectedCamera(matchingCam);
    }
    setTimeout(() => setFocusTarget(null), 100);
  }, [cameras]);

  const handleSelectCamera = useCallback((cam, expandMode = null) => {
    setSelectedCamera(cam);
    setIsPipVisible(true);
    if (expandMode) {
      setPipSize(expandMode);
    }
    setFocusTarget({ lat: cam.lat, lng: cam.lng });
    setTimeout(() => setFocusTarget(null), 100);
  }, []);

  const handleCycleCamera = useCallback((direction) => {
    setCameras(currCameras => {
      const currentIndex = currCameras.findIndex(c => c.id === selectedCamera?.id);
      const nextIndex = (currentIndex + direction + currCameras.length) % currCameras.length;
      const nextCam = currCameras[nextIndex];
      setSelectedCamera(nextCam);
      setIsPipVisible(true);
      setFocusTarget({ lat: nextCam.lat, lng: nextCam.lng });
      setTimeout(() => setFocusTarget(null), 100);
      return currCameras;
    });
  }, [selectedCamera]);

  const handleToggleFollow = useCallback((target) => {
    setFollowTarget(prev => prev?.id === target.id ? null : target);
  }, []);

  const followedTarget = followTarget ? targets.find(t => t.id === followTarget.id) : null;
  const filteredTargets = targets.filter(t =>
    t.label.toLowerCase().includes(searchQuery.toLowerCase()) ||
    t.phone.includes(searchQuery) ||
    t.zone.toLowerCase().includes(searchQuery.toLowerCase()) ||
    t.risk.toLowerCase().includes(searchQuery.toLowerCase())
  );

  return (
    <div
      ref={containerRef}
      style={{
        position: isLargeView ? 'fixed' : 'relative',
        top: isLargeView ? 0 : 'auto',
        left: isLargeView ? 0 : 'auto',
        right: isLargeView ? 0 : 'auto',
        bottom: isLargeView ? 0 : 'auto',
        width: isLargeView ? '100vw' : '100%',
        height: isLargeView ? '100vh' : 'calc(100vh - 110px)',
        zIndex: isLargeView ? 2147483647 : 1,
        background: '#020617',
        display: 'flex',
        flexDirection: 'column',
        overflow: 'hidden',
        transition: 'all 0.2s ease'
      }}
    >


      {/* - Top Tactical HUD Control Bar - */}
      <div style={{
        flexShrink: 0,
        background: 'linear-gradient(135deg, #0a0f1e 0%, #0d1526 60%, #0a1220 100%)',
        borderBottom: '1px solid rgba(2,132,199,0.35)',
        boxShadow: '0 2px 20px rgba(0,0,0,0.6)',
        zIndex: 10
      }}>
        {/* - Row 1: Branding + Status Chips + Sensor Counters - */}
        <div style={{
          padding: '10px 18px 6px 18px',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: '12px'
        }}>
          {/* Left: Icon + Title + Live Badge */}
          <div style={{ display: 'flex', alignItems: 'center', gap: '12px', flexShrink: 0 }}>
            <div style={{
              width: '38px', height: '38px', borderRadius: '8px',
              background: 'linear-gradient(135deg, rgba(2,132,199,0.3), rgba(124,58,237,0.2))',
              border: '1px solid rgba(2,132,199,0.5)',
              display: 'flex', alignItems: 'center', justifyContent: 'center',
              boxShadow: '0 0 14px rgba(2,132,199,0.3)'
            }}>
              <Radar size={20} color="#38bdf8" />
            </div>
            <div>
              <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                <h3 style={{ fontSize: '0.88rem', fontWeight: '800', color: '#f1f5f9', margin: 0, letterSpacing: '0.03em' }}>
                  SENTINEL Live Multi-Sensor Surveillance Mesh & Hardware Ingestor
                </h3>
                {/* Hardware live status badge */}
                <span style={{
                  display: 'flex', alignItems: 'center', gap: '5px',
                  background: isWebcamActive ? 'rgba(22,163,74,0.2)' : 'rgba(148,163,184,0.1)',
                  border: `1px solid ${isWebcamActive ? 'rgba(22,163,74,0.5)' : 'rgba(148,163,184,0.3)'}`,
                  color: isWebcamActive ? '#4ade80' : '#94a3b8',
                  padding: '2px 9px', borderRadius: '20px', fontSize: '0.62rem', fontWeight: '800'
                }}>
                  <span style={{
                    width: 6, height: 6, borderRadius: '50%',
                    background: isWebcamActive ? '#22c55e' : '#475569',
                    boxShadow: isWebcamActive ? '0 0 6px #22c55e' : 'none',
                    display: 'inline-block',
                    animation: isWebcamActive ? 'pulse 1.5s ease-in-out infinite' : 'none'
                  }} />
                  {isWebcamActive ? 'HARDWARE LIVE CAM & MIC' : 'READY FOR HARDWARE INPUT'}
                </span>
              </div>

              {/* Sensor counter row */}
              <div style={{ display: 'flex', alignItems: 'center', gap: '16px', marginTop: '2px' }}>
                {[
                  { label: 'Zoom', value: `${currentZoom}×`, color: '#38bdf8' },
                  { label: 'UAV Drones', value: cameras.filter(c => c.type === 'DRONE').length, color: '#38bdf8', icon: <Plane size={10} color="#38bdf8" /> },
                  { label: 'CCTV Sensors', value: cameras.filter(c => c.type === 'CCTV').length, color: '#a78bfa', icon: <Camera size={10} color="#a78bfa" /> },
                  { label: 'Mobile Taps', value: cameras.filter(c => c.type === 'MOBILE').length, color: '#34d399', icon: <Smartphone size={10} color="#34d399" /> },
                  { label: 'Active Targets', value: targets.filter(t => t.status !== 'INACTIVE').length, color: '#f87171', icon: <Target size={10} color="#f87171" /> },
                ].map((s, i) => (
                  <div key={i} style={{ display: 'flex', alignItems: 'center', gap: '4px' }}>
                    {s.icon}
                    <span style={{ fontSize: '0.64rem', color: '#64748b' }}>{s.label}:</span>
                    <strong style={{ fontSize: '0.68rem', color: s.color }}>{s.value}</strong>
                  </div>
                ))}
              </div>
            </div>
          </div>

          {/* Right of Row 1: Hardware Connect + Mic VU Meter + Multi-Cam Matrix Mix */}
          <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
            {/* Live Mic Meter (when active) */}
            {isMicActive && (
              <div style={{ display: 'flex', alignItems: 'center', gap: '6px', background: 'rgba(0,0,0,0.4)', padding: '5px 10px', borderRadius: '7px', border: '1px solid rgba(34,197,94,0.35)' }}>
                <Mic size={13} color="#4ade80" />
                <div style={{ display: 'flex', gap: '2px', alignItems: 'flex-end', height: '14px' }}>
                  {[...Array(12)].map((_, i) => {
                    const level = (audioLevel / 255) * 12;
                    return (
                      <div key={i} style={{
                        width: '3px',
                        height: `${Math.max(2, i < level ? (3 + i * 1.0) : 2)}px`,
                        background: i < level
                          ? (i > 9 ? '#ef4444' : i > 6 ? '#f59e0b' : '#22c55e')
                          : 'rgba(100,116,139,0.3)',
                        borderRadius: '1px',
                        transition: 'height 0.05s'
                      }} />
                    );
                  })}
                </div>
                <span style={{ fontSize: '0.60rem', color: '#4ade80', fontWeight: '800' }}>MIC LIVE</span>
              </div>
            )}

            {/* Hardware PC Webcam & Audio Trigger Button */}
            <button
              onClick={isWebcamActive ? stopRealWebcam : startRealWebcam}
              style={{
                display: 'flex', alignItems: 'center', gap: '6px',
                padding: '6px 14px', borderRadius: '7px', fontSize: '0.72rem', fontWeight: '800',
                background: isWebcamActive
                  ? 'linear-gradient(135deg, #dc2626, #b91c1c)'
                  : 'linear-gradient(135deg, #059669, #047857)',
                border: `1px solid ${isWebcamActive ? '#ef4444' : '#34d399'}`,
                color: '#ffffff',
                cursor: 'pointer', transition: 'all 0.15s ease',
                boxShadow: isWebcamActive ? '0 0 12px rgba(239,68,68,0.4)' : '0 0 12px rgba(52,211,153,0.3)'
              }}
              title="Turns on real PC Webcam & Microphone for live ingest"
            >
              {isWebcamActive ? <MicOff size={13} /> : <Camera size={13} />}
              {isWebcamActive ? 'Disconnect PC Webcam & Mic' : 'Connect Real Device Cam / Mic'}
            </button>

            {/* Multi-Camera Matrix Mix View Button */}
            <button
              onClick={() => setShowVideoMatrix(v => !v)}
              style={{
                display: 'flex', alignItems: 'center', gap: '6px',
                padding: '6px 13px', borderRadius: '7px', fontSize: '0.72rem', fontWeight: '800',
                background: showVideoMatrix
                  ? 'linear-gradient(135deg, #7c3aed, #6d28d9)'
                  : 'linear-gradient(135deg, rgba(124,58,237,0.25), rgba(109,40,217,0.15))',
                border: `1px solid ${showVideoMatrix ? '#a78bfa' : 'rgba(167,139,250,0.4)'}`,
                color: showVideoMatrix ? '#ffffff' : '#c4b5fd',
                cursor: 'pointer', transition: 'all 0.15s ease',
                boxShadow: showVideoMatrix ? '0 0 14px rgba(124,58,237,0.5)' : 'none'
              }}
              title="Open the 6-camera simultaneous video grid mix"
            >
              <Grid size={13} /> Multi-Camera Mix
            </button>
          </div>
        </div>

        {/* - Row 2: Tactical Filter & Sensor Quick-Controls - */}
        <div style={{
          padding: '7px 18px',
          display: 'flex',
          alignItems: 'center',
          gap: '12px',
          borderTop: '1px solid rgba(255,255,255,0.05)',
          background: 'rgba(5, 10, 20, 0.6)',
          overflowX: 'auto',
          scrollbarWidth: 'none'
        }}>
          {/* Group 1: Map Imagery Layer Selector */}
          <div style={{ display: 'flex', alignItems: 'center', gap: '5px', flexShrink: 0 }}>
            <span style={{
              fontSize: '0.62rem',
              color: '#64748b',
              fontWeight: '800',
              display: 'flex',
              alignItems: 'center',
              gap: '4px',
              textTransform: 'uppercase',
              letterSpacing: '0.05em'
            }}>
              <Layers size={11} color="#38bdf8" /> IMAGERY:
            </span>
            <div style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: '2px',
              background: 'rgba(15, 23, 42, 0.8)',
              padding: '2px',
              borderRadius: '6px',
              border: '1px solid rgba(2, 132, 199, 0.25)'
            }}>
              {Object.entries(TILE_PROVIDERS).map(([key]) => {
                const isActive = selectedLayer === key;
                return (
                  <button
                    key={key}
                    onClick={() => setSelectedLayer(key)}
                    style={{
                      padding: '4px 8px',
                      borderRadius: '4px',
                      border: 'none',
                      fontSize: '0.66rem',
                      fontWeight: isActive ? '800' : '600',
                      background: isActive ? 'linear-gradient(135deg, #0284c7, #0369a1)' : 'transparent',
                      color: isActive ? '#ffffff' : '#94a3b8',
                      cursor: 'pointer',
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: '4px',
                      whiteSpace: 'nowrap',
                      boxShadow: isActive ? '0 0 8px rgba(2,132,199,0.5)' : 'none',
                      transition: 'all 0.15s ease'
                    }}
                  >
                    {key === 'googleHybrid' ? <><Satellite size={11} /> 4K Satellite</> :
                     key === 'esriClarity' ? <><Globe size={11} /> Clarity Aerial</> :
                     key === 'daylightRoads' ? <><MapIcon size={11} /> Daylight Roads</> :
                     <><MapPin size={11} /> OpenStreet</>}
                  </button>
                );
              })}
            </div>
          </div>

          {/* Group 2: Camera Feed Quick-Selector */}
          <div style={{ display: 'flex', alignItems: 'center', gap: '5px', flexShrink: 0 }}>
            <span style={{
              fontSize: '0.62rem',
              color: '#64748b',
              fontWeight: '800',
              display: 'flex',
              alignItems: 'center',
              gap: '4px',
              textTransform: 'uppercase',
              letterSpacing: '0.05em'
            }}>
              <Video size={11} color="#22c55e" /> CAMERAS:
            </span>
            <div style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: '3px',
              background: 'rgba(15, 23, 42, 0.8)',
              padding: '2px',
              borderRadius: '6px',
              border: '1px solid rgba(34, 197, 94, 0.25)'
            }}>
              {cameras.map(cam => {
                const isActive = selectedCamera?.id === cam.id;
                const shortLabel = cam.name.replace(/\s*\(.*\)/, '').replace('MOBILE-CAM-', '').replace('CCTV-PTZ-', 'PTZ-');
                return (
                  <button
                    key={cam.id}
                    onClick={() => handleSelectCamera(cam)}
                    style={{
                      padding: '4px 8px',
                      borderRadius: '4px',
                      border: isActive ? `1px solid ${cam.color}` : '1px solid transparent',
                      fontSize: '0.65rem',
                      fontWeight: isActive ? '800' : '600',
                      background: isActive ? `${cam.color}30` : 'transparent',
                      color: isActive ? '#ffffff' : '#94a3b8',
                      cursor: 'pointer',
                      display: 'inline-flex',
                      alignItems: 'center',
                      gap: '5px',
                      whiteSpace: 'nowrap',
                      boxShadow: isActive ? `0 0 8px ${cam.color}40` : 'none',
                      transition: 'all 0.15s ease'
                    }}
                    title={`Select & Focus: ${cam.name} (${cam.type})`}
                  >
                    {cam.type === 'DRONE' ? <Plane size={11} color={cam.color} /> : cam.type === 'CCTV' ? <Camera size={11} color={cam.color} /> : <Smartphone size={11} color={cam.color} />}
                    <span>{shortLabel}</span>
                    <span style={{
                      fontSize: '0.55rem',
                      padding: '1px 3px',
                      borderRadius: '2px',
                      background: `${cam.color}25`,
                      color: cam.color,
                      fontWeight: '800'
                    }}>
                      {cam.type}
                    </span>
                  </button>
                );
              })}
            </div>
          </div>

          {/* Group 3: Tactical Overlays */}
          <div style={{ display: 'flex', alignItems: 'center', gap: '3px', flexShrink: 0 }}>
            {[
              { label: 'Towers', active: showTowers, toggle: () => setShowTowers(v => !v), color: '#f59e0b', icon: <Radio size={11} /> },
              { label: 'Call Traces', active: showCallTraces, toggle: () => setShowCallTraces(v => !v), color: '#ec4899', icon: <PhoneCall size={11} /> },
            ].map(ctrl => (
              <button
                key={ctrl.label}
                onClick={ctrl.toggle}
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: '4px',
                  padding: '4px 8px',
                  borderRadius: '5px',
                  fontSize: '0.65rem',
                  fontWeight: '700',
                  background: ctrl.active ? `${ctrl.color}18` : 'rgba(255,255,255,0.03)',
                  border: `1px solid ${ctrl.active ? ctrl.color + '60' : 'rgba(255,255,255,0.06)'}`,
                  color: ctrl.active ? ctrl.color : '#64748b',
                  cursor: 'pointer',
                  whiteSpace: 'nowrap',
                  transition: 'all 0.15s ease'
                }}
              >
                {ctrl.icon}{ctrl.label}
              </button>
            ))}
          </div>

          {/* Group 4: Vision Mode Cycle */}
          <button
            onClick={() => setCameraMode(m => m === 'OPTICAL' ? 'THERMAL_FLIR' : m === 'THERMAL_FLIR' ? 'NIGHT_VISION' : 'OPTICAL')}
            style={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: '4px',
              padding: '4px 9px',
              borderRadius: '5px',
              fontSize: '0.65rem',
              fontWeight: '700',
              background: cameraMode !== 'OPTICAL' ? 'rgba(251,191,36,0.12)' : 'rgba(255,255,255,0.03)',
              border: `1px solid ${cameraMode !== 'OPTICAL' ? 'rgba(251,191,36,0.4)' : 'rgba(255,255,255,0.06)'}`,
              color: cameraMode === 'THERMAL_FLIR' ? '#fbbf24' : cameraMode === 'NIGHT_VISION' ? '#4ade80' : '#64748b',
              cursor: 'pointer',
              whiteSpace: 'nowrap',
              flexShrink: 0,
              transition: 'all 0.15s ease'
            }}
          >
            <Eye size={11} />
            {cameraMode === 'OPTICAL' ? 'Optical' : cameraMode === 'THERMAL_FLIR' ? '🔴 FLIR' : '🟢 Night'}
          </button>

          {/* Spacer */}
          <div style={{ flex: 1 }} />

          {/* Fullscreen Toggle */}
          <button
            onClick={toggleLargeView}
            title={isLargeView ? 'Exit Fullscreen' : 'Enter Fullscreen'}
            style={{
              display: 'flex', alignItems: 'center', justifyContent: 'center',
              width: '32px', height: '32px', borderRadius: '7px',
              background: isLargeView ? 'rgba(2,132,199,0.2)' : 'rgba(255,255,255,0.04)',
              border: `1px solid ${isLargeView ? 'rgba(2,132,199,0.5)' : 'rgba(255,255,255,0.1)'}`,
              color: isLargeView ? '#38bdf8' : '#475569',
              cursor: 'pointer', transition: 'all 0.15s'
            }}
          >
            {isLargeView ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
          </button>
        </div>
      </div>

      {/* - Main Map Canvas & Video Grid Layout - */}
      <div style={{
        display: 'grid',
        gridTemplateColumns: sidePanelOpen ? '1fr 370px' : '1fr 0px',
        flex: 1,
        minHeight: 0,
        position: 'relative',
        transition: 'grid-template-columns 0.3s ease'
      }}>

        {/* - Map Canvas Container - */}
        <div style={{ position: 'relative', width: '100%', height: '100%', overflow: 'hidden' }}>
          <MapContainer
            center={[9.082, 8.675]}
            zoom={6}
            maxZoom={TILE_PROVIDERS[selectedLayer].maxZoom}
            style={{ width: '100%', height: '100%', background: '#020617' }}
            zoomControl={false}
            attributionControl={true}
          >
            {/* Razor-Sharp 4K Satellite Layer */}
            <TileLayer
              key={selectedLayer}
              url={TILE_PROVIDERS[selectedLayer].url}
              attribution={TILE_PROVIDERS[selectedLayer].attribution}
              maxZoom={TILE_PROVIDERS[selectedLayer].maxZoom}
              maxNativeZoom={TILE_PROVIDERS[selectedLayer].maxNativeZoom}
            />

            <ZoomControl position="bottomright" />

            {/* Event & Camera Controller */}
            <MapController
              onZoomChange={setCurrentZoom}
              focusTarget={focusTarget}
              followTarget={followedTarget}
              isLargeView={isLargeView}
              sidePanelOpen={sidePanelOpen}
            />


            {/* 1. Regional Security Zones */}
            {ZONES.map(zone => (
              <Circle
                key={zone.id}
                center={[zone.lat, zone.lng]}
                radius={zone.radius}
                pathOptions={{
                  color: ZONE_COLORS[zone.risk],
                  fillColor: ZONE_COLORS[zone.risk],
                  fillOpacity: 0.08,
                  weight: 2,
                  dashArray: zone.risk === 'CRITICAL' ? '6 4' : '4 4'
                }}
              />
            ))}

            {/* 2. GSM Cellular Towers */}
            {showTowers && CELL_TOWERS.map(tow => (
              <Marker
                key={tow.id}
                position={[tow.lat, tow.lng]}
                icon={L.divIcon({
                  className: 'tower-marker',
                  iconSize: [26, 26],
                  iconAnchor: [13, 13],
                  html: `
                    <div style="
                      width: 26px;
                      height: 26px;
                      background: #0284c7;
                      border: 2px solid #ffffff;
                      border-radius: 50%;
                      display: flex;
                      align-items: center;
                      justify-content: center;
                      box-shadow: 0 2px 8px rgba(0,0,0,0.4);
                      color: #fff;
                    ">
                      <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2.5"><path d="M4.9 19.1C1 15.2 1 8.8 4.9 4.9"/><path d="M7.8 16.2c-2.3-2.3-2.3-6.1 0-8.5"/><circle cx="12" cy="12" r="2"/><path d="M16.2 7.8c2.3 2.3 2.3 6.1 0 8.5"/><path d="M19.1 4.9C23 8.8 23 15.1 19.1 19"/></svg>
                    </div>
                  `
                })}
              />
            ))}

            {/* 3. Real-Time GSM Call Tracing Lines + SS7 Arcs + Triangulation Pulses */}
            {showCallTraces && targets.map(t => {
              const tower = CELL_TOWERS.find(tow => tow.id === t.towerId);
              if (!tower) return null;
              const isActive = t.status === 'ACTIVE_CALL';
              const isLiveIntercept = liveIntercepts[t.id];
              const color = isLiveIntercept ? '#f87171' : isActive ? '#22c55e' : '#f59e0b33';
              if (!isActive && !isLiveIntercept) return null;

              return (
                <React.Fragment key={`ct-${t.id}`}>
                  {/* Primary call trace line */}
                  <Polyline
                    positions={[[t.lat, t.lng], [tower.lat, tower.lng]]}
                    pathOptions={{
                      color,
                      weight: isLiveIntercept ? 3 : 2,
                      opacity: 0.95,
                      dashArray: isLiveIntercept ? null : '8 5'
                    }}
                  />
                  {/* SS7 arc — wider dashed line showing signalling path */}
                  {isLiveIntercept && (
                    <Polyline
                      positions={[[t.lat, t.lng], [tower.lat, tower.lng]]}
                      pathOptions={{ color: '#f59e0b', weight: 6, opacity: 0.15 + (tick % 6) * 0.04, dashArray: '2 10' }}
                    />
                  )}
                  {/* Triangulation pulse ring around tower */}
                  <Circle
                    center={[tower.lat, tower.lng]}
                    radius={8000 + (tick % 8) * 1200}
                    pathOptions={{ color, fillColor: color, fillOpacity: 0.04 - (tick % 8) * 0.004, weight: 1, opacity: 0.3 }}
                  />
                </React.Fragment>
              );
            })}

            {/* 4. Connected Cameras & Drones on Map */}
            {cameras.map(cam => (
              <Marker
                key={cam.id}
                position={[cam.lat, cam.lng]}
                icon={makeCameraIcon(cam.name.split(' ')[0], cam.type, cam.isRealWebcam && isWebcamActive ? '#10b981' : cam.color)}
                eventHandlers={{
                  click: () => handleSelectCamera(cam)
                }}
              >
                <Popup>
                  <div style={{ padding: '8px', minWidth: '220px' }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <strong style={{ color: cam.color, fontSize: '13px' }}>{cam.name}</strong>
                      <span style={{ fontSize: '10px', background: `${cam.color}20`, color: cam.color, padding: '2px 6px', borderRadius: '4px', fontWeight: 'bold' }}>
                        {cam.type}
                      </span>
                    </div>
                    <div style={{ fontSize: '11px', color: '#334155', marginTop: '4px', display: 'flex', flexDirection: 'column', gap: '3px' }}>
                      <div>Protocol: <strong>{cam.protocol}</strong></div>
                      <div>Resolution: <strong>{cam.resolution}</strong></div>
                      <div>Status: <strong style={{ color: '#059669' }}>{cam.status}</strong></div>
                    </div>
                    {cam.isRealWebcam && !isWebcamActive && (
                      <button
                        onClick={startRealWebcam}
                        style={{ marginTop: '8px', width: '100%', padding: '6px', background: '#059669', color: '#fff', border: 'none', borderRadius: '4px', fontSize: '11px', fontWeight: '700', cursor: 'pointer', display: 'flex', alignItems: 'center', justifyContent: 'center', gap: '5px' }}
                      >
                        <Video size={13} /> Connect Actual Device Camera
                      </button>
                    )}
                  </div>
                </Popup>
              </Marker>
            ))}

            {/* 5. Live Moving Surveillance Targets */}
            {targets.map(t => {
              const isSelected = selectedTarget?.id === t.id;
              const markerColor = ZONE_COLORS[t.risk];
              const shape = t.type === 'VEHICLE' ? 'triangle' : 'circle';
              const isCalling = t.status === 'ACTIVE_CALL';

              return (
                <Marker
                  key={t.id}
                  position={[t.lat, t.lng]}
                  icon={makeTargetIcon(t.label, markerColor, shape, isSelected ? 36 : 28, isCalling, t.heading)}
                  eventHandlers={{
                    click: () => handleSelectTarget(t)
                  }}
                />
              );
            })}
          </MapContainer>

          {/* - Multi-Camera Live Matrix Overlay (Grid View) - */}
          {showVideoMatrix && (
            <div style={{
              position: 'absolute',
              top: '16px',
              left: '16px',
              right: '16px',
              bottom: '16px',
              background: 'rgba(2, 6, 23, 0.95)',
              backdropFilter: 'blur(12px)',
              borderRadius: '10px',
              border: '2px solid #0284c7',
              zIndex: 2000,
              display: 'flex',
              flexDirection: 'column',
              padding: '12px',
              boxShadow: '0 10px 40px rgba(0,0,0,0.8)'
            }}>
              {/* Matrix Header */}
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '10px', borderBottom: '1px solid #1e293b', paddingBottom: '8px' }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
                  <Tv size={20} color="#38bdf8" />
                  <span style={{ fontSize: '1rem', fontWeight: '800', color: '#fff' }}>
                    SENTINEL Real-Time Video Matrix — (Hardware & Edge Feeds Connected)
                  </span>
                </div>
                <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                  <button
                    onClick={isWebcamActive ? stopRealWebcam : startRealWebcam}
                    style={{
                      background: isWebcamActive ? '#16a34a' : '#0284c7',
                      color: '#fff',
                      border: 'none',
                      borderRadius: '4px',
                      padding: '4px 10px',
                      fontSize: '11px',
                      fontWeight: '800',
                      cursor: 'pointer'
                    }}
                  >
                    {isWebcamActive ? '✓ Real Cam Active' : '+ Connect Real Hardware Cam'}
                  </button>
                  <button
                    onClick={() => setShowVideoMatrix(false)}
                    style={{ background: '#e11d48', border: 'none', color: '#fff', borderRadius: '4px', padding: '4px 10px', fontWeight: '800', cursor: 'pointer' }}
                  >
                    ✕ Close Matrix
                  </button>
                </div>
              </div>

              {/* 6-Camera Live Video Grid */}
              <div style={{ flex: 1, display: 'grid', gridTemplateColumns: 'repeat(3, 1fr)', gridTemplateRows: 'repeat(2, 1fr)', gap: '12px', overflow: 'hidden' }}>
                {cameras.map(cam => {
                  const isSelected = selectedCamera?.id === cam.id;
                  return (
                    <div
                      key={cam.id}
                      onClick={() => handleSelectCamera(cam)}
                      style={{
                        background: '#07090e',
                        borderRadius: '8px',
                        border: isSelected ? `2px solid #38bdf8` : `1.5px solid ${cam.color}40`,
                        position: 'relative',
                        display: 'flex',
                        flexDirection: 'column',
                        overflow: 'hidden',
                        cursor: 'pointer',
                        boxShadow: isSelected ? `0 0 16px rgba(56,189,248,0.4)` : '0 4px 12px rgba(0,0,0,0.5)',
                        transition: 'all 0.2s ease'
                      }}
                    >
                      {/* Screen Title Bar */}
                      <div style={{
                        padding: '6px 10px',
                        background: isSelected ? 'linear-gradient(135deg, #0369a1, #0f172a)' : 'rgba(15, 23, 42, 0.95)',
                        display: 'flex',
                        justifyContent: 'space-between',
                        alignItems: 'center',
                        fontSize: '11px',
                        color: '#fff',
                        borderBottom: '1px solid rgba(255,255,255,0.08)',
                        zIndex: 2
                      }}>
                        <div style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                          <span style={{ display: 'flex', alignItems: 'center' }}>
                            {cam.type === 'DRONE' ? <Plane size={13} color={cam.color} /> : cam.type === 'CCTV' ? <Camera size={13} color={cam.color} /> : <Smartphone size={13} color={cam.color} />}
                          </span>
                          <strong style={{ color: '#f8fafc', fontSize: '0.74rem' }}>{cam.name}</strong>
                          {isSelected && (
                            <span style={{ fontSize: '0.55rem', background: '#38bdf8', color: '#020617', padding: '1px 5px', borderRadius: '3px', fontWeight: '900' }}>
                              SELECTED
                            </span>
                          )}
                        </div>

                        <span style={{ fontSize: '9px', background: `${cam.color}25`, color: cam.color, border: `1px solid ${cam.color}40`, padding: '2px 6px', borderRadius: '3px', fontWeight: 'bold' }}>
                          {cam.isRealWebcam && isWebcamActive ? 'LIVE WEBRTC' : cam.protocol.split(' ')[0]}
                        </span>
                      </div>

                      {/* Video Stream: Real Device Webcam OR Dynamic Canvas */}
                      <div style={{ flex: 1, position: 'relative', overflow: 'hidden' }}>
                        {cam.isRealWebcam && !isWebcamActive ? (
                          <div style={{
                            width: '100%', height: '100%',
                            background: 'linear-gradient(135deg, #022c22 0%, #064e3b 100%)',
                            display: 'flex', flexDirection: 'column', alignItems: 'center', justifyContent: 'center',
                            gap: '8px', padding: '16px', textAlign: 'center'
                          }}>
                            <Camera size={26} color="#34d399" />
                            <span style={{ fontSize: '11px', color: '#ecfdf5', fontWeight: '800' }}>
                              Local PC Webcam & Audio Ingest
                            </span>
                            <span style={{ fontSize: '9px', color: '#a7f3d0' }}>
                              Click to stream your computer camera into this multi-screen wall
                            </span>
                            <button
                              onClick={(e) => {
                                e.stopPropagation();
                                startRealWebcam();
                              }}
                              style={{
                                background: '#10b981', color: '#022c22', border: 'none',
                                borderRadius: '5px', padding: '5px 12px', fontSize: '10px',
                                fontWeight: '800', cursor: 'pointer', display: 'flex', alignItems: 'center', gap: '5px',
                                boxShadow: '0 2px 8px rgba(0,0,0,0.3)'
                              }}
                            >
                              <Camera size={12} /> Turn ON PC Webcam & Audio
                            </button>
                          </div>
                        ) : cam.isRealWebcam && isWebcamActive ? (
                          <video
                            ref={matrixVideoRef}
                            autoPlay
                            playsInline
                            muted
                            style={{ width: '100%', height: '100%', objectFit: 'cover', display: 'block' }}
                          />
                        ) : (
                          <AnimatedVideoFeed
                            camera={cam}
                            mode={cam.type === 'DRONE' && cam.id.includes('02') ? 'THERMAL_FLIR' : 'OPTICAL'}
                          />
                        )}

                        {/* Top Left Readout */}
                        <div style={{
                          position: 'absolute',
                          top: 6,
                          left: 8,
                          fontSize: '9px',
                          color: '#22c55e',
                          fontFamily: 'monospace',
                          zIndex: 2,
                          background: 'rgba(0,0,0,0.65)',
                          padding: '2px 6px',
                          borderRadius: '3px',
                          border: '1px solid rgba(34,197,94,0.3)'
                        }}>
                          {cam.isRealWebcam && isWebcamActive ? 'REAL WEBCAM 60FPS' : `RES: ${cam.resolution.split(' ')[0]}`}
                        </div>

                        {/* Top Right Live Indicator */}
                        <div style={{
                          position: 'absolute',
                          top: 6,
                          right: 8,
                          fontSize: '9px',
                          color: '#ef4444',
                          fontWeight: 'bold',
                          fontFamily: 'monospace',
                          zIndex: 2,
                          background: 'rgba(0,0,0,0.65)',
                          padding: '2px 6px',
                          borderRadius: '3px',
                          border: '1px solid rgba(239,68,68,0.3)'
                        }}>
                          ● LIVE FEED
                        </div>

                        {/* Bottom Actions Bar */}
                        <div style={{
                          position: 'absolute',
                          bottom: 6,
                          left: 8,
                          right: 8,
                          display: 'flex',
                          justifyContent: 'space-between',
                          alignItems: 'center',
                          zIndex: 2
                        }}>
                          <button
                            onClick={(e) => {
                              e.stopPropagation();
                              handleSelectCamera(cam, 'expanded');
                              setShowVideoMatrix(false);
                            }}
                            style={{
                              background: 'linear-gradient(135deg, #0284c7, #0369a1)',
                              color: '#ffffff',
                              border: '1px solid #38bdf8',
                              borderRadius: '4px',
                              padding: '3px 9px',
                              fontSize: '10px',
                              fontWeight: '800',
                              cursor: 'pointer',
                              display: 'flex',
                              alignItems: 'center',
                              gap: '4px',
                              boxShadow: '0 2px 8px rgba(0,0,0,0.5)'
                            }}
                            title="Expand this camera to full theater player"
                          >
                            <Maximize2 size={11} /> Expand Screen
                          </button>

                          <button
                            onClick={(e) => {
                              e.stopPropagation();
                              handleSelectCamera(cam);
                            }}
                            style={{
                              background: isSelected ? '#22c55e' : 'rgba(0,0,0,0.65)',
                              color: isSelected ? '#020617' : '#94a3b8',
                              border: `1px solid ${isSelected ? '#22c55e' : 'rgba(255,255,255,0.2)'}`,
                              borderRadius: '4px',
                              padding: '3px 8px',
                              fontSize: '9px',
                              fontWeight: '800',
                              cursor: 'pointer'
                            }}
                          >
                            {isSelected ? '✓ Active Feed' : 'Select'}
                          </button>
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {/* Floating Picture-in-Picture: Live Drone / Camera Gimbal Viewport */}
          {!showVideoMatrix && selectedCamera && isPipVisible && (
            <div style={{
              position: 'absolute',
              ...(pipSize === 'compact' ? {
                bottom: '16px',
                left: '16px',
                width: '360px',
                height: '240px',
                maxWidth: 'calc(100% - 32px)',
                maxHeight: 'calc(100% - 32px)'
              } : pipSize === 'expanded' ? {
                bottom: '16px',
                left: '16px',
                width: '640px',
                height: '420px',
                maxWidth: 'calc(100% - 32px)',
                maxHeight: 'calc(100% - 32px)'
              } : {
                top: '20px',
                bottom: '20px',
                left: '20px',
                right: '20px'
              }),
              background: '#020617',
              borderRadius: pipSize === 'cinema' ? '12px' : '8px',
              border: `2px solid ${selectedCamera.color}`,
              boxShadow: pipSize === 'cinema' ? '0 20px 60px rgba(0,0,0,0.95), 0 0 40px rgba(2,132,199,0.3)' : '0 8px 30px rgba(0,0,0,0.8), 0 0 20px rgba(2,132,199,0.2)',
              zIndex: pipSize === 'cinema' ? 1500 : 1000,
              overflow: 'hidden',
              display: 'flex',
              flexDirection: 'column',
              transition: 'all 0.25s cubic-bezier(0.16, 1, 0.3, 1)'
            }}>
              {/* Drone / Camera Header with Cycling & Expansion */}
              <div style={{
                padding: '6px 10px',
                background: 'linear-gradient(135deg, rgba(15, 23, 42, 0.98), rgba(30, 41, 59, 0.95))',
                display: 'flex',
                justifyContent: 'space-between',
                alignItems: 'center',
                borderBottom: '1px solid rgba(255,255,255,0.08)',
                zIndex: 3
              }}>
                {/* Left: Prev / Next Camera Navigation + Camera Label */}
                <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '2px', background: 'rgba(0,0,0,0.5)', borderRadius: '5px', padding: '1px', border: '1px solid rgba(255,255,255,0.1)' }}>
                    <button
                      onClick={() => handleCycleCamera(-1)}
                      title="Previous Camera"
                      style={{ background: 'transparent', border: 'none', color: '#38bdf8', cursor: 'pointer', padding: '3px 4px', display: 'flex', alignItems: 'center' }}
                    >
                      <ChevronLeft size={14} />
                    </button>
                    <button
                      onClick={() => handleCycleCamera(1)}
                      title="Next Camera"
                      style={{ background: 'transparent', border: 'none', color: '#38bdf8', cursor: 'pointer', padding: '3px 4px', display: 'flex', alignItems: 'center' }}
                    >
                      <ChevronRight size={14} />
                    </button>
                  </div>

                  <div style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                    <span style={{ display: 'flex', alignItems: 'center' }}>
                      {selectedCamera.type === 'DRONE' ? <Plane size={14} color={selectedCamera.color} /> : selectedCamera.type === 'CCTV' ? <Camera size={14} color={selectedCamera.color} /> : <Smartphone size={14} color={selectedCamera.color} />}
                    </span>
                    <strong style={{ fontSize: '0.78rem', color: '#f8fafc', letterSpacing: '0.02em' }}>
                      {selectedCamera.name}
                    </strong>
                    <span style={{
                      fontSize: '0.58rem',
                      fontWeight: '800',
                      background: `${selectedCamera.color}25`,
                      color: selectedCamera.color,
                      border: `1px solid ${selectedCamera.color}40`,
                      padding: '1px 5px',
                      borderRadius: '4px'
                    }}>
                      {selectedCamera.type}
                    </span>
                  </div>
                </div>

                {/* Right: Expand / Size Switchers & Live Connect */}
                <div style={{ display: 'flex', alignItems: 'center', gap: '5px' }}>
                  {selectedCamera.isRealWebcam && (
                    <button
                      onClick={isWebcamActive ? stopRealWebcam : startRealWebcam}
                      style={{
                        background: isWebcamActive ? '#dc2626' : '#059669',
                        color: '#fff',
                        border: 'none',
                        borderRadius: '4px',
                        padding: '3px 7px',
                        fontSize: '0.62rem',
                        fontWeight: '800',
                        cursor: 'pointer',
                        display: 'flex', alignItems: 'center', gap: '4px'
                      }}
                    >
                      {isWebcamActive ? <MicOff size={10} /> : <Camera size={10} />}
                      {isWebcamActive ? 'Stop Cam' : 'Start Real Cam'}
                    </button>
                  )}

                  {/* Size Expansion Buttons */}
                  <div style={{ display: 'flex', background: 'rgba(0,0,0,0.5)', padding: '2px', borderRadius: '5px', border: '1px solid rgba(255,255,255,0.1)' }}>
                    <button
                      onClick={() => setPipSize('compact')}
                      title="Compact View (360x240)"
                      style={{
                        background: pipSize === 'compact' ? '#0284c7' : 'transparent',
                        color: pipSize === 'compact' ? '#fff' : '#94a3b8',
                        border: 'none', borderRadius: '3px', padding: '3px 7px', fontSize: '0.60rem', fontWeight: '700', cursor: 'pointer'
                      }}
                    >
                      Compact
                    </button>
                    <button
                      onClick={() => setPipSize('expanded')}
                      title="Expanded View (640x420)"
                      style={{
                        background: pipSize === 'expanded' ? '#0284c7' : 'transparent',
                        color: pipSize === 'expanded' ? '#fff' : '#94a3b8',
                        border: 'none', borderRadius: '3px', padding: '3px 7px', fontSize: '0.60rem', fontWeight: '700', cursor: 'pointer'
                      }}
                    >
                      Expanded
                    </button>
                    <button
                      onClick={() => setPipSize('cinema')}
                      title="Cinema Theater View (Full Overlay)"
                      style={{
                        background: pipSize === 'cinema' ? '#7c3aed' : 'transparent',
                        color: pipSize === 'cinema' ? '#fff' : '#94a3b8',
                        border: 'none', borderRadius: '3px', padding: '3px 7px', fontSize: '0.60rem', fontWeight: '700', cursor: 'pointer',
                        display: 'flex', alignItems: 'center', gap: '3px'
                      }}
                    >
                      <Maximize2 size={10} /> Theater
                    </button>
                  </div>

                  <button
                    onClick={() => setShowVideoMatrix(true)}
                    title="Switch to 6-Camera Matrix Grid"
                    style={{ background: 'rgba(124,58,237,0.2)', border: '1px solid #7c3aed', color: '#c4b5fd', borderRadius: '4px', padding: '3px 7px', fontSize: '0.62rem', fontWeight: '700', cursor: 'pointer', display: 'flex', alignItems: 'center', gap: '3px' }}
                  >
                    <Grid size={11} /> Matrix
                  </button>

                  <button
                    onClick={() => setIsPipVisible(false)}
                    title="Hide Floating Camera"
                    style={{ background: 'rgba(255,255,255,0.05)', border: 'none', color: '#94a3b8', borderRadius: '4px', padding: '3px 5px', cursor: 'pointer', display: 'flex', alignItems: 'center' }}
                  >
                    <X size={13} />
                  </button>
                </div>
              </div>

              {/* Real Webcam Stream OR Animated Canvas Viewport with Telemetry HUD */}
              <div style={{ flex: 1, position: 'relative', overflow: 'hidden' }}>
                {selectedCamera.isRealWebcam && isWebcamActive ? (
                  <video
                    ref={videoRef}
                    autoPlay
                    playsInline
                    muted
                    style={{ width: '100%', height: '100%', objectFit: 'cover', display: 'block' }}
                  />
                ) : (
                  <AnimatedVideoFeed
                    camera={selectedCamera}
                    mode={cameraMode}
                  />
                )}

                {/* Top Left HUD: Resolution + Protocol */}
                <div style={{
                  position: 'absolute',
                  top: 8,
                  left: 10,
                  fontSize: pipSize === 'cinema' ? '11px' : '9px',
                  color: '#22c55e',
                  fontFamily: 'monospace',
                  background: 'rgba(0,0,0,0.6)',
                  padding: '2px 6px',
                  borderRadius: '3px',
                  border: '1px solid rgba(34,197,94,0.3)',
                  zIndex: 2
                }}>
                  {selectedCamera.isRealWebcam && isWebcamActive ? 'REAL HARDWARE FEED (WEBRTC 60FPS)' : `RES: ${selectedCamera.resolution} | PROTOCOL: ${selectedCamera.protocol}`}
                </div>

                {/* Top Right HUD: GPS Coordinates & Altitude */}
                <div style={{
                  position: 'absolute',
                  top: 8,
                  right: 10,
                  fontSize: pipSize === 'cinema' ? '11px' : '9px',
                  color: '#38bdf8',
                  fontFamily: 'monospace',
                  background: 'rgba(0,0,0,0.6)',
                  padding: '2px 6px',
                  borderRadius: '3px',
                  border: '1px solid rgba(56,189,248,0.3)',
                  zIndex: 2
                }}>
                  LAT {selectedCamera.lat.toFixed(4)}°N LNG {selectedCamera.lng.toFixed(4)}°E | ALT: {selectedCamera.altM}m MSL
                </div>

                {/* Bottom Left HUD: Zoom + Azimuth + Battery */}
                <div style={{
                  position: 'absolute',
                  bottom: 8,
                  left: 10,
                  fontSize: pipSize === 'cinema' ? '11px' : '9px',
                  color: '#fbbf24',
                  fontFamily: 'monospace',
                  background: 'rgba(0,0,0,0.6)',
                  padding: '2px 6px',
                  borderRadius: '3px',
                  border: '1px solid rgba(251,191,36,0.3)',
                  zIndex: 2
                }}>
                  ZOOM: {selectedCamera.zoom} | AZ: {Math.round(selectedCamera.heading)}° | BATTERY: {selectedCamera.battery}%
                </div>

                {/* Bottom Right HUD: REC Indicator */}
                <div style={{
                  position: 'absolute',
                  bottom: 8,
                  right: 10,
                  fontSize: pipSize === 'cinema' ? '11px' : '9px',
                  color: '#ef4444',
                  fontWeight: 'bold',
                  fontFamily: 'monospace',
                  background: 'rgba(0,0,0,0.6)',
                  padding: '2px 6px',
                  borderRadius: '3px',
                  border: '1px solid rgba(239,68,68,0.3)',
                  zIndex: 2
                }}>
                  ● REC 00:{String(tick % 60).padStart(2, '0')}s
                </div>

                {/* Detected Objects Overlay (on expanded / cinema views) */}
                {pipSize !== 'compact' && selectedCamera.detectedObjects?.length > 0 && (
                  <div style={{
                    position: 'absolute',
                    bottom: 34,
                    left: 10,
                    display: 'flex',
                    gap: '4px',
                    zIndex: 2
                  }}>
                    {selectedCamera.detectedObjects.map((obj, i) => (
                      <span key={i} style={{
                        fontSize: '9px',
                        background: 'rgba(2,132,199,0.75)',
                        color: '#fff',
                        padding: '2px 6px',
                        borderRadius: '3px',
                        border: '1px solid #38bdf8',
                        fontWeight: '700'
                      }}>
                        🎯 {obj}
                      </span>
                    ))}
                  </div>
                )}
              </div>
            </div>
          )}

          {/* Toggle Right Panel Arrow Button */}
          <button
            onClick={() => setSidePanelOpen(v => !v)}
            style={{
              position: 'absolute',
              top: '12px',
              right: '12px',
              zIndex: 1000,
              background: '#ffffff',
              border: '1px solid #cbd5e1',
              borderRadius: '6px',
              padding: '6px',
              cursor: 'pointer',
              boxShadow: '0 2px 6px rgba(0,0,0,0.1)'
            }}
            title={sidePanelOpen ? 'Collapse Tactical Panel' : 'Expand Tactical Panel'}
          >
            {sidePanelOpen ? <ChevronRight size={16} /> : <ChevronLeft size={16} />}
          </button>
        </div>

        {/* - Right Tactical HUD & Multi-Sensor Panel - */}
        {sidePanelOpen && (
          <div style={{
            background: '#ffffff',
            borderLeft: '1px solid #cbd5e1',
            display: 'flex',
            flexDirection: 'column',
            gap: '8px',
            padding: '10px',
            overflow: 'hidden',
            boxShadow: '-2px 0 10px rgba(0,0,0,0.06)'
          }}>

            {/* 1. Active Call Wiretap & Audio Intercept */}
            {activeCallWiretap && (
              <div style={{
                background: '#f0fdf4',
                border: '1.5px solid #22c55e',
                borderRadius: '8px',
                padding: '9px',
                display: 'flex',
                flexDirection: 'column',
                gap: '5px'
              }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                    <PhoneCall size={14} color="#16a34a" />
                    <span style={{ fontSize: '11px', fontWeight: '800', color: '#15803d' }}>
                      GSM CALL WIRETAP INTERCEPT
                    </span>
                  </div>
                  <span style={{
                    background: '#22c55e',
                    color: '#fff',
                    fontSize: '9px',
                    fontWeight: '800',
                    padding: '1px 5px',
                    borderRadius: '4px'
                  }}>
                    LIVE 00:{String(activeCallWiretap.callDuration).padStart(2, '0')}s
                  </span>
                </div>

                <div style={{ fontSize: '10px', color: '#334155', display: 'flex', flexDirection: 'column', gap: '2px' }}>
                  <div>Source: <strong style={{ color: '#0f172a' }}>{activeCallWiretap.phone} ({activeCallWiretap.label})</strong></div>
                  <div>Dialed: <strong style={{ color: '#0f172a' }}>{activeCallWiretap.callPartner || 'Direct Line'}</strong></div>
                  <div>IMSI / IMEI: <span style={{ fontFamily: 'monospace' }}>{activeCallWiretap.imsi.substring(0,8)}... / {activeCallWiretap.imei}</span></div>
                </div>

                {/* Real-Time Audio Equalizer Bars (driven by real mic if active, else telemetry) */}
                <div style={{
                  height: '24px',
                  background: '#052e16',
                  borderRadius: '4px',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-around',
                  padding: '0 4px',
                  overflow: 'hidden'
                }}>
                  {[4, 14, 8, 22, 18, 12, 20, 9, 16, 24, 7, 19, 11, 15, 23, 10, 18].map((h, idx) => (
                    <div
                      key={idx}
                      style={{
                        width: '2px',
                        height: isMicActive ? `${Math.min(22, (audioLevel * (idx + 1)) % 22 + 4)}px` : `${(h * ((tick % 3) + 1)) % 22 + 4}px`,
                        background: '#4ade80',
                        borderRadius: '1px',
                        transition: 'height 0.1s ease'
                      }}
                    />
                  ))}
                </div>

                {/* Speech Transcript */}
                <div style={{
                  background: '#ffffff',
                  border: '1px solid #bbf7d0',
                  borderRadius: '4px',
                  padding: '6px',
                  fontSize: '10px',
                  color: '#1e293b',
                  fontStyle: 'italic',
                  lineHeight: 1.3
                }}>
                  {activeCallWiretap.transcript}
                </div>
              </div>
            )}

            {/* 2. Connected Camera Feeds Switcher */}
            <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: '0.70rem', fontWeight: '800', textTransform: 'uppercase', color: '#64748b' }}>
                  Connected Edge Cameras ({cameras.length})
                </span>
                <button
                  onClick={() => setShowVideoMatrix(true)}
                  style={{ background: 'transparent', border: 'none', color: '#0284c7', fontSize: '0.68rem', fontWeight: '700', cursor: 'pointer' }}
                >
                  [Open Matrix Grid]
                </button>
              </div>

              <div style={{ display: 'flex', flexDirection: 'column', gap: '4px', maxHeight: '160px', overflowY: 'auto' }}>
                {cameras.map(cam => {
                  const isSelected = selectedCamera?.id === cam.id;
                  return (
                    <div
                      key={cam.id}
                      onClick={() => handleSelectCamera(cam)}
                      style={{
                        padding: '6px 8px',
                        borderRadius: '6px',
                        cursor: 'pointer',
                        background: isSelected ? `${cam.color}15` : '#f8fafc',
                        border: `1.5px solid ${isSelected ? cam.color : '#e2e8f0'}`,
                        display: 'flex',
                        justifyContent: 'space-between',
                        alignItems: 'center',
                        transition: 'all 0.15s'
                      }}
                    >
                      <div style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
                        <span style={{ display: 'flex', alignItems: 'center' }}>
                          {cam.type === 'DRONE' ? <Plane size={13} color={cam.color} /> : cam.type === 'CCTV' ? <Camera size={13} color={cam.color} /> : <Smartphone size={13} color={cam.color} />}
                        </span>
                        <div>
                          <div style={{ fontSize: '0.72rem', fontWeight: '800', color: '#0f172a', display: 'flex', alignItems: 'center', gap: '4px' }}>
                            {cam.name}
                            {isSelected && <span style={{ fontSize: '0.58rem', background: cam.color, color: '#fff', padding: '1px 4px', borderRadius: '3px' }}>ACTIVE</span>}
                          </div>
                          <div style={{ fontSize: '0.62rem', color: '#64748b' }}>
                            {cam.type === 'DRONE' ? `Alt: ${cam.altM}m · Bat: ${cam.battery}%` : cam.protocol}
                          </div>
                        </div>
                      </div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: '4px' }}>
                        <button
                          onClick={(e) => {
                            e.stopPropagation();
                            handleSelectCamera(cam, 'expanded');
                          }}
                          style={{
                            background: isSelected ? cam.color : 'rgba(2,132,199,0.1)',
                            color: isSelected ? '#fff' : '#0284c7',
                            border: `1px solid ${isSelected ? cam.color : 'rgba(2,132,199,0.3)'}`,
                            borderRadius: '4px',
                            padding: '2px 6px',
                            fontSize: '0.60rem',
                            fontWeight: '800',
                            cursor: 'pointer'
                          }}
                        >
                          Expand
                        </button>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>

            {/* 3. Tracked Targets Queue */}
            <div style={{ flex: 1, overflowY: 'auto', display: 'flex', flexDirection: 'column', gap: '4px', borderTop: '1px solid #e2e8f0', paddingTop: '6px' }}>
              <span style={{ fontSize: '0.70rem', fontWeight: '800', textTransform: 'uppercase', color: '#64748b' }}>
                Target Entities ({filteredTargets.length})
              </span>

              {filteredTargets.map(t => {
                const isSelected = selectedTarget?.id === t.id;
                const markerColor = ZONE_COLORS[t.risk];
                const liveT = targets.find(x => x.id === t.id) || t;
                const isCalling = t.status === 'ACTIVE_CALL';

                return (
                  <div
                    key={t.id}
                    onClick={() => handleSelectTarget(liveT)}
                    style={{
                      padding: '6px 8px',
                      borderRadius: '5px',
                      cursor: 'pointer',
                      background: isSelected ? '#f0f9ff' : '#f8fafc',
                      border: `1.5px solid ${isSelected ? '#0284c7' : isCalling ? '#86efac' : '#e2e8f0'}`,
                      transition: 'all 0.15s ease'
                    }}
                  >
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: '5px' }}>
                        <div style={{ width: 7, height: 7, borderRadius: '50%', background: markerColor }} />
                        <span style={{ fontWeight: '800', fontSize: '0.74rem', color: '#0f172a', fontFamily: 'monospace' }}>
                          {t.label}
                        </span>
                        {isCalling && <PhoneCall size={11} color="#ef4444" />}
                      </div>
                      <span style={{ fontSize: '0.60rem', fontWeight: '800', color: markerColor, background: `${markerColor}15`, padding: '1px 4px', borderRadius: '3px' }}>
                        {t.risk}
                      </span>
                    </div>

                    <div style={{ display: 'flex', justifyContent: 'space-between', marginTop: '2px', fontSize: '0.64rem', color: '#475569' }}>
                      <span>{t.phone}</span>
                      <strong style={{ color: '#0284c7' }}>{(t.confidence * 100).toFixed(0)}% Match</strong>
                    </div>
                  </div>
                );
              })}
            </div>

            {/* 4. Real-Time Activity Stream */}
            <div style={{
              height: '130px',
              borderTop: '1px solid #e2e8f0',
              paddingTop: '6px',
              display: 'flex',
              flexDirection: 'column',
              gap: '4px',
              overflow: 'hidden'
            }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span style={{ fontSize: '0.68rem', fontWeight: '800', textTransform: 'uppercase', color: '#64748b' }}>
                  Live Multi-Sensor Mesh Activity
                </span>
                <span style={{ background: '#dcfce7', color: '#15803d', fontSize: '0.60rem', padding: '1px 4px', borderRadius: '3px', fontWeight: '800' }}>
                  {activityFeed.length} Events
                </span>
              </div>

              <div style={{ overflowY: 'auto', flex: 1, display: 'flex', flexDirection: 'column', gap: '3px' }}>
                {activityFeed.map((act, idx) => (
                  <div
                    key={act.id}
                    onClick={() => handleSelectTarget(act.target)}
                    style={{
                      padding: '4px 6px',
                      borderRadius: '4px',
                      background: idx === 0 ? '#f0fdf4' : '#f8fafc',
                      border: `1px solid ${idx === 0 ? '#bbf7d0' : '#e2e8f0'}`,
                      fontSize: '0.64rem',
                      cursor: 'pointer'
                    }}
                  >
                    <div style={{ display: 'flex', justifyContent: 'space-between', color: '#0f172a', fontWeight: '700' }}>
                      <span>{act.target.label}</span>
                      <span style={{ color: '#94a3b8', fontSize: '0.58rem' }}>{act.time}</span>
                    </div>
                    <div style={{ color: '#334155', fontSize: '0.62rem', marginTop: '1px' }}>{act.text}</div>
                  </div>
                ))}
              </div>
            </div>

          </div>
        )}

      </div>

    </div>
  );
}
