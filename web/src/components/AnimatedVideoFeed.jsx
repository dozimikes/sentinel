import React, { useRef, useEffect } from 'react';

/**
 * AnimatedVideoFeed renders a dynamic 60fps canvas stream simulating
 * real-time tactical optical, thermal FLIR, and night vision feeds with
 * moving vehicles, persons, scanlines, crosshairs, and noise.
 */
export default function AnimatedVideoFeed({
  camera,
  mode = 'OPTICAL', // OPTICAL | THERMAL_FLIR | NIGHT_VISION
  width = '100%',
  height = '100%',
  style = {}
}) {
  const canvasRef = useRef(null);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    let animationFrameId;
    let frameCount = 0;

    // Simulation objects inside the camera feed
    const persons = [
      { x: 80, y: 110, vx: 0.4, vy: 0.1, label: 'PERSON-1' },
      { x: 190, y: 80, vx: -0.3, vy: 0.2, label: 'PERSON-2' }
    ];
    const vehicle = { x: 140, y: 130, vx: 0.8, vy: 0.05, label: 'HILUX 4x4' };

    const render = () => {
      frameCount++;
      const w = canvas.width;
      const h = canvas.height;

      // 1. Background Gradient / Terrain based on mode
      if (mode === 'THERMAL_FLIR') {
        const grad = ctx.createRadialGradient(w / 2, h / 2, 10, w / 2, h / 2, w * 0.7);
        grad.addColorStop(0, '#7c2d12');
        grad.addColorStop(0.5, '#431407');
        grad.addColorStop(1, '#0c0a09');
        ctx.fillStyle = grad;
      } else if (mode === 'NIGHT_VISION') {
        const grad = ctx.createRadialGradient(w / 2, h / 2, 20, w / 2, h / 2, w * 0.8);
        grad.addColorStop(0, '#14532d');
        grad.addColorStop(0.6, '#052e16');
        grad.addColorStop(1, '#021e10');
        ctx.fillStyle = grad;
      } else {
        // Optical Daylight / Drone 4K
        const grad = ctx.createLinearGradient(0, 0, 0, h);
        grad.addColorStop(0, '#1e293b');
        grad.addColorStop(0.4, '#334155');
        grad.addColorStop(1, '#0f172a');
        ctx.fillStyle = grad;
      }
      ctx.fillRect(0, 0, w, h);

      // 2. Road / Ground Contour Lines
      ctx.strokeStyle = mode === 'THERMAL_FLIR' ? 'rgba(234, 88, 12, 0.25)' : mode === 'NIGHT_VISION' ? 'rgba(74, 222, 128, 0.2)' : 'rgba(148, 163, 184, 0.2)';
      ctx.lineWidth = 2;
      ctx.beginPath();
      ctx.moveTo(0, h * 0.65);
      ctx.lineTo(w, h * 0.75);
      ctx.stroke();

      // 3. Move & Draw Vehicle
      vehicle.x = (vehicle.x + vehicle.vx) % (w + 40);
      if (vehicle.x < -40) vehicle.x = w + 40;

      // Draw vehicle body
      ctx.save();
      ctx.translate(vehicle.x, vehicle.y);
      if (mode === 'THERMAL_FLIR') {
        // Engine heat signature (hot white/orange)
        ctx.fillStyle = '#ffedd5';
        ctx.fillRect(-22, -10, 44, 20);
        ctx.fillStyle = '#ea580c';
        ctx.fillRect(-18, -8, 36, 16);
      } else if (mode === 'NIGHT_VISION') {
        ctx.fillStyle = '#86efac';
        ctx.fillRect(-22, -10, 44, 20);
      } else {
        ctx.fillStyle = '#64748b';
        ctx.fillRect(-22, -10, 44, 20);
        ctx.fillStyle = '#1e293b';
        ctx.fillRect(-14, -8, 16, 16);
      }

      // AI Bounding Box on vehicle
      ctx.strokeStyle = '#22c55e';
      ctx.lineWidth = 1.5;
      ctx.strokeRect(-26, -14, 52, 28);
      ctx.fillStyle = '#22c55e';
      ctx.font = 'bold 8px monospace';
      ctx.fillText(`VEHICLE 94%`, -26, -17);
      ctx.restore();

      // 4. Move & Draw Persons
      persons.forEach((p, idx) => {
        p.x = (p.x + p.vx) % (w + 20);
        p.y = (p.y + p.vy);
        if (p.y > h * 0.85 || p.y < h * 0.4) p.vy *= -1;

        ctx.save();
        ctx.translate(p.x, p.y);

        // Person Heat Signature / Body
        if (mode === 'THERMAL_FLIR') {
          ctx.fillStyle = '#fed7aa'; // Body heat
          ctx.beginPath();
          ctx.arc(0, -10, 4, 0, Math.PI * 2); // Head
          ctx.fill();
          ctx.fillRect(-3, -6, 6, 14); // Torso
        } else if (mode === 'NIGHT_VISION') {
          ctx.fillStyle = '#4ade80';
          ctx.beginPath();
          ctx.arc(0, -10, 4, 0, Math.PI * 2);
          ctx.fill();
          ctx.fillRect(-3, -6, 6, 14);
        } else {
          ctx.fillStyle = '#cbd5e1';
          ctx.beginPath();
          ctx.arc(0, -10, 4, 0, Math.PI * 2);
          ctx.fill();
          ctx.fillRect(-3, -6, 6, 14);
        }

        // AI Bounding box
        ctx.strokeStyle = idx === 0 ? '#38bdf8' : '#f59e0b';
        ctx.lineWidth = 1;
        ctx.strokeRect(-8, -17, 16, 28);
        ctx.fillStyle = idx === 0 ? '#38bdf8' : '#f59e0b';
        ctx.font = '7px monospace';
        ctx.fillText(p.label, -8, -19);
        ctx.restore();
      });

      // 5. Tactical Center Crosshair & Reticle
      ctx.strokeStyle = mode === 'THERMAL_FLIR' ? 'rgba(255, 255, 255, 0.7)' : mode === 'NIGHT_VISION' ? 'rgba(74, 222, 128, 0.8)' : 'rgba(34, 197, 94, 0.8)';
      ctx.lineWidth = 1.5;
      const cx = w / 2;
      const cy = h / 2;
      const r = 24;

      // Crosshair lines
      ctx.beginPath();
      ctx.moveTo(cx - r, cy);
      ctx.lineTo(cx - 6, cy);
      ctx.moveTo(cx + 6, cy);
      ctx.lineTo(cx + r, cy);
      ctx.moveTo(cx, cy - r);
      ctx.lineTo(cx, cy - 6);
      ctx.moveTo(cx, cy + 6);
      ctx.lineTo(cx, cy + r);
      ctx.stroke();

      // Corner Brackets
      const bSize = 12;
      const margin = 14;
      ctx.strokeRect(margin, margin, bSize, 0);
      ctx.strokeRect(margin, margin, 0, bSize);
      ctx.strokeRect(w - margin - bSize, margin, bSize, 0);
      ctx.strokeRect(w - margin, margin, 0, bSize);
      ctx.strokeRect(margin, h - margin, bSize, 0);
      ctx.strokeRect(margin, h - margin - bSize, 0, bSize);
      ctx.strokeRect(w - margin - bSize, h - margin, bSize, 0);
      ctx.strokeRect(w - margin, h - margin - bSize, 0, bSize);

      // 6. Scanlines effect
      ctx.fillStyle = 'rgba(0, 0, 0, 0.12)';
      for (let y = 0; y < h; y += 3) {
        ctx.fillRect(0, y, w, 1);
      }

      // 7. Video Noise / Grain
      if (Math.random() < 0.3) {
        ctx.fillStyle = 'rgba(255, 255, 255, 0.04)';
        for (let i = 0; i < 40; i++) {
          ctx.fillRect(Math.random() * w, Math.random() * h, 2, 2);
        }
      }

      animationFrameId = requestAnimationFrame(render);
    };

    render();

    return () => {
      cancelAnimationFrame(animationFrameId);
    };
  }, [mode]);

  return (
    <div style={{ width, height, position: 'relative', overflow: 'hidden', ...style }}>
      <canvas
        ref={canvasRef}
        width={360}
        height={220}
        style={{ width: '100%', height: '100%', display: 'block', objectFit: 'cover' }}
      />
    </div>
  );
}
