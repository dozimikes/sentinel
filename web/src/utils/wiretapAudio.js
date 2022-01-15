/**
 * SENTINEL Wiretap Audio Engine
 * ==============================
 * Full tactical audio suite for the SIGINT call tracing demo:
 *
 *   startRadioStatic()     — continuous GSM radio hiss + carrier hum (for active call background)
 *   stopRadioStatic()
 *   playRing()             — GSM ring tone (DECT-style dual-tone 400ms on / 200ms off)
 *   stopRing()
 *   playConnect()          — call connect confirmation chirp
 *   playDisconnect()       — call ended / line drop tone
 *   playDTMF(digit)        — DTMF tones for digits 0-9, *, #
 *   playSignalFade()       — signal degradation noise burst
 *   playAlert()            — threat alert notification tone
 *   speakIntercept(text)   — Web Speech API TTS for transcript lines
 */

class WiretapAudioEngine {
  constructor() {
    this.ctx          = null;
    this.gainNode     = null;
    this.noiseNode    = null;
    this.osc1         = null;
    this.ringInterval = null;
    this.isPlaying    = false;
    this.speechSynth  = typeof window !== 'undefined' && window.speechSynthesis
      ? window.speechSynthesis : null;
    this.lastSpokenText = '';
  }

  // ── Lazy AudioContext init ─────────────────────────────────────────────────

  init() {
    if (this.ctx) return true;
    try {
      const AudioContext = window.AudioContext || window.webkitAudioContext;
      if (!AudioContext) return false;
      this.ctx      = new AudioContext();
      this.gainNode = this.ctx.createGain();
      this.gainNode.gain.setValueAtTime(0.12, this.ctx.currentTime);
      this.gainNode.connect(this.ctx.destination);
      return true;
    } catch { return false; }
  }

  _resume() {
    if (this.ctx?.state === 'suspended') this.ctx.resume();
  }

  // ── Helpers ───────────────────────────────────────────────────────────────

  /**
   * Create and connect an oscillator that plays for `durationS` seconds.
   * Returns the oscillator node.
   */
  _beep(freq, durationS, gainVal = 0.08, type = 'sine', startOffset = 0) {
    if (!this.init()) return null;
    this._resume();
    try {
      const osc  = this.ctx.createOscillator();
      const gain = this.ctx.createGain();
      osc.type      = type;
      osc.frequency.setValueAtTime(freq, this.ctx.currentTime);
      gain.gain.setValueAtTime(0, this.ctx.currentTime);
      gain.gain.linearRampToValueAtTime(gainVal, this.ctx.currentTime + startOffset + 0.01);
      gain.gain.setValueAtTime(gainVal, this.ctx.currentTime + startOffset + durationS - 0.01);
      gain.gain.linearRampToValueAtTime(0, this.ctx.currentTime + startOffset + durationS);
      osc.connect(gain);
      gain.connect(this.gainNode);
      osc.start(this.ctx.currentTime + startOffset);
      osc.stop(this.ctx.currentTime + startOffset + durationS);
      return osc;
    } catch { return null; }
  }

  // ── Radio static / carrier ─────────────────────────────────────────────────

  startRadioStatic() {
    if (!this.init() || this.isPlaying) return;
    this._resume();
    try {
      // White noise buffer (2s looping)
      const sr     = this.ctx.sampleRate;
      const buf    = this.ctx.createBuffer(1, sr * 2, sr);
      const data   = buf.getChannelData(0);
      for (let i = 0; i < data.length; i++) data[i] = Math.random() * 2 - 1;

      this.noiseNode = this.ctx.createBufferSource();
      this.noiseNode.buffer = buf;
      this.noiseNode.loop   = true;

      // Telephone bandpass 300–3400 Hz
      const bp  = this.ctx.createBiquadFilter();
      bp.type   = 'bandpass';
      bp.frequency.setValueAtTime(1000, this.ctx.currentTime);
      bp.Q.setValueAtTime(1.5, this.ctx.currentTime);

      const ng  = this.ctx.createGain();
      ng.gain.setValueAtTime(0.012, this.ctx.currentTime);

      this.noiseNode.connect(bp);
      bp.connect(ng);
      ng.connect(this.gainNode);
      this.noiseNode.start(0);

      // Carrier hum 420 Hz (typical tactical radio audio)
      this.osc1 = this.ctx.createOscillator();
      this.osc1.type = 'sine';
      this.osc1.frequency.setValueAtTime(420, this.ctx.currentTime);
      const og = this.ctx.createGain();
      og.gain.setValueAtTime(0.006, this.ctx.currentTime);
      this.osc1.connect(og);
      og.connect(this.gainNode);
      this.osc1.start(0);

      this.isPlaying = true;
    } catch (e) { console.warn('[WiretapAudio] static start:', e); }
  }

  stopRadioStatic() {
    if (!this.isPlaying) return;
    try {
      this.noiseNode?.stop(); this.noiseNode?.disconnect();
      this.osc1?.stop();      this.osc1?.disconnect();
    } catch { /* already stopped */ }
    this.isPlaying = false;
  }

  // ── GSM ring tone ─────────────────────────────────────────────────────────
  // DECT dual-tone: 400 Hz + 450 Hz · 400ms ON / 200ms OFF / repeat

  playRing() {
    if (!this.init()) return;
    this._resume();
    this.stopRing();

    const playOnce = () => {
      try {
        [400, 450].forEach((f, i) => {
          const osc  = this.ctx.createOscillator();
          const gain = this.ctx.createGain();
          osc.type   = 'sine';
          osc.frequency.setValueAtTime(f, this.ctx.currentTime);
          gain.gain.setValueAtTime(0, this.ctx.currentTime);
          gain.gain.linearRampToValueAtTime(0.06 - i * 0.01, this.ctx.currentTime + 0.01);
          gain.gain.setValueAtTime(0.06 - i * 0.01, this.ctx.currentTime + 0.38);
          gain.gain.linearRampToValueAtTime(0, this.ctx.currentTime + 0.40);
          osc.connect(gain);
          gain.connect(this.gainNode);
          osc.start(this.ctx.currentTime);
          osc.stop(this.ctx.currentTime + 0.41);
        });
      } catch { /* ctx closed */ }
    };

    playOnce();
    this.ringInterval = setInterval(playOnce, 600); // 400ms on + 200ms off
  }

  stopRing() {
    if (this.ringInterval) { clearInterval(this.ringInterval); this.ringInterval = null; }
  }

  // ── Call connect chirp ────────────────────────────────────────────────────
  // Two ascending tones: 800 Hz -> 1200 Hz (like a relay click + confirmation)

  playConnect() {
    this.stopRing();
    if (!this.init()) return;
    this._resume();
    this._beep(800,  0.08, 0.09, 'sine', 0.00);
    this._beep(1200, 0.12, 0.09, 'sine', 0.10);
    // Start radio static after connect
    setTimeout(() => this.startRadioStatic(), 250);
  }

  // ── Call disconnect / line drop ───────────────────────────────────────────
  // Three descending tones + fade out

  playDisconnect() {
    this.stopRadioStatic();
    if (!this.init()) return;
    this._resume();
    this._beep(900, 0.10, 0.10, 'sine',   0.00);
    this._beep(600, 0.10, 0.08, 'sine',   0.12);
    this._beep(300, 0.18, 0.06, 'sine',   0.25);
  }

  // ── DTMF tones ────────────────────────────────────────────────────────────
  // Standard ITU-T Q.24 DTMF frequencies

  playDTMF(digit) {
    const DTMF = {
      '1': [697, 1209], '2': [697, 1336], '3': [697, 1477],
      '4': [770, 1209], '5': [770, 1336], '6': [770, 1477],
      '7': [852, 1209], '8': [852, 1336], '9': [852, 1477],
      '*': [941, 1209], '0': [941, 1336], '#': [941, 1477],
    };
    const pair = DTMF[String(digit)];
    if (!pair || !this.init()) return;
    this._resume();
    pair.forEach(f => this._beep(f, 0.12, 0.07, 'sine', 0));
  }

  // ── Signal fade / degradation ─────────────────────────────────────────────
  // Pitched noise burst with rapid FM modulation — sounds like GSM fading

  playSignalFade() {
    if (!this.init()) return;
    this._resume();
    try {
      const sr    = this.ctx.sampleRate;
      const dur   = 0.6;
      const buf   = this.ctx.createBuffer(1, Math.floor(sr * dur), sr);
      const data  = buf.getChannelData(0);
      for (let i = 0; i < data.length; i++) {
        const t = i / sr;
        const env = Math.sin(Math.PI * t / dur);
        data[i] = (Math.random() * 2 - 1) * env * Math.sin(2 * Math.PI * 800 * t);
      }
      const src  = this.ctx.createBufferSource();
      src.buffer = buf;
      const gain = this.ctx.createGain();
      gain.gain.setValueAtTime(0.15, this.ctx.currentTime);
      src.connect(gain);
      gain.connect(this.gainNode);
      src.start(0);
    } catch { /* ignore */ }
  }

  // ── Threat alert tone ─────────────────────────────────────────────────────
  // Fast repeating high-pitched alert: 1500 Hz 3x

  playAlert() {
    if (!this.init()) return;
    this._resume();
    [0.00, 0.15, 0.30].forEach(offset => {
      this._beep(1500, 0.10, 0.12, 'square', offset);
    });
  }

  // ── Speech synthesis ──────────────────────────────────────────────────────
  // Speaks intercepted transcript lines through the system TTS engine

  speakIntercept(text) {
    if (!this.speechSynth) return;
    if (this.lastSpokenText === text) return;
    this.lastSpokenText = text;
    try {
      this.speechSynth.cancel();
      const clean     = text.replace(/["""''...]/g, ' ').trim();
      const utterance = new SpeechSynthesisUtterance(clean);
      utterance.rate   = 1.05;
      utterance.pitch  = 0.85;
      utterance.volume = 0.88;

      const voices = this.speechSynth.getVoices();
      if (voices?.length) {
        const preferred = voices.find(v =>
          v.lang?.startsWith('en') &&
          (v.name.includes('Male') || v.name.includes('David') ||
           v.name.includes('Natural') || v.name.includes('Guy'))
        );
        if (preferred) utterance.voice = preferred;
      }
      this.speechSynth.speak(utterance);
    } catch (e) { console.warn('[WiretapAudio] TTS:', e); }
  }
}

export const wiretapAudio = new WiretapAudioEngine();
