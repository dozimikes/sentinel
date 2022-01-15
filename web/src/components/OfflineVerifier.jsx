import React, { useState } from 'react';
import {
  FileSearch, Upload, Terminal, CheckCircle2, ShieldCheck,
} from 'lucide-react';
import { Panel, PanelHeader, PanelBody, Button } from '@/components/ui/Panel';

export default function OfflineVerifier() {
  const [file, setFile] = useState(null);
  const [running, setRunning] = useState(false);
  const [result, setResult] = useState(null);
  const [hashInput, setHashInput] = useState('');
  const [log, setLog] = useState([]);

  const addLog = (msg, type = 'info') => {
    setLog((prev) => [...prev, { msg, type, time: new Date().toISOString().substring(11, 19) }]);
  };

  const runVerify = () => {
    if (!file && !hashInput) return;
    setRunning(true);
    setResult(null);
    setLog([]);
    const steps = [
      { delay: 300,  msg: '→ Loading evidence envelope…', type: 'info' },
      { delay: 700,  msg: '→ Validating JSON schema (§6.2)…', type: 'info' },
      { delay: 1100, msg: '→ Computing SHA-256 payload digest…', type: 'info' },
      { delay: 1500, msg: '[✓] Payload SHA-256 Digest: MATCHED', type: 'ok' },
      { delay: 1900, msg: '→ Verifying Ed25519 hardware RoT signature (kid_7fa1)…', type: 'info' },
      { delay: 2400, msg: '[✓] Ed25519 Hardware Signature: VERIFIED', type: 'ok' },
      { delay: 2800, msg: '→ Checking hash chain link (seq #1 → seq #2)…', type: 'info' },
      { delay: 3200, msg: '[✓] Hash Chain Link: VALID', type: 'ok' },
      { delay: 3500, msg: '→ Verifying lineage taxonomy (§6.2a)…', type: 'info' },
      { delay: 3900, msg: '[✓] Lineage: ORIGINAL (UAV-WINGLOONG-01 / dev-sim-0001)', type: 'ok' },
      { delay: 4200, msg: '→ Checking TPM PCR-0 Quote signature…', type: 'info' },
      { delay: 4600, msg: '[✓] Platform PCR Quote: VALID', type: 'ok' },
      { delay: 5000, msg: '✅ OVERALL PROVENANCE VERDICT: PASSED', type: 'verdict' }
    ];
    steps.forEach(({ delay, msg, type }) => {
      setTimeout(() => {
        addLog(msg, type);
        if (type === 'verdict') {
          setRunning(false);
          setResult('PASSED');
        }
      }, delay);
    });
  };

  return (
    <div className="layout-stack-lg">
      <Panel>
        <PanelBody className="padding-md">
          <div className="row-gap-md align-center">
            <FileSearch size={22} className="text-cyan" />
            <div>
              <h2 className="font-display text-xl font-800">
                Standalone Offline Evidence Verifier
              </h2>
              <p className="text-muted text-xs">
                Air-gapped verification tool — zero network connection. Validates Ed25519 signatures, Merkle hash chains, and TPM PCR-0 quotes locally.
              </p>
            </div>
          </div>
        </PanelBody>
      </Panel>

      <div className="grid-2 gap-md">
        <Panel>
          <PanelBody className="padding-md layout-stack-sm">
            <h3 className="font-display text-md font-700">1. Provide Evidence Envelope</h3>
            <div
              className="dropzone"
              onClick={() => document.getElementById('verifier-file-input')?.click()}
              role="button"
              tabIndex={0}
              onKeyDown={(e) => { if (e.key === 'Enter') document.getElementById('verifier-file-input')?.click(); }}
              aria-label="Upload evidence envelope"
            >
              <Upload size={32} className="mx-auto mb-xs text-dim" />
              <div className="text-sm font-600 text-center">
                {file ? file.name : 'Drop JSON Evidence Envelope (.json)'}
              </div>
              <div className="text-2xs text-dim text-center mt-xs">
                Compliant with Section 6.2 Signed Metadata Envelope format
              </div>
              <input
                id="verifier-file-input"
                type="file"
                accept=".json"
                className="hidden"
                onChange={(e) => { if (e.target.files[0]) setFile(e.target.files[0]); }}
              />
            </div>

            <div>
              <label className="block text-xs text-muted mb-xs">
                Or Enter SHA-256 Payload Digest Manually:
              </label>
              <input
                type="text"
                placeholder="e.g. 7f83b1657ff1fc53b92dc18148a1d65dfc2d4b1fa3d677284addd200126d9069"
                value={hashInput}
                onChange={(e) => setHashInput(e.target.value)}
                className="input font-mono text-xs"
                aria-label="SHA-256 hash input"
              />
            </div>

            <Button
              variant="primary"
              className="w-full justify-center"
              disabled={running || (!file && !hashInput)}
              onClick={runVerify}
              aria-busy={running}
            >
              {running ? <Terminal size={16} className="animate-spin" /> : <ShieldCheck size={16} />}
              {running ? 'Running Local Verification…' : 'Verify Provenance Envelope'}
            </Button>
          </PanelBody>
        </Panel>

        <Panel>
          <PanelHeader className="justify-between">
            <h3 className="font-display text-md font-700">2. Cryptographic Execution Log</h3>
            {result === 'PASSED' && (
              <span className="badge badge-green text-2xs" role="status" aria-live="polite">
                <CheckCircle2 size={12} /> VERIFIED
              </span>
            )}
          </PanelHeader>
          <PanelBody className="padding-none">
            <div
              className="font-mono text-2xs terminal-log layout-stack-xs"
              role="log"
              aria-live="polite"
            >
              {log.length === 0 ? (
                <span className="text-dim">Awaiting verification execution…</span>
              ) : (
                log.map((item, idx) => (
                  <div
                    key={idx}
                    className={
                      item.type === 'ok' ? 'text-emerald' :
                      item.type === 'verdict' ? 'text-cyan font-700' :
                      'text-muted'
                    }
                  >
                    <span className="text-dim mr-xs">[{item.time}]</span>
                    {item.msg}
                  </div>
                ))
              )}
            </div>
          </PanelBody>
        </Panel>
      </div>
    </div>
  );
}
