import { svelte } from '@sveltejs/vite-plugin-svelte';
import { defineConfig } from 'vitest/config';

// The build goes straight into the Go embed directory (internal/web).
// emptyOutDir removes dist/.gitkeep; `make web` puts it back.
export default defineConfig({
  plugins: [svelte()],
  build: {
    outDir: '../internal/web/dist',
    emptyOutDir: true,
    target: 'es2022',
  },
  server: {
    // `npm run dev` talks to a core started with `bin/thin-ha serve`.
    proxy: {
      '/health': 'http://127.0.0.1:8080',
      '/api': { target: 'http://127.0.0.1:8080', ws: true },
    },
  },
  test: {
    include: ['src/**/*.test.ts'],
    environment: 'node',
  },
});
