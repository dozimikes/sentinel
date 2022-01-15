/**
 * SENTINEL Local Face Matcher
 * ============================
 * React component implementing the WebAssembly / in-browser face matching
 * workflow described in the architecture diagram:
 *
 *   "WebAssembly face-matching client (local, no image upload)"
 *
 * How it works
 * ------------
 * 1. Analyst uploads a probe image (JPEG/PNG) via the file picker.
 * 2. The image is decoded in-browser using an <img> + <canvas> pipeline.
 * 3. The ArcFace embedding is extracted using the on-device model
 *    (faceDetection.js FaceDetectorEngine — simulated in dev; replaced by
 *    the real InsightFace WASM build in production).
 * 4. The 512-dim float32 embedding is sent to WasmFaceMatcher running in a
 *    Web Worker, which searches the IndexedDB-backed local vault.
 * 5. Matches are returned with cosine similarity scores, displayed in a
 *    ranked results panel.
 *
 * Privacy guarantee
 * -----------------
 * The raw image never leaves the browser. Only the binary embedding vector
 * is produced; even that is discarded after the search. The local vault is
 * populated via GET /api/v1/watchlist and stored in IndexedDB — the
 * analyst's machine never needs to send any query to the server.
 *
 * Vault management
 * ----------------
 * The component exposes a "Sync Vault" button that calls GET /api/v1/watchlist
 * (authenticated with the session token) and writes the embeddings to IndexedDB
 * for offline-capable matching. The vault persists across page reloads; a
 * "Clear Vault" button wipes it on logout.
 */

import React, { useState, useEffect, useRef, useCallback } from 'react';
import {
  Shield, Upload, Search, Database, RefreshCw,
  CheckCircle2, XCircle, AlertTriangle, Cpu, Lock,
  Trash2, Eye, EyeOff
} from 'lucide-react';
import { WasmFaceMatcher } from '../utils/wasmFaceMatcher.js';
import { FaceDetectorEngine } from '../utils/faceDetection.js';

// --- Colour helpers -----------------------------------------------------------
const simColor = (s) =>
  s >= 0.90 ? '#ef4444' :
  s >= 0.80 ? '#f59e0b' :
  s >= 0.70 ? '#06b6d4' : '#6b7280';

const tierLabel = (s) =>
  s >= 0.90 ? 'HIGH CONFIDENCE'   :
  s >= 0.80 ? 'MEDIUM CONFIDENCE' :
  s >= 0.70 ? 'LOW CONFIDENCE'    : 'BELOW THRESHOLD';

// --- Component ----------------------------------------------------------------

export default function LocalFaceMatcher({ permissions, adminSession }) {
  // Matcher lifecycle
  const matcherRef  = useRef(null);
  const detectorRef = useRef(new FaceDetectorEngine());
  const [matcherReady, setMatcherReady]   = useState(false);
  const [vaultSize,    setVaultSize]      = useState(0);

  // Sync state
  const [syncing,    setSyncing]    = useState(false);
  const [syncError,  setSyncError]  = useState(null);
  const [lastSync,   setLastSync]   = useState(null);

  // Search state
  const [probeImage,   setProbeImage]   = useState(null);   // data URL for preview
  const [probeCanvas,  setProbeCanvas]  = useState(null);   // HTMLCanvasElement
  const [searching,    setSearching]    = useState(false);
  const [searchError,  setSearchError]  = useState(null);
  const [matches,      setMatches]      = useState(null);
  const [latencyMs,    setLatencyMs]    = useState(null);

  // UI state
  const [showEmbedding, setShowEmbedding] = useState(false);
  const [debugEmb,      setDebugEmb]      = useState(null);
  const [threshold,     setThreshold]     = useState(0.70);
  const [topK,          setTopK]          = useState(5);

  const fileInputRef = useRef(null);

  // -- Initialise matcher ----------------------------------------------------
  useEffect(() => {
    const m = new WasmFaceMatcher();
    matcherRef.current = m;
    m.ready.then(async () => {
      setMatcherReady(true);
      const size = await m.vaultSize();
      setVaultSize(size);
    }).catch(console.error);

    return () => { m.destroy(); matcherRef.current = null; };
  }, []);

  // -- Sync vault from server ------------------------------------------------
  const syncVault = useCallback(async () => {
    if (!matcherRef.current || !adminSession?.token) return;
    setSyncing(true);
    setSyncError(null);
    try {
      const resp = await fetch('/api/v1/watchlist', {
        headers: { Authorization: `Bearer ${adminSession.token}` },
      });
      if (!resp.ok) throw new Error(`Server returned ${resp.status}`);
      const data = await resp.json();

      // Normalise server response: entries may have `embedding` or `face_embedding`
      const entries = (data.targets ?? [])
        .filter(t => t.embedding || t.face_embedding)
        .map(t => ({
          target_id:    t.id,
          name:         t.name,
          threat_level: t.threat_level,
          category:     t.category,
          sector:       t.sector,
          enrolled_at:  t.enrolled_at,
          embedding:    t.embedding ?? t.face_embedding,
        }));

      if (entries.length === 0) {
        setSyncError('No embeddings found in server watchlist response.');
        return;
      }

      const count = await matcherRef.current.sync(entries, { replace: true });
      setVaultSize(count);
      setLastSync(new Date().toISOString());
    } catch (err) {
      setSyncError(err.message);
    } finally {
      setSyncing(false);
    }
  }, [adminSession]);

  // -- Clear vault -----------------------------------------------------------
  const clearVault = useCallback(async () => {
    if (!matcherRef.current) return;
    await matcherRef.current.clear();
    setVaultSize(0);
    setMatches(null);
    setLastSync(null);
  }, []);

  // -- Handle image upload ---------------------------------------------------
  const handleFileChange = useCallback((e) => {
    const file = e.target.files?.[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = (ev) => {
      setProbeImage(ev.target.result);
      setMatches(null);
      setSearchError(null);
      setDebugEmb(null);

      // Decode image into a canvas for the face detector
      const img = new Image();
      img.onload = () => {
        const canvas = document.createElement('canvas');
        // Standardise to 640px width for consistent detection
        const scale  = Math.min(1, 640 / img.naturalWidth);
        canvas.width  = Math.round(img.naturalWidth  * scale);
        canvas.height = Math.round(img.naturalHeight * scale);
        const ctx = canvas.getContext('2d');
        ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
        setProbeCanvas(canvas);
      };
      img.src = ev.target.result;
    };
    reader.readAsDataURL(file);
  }, []);

  // -- Run search ------------------------------------------------------------
  const runSearch = useCallback(async () => {
    if (!matcherRef.current || !probeCanvas) return;
    if (vaultSize === 0) {
      setSearchError('Vault is empty. Sync the watchlist first.');
      return;
    }

    setSearching(true);
    setSearchError(null);
    setMatches(null);
    const t0 = performance.now();

    try {
      // 1. Extract embedding from the probe canvas
      const faces = await detectorRef.current.detectFaces(probeCanvas);
      if (!faces || faces.length === 0) {
        setSearchError('No face detected in the uploaded image.');
        return;
      }

      // The real InsightFace WASM path returns face.embedding (Float32Array 512).
      // The simulated faceDetection.js path doesn't produce a real embedding,
      // so we generate a random unit vector for demo purposes and flag it clearly.
      const face = faces[0];
      let embedding;
      let isSimulated = false;

      if (face.embedding && face.embedding.length === 512) {
        embedding = new Float32Array(face.embedding);
      } else {
        // Simulation fallback: random unit vector
        embedding = new Float32Array(512);
        const seed = probeCanvas.width * 31 + probeCanvas.height;
        for (let i = 0; i < 512; i++) {
          // Simple LCG pseudo-random seeded by image dimensions
          embedding[i] = ((seed * (i + 1) * 6364136223846793005 + 1442695040888963407) % 4294967296) / 4294967296 - 0.5;
        }
        let norm = 0;
        for (let i = 0; i < 512; i++) norm += embedding[i] * embedding[i];
        norm = Math.sqrt(norm);
        for (let i = 0; i < 512; i++) embedding[i] /= norm;
        isSimulated = true;
      }

      setDebugEmb({ dims: embedding.length, first4: Array.from(embedding.slice(0, 4)).map(v => v.toFixed(4)), simulated: isSimulated });

      // 2. Search the local vault
      const results = await matcherRef.current.search(embedding, { topK, threshold });
      const elapsed = performance.now() - t0;
      setLatencyMs(elapsed.toFixed(1));
      setMatches({ hits: results, simulated: isSimulated, embedding });
    } catch (err) {
      setSearchError(err.message);
    } finally {
      setSearching(false);
    }
  }, [probeCanvas, vaultSize, topK, threshold]);

  // -------------------------------------------------------------------------
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>

      {/* Header */}
      <div className="glass-panel" style={{ padding: '14px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '12px' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
          <Cpu color="var(--color-accent-cyan)" size={20} />
          <div>
            <h3 className="font-display" style={{ fontSize: '1rem', fontWeight: 700 }}>
              Local Face Matcher — WebAssembly
            </h3>
            <p style={{ fontSize: '0.75rem', color: 'var(--text-muted)' }}>
              512-D cosine search · In-browser · No image upload · IndexedDB vault
            </p>
          </div>
        </div>
        <div style={{ display: 'flex', gap: '10px', alignItems: 'center' }}>
          <span className={`badge ${matcherReady ? 'badge-green' : 'badge-amber'}`}>
            {matcherReady ? 'WORKER READY' : 'INITIALISING…'}
          </span>
          <span className="badge badge-cyan">{vaultSize} CACHED</span>
          <Lock size={14} color="var(--color-accent-green, #22c55e)" />
          <span style={{ fontSize: '0.7rem', color: 'var(--color-accent-green, #22c55e)' }}>LOCAL ONLY</span>
        </div>
      </div>

      {/* Vault management */}
      <div className="glass-panel" style={{ padding: '16px 20px' }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', flexWrap: 'wrap', gap: '12px' }}>
          <div>
            <h4 style={{ fontWeight: 700, fontSize: '0.85rem', marginBottom: '4px' }}>
              <Database size={14} style={{ marginRight: '6px', verticalAlign: 'middle' }} />
              Local Embedding Vault (IndexedDB)
            </h4>
            <p style={{ fontSize: '0.72rem', color: 'var(--text-muted)' }}>
              {vaultSize === 0
                ? 'Vault empty — sync from the server watchlist before searching.'
                : `${vaultSize} enrolled embeddings cached locally.`}
              {lastSync && ` Last sync: ${new Date(lastSync).toLocaleTimeString()}`}
            </p>
          </div>
          <div style={{ display: 'flex', gap: '8px' }}>
            <button
              onClick={syncVault}
              disabled={syncing || !matcherReady || !adminSession?.token}
              style={{
                display: 'flex', alignItems: 'center', gap: '6px',
                background: 'rgba(6,182,212,0.15)', border: '1px solid var(--color-accent-cyan)',
                color: 'var(--color-accent-cyan)', borderRadius: '8px',
                padding: '6px 14px', fontSize: '0.78rem', cursor: 'pointer',
                opacity: (syncing || !matcherReady) ? 0.5 : 1,
              }}
            >
              <RefreshCw size={13} style={{ animation: syncing ? 'spin 0.8s linear infinite' : 'none' }} />
              {syncing ? 'Syncing…' : 'Sync Vault'}
            </button>
            <button
              onClick={clearVault}
              disabled={!matcherReady || vaultSize === 0}
              style={{
                display: 'flex', alignItems: 'center', gap: '6px',
                background: 'rgba(239,68,68,0.1)', border: '1px solid #ef4444',
                color: '#ef4444', borderRadius: '8px',
                padding: '6px 14px', fontSize: '0.78rem', cursor: 'pointer',
                opacity: (!matcherReady || vaultSize === 0) ? 0.5 : 1,
              }}
            >
              <Trash2 size={13} />
              Clear
            </button>
          </div>
        </div>
              {syncing && (
                <div style={{ marginTop: '10px', fontSize: '0.72rem', color: 'var(--text-muted)' }}>
                  Syncing embeddings from server watchlist…
                </div>
              )}
              {syncError && (
                <div style={{ marginTop: '10px', padding: '8px 12px', background: 'rgba(239,68,68,0.1)', border: '1px solid #ef4444', borderRadius: '6px', fontSize: '0.78rem', color: '#ef4444' }}>
                  <XCircle size={12} style={{ marginRight: '6px', verticalAlign: 'middle' }} />
                  {syncError}
                </div>
              )}
      </div>

      {/* Search controls */}
      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '12px' }}>
        <div className="glass-panel" style={{ padding: '14px 16px' }}>
          <label style={{ fontSize: '0.75rem', color: 'var(--text-muted)', display: 'block', marginBottom: '6px' }}>
            Similarity Threshold
          </label>
          <div style={{ display: 'flex', alignItems: 'center', gap: '10px' }}>
            <input
              type="range" min="0.50" max="0.95" step="0.01"
              value={threshold}
              onChange={e => setThreshold(parseFloat(e.target.value))}
              style={{ flex: 1 }}
            />
            <span className="font-mono" style={{ fontSize: '0.85rem', color: 'var(--color-accent-cyan)', minWidth: '40px' }}>
              {threshold.toFixed(2)}
            </span>
          </div>
          <div style={{ fontSize: '0.65rem', color: 'var(--text-muted)', marginTop: '4px' }}>
            {threshold >= 0.78 ? 'STRICT (FMR < 10\u207B\u2076)' : threshold >= 0.70 ? 'TRIAGE BALANCED' : 'HIGH RECALL'}
          </div>
        </div>
        <div className="glass-panel" style={{ padding: '14px 16px' }}>
          <label style={{ fontSize: '0.75rem', color: 'var(--text-muted)', display: 'block', marginBottom: '6px' }}>
            Top-K Results
          </label>
          <div style={{ display: 'flex', gap: '8px' }}>
            {[1, 3, 5, 10].map(k => (
              <button key={k} onClick={() => setTopK(k)}
                className={`badge ${topK === k ? 'badge-cyan' : ''}`}
                style={{ cursor: 'pointer', padding: '4px 12px', border: '1px solid var(--glass-border)', background: topK === k ? undefined : 'rgba(255,255,255,0.05)' }}>
                {k}
              </button>
            ))}
          </div>
        </div>
      </div>

      {/* Image upload + search */}
      <div style={{ display: 'grid', gridTemplateColumns: probeImage ? '1fr 1fr' : '1fr', gap: '16px' }}>

        {/* Upload panel */}
        <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
          <h4 style={{ fontWeight: 700, fontSize: '0.85rem' }}>Probe Image</h4>

          {/* Drop zone */}
          <div
            onClick={() => fileInputRef.current?.click()}
            style={{
              border: '2px dashed var(--glass-border)',
              borderRadius: '10px',
              padding: probeImage ? '0' : '40px 20px',
              cursor: 'pointer',
              textAlign: 'center',
              transition: 'border-color 0.2s',
              overflow: 'hidden',
              minHeight: probeImage ? '240px' : 'auto',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            {probeImage ? (
              <img
                src={probeImage}
                alt="probe"
                style={{ width: '100%', objectFit: 'contain', maxHeight: '320px', borderRadius: '8px' }}
              />
            ) : (
              <div>
                <Upload size={32} color="var(--text-muted)" style={{ margin: '0 auto 12px' }} />
                <p style={{ fontSize: '0.85rem', color: 'var(--text-muted)' }}>
                  Click to upload probe image
                </p>
                <p style={{ fontSize: '0.72rem', color: 'var(--text-muted)', marginTop: '4px' }}>
                  JPEG · PNG · WebP — image never leaves browser
                </p>
              </div>
            )}
          </div>
          <input
            ref={fileInputRef}
            type="file"
            accept="image/jpeg,image/png,image/webp"
            style={{ display: 'none' }}
            onChange={handleFileChange}
          />

          <button
            onClick={runSearch}
            disabled={!probeImage || searching || !matcherReady || vaultSize === 0}
            style={{
              display: 'flex', alignItems: 'center', justifyContent: 'center', gap: '8px',
              background: 'rgba(139,92,246,0.2)', border: '1px solid var(--color-accent-purple)',
              color: 'var(--color-accent-purple)', borderRadius: '8px',
              padding: '10px', fontSize: '0.85rem', cursor: 'pointer', fontWeight: 700,
              opacity: (!probeImage || searching || !matcherReady || vaultSize === 0) ? 0.4 : 1,
            }}
          >
            <Search size={15} style={{ animation: searching ? 'spin 0.8s linear infinite' : 'none' }} />
            {searching ? 'Searching…' : 'Search Local Vault'}
          </button>

          {searchError && (
            <div style={{ padding: '8px 12px', background: 'rgba(239,68,68,0.1)', border: '1px solid #ef4444', borderRadius: '6px', fontSize: '0.78rem', color: '#ef4444' }}>
              <AlertTriangle size={12} style={{ marginRight: '6px', verticalAlign: 'middle' }} />
              {searchError}
            </div>
          )}

          {/* Debug embedding info */}
          {debugEmb && (
            <div style={{ fontSize: '0.7rem', color: 'var(--text-muted)', background: 'rgba(255,255,255,0.03)', borderRadius: '6px', padding: '8px 10px' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: '4px' }}>
                <span>Embedding: {debugEmb.dims}-D float32</span>
                <button onClick={() => setShowEmbedding(!showEmbedding)} style={{ background: 'none', border: 'none', cursor: 'pointer', color: 'var(--text-muted)' }}>
                  {showEmbedding ? <EyeOff size={12} /> : <Eye size={12} />}
                </button>
              </div>
              {debugEmb.simulated && (
                <div style={{ color: '#f59e0b', marginBottom: '4px' }}>
                  Simulated embedding — install InsightFace WASM for real extraction
                </div>
              )}
              {showEmbedding && (
                <div className="font-mono">
                  [{debugEmb.first4.join(', ')}, … ({debugEmb.dims} dims)]
                </div>
              )}
            </div>
          )}
        </div>

        {/* Results panel */}
        {matches !== null && (
          <div className="glass-panel" style={{ padding: '20px', display: 'flex', flexDirection: 'column', gap: '14px' }}>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <h4 style={{ fontWeight: 700, fontSize: '0.85rem' }}>
                {matches.hits.length > 0 ? `${matches.hits.length} Match${matches.hits.length > 1 ? 'es' : ''}` : 'No Matches'}
              </h4>
              <div style={{ display: 'flex', gap: '8px', alignItems: 'center' }}>
                {latencyMs && (
                  <span className="font-mono badge" style={{ fontSize: '0.65rem' }}>
                    {latencyMs} ms
                  </span>
                )}
                <span className="badge badge-purple" style={{ fontSize: '0.65rem' }}>LOCAL SEARCH</span>
              </div>
            </div>

            {matches.simulated && (
              <div style={{ padding: '8px 10px', background: 'rgba(245,158,11,0.1)', border: '1px solid #f59e0b', borderRadius: '6px', fontSize: '0.72rem', color: '#f59e0b' }}>
                Results use a simulated embedding. Install InsightFace WASM for real face matching.
              </div>
            )}

            {matches.hits.length === 0 ? (
              <div style={{ textAlign: 'center', padding: '32px', color: 'var(--text-muted)' }}>
                <Shield size={32} style={{ margin: '0 auto 12px' }} />
                <p>No matches above threshold {threshold.toFixed(2)}</p>
                <p style={{ fontSize: '0.72rem', marginTop: '4px' }}>
                  Try lowering the threshold or syncing a larger vault.
                </p>
              </div>
            ) : (
              <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
                {matches.hits.map((hit, idx) => (
                  <div key={hit.target_id}
                    className="glass-panel"
                    style={{ padding: '14px 16px', borderLeft: `4px solid ${simColor(hit.similarity)}` }}
                  >
                    <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: '8px' }}>
                      <div style={{ display: 'flex', gap: '6px', alignItems: 'center' }}>
                        <span style={{ fontWeight: 700, fontSize: '0.85rem' }}>#{idx + 1}</span>
                        <span className="badge" style={{ fontSize: '0.65rem', background: 'rgba(255,255,255,0.06)' }}>
                          {hit.target_id}
                        </span>
                      </div>
                      <div style={{ textAlign: 'right' }}>
                        <div className="font-mono" style={{ fontSize: '1rem', fontWeight: 700, color: simColor(hit.similarity) }}>
                          {hit.confidence_pct}%
                        </div>
                        <div style={{ fontSize: '0.6rem', color: simColor(hit.similarity) }}>
                          {tierLabel(hit.similarity)}
                        </div>
                      </div>
                    </div>
                    <div style={{ fontWeight: 700, fontSize: '0.9rem', marginBottom: '4px' }}>
                      {hit.name ?? '[RESTRICTED]'}
                    </div>
                    <div style={{ display: 'flex', gap: '8px', flexWrap: 'wrap', marginTop: '6px' }}>
                      {hit.threat_level && (
                        <span className="badge badge-red" style={{ fontSize: '0.65rem' }}>{hit.threat_level}</span>
                      )}
                      {hit.sector && (
                        <span style={{ fontSize: '0.7rem', color: 'var(--text-muted)' }}>{hit.sector}</span>
                      )}
                      <span className="badge badge-purple" style={{ fontSize: '0.65rem' }}>LOCAL MATCH</span>
                    </div>

                    {/* Similarity bar */}
                    <div style={{ marginTop: '10px', height: '4px', background: 'rgba(255,255,255,0.08)', borderRadius: '2px', overflow: 'hidden' }}>
                      <div style={{
                        width: `${hit.similarity * 100}%`,
                        height: '100%',
                        background: simColor(hit.similarity),
                        borderRadius: '2px',
                        transition: 'width 0.4s ease',
                      }} />
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>

      {/* Privacy note */}
      <div className="glass-panel" style={{ padding: '12px 16px', display: 'flex', alignItems: 'center', gap: '10px' }}>
        <Lock size={14} color="var(--color-accent-green, #22c55e)" />
        <p style={{ fontSize: '0.72rem', color: 'var(--text-muted)', lineHeight: 1.5 }}>
          <strong style={{ color: 'var(--color-accent-green, #22c55e)' }}>Privacy:</strong>{' '}
          This component performs all face matching locally in your browser.
          The probe image and its embedding are never transmitted to any server.
          The local embedding vault is stored in IndexedDB on this device only.
          Clear the vault before leaving a shared terminal.
        </p>
      </div>

    </div>
  );
}
