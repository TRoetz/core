import { fileURLToPath } from 'node:url';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vite';

// Windshift Crew console. Re-uses src/lib components and the design system,
// but builds to ../crew/web/dist (embedded by the crew binary) and never into
// dist/, which the windshift binary embeds.
export default defineConfig({
  root: fileURLToPath(new URL('./src/crew', import.meta.url)),
  publicDir: false,
  base: './',
  // The root is src/crew, so point the plugin at svelte.config.js explicitly:
  // shared lib dialogs need its MeltUI preprocessor.
  plugins: [
    svelte({ configFile: fileURLToPath(new URL('./svelte.config.js', import.meta.url)) }),
    tailwindcss(),
  ],
  server: {
    port: 5556,
    proxy: {
      '/api': { target: 'http://localhost:8090', changeOrigin: true },
    },
  },
  build: {
    sourcemap: false,
    outDir: fileURLToPath(new URL('../crew/web/dist', import.meta.url)),
    emptyOutDir: true,
    assetsDir: 'assets',
  },
});
