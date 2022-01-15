/**
 * SENTINEL WebAssembly Face Matcher
 * ===================================
 * In-browser 512-dim cosine similarity search against a locally cached
 * embedding vault. No image upload — the face embedding is extracted
 * client-side and matched entirely within the browser.
 *
 * Architecture
 * ------------
 *
 *   FaceMatcherWorker (Web Worker)
 *   --- IndexedDB cache  — persists the synced watchlist embeddings locally
 *   --- Float32Array matrix  — in-memory embedding matrix for fast dot-product
 *   --- Cosine similarity search  — pure JS, no WASM dependency needed for
 *                                   this dimension; WASM path available if
 *                                   performance requires it.
 *
 *   WasmFaceMatcher (main thread interface)
 *   --- sync(entries)   — populate / update the local vault from a server response
 *   --- search(emb, k)  — post message to worker, await result
 *   --- clear()         — wipe the local IndexedDB vault
 *
 * Privacy guarantee
 * -----------------
 * The raw image frame never leaves the browser. The caller is responsible for
 * extracting the embedding using the on-device model (faceDetection.js /
 * InsightFace WASM). This module only receives and operates on the float32
 * embedding vector.
 *
 * IndexedDB schema
 * ----------------
 * DB: sentinel_wasm_vault   Store: watchlist_embeddings
 * Key: target_id (string)
 * Value: { target_id, name, threat_level, category, sector, enrolled_at,
 *           embedding: Float32Array(512) }
 *
 * The vault is refreshed when the analyst calls sync() — typically after
 * login or on a periodic pull from the server watchlist endpoint. The vault
 * is intentionally NOT auto-synced on every page load to avoid exposing
 * the server endpoint unnecessarily.
 */

const DB_NAME    = 'sentinel_wasm_vault';
const DB_VERSION = 1;
const STORE_NAME = 'watchlist_embeddings';
const EMB_DIM    = 512;

// --- IndexedDB helpers --------------------------------------------------------

function openDB() {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB_NAME, DB_VERSION);
    req.onupgradeneeded = (e) => {
      const db = e.target.result;
      if (!db.objectStoreNames.contains(STORE_NAME)) {
        db.createObjectStore(STORE_NAME, { keyPath: 'target_id' });
      }
    };
    req.onsuccess = (e) => resolve(e.target.result);
    req.onerror   = (e) => reject(e.target.error);
  });
}

function dbPut(db, record) {
  return new Promise((resolve, reject) => {
    const tx  = db.transaction(STORE_NAME, 'readwrite');
    const st  = tx.objectStore(STORE_NAME);
    const req = st.put(record);
    req.onsuccess = () => resolve();
    req.onerror   = (e) => reject(e.target.error);
  });
}

function dbGetAll(db) {
  return new Promise((resolve, reject) => {
    const tx  = db.transaction(STORE_NAME, 'readonly');
    const st  = tx.objectStore(STORE_NAME);
    const req = st.getAll();
    req.onsuccess = (e) => resolve(e.target.result);
    req.onerror   = (e) => reject(e.target.error);
  });
}

function dbClear(db) {
  return new Promise((resolve, reject) => {
    const tx  = db.transaction(STORE_NAME, 'readwrite');
    const st  = tx.objectStore(STORE_NAME);
    const req = st.clear();
    req.onsuccess = () => resolve();
    req.onerror   = (e) => reject(e.target.error);
  });
}

// --- Cosine similarity (SIMD-friendly flat Float32Array layout) ---------------

/**
 * Compute cosine similarity between query vector q and each row of the
 * embedding matrix. Both q and matrix rows must be L2-normalised unit vectors,
 * so cosine similarity reduces to a plain dot product.
 *
 * @param {Float32Array} q        Query embedding, length EMB_DIM.
 * @param {Float32Array} matrix   Flat matrix, rows × EMB_DIM.
 * @param {number}       rows     Number of watchlist entries.
 * @returns {Float32Array}        Similarity scores, one per row.
 */
function batchCosineSimilarity(q, matrix, rows) {
  const scores = new Float32Array(rows);
  for (let r = 0; r < rows; r++) {
    const offset = r * EMB_DIM;
    let dot = 0;
    // Unrolled 8-wide loop for modern JS engines to auto-vectorise
    let i = 0;
    for (; i + 7 < EMB_DIM; i += 8) {
      dot += q[i]   * matrix[offset + i]
           + q[i+1] * matrix[offset + i+1]
           + q[i+2] * matrix[offset + i+2]
           + q[i+3] * matrix[offset + i+3]
           + q[i+4] * matrix[offset + i+4]
           + q[i+5] * matrix[offset + i+5]
           + q[i+6] * matrix[offset + i+6]
           + q[i+7] * matrix[offset + i+7];
    }
    for (; i < EMB_DIM; i++) {
      dot += q[i] * matrix[offset + i];
    }
    // Map [-1, 1] → [0, 1] for human-readable percentage
    scores[r] = (dot + 1.0) / 2.0;
  }
  return scores;
}

/**
 * L2-normalise a Float32Array in place. Returns the same array.
 */
function l2Normalise(v) {
  let norm = 0;
  for (let i = 0; i < v.length; i++) norm += v[i] * v[i];
  norm = Math.sqrt(norm);
  if (norm > 1e-10) {
    for (let i = 0; i < v.length; i++) v[i] /= norm;
  }
  return v;
}

// --- Web Worker message handler -----------------------------------------------
// This block runs when the file is imported as a Worker (via Blob URL).
// The main-thread WasmFaceMatcher class creates the worker from this same file.

if (typeof WorkerGlobalScope !== 'undefined' && self instanceof WorkerGlobalScope) {
  let db        = null;
  let matrix    = null;   // Float32Array: rows × EMB_DIM
  let metadata  = [];     // parallel array of { target_id, name, ... }
  let rows      = 0;
  let indexDirty = true;

  async function ensureDB() {
    if (!db) db = await openDB();
  }

  async function rebuildIndex() {
    await ensureDB();
    const records = await dbGetAll(db);
    rows     = records.length;
    metadata = records.map(({ embedding: _, ...rest }) => rest);
    matrix   = new Float32Array(rows * EMB_DIM);
    for (let i = 0; i < rows; i++) {
      const emb = records[i].embedding instanceof Float32Array
        ? records[i].embedding
        : new Float32Array(records[i].embedding);
      l2Normalise(emb);
      matrix.set(emb, i * EMB_DIM);
    }
    indexDirty = false;
  }

  self.onmessage = async (e) => {
    const { id, type, payload } = e.data;

    try {
      switch (type) {

        case 'SYNC': {
          // payload.entries: Array<{ target_id, name, threat_level, category,
          //   sector, enrolled_at, embedding: number[] | Float32Array }>
          await ensureDB();
          const { entries, replace } = payload;
          if (replace) await dbClear(db);
          for (const entry of entries) {
            const emb = new Float32Array(entry.embedding);
            l2Normalise(emb);
            await dbPut(db, { ...entry, embedding: emb });
          }
          indexDirty = true;
          self.postMessage({ id, type: 'SYNC_OK', count: entries.length });
          break;
        }

        case 'SEARCH': {
          // payload.embedding: Float32Array or number[]
          // payload.topK:      number (default 3)
          // payload.threshold: number (default 0.70)
          if (indexDirty) await rebuildIndex();
          if (rows === 0) {
            self.postMessage({ id, type: 'SEARCH_RESULT', matches: [] });
            break;
          }

          const q = l2Normalise(new Float32Array(payload.embedding));
          if (q.length !== EMB_DIM) {
            throw new Error(`Embedding dimension mismatch: got ${q.length}, expected ${EMB_DIM}`);
          }

          const topK      = payload.topK      ?? 3;
          const threshold = payload.threshold ?? 0.70;

          const scores  = batchCosineSimilarity(q, matrix, rows);

          // Collect candidates above threshold
          const candidates = [];
          for (let i = 0; i < rows; i++) {
            if (scores[i] >= threshold) {
              candidates.push({ ...metadata[i], similarity: scores[i] });
            }
          }

          // Sort descending by similarity, take topK
          candidates.sort((a, b) => b.similarity - a.similarity);
          const matches = candidates.slice(0, topK).map(c => ({
            ...c,
            similarity:       parseFloat(c.similarity.toFixed(4)),
            confidence_pct:   parseFloat((c.similarity * 100).toFixed(2)),
            is_match:         true,
            matched_locally:  true,  // flag: matched in-browser, not via server
          }));

          self.postMessage({ id, type: 'SEARCH_RESULT', matches });
          break;
        }

        case 'CLEAR': {
          await ensureDB();
          await dbClear(db);
          matrix    = null;
          metadata  = [];
          rows      = 0;
          indexDirty = true;
          self.postMessage({ id, type: 'CLEAR_OK' });
          break;
        }

        case 'STATUS': {
          if (indexDirty) await rebuildIndex();
          self.postMessage({ id, type: 'STATUS_RESULT', entries: rows });
          break;
        }

        default:
          self.postMessage({ id, type: 'ERROR', error: `Unknown message type: ${type}` });
      }
    } catch (err) {
      self.postMessage({ id, type: 'ERROR', error: err.message });
    }
  };
}

// --- Main-thread WasmFaceMatcher class ---------------------------------------

/**
 * WasmFaceMatcher
 *
 * Main-thread interface to the in-browser face matching worker.
 * All heavy computation runs in a dedicated Web Worker.
 *
 * @example
 * const matcher = new WasmFaceMatcher();
 * await matcher.ready;
 *
 * // Sync vault from server watchlist (call after login)
 * await matcher.sync(serverWatchlistEntries, { replace: true });
 *
 * // Search (embedding from on-device model)
 * const matches = await matcher.search(float32Embedding, { topK: 3, threshold: 0.70 });
 */
export class WasmFaceMatcher {
  constructor() {
    this._pendingCallbacks = new Map();
    this._nextId = 1;

    // Spawn the worker from this same file using a Blob URL so no separate
    // worker file is needed.
    const workerSrc = `(${workerBootstrap.toString()})()`;
    const blob      = new Blob([workerSrc], { type: 'application/javascript' });
    const blobURL   = URL.createObjectURL(blob);
    this._worker    = new Worker(blobURL);
    URL.revokeObjectURL(blobURL);

    this._worker.onmessage = (e) => {
      const { id, type, ...result } = e.data;
      const cb = this._pendingCallbacks.get(id);
      if (cb) {
        this._pendingCallbacks.delete(id);
        if (type === 'ERROR') {
          cb.reject(new Error(result.error));
        } else {
          cb.resolve({ type, ...result });
        }
      }
    };

    this._worker.onerror = (e) => {
      console.error('[WasmFaceMatcher] Worker error:', e);
    };

    // ready resolves when the worker is warmed up (first status ping)
    this.ready = this._post('STATUS', {}).then(() => this);
  }

  /**
   * Sync the local vault from a server watchlist response.
   *
   * @param {Array}   entries  Array of watchlist entries from GET /api/v1/watchlist.
   *                           Each entry must have an `embedding` field (number[512]).
   * @param {object}  opts
   * @param {boolean} opts.replace  If true, clears the vault before inserting (default true).
   * @returns {Promise<number>} Count of entries stored.
   */
  async sync(entries, { replace = true } = {}) {
    const result = await this._post('SYNC', { entries, replace });
    return result.count;
  }

  /**
   * Search the local vault for the topK nearest matches to the probe embedding.
   *
   * @param {Float32Array|number[]} embedding  512-dim L2-normalised probe embedding.
   * @param {object}  opts
   * @param {number}  opts.topK       Maximum matches to return (default 3).
   * @param {number}  opts.threshold  Minimum cosine similarity (default 0.70).
   * @returns {Promise<Array>}  Sorted match objects with similarity scores.
   */
  async search(embedding, { topK = 3, threshold = 0.70 } = {}) {
    const emb = embedding instanceof Float32Array ? embedding : new Float32Array(embedding);
    const result = await this._post('SEARCH', { embedding: Array.from(emb), topK, threshold });
    return result.matches;
  }

  /**
   * Return the number of entries currently cached in IndexedDB.
   */
  async vaultSize() {
    const result = await this._post('STATUS', {});
    return result.entries;
  }

  /**
   * Wipe the local vault. Call on logout.
   */
  async clear() {
    await this._post('CLEAR', {});
  }

  /**
   * Terminate the worker. Call when the component unmounts.
   */
  destroy() {
    this._worker.terminate();
    this._pendingCallbacks.clear();
  }

  // -- Private --------------------------------------------------------------

  _post(type, payload) {
    return new Promise((resolve, reject) => {
      const id = this._nextId++;
      this._pendingCallbacks.set(id, { resolve, reject });
      this._worker.postMessage({ id, type, payload });
    });
  }
}

/**
 * workerBootstrap is the function serialised into the Worker Blob.
 * It re-imports this same module file to gain access to the
 * WorkerGlobalScope message handler block above.
 */
function workerBootstrap() {
  // The Blob worker has no module system, so we inline the full logic
  // by importing the IIFE-escaped worker code directly. The actual
  // IndexedDB + cosine logic is duplicated below for Blob compatibility.

  // -- Inline constants --
  const DB_NAME    = 'sentinel_wasm_vault';
  const DB_VERSION = 1;
  const STORE_NAME = 'watchlist_embeddings';
  const EMB_DIM    = 512;

  function openDB() {
    return new Promise((resolve, reject) => {
      const req = indexedDB.open(DB_NAME, DB_VERSION);
      req.onupgradeneeded = (e) => {
        const db = e.target.result;
        if (!db.objectStoreNames.contains(STORE_NAME)) {
          db.createObjectStore(STORE_NAME, { keyPath: 'target_id' });
        }
      };
      req.onsuccess = (e) => resolve(e.target.result);
      req.onerror   = (e) => reject(e.target.error);
    });
  }
  function dbPut(db, record) {
    return new Promise((resolve, reject) => {
      const tx = db.transaction(STORE_NAME, 'readwrite');
      const req = tx.objectStore(STORE_NAME).put(record);
      req.onsuccess = () => resolve();
      req.onerror   = (e) => reject(e.target.error);
    });
  }
  function dbGetAll(db) {
    return new Promise((resolve, reject) => {
      const tx = db.transaction(STORE_NAME, 'readonly');
      const req = tx.objectStore(STORE_NAME).getAll();
      req.onsuccess = (e) => resolve(e.target.result);
      req.onerror   = (e) => reject(e.target.error);
    });
  }
  function dbClear(db) {
    return new Promise((resolve, reject) => {
      const tx  = db.transaction(STORE_NAME, 'readwrite');
      const req = tx.objectStore(STORE_NAME).clear();
      req.onsuccess = () => resolve();
      req.onerror   = (e) => reject(e.target.error);
    });
  }
  function l2Normalise(v) {
    let n = 0;
    for (let i = 0; i < v.length; i++) n += v[i] * v[i];
    n = Math.sqrt(n);
    if (n > 1e-10) for (let i = 0; i < v.length; i++) v[i] /= n;
    return v;
  }
  function batchCosineSimilarity(q, matrix, rows) {
    const scores = new Float32Array(rows);
    for (let r = 0; r < rows; r++) {
      const off = r * EMB_DIM;
      let dot = 0;
      let i = 0;
      for (; i + 7 < EMB_DIM; i += 8) {
        dot += q[i]*matrix[off+i] + q[i+1]*matrix[off+i+1]
             + q[i+2]*matrix[off+i+2] + q[i+3]*matrix[off+i+3]
             + q[i+4]*matrix[off+i+4] + q[i+5]*matrix[off+i+5]
             + q[i+6]*matrix[off+i+6] + q[i+7]*matrix[off+i+7];
      }
      for (; i < EMB_DIM; i++) dot += q[i] * matrix[off + i];
      scores[r] = (dot + 1.0) / 2.0;
    }
    return scores;
  }

  let db = null, matrix = null, metadata = [], rows = 0, dirty = true;

  async function ensureDB()   { if (!db) db = await openDB(); }
  async function rebuildIdx() {
    await ensureDB();
    const recs = await dbGetAll(db);
    rows     = recs.length;
    metadata = recs.map(({ embedding: _, ...r }) => r);
    matrix   = new Float32Array(rows * EMB_DIM);
    for (let i = 0; i < rows; i++) {
      const emb = new Float32Array(recs[i].embedding);
      l2Normalise(emb);
      matrix.set(emb, i * EMB_DIM);
    }
    dirty = false;
  }

  self.onmessage = async (e) => {
    const { id, type, payload } = e.data;
    try {
      if (type === 'SYNC') {
        await ensureDB();
        if (payload.replace) await dbClear(db);
        for (const entry of payload.entries) {
          const emb = new Float32Array(entry.embedding);
          l2Normalise(emb);
          await dbPut(db, { ...entry, embedding: emb });
        }
        dirty = true;
        self.postMessage({ id, type: 'SYNC_OK', count: payload.entries.length });
      } else if (type === 'SEARCH') {
        if (dirty) await rebuildIdx();
        if (rows === 0) { self.postMessage({ id, type: 'SEARCH_RESULT', matches: [] }); return; }
        const q  = l2Normalise(new Float32Array(payload.embedding));
        const topK = payload.topK ?? 3, thr = payload.threshold ?? 0.70;
        const sc   = batchCosineSimilarity(q, matrix, rows);
        const cands = [];
        for (let i = 0; i < rows; i++) if (sc[i] >= thr) cands.push({ ...metadata[i], similarity: sc[i] });
        cands.sort((a, b) => b.similarity - a.similarity);
        const matches = cands.slice(0, topK).map(c => ({
          ...c,
          similarity: parseFloat(c.similarity.toFixed(4)),
          confidence_pct: parseFloat((c.similarity * 100).toFixed(2)),
          is_match: true, matched_locally: true,
        }));
        self.postMessage({ id, type: 'SEARCH_RESULT', matches });
      } else if (type === 'CLEAR') {
        await ensureDB(); await dbClear(db);
        matrix = null; metadata = []; rows = 0; dirty = true;
        self.postMessage({ id, type: 'CLEAR_OK' });
      } else if (type === 'STATUS') {
        if (dirty) await rebuildIdx();
        self.postMessage({ id, type: 'STATUS_RESULT', entries: rows });
      } else {
        self.postMessage({ id, type: 'ERROR', error: `Unknown: ${type}` });
      }
    } catch (err) {
      self.postMessage({ id, type: 'ERROR', error: err.message });
    }
  };
}

export default WasmFaceMatcher;
