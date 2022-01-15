import React, { useState } from 'react';
import { Network, Database, ArrowRight, CheckCircle2, AlertCircle, Shield, GitCommit } from 'lucide-react';

export default function KnowledgeGraphView() {
  const [activeNode, setActiveNode] = useState('obs-9082');

  const nodes = [
    { id: 'sensor-radar-01', type: 'SENSOR', label: 'Radar Node 01', zone: 'Sector 14', confidence: '1.0 (P0)' },
    { id: 'obs-9082', type: 'OBSERVATION', label: 'Track #9042 Detected', zone: 'Sector 14', confidence: '0.94' },
    { id: 'entity-v901', type: 'ENTITY', label: 'Consequential Vehicle V-901', zone: 'Sector 14', confidence: '0.92' },
    { id: 'inc-0421', type: 'INCIDENT', label: 'Unauthorized Perimeter Boundary Event', zone: 'Sector 14', confidence: '0.95' },
    { id: 'bio-ev-08', type: 'IDENTITY_EVIDENCE', label: 'Biometric Candidate Candidate-104', class: 'Biometric (Highest Reliability)', confidence: '0.88' },
    { id: 'app-ev-09', type: 'IDENTITY_EVIDENCE', label: 'Gait / Clothing Association', class: 'AppearanceContext (Association Signal)', confidence: '0.72' }
  ];

  const edges = [
    { from: 'sensor-radar-01', rel: 'PRODUCED', to: 'obs-9082', card: '1:N' },
    { from: 'obs-9082', rel: 'CONCERNS', to: 'entity-v901', card: '1:1' },
    { from: 'obs-9082', rel: 'SUPPORTED_BY', to: 'bio-ev-08', card: '1:1' },
    { from: 'obs-9082', rel: 'CORROBORATES', to: 'app-ev-09', card: '1:1' },
    { from: 'inc-0421', rel: 'CONTAINS', to: 'obs-9082', card: '1:N' }
  ];

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
      
      {/* Header */}
      <div className="glass-panel" style={{ padding: '14px 20px', display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
          <Network color="var(--color-accent-purple)" size={20} />
          <div>
            <h3 className="font-display" style={{ fontSize: '1rem', fontWeight: '700' }}>Event Intelligence Property Graph (§7.1, §9b)</h3>
            <p style={{ fontSize: '0.75rem', color: 'var(--text-muted)' }}>Structured Entity/Relationship Model & Identity Evidence Classification</p>
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
          <span className="badge badge-purple">Neo4j Engine</span>
          <span className="badge badge-cyan">Scale Threshold: &lt;20M Nodes</span>
        </div>
      </div>

      {/* Main Container */}
      <div style={{ display: 'grid', gridTemplateColumns: '1fr 340px', gap: '16px' }}>
        
        {/* Interactive Graph Canvas */}
        <div className="glass-panel" style={{ padding: '24px', minHeight: '500px', display: 'flex', flexDirection: 'column', gap: '20px' }}>
          
          {/* Identity Evidence Classification Legend */}
          <div style={{ background: 'rgba(255,255,255,0.03)', padding: '12px 16px', borderRadius: '8px', border: '1px solid var(--glass-border)', display: 'flex', gap: '16px', flexWrap: 'wrap' }}>
            <span style={{ fontSize: '0.75rem', fontWeight: '700', color: 'var(--text-muted)' }}>Evidence Taxonomy (§9b):</span>
            <span className="badge badge-green">Biometric (Class 1)</span>
            <span className="badge badge-cyan">Device / Token</span>
            <span className="badge badge-purple">Credential</span>
            <span className="badge badge-amber">Appearance / Context (Association Only)</span>
          </div>

          {/* Graph Nodes Visualizer Grid */}
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, 1fr)', gap: '16px' }}>
            {nodes.map((node) => {
              const isSelected = activeNode === node.id;
              return (
                <div 
                  key={node.id}
                  onClick={() => setActiveNode(node.id)}
                  className="glass-panel"
                  style={{
                    padding: '16px',
                    cursor: 'pointer',
                    borderColor: isSelected ? 'var(--color-accent-purple)' : 'var(--glass-border)',
                    boxShadow: isSelected ? '0 0 15px rgba(139, 92, 246, 0.3)' : 'none',
                    background: isSelected ? 'rgba(139, 92, 246, 0.1)' : 'var(--bg-card)'
                  }}
                >
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '8px' }}>
                    <span className="badge badge-purple" style={{ fontSize: '0.65rem' }}>{node.type}</span>
                    <span className="font-mono" style={{ fontSize: '0.7rem', color: 'var(--color-accent-cyan)' }}>Conf: {node.confidence}</span>
                  </div>
                  <div style={{ fontSize: '0.9rem', fontWeight: '700', color: '#fff', marginBottom: '4px' }}>{node.label}</div>
                  <div className="font-mono" style={{ fontSize: '0.7rem', color: 'var(--text-muted)' }}>ID: {node.id}</div>
                  {node.class && (
                    <div style={{ fontSize: '0.65rem', color: 'var(--color-accent-amber)', marginTop: '6px', fontWeight: '600' }}>
                      Taxonomy: {node.class}
                    </div>
                  )}
                </div>
              );
            })}
          </div>

        </div>

        {/* Selected Node Connections & Relationships */}
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          
          <div className="glass-panel" style={{ padding: '16px' }}>
            <h4 style={{ fontSize: '0.85rem', fontWeight: '700', textTransform: 'uppercase', color: 'var(--text-muted)', marginBottom: '12px' }}>
              Relationship Topology
            </h4>
            <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
              {edges.map((e, idx) => (
                <div key={idx} style={{ background: 'rgba(255,255,255,0.03)', padding: '10px', borderRadius: '8px', border: '1px solid var(--glass-border)' }}>
                  <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', fontSize: '0.75rem', marginBottom: '4px' }}>
                    <span className="font-mono" style={{ color: 'var(--color-accent-cyan)' }}>{e.from}</span>
                    <ArrowRight size={12} color="var(--text-muted)" />
                    <span className="font-mono" style={{ color: 'var(--color-accent-purple)' }}>{e.to}</span>
                  </div>
                  <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                    <span className="badge badge-amber" style={{ fontSize: '0.65rem' }}>rel: {e.rel}</span>
                    <span style={{ fontSize: '0.65rem', color: 'var(--text-muted)' }}>cardinality: {e.card}</span>
                  </div>
                </div>
              ))}
            </div>
          </div>

          {/* Temporal / Spatial Query Engine */}
          <div className="glass-panel" style={{ padding: '16px' }}>
            <h4 style={{ fontSize: '0.85rem', fontWeight: '700', textTransform: 'uppercase', color: 'var(--text-muted)', marginBottom: '10px' }}>
              Query Router Architecture
            </h4>
            <p style={{ fontSize: '0.75rem', color: 'var(--text-muted)', lineHeight: 1.4 }}>
              Spatial & temporal aggregation queries route to TimescaleDB/Elasticsearch range indexes; graph relationships route to Neo4j.
            </p>
          </div>

        </div>

      </div>

    </div>
  );
}
