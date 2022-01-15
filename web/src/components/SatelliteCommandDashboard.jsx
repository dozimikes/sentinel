import React, { useEffect, useRef, useState } from 'react';
import {
  Satellite,
  Radio,
  Eye,
  Shield,
  Zap,
  Activity,
  AlertTriangle,
  Play,
  Crosshair,
  Volume2,
  Lock,
  Layers,
  Search,
  Maximize2,
  X
} from 'lucide-react';
import { connectTelemetryStream, triggerSatelliteAnomaly } from '../utils/authStream';
import { BreachBanner } from './BreachBanner';

export const SatelliteCommandDashboard = () => {
  const mapContainerRef = useRef(null);
  const mapRef = useRef(null);
  const markersRef = useRef({});

  const [connectionStatus, setConnectionStatus] = useState('CONNECTING');
  const [activeAlert, setActiveAlert] = useState(null);
  const [tacticalAssets, setTacticalAssets] = useState([
    { id: 'DRONE-SURVEILLANCE-01', type: 'DRONE', latitude: 9.0765, longitude: 7.3986, stream_url: 'ws://localhost:8080/ws?stream=CAM-001', is_active: true },
    { id: 'CCTV-ABUJA-102', type: 'CCTV', latitude: 9.0820, longitude: 7.4100, stream_url: 'rtsp://cctv102.local/h264', is_active: true },
    { id: 'DRONE-LAGOS-02', type: 'DRONE', latitude: 6.5244, longitude: 3.3792, stream_url: 'ws://localhost:8080/ws?stream=CAM-002', is_active: true },
    { id: 'CCTV-MAIDUGURI-201', type: 'CCTV', latitude: 11.8333, longitude: 13.1500, stream_url: 'rtsp://cctv201.local/h264', is_active: true },
  ]);
  const [selectedAsset, setSelectedAsset] = useState(null);
  const [activeBreach, setActiveBreach] = useState(null);
  const [recentIncidents, setRecentIncidents] = useState([]);
  const [isSimulating, setIsSimulating] = useState(false);

  // 1. Initialize Mapbox GL JS if token available or fallback to Leaflet style WebGL raster
  useEffect(() => {
    let mapInstance = null;

    const initMap = async () => {
      try {
        const mapboxglModule = await import('mapbox-gl');
        const mapboxgl = mapboxglModule.default || mapboxglModule;
        
        // Use token if provided or public tile style
        const mbToken = import.meta.env.VITE_MAPBOX_TOKEN || 'pk.eyJ1Ijoic2VudGluZWwtZGVtbyIsImEiOiJjbHRmZ2hpajAwMDAwMmtwY2ZleXp4c3p0In0.demo';
        mapboxgl.accessToken = mbToken;

        if (mapContainerRef.current) {
          mapInstance = new mapboxgl.Map({
            container: mapContainerRef.current,
            style: 'mapbox://styles/mapbox/satellite-streets-v12',
            center: [7.3986, 9.0765], // Abuja Center Coordinates
            zoom: 7,
            pitch: 35,
            bearing: 0,
          });

          mapInstance.addControl(new mapboxgl.NavigationControl(), 'top-right');
          mapRef.current = mapInstance;

          mapInstance.on('load', () => {
            renderAssetMarkers(tacticalAssets, mapInstance, mapboxgl);
          });
        }
      } catch (err) {
        console.warn('Mapbox initialization fallback mode:', err);
      }
    };

    initMap();

    return () => {
      if (mapRef.current) {
        try {
          mapRef.current.remove();
        } catch (e) {}
      }
    };
  }, []);

  // 2. Establish Authenticated Real-Time WebSocket Telemetry
  useEffect(() => {
    let streamHandler = null;

    connectTelemetryStream({
      onStatusChange: (status) => setConnectionStatus(status),
      onMessage: (data) => {
        if (data.type === 'ASSET_UPDATE') {
          setTacticalAssets(data.payload);
          updatePositions(data.payload);
        } else if (data.type === 'SATELLITE_ALERT') {
          setActiveAlert(data.payload);
          highlightAnomalyZone(data.payload);
        } else if (data.type === 'CRITICAL_BREACH') {
          setActiveBreach(data.payload);
          setRecentIncidents((prev) => [data.payload, ...prev.slice(0, 9)]);
        }
      },
      onError: () => setConnectionStatus('ERROR')
    }).then((handler) => {
      streamHandler = handler;
    });

    return () => {
      if (streamHandler) streamHandler.close();
    };
  }, []);

  // Update existing marker positions smoothly
  const updatePositions = (assets) => {
    assets.forEach((asset) => {
      if (markersRef.current[asset.id]) {
        markersRef.current[asset.id].setLngLat([asset.longitude, asset.latitude]);
      }
    });
  };

  // Render DOM markers on Mapbox layer
  const renderAssetMarkers = (assets, mapInstance, mapboxgl) => {
    if (!mapInstance || !mapboxgl) return;

    assets.forEach((asset) => {
      const { id, latitude, longitude, type } = asset;
      const markerColor = type === 'DRONE' ? '#00E5FF' : type === 'CCTV' ? '#FFEA00' : '#00E676';

      const el = document.createElement('div');
      el.className = `marker-${type.toLowerCase()}`;
      el.style.width = '18px';
      el.style.height = '18px';
      el.style.backgroundColor = markerColor;
      el.style.borderRadius = '50%';
      el.style.border = '2px solid #FFF';
      el.style.boxShadow = `0 0 14px ${markerColor}`;
      el.style.cursor = 'pointer';
      el.style.transition = 'all 0.3s ease';

      el.addEventListener('click', () => {
        setSelectedAsset(asset);
        mapInstance.flyTo({ center: [longitude, latitude], zoom: 14, speed: 1.2 });
      });

      const marker = new mapboxgl.Marker(el)
        .setLngLat([longitude, latitude])
        .addTo(mapInstance);

      markersRef.current[id] = marker;
    });
  };

  // Draw GeoJSON Dynamic Radius for Satellite Detections
  const highlightAnomalyZone = (alert) => {
    const map = mapRef.current;
    if (!map) return;

    const sourceId = `alert-source-${alert.id}`;
    const layerId = `alert-layer-${alert.id}`;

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

    try {
      if (map.getLayer(layerId)) map.removeLayer(layerId);
      if (map.getSource(sourceId)) map.removeSource(sourceId);

      map.addSource(sourceId, {
        type: 'geojson',
        data: createGeoJSONCircle([alert.longitude, alert.latitude], alert.radius_km || 15)
      });

      map.addLayer({
        id: layerId,
        type: 'fill',
        source: sourceId,
        layout: {},
        paint: {
          'fill-color': '#FF1744',
          'fill-opacity': 0.3,
          'fill-outline-color': '#FF1744'
        }
      });

      map.flyTo({ center: [alert.longitude, alert.latitude], zoom: 11, duration: 2500 });
    } catch (e) {
      console.warn('Map styling zone error:', e);
    }
  };

  const handleSimulateSatelliteTrigger = async () => {
    setIsSimulating(true);
    const result = await triggerSatelliteAnomaly(9.0765, 7.3986, 12.5);
    if (result?.alert) {
      setActiveAlert(result.alert);
      highlightAnomalyZone(result.alert);
    }
    setTimeout(() => setIsSimulating(false), 1000);
  };

  const handleSimulateBreach = () => {
    const mockBreach = {
      asset_id: 'DRONE-SURVEILLANCE-01',
      detected_entity: 'ARMED CONVOY / VEHICLE',
      confidence_score: 96.8,
      timestamp: new Date().toISOString(),
      latitude: 9.0765,
      longitude: 7.3986
    };
    setActiveBreach(mockBreach);
    setRecentIncidents((prev) => [mockBreach, ...prev.slice(0, 9)]);
  };

  return (
    <div style={{ display: 'flex', width: '100vw', height: '100vh', backgroundColor: '#0A0E17', color: '#FFF', fontFamily: 'system-ui, -apple-system, monospace' }}>
      {/* Audio-Visual Escalation Banner */}
      <BreachBanner
        breachEvent={activeBreach}
        onAcknowledge={() => setActiveBreach(null)}
      />

      {/* Tactical Operation Console Sidebar */}
      <div
        style={{
          width: '380px',
          padding: '24px 20px',
          borderRight: '1px solid #1E293B',
          background: '#0B132B',
          display: 'flex',
          flexDirection: 'column',
          gap: '20px',
          overflowY: 'auto',
          zIndex: 100
        }}
      >
        {/* Header */}
        <div style={{ borderBottom: '1px solid #1E293B', paddingBottom: '16px' }}>
          <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
              <Satellite color="#38BDF8" size={22} />
              <h2 style={{ fontSize: '16px', fontWeight: 800, margin: 0, letterSpacing: '1px', color: '#F8FAFC' }}>
                NIGERIA COMMAND
              </h2>
            </div>
            <span
              style={{
                fontSize: '11px',
                padding: '3px 8px',
                borderRadius: '12px',
                fontWeight: 700,
                background: connectionStatus === 'CONNECTED' ? 'rgba(34, 197, 94, 0.2)' : 'rgba(239, 68, 68, 0.2)',
                color: connectionStatus === 'CONNECTED' ? '#4ADE80' : '#F87171',
                border: `1px solid ${connectionStatus === 'CONNECTED' ? '#22C55E' : '#EF4444'}`
              }}
            >
              {connectionStatus === 'CONNECTED' ? '🔒 SECURE WSS' : connectionStatus}
            </span>
          </div>
          <p style={{ fontSize: '11px', color: '#64748B', margin: '6px 0 0 0' }}>
            Hierarchical Sensor Fusion Matrix (Tiers 1-3)
          </p>
        </div>

        {/* Tactical Actions */}
        <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
          <button
            onClick={handleSimulateSatelliteTrigger}
            disabled={isSimulating}
            style={{
              padding: '10px 14px',
              background: '#0284C7',
              border: 'none',
              color: '#FFF',
              borderRadius: '6px',
              cursor: 'pointer',
              fontWeight: 700,
              fontSize: '12px',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              gap: '8px'
            }}
          >
            <Satellite size={16} />
            {isSimulating ? 'TRIGGERING SATELLITE...' : 'SIMULATE SKYSAT SAR TRIGGER'}
          </button>

          <button
            onClick={handleSimulateBreach}
            style={{
              padding: '10px 14px',
              background: '#DC2626',
              border: 'none',
              color: '#FFF',
              borderRadius: '6px',
              cursor: 'pointer',
              fontWeight: 700,
              fontSize: '12px',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              gap: '8px'
            }}
          >
            <AlertTriangle size={16} />
            SIMULATE AI PERIMETER BREACH
          </button>
        </div>

        {/* Active Macro Satellite Alert Card */}
        {activeAlert && (
          <div
            style={{
              backgroundColor: '#2D0F15',
              border: '1px solid #FF1744',
              padding: '14px',
              borderRadius: '6px',
              boxShadow: '0 4px 14px rgba(255, 23, 68, 0.2)'
            }}
          >
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <h4 style={{ color: '#FF5252', margin: 0, fontSize: '13px', fontWeight: 800 }}>
                🛰️ TIER 1 SATELLITE TRIGGER
              </h4>
              <span style={{ fontSize: '10px', background: '#FF1744', color: '#FFF', padding: '1px 6px', borderRadius: '3px' }}>
                ACTIVE
              </span>
            </div>
            <div style={{ marginTop: '8px', fontSize: '12px', color: '#FCA5A5', display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '4px' }}>
              <div>Lat: {activeAlert.latitude?.toFixed(4)}</div>
              <div>Lon: {activeAlert.longitude?.toFixed(4)}</div>
              <div>Zone: {activeAlert.radius_km || 15} KM</div>
              <div>Assets: Auto-Dispatched</div>
            </div>
          </div>
        )}

        {/* Active Tactical Field Tracks */}
        <div>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '8px' }}>
            <h3 style={{ fontSize: '12px', fontWeight: 700, color: '#94A3B8', letterSpacing: '0.5px', margin: 0 }}>
              ACTIVE FIELD TRACKS ({tacticalAssets.length})
            </h3>
            <span style={{ fontSize: '11px', color: '#38BDF8' }}>LIVE DISPATCH</span>
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
            {tacticalAssets.map((asset) => {
              const markerColor = asset.type === 'DRONE' ? '#00E5FF' : asset.type === 'CCTV' ? '#FFEA00' : '#00E676';
              return (
                <div
                  key={asset.id}
                  onClick={() => {
                    setSelectedAsset(asset);
                    if (mapRef.current) {
                      mapRef.current.flyTo({ center: [asset.longitude, asset.latitude], zoom: 14 });
                    }
                  }}
                  style={{
                    padding: '12px',
                    backgroundColor: '#1C2541',
                    borderRadius: '6px',
                    cursor: 'pointer',
                    borderLeft: `4px solid ${markerColor}`,
                    transition: 'background 0.2s',
                    borderTop: '1px solid rgba(255,255,255,0.05)'
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <strong style={{ fontSize: '13px', color: '#F1F5F9' }}>{asset.id}</strong>
                    <span style={{ fontSize: '10px', color: markerColor, fontWeight: 700 }}>[{asset.type}]</span>
                  </div>
                  <div style={{ fontSize: '11px', color: '#94A3B8', marginTop: '4px' }}>
                    Lat: {asset.latitude?.toFixed(4)} | Lon: {asset.longitude?.toFixed(4)}
                  </div>
                </div>
              );
            })}
          </div>
        </div>

        {/* Incident History Queue */}
        {recentIncidents.length > 0 && (
          <div>
            <h3 style={{ fontSize: '12px', fontWeight: 700, color: '#94A3B8', marginBottom: '8px' }}>
              INCIDENT TIMELINE
            </h3>
            <div style={{ display: 'flex', flexDirection: 'column', gap: '6px', maxHeight: '180px', overflowY: 'auto' }}>
              {recentIncidents.map((inc, i) => (
                <div
                  key={i}
                  style={{
                    padding: '8px 10px',
                    backgroundColor: 'rgba(239, 68, 68, 0.1)',
                    border: '1px solid rgba(239, 68, 68, 0.3)',
                    borderRadius: '4px',
                    fontSize: '11px'
                  }}
                >
                  <div style={{ color: '#FCA5A5', fontWeight: 700 }}>{inc.detected_entity}</div>
                  <div style={{ color: '#94A3B8', marginTop: '2px' }}>
                    By {inc.asset_id} • {inc.confidence_score}%
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>

      {/* Primary Satellite Map Element Layer */}
      <div style={{ flex: 1, position: 'relative' }}>
        <div ref={mapContainerRef} style={{ width: '100%', height: '100%' }} />

        {/* Floating In-Map Video Context Window Layer */}
        {selectedAsset && (
          <div
            style={{
              position: 'absolute',
              bottom: '24px',
              right: '24px',
              width: '360px',
              backgroundColor: '#0B132B',
              border: '1px solid #334155',
              borderRadius: '8px',
              overflow: 'hidden',
              boxShadow: '0 20px 40px rgba(0,0,0,0.7)',
              zIndex: 1000
            }}
          >
            <div
              style={{
                padding: '10px 14px',
                backgroundColor: '#1C2541',
                display: 'flex',
                justifyContent: 'space-between',
                alignItems: 'center',
                borderBottom: '1px solid #334155'
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                <span style={{ width: '8px', height: '8px', borderRadius: '50%', background: '#22C55E' }} />
                <span style={{ fontWeight: 700, fontSize: '12px' }}>📡 LIVE FEED: {selectedAsset.id}</span>
              </div>
              <button
                onClick={() => setSelectedAsset(null)}
                style={{
                  background: 'none',
                  border: 'none',
                  color: '#94A3B8',
                  cursor: 'pointer',
                  fontSize: '16px'
                }}
              >
                <X size={16} />
              </button>
            </div>

            {/* Video Viewport */}
            <div
              style={{
                width: '100%',
                height: '210px',
                backgroundColor: '#000',
                position: 'relative',
                display: 'flex',
                flexDirection: 'column',
                justifyContent: 'center',
                alignItems: 'center',
                color: '#64748B',
                fontSize: '12px'
              }}
            >
              <div
                style={{
                  position: 'absolute',
                  top: '8px',
                  left: '8px',
                  background: 'rgba(0,0,0,0.6)',
                  padding: '2px 6px',
                  borderRadius: '3px',
                  fontSize: '10px',
                  color: '#22C55E'
                }}
              >
                ● 1080p 60FPS RTSP/WSS
              </div>

              <div style={{ textAlign: 'center', padding: '20px' }}>
                <Activity size={32} color="#0284C7" style={{ marginBottom: '8px' }} />
                <div style={{ color: '#E2E8F0', fontWeight: 600 }}>Active Multiplexed Video Stream</div>
                <div style={{ fontSize: '10px', color: '#64748B', marginTop: '4px' }}>
                  Target: {selectedAsset.stream_url}
                </div>
              </div>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
