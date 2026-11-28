import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [react()],
  build: {
    // The Go binary embeds the build from here.
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
  },
  server: {
    // Run Branchverse with BRANCHVERSE_DOMAIN=localhost next to "npm run dev".
    proxy: { '/api': 'http://127.0.0.1:8080' },
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
    setupFiles: ['src/test/setup.ts'],
    restoreMocks: true,
    unstubGlobals: true,
  },
});
