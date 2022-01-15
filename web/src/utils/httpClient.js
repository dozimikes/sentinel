const BASE_URL =
  (typeof import.meta !== 'undefined' && import.meta.env?.VITE_API_BASE_URL) ||
  'http://127.0.0.1:8000';

const DEFAULT_TIMEOUT_MS = 15000;
const RETRYABLE_CODES = new Set([408, 425, 429, 500, 502, 503, 504]);

export function getToken() {
  try {
    return window.__sentinelToken || null;
  } catch {
    return null;
  }
}

export function setGlobalToken(tok) {
  try {
    window.__sentinelToken = tok;
  } catch {}
}

function genTraceId() {
  const bytes = new Uint8Array(16);
  (window.crypto || window.msCrypto).getRandomValues(bytes);
  return Array.from(bytes).map((b) => b.toString(16).padStart(2, '0')).join('');
}

function buildRequest(
  method,
  path,
  { body, headers = {}, signal, token, json = true, contentType } = {}
) {
  const url = path.startsWith('http') ? path : `${BASE_URL}${path}`;
  const h = new Headers();
  if (json && body) h.set('Content-Type', contentType || 'application/json');
  h.set('Accept', 'application/json');
  const tok = token || getToken();
  if (tok) h.set('Authorization', `Bearer ${tok}`);
  h.set('X-Request-ID', `req_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`);
  h.set('traceparent', `00-${genTraceId()}-${Math.random().toString(16).slice(2, 18).padStart(16, '0')}-01`);
  for (const [k, v] of Object.entries(headers)) h.set(k, v);

  const init = { method, headers: h };
  if (signal) init.signal = signal;
  if (body != null) init.body = json ? JSON.stringify(body) : body;
  return new Request(url, init);
}

async function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
}

export async function httpFetch(
  method,
  path,
  opts = {}
) {
  const { retries = 2, retryDelay = 500, on401, on403, timeoutMs = DEFAULT_TIMEOUT_MS } = opts;

  let lastErr = null;
  for (let attempt = 0; attempt <= retries; attempt++) {
    const ctrl = new AbortController();
    const timer = setTimeout(() => ctrl.abort(), timeoutMs);
    try {
      const req = buildRequest(method, path, { ...opts, signal: ctrl.signal });
      const res = await fetch(req);

      if (res.status === 401) {
        if (on401) await on401(res);
        throw new HttpError(401, 'Authentication required', res);
      }
      if (res.status === 403) {
        if (on403) await on403(res);
        throw new HttpError(403, 'Access denied', res);
      }
      if (!res.ok) {
        let msg = `HTTP ${res.status}`;
        try {
          const err = await res.json();
          msg = err.detail || msg;
        } catch {}
        throw new HttpError(res.status, msg, res);
      }
      const ct = res.headers.get('content-type') || '';
      if (ct.includes('application/json')) {
        return await res.json();
      }
      return await res.text();
    } catch (err) {
      if (err instanceof HttpError) {
        if (!RETRYABLE_CODES.has(err.status) || attempt === retries) throw err;
      } else if (err.name === 'AbortError') {
        if (attempt === retries) throw new HttpError(0, 'Request timeout', null);
      } else if (attempt === retries) {
        throw err;
      }
      lastErr = err;
      await sleep(retryDelay * Math.pow(2, attempt));
    } finally {
      clearTimeout(timer);
    }
  }
  throw lastErr || new Error('Request failed');
}

export class HttpError extends Error {
  constructor(status, message, response) {
    super(message);
    this.name = 'HttpError';
    this.status = status;
    this.response = response;
  }
}

export const api = {
  get: (p, o) => httpFetch('GET', p, o),
  post: (p, body, o) => httpFetch('POST', p, { ...o, body }),
  put: (p, body, o) => httpFetch('PUT', p, { ...o, body }),
  patch: (p, body, o) => httpFetch('PATCH', p, { ...o, body }),
  del: (p, o) => httpFetch('DELETE', p, o),
};

export function makeWsUrl(path) {
  const base = (typeof import.meta !== 'undefined' && import.meta.env?.VITE_WS_BASE_URL) ||
    BASE_URL.replace('http', 'ws');
  return `${base}${path}`;
}

export function connectWS(path, { onOpen, onMessage, onClose, onError, protocols }) {
  const url = makeWsUrl(path);
  const tok = getToken();
  const full = tok ? `${url}?token=${encodeURIComponent(tok)}` : url;
  const ws = new WebSocket(full, protocols);
  if (onOpen) ws.addEventListener('open', onOpen);
  if (onMessage) {
    ws.addEventListener('message', (e) => {
      try {
        const parsed = typeof e.data === 'string' ? JSON.parse(e.data) : e.data;
        onMessage(parsed, e);
      } catch {
        onMessage(e.data, e);
      }
    });
  }
  if (onClose) ws.addEventListener('close', onClose);
  if (onError) ws.addEventListener('error', onError);
  return ws;
}
