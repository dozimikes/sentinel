/**
 * Tactical Stream Authentication & Real-Time WebSocket Manager
 * Handles JWT token acquisition and authenticated WebSockets with fallback modes.
 */

const API_BASE_URL = import.meta.env.VITE_API_URL || 'http://localhost:7070';
const WS_BASE_URL = import.meta.env.VITE_WS_URL || 'ws://localhost:7070';

let cachedToken = null;
let tokenExpiresAt = 0;

/**
 * Obtain or refresh JWT token from backend
 */
export async function getTacticalToken() {
  const now = Date.now();
  if (cachedToken && now < tokenExpiresAt - 60000) {
    return cachedToken;
  }

  try {
    const res = await fetch(`${API_BASE_URL}/api/v1/auth/token`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
    });

    if (!res.ok) {
      throw new Error(`Token request failed with status: ${res.status}`);
    }

    const data = await res.json();
    cachedToken = data.access_token;
    tokenExpiresAt = now + (data.expires_in || 28800) * 1000;
    return cachedToken;
  } catch (err) {
    console.warn('[AUTH] Could not fetch tactical JWT token, using offline/mock fallback:', err);
    return 'MOCK_TACTICAL_TOKEN_DEV';
  }
}

/**
 * Connect to authenticated WebSocket telemetry hub
 */
export async function connectTelemetryStream({ onMessage, onStatusChange, onError }) {
  const token = await getTacticalToken();
  let socket = null;
  let isClosedManually = false;

  const initSocket = () => {
    try {
      // Connect using Sec-WebSocket-Protocol or query param
      const wsUrl = `${WS_BASE_URL}/api/v1/telemetry-stream?token=${encodeURIComponent(token)}`;
      socket = new WebSocket(wsUrl);

      socket.onopen = () => {
        console.log('🔒 Encrypted Telemetry WebSocket connected.');
        onStatusChange?.('CONNECTED');
      };

      socket.onmessage = (event) => {
        try {
          const parsed = JSON.parse(event.data);
          onMessage?.(parsed);
        } catch (e) {
          console.error('[WS PARSE ERROR]', e);
        }
      };

      socket.onerror = (err) => {
        console.error('[WS ERROR]', err);
        onError?.(err);
      };

      socket.onclose = () => {
        onStatusChange?.('DISCONNECTED');
        if (!isClosedManually) {
          console.log('[WS] Reconnecting in 3s...');
          setTimeout(initSocket, 3000);
        }
      };
    } catch (err) {
      console.error('[WS INIT FAILED]', err);
      onError?.(err);
    }
  };

  initSocket();

  return {
    close: () => {
      isClosedManually = true;
      if (socket) socket.close();
    },
    send: (data) => {
      if (socket && socket.readyState === WebSocket.OPEN) {
        socket.send(JSON.stringify(data));
      }
    }
  };
}

/**
 * Trigger manual satellite anomaly test dispatch
 */
export async function triggerSatelliteAnomaly(lat = 9.0765, lon = 7.3986, radiusKm = 15.0) {
  try {
    const res = await fetch(`${API_BASE_URL}/api/v1/satellite-trigger`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        source_id: `SAT-SKYSAT-${Math.floor(Math.random() * 9000 + 1000)}`,
        latitude: lat,
        longitude: lon,
        radius_km: radiusKm,
      }),
    });
    return await res.json();
  } catch (err) {
    console.error('Satellite trigger failed:', err);
    return null;
  }
}
