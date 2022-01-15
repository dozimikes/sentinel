import { defineConfig, loadEnv } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '');
  const apiBase = env.VITE_API_BASE_URL || 'http://127.0.0.1:8000';
  const analystApi = env.VITE_ANALYST_API_URL || 'http://127.0.0.1:8080';

  return {
    plugins: [react()],
    resolve: {
      alias: {
        '@': new URL('./src', import.meta.url).pathname,
      },
    },
    server: {
      port: parseInt(env.VITE_PORT || '5173', 10),
      host: true,
      proxy: {
        '/api': {
          target: apiBase,
          changeOrigin: true,
          rewrite: (p) => p,
          configure: (proxy) => {
            proxy.on('error', (err) => {
              console.warn('[proxy] API upstream unavailable (resilient fallback active):', err.code);
            });
          },
        },
        '/analyst': {
          target: analystApi,
          changeOrigin: true,
          rewrite: (p) => p.replace(/^\/analyst/, '/api'),
        },
        '/ws': {
          target: apiBase.replace('http', 'ws'),
          ws: true,
          changeOrigin: true,
        },
        '/streams': {
          target: apiBase.replace('http', 'ws'),
          ws: true,
          changeOrigin: true,
        },
      },
    },
    build: {
      target: 'es2022',
      sourcemap: true,
      rollupOptions: {
        output: {
      manualChunks: (id) => {
            if (id.includes('react') || id.includes('react-dom') || id.includes('react-router-dom') || id.includes('zustand')) return 'react-core';
            if (id.includes('leaflet') || id.includes('react-leaflet')) return 'leaflet-map';
            if (id.includes('face-api') || id.includes('@tensorflow')) return 'ml-face';
            if (id.includes('sonner')) return 'sonner-toast';
            if (id.includes('lucide-react')) return 'lucide-icons';
          },
        },
      },
    },
    optimizeDeps: {
      include: ['react', 'react-dom', 'react-router-dom', 'zustand', 'sonner', 'clsx'],
    },
  };
});
